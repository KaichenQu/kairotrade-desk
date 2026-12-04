package market

import (
	"context"
	"encoding/json"
	"errors"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var errFinnhubUnavailable = errors.New("analyst source unavailable")

func finnhubCacheKey(app *core.App, suffix string) string {
	return "market:finnhub:" + hash(app.Get("FINNHUB_API_KEY", ""))[:16] + ":" + suffix
}
func (s *Service) finnhubKey(suffix string) string { return finnhubCacheKey(s.app, suffix) }
func finnhubScope(path string, params url.Values) string {
	if path == "/news" {
		return path + ":" + params.Get("category")
	}
	return path
}

// WaitFinnhub waits for recoverable shared cooldowns; permission cooldowns beyond the caller's deadline fail closed.
func WaitFinnhub(ctx context.Context, app *core.App, path string, params url.Values) error {
	if app.Cache == nil {
		return core.ErrCacheUnavailable
	}
	scope := finnhubScope(path, params)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var until time.Time
		for _, suffix := range []string{"cooldown", "cooldown:" + scope} {
			var marker M
			if _, err := app.Cache.Get(ctx, finnhubCacheKey(app, suffix), &marker); err != nil {
				return err
			}
			if at := parseISO(marker["until"]); at.After(until) {
				until = at
			}
		}
		if !until.After(time.Now()) {
			return nil
		}
		if deadline, ok := ctx.Deadline(); ok && !until.Before(deadline) {
			return core.ErrSourceCooldown
		}
		timer := time.NewTimer(min(time.Until(until), 250*time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *Service) finnhubCooldown(ctx context.Context, scope string) M {
	for _, suffix := range []string{"cooldown", "cooldown:" + scope} {
		var marker M
		_, _ = s.store().Get(ctx, s.finnhubKey(suffix), &marker)
		if parseISO(marker["until"]).After(s.now()) {
			return marker
		}
	}
	return nil
}

// News and recommendations share the credential's request pace and cooldown across instances.
func (s *Service) finnhubJSON(ctx context.Context, path string, params url.Values, out any) error {
	// Leave time for cache operations rather than starting them on an expiring context.
	deadline, hasDeadline := ctx.Deadline()
	exhausted := func() bool { return ctx.Err() != nil || (hasDeadline && time.Until(deadline) <= 50*time.Millisecond) }
	if exhausted() {
		return errFinnhubUnavailable
	}
	scope := finnhubScope(path, params)
	if s.app.Get("FINNHUB_API_KEY", "") == "" || s.finnhubCooldown(ctx, scope) != nil {
		return errFinnhubUnavailable
	}
	for {
		if exhausted() {
			return errFinnhubUnavailable
		}
		_, acquired, err := s.store().Acquire(ctx, s.finnhubKey("request"), 1100*time.Millisecond)
		if err != nil {
			return errFinnhubUnavailable
		}
		if acquired {
			break
		}
		select {
		case <-ctx.Done():
			return errFinnhubUnavailable
		case <-time.After(50 * time.Millisecond):
		}
	}
	if exhausted() || s.finnhubCooldown(ctx, scope) != nil {
		return errFinnhubUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://finnhub.io/api/v1"+path+"?"+params.Encode(), nil)
	if err != nil {
		return errFinnhubUnavailable
	}
	req.Header.Set("X-Finnhub-Token", s.app.Get("FINNHUB_API_KEY", ""))
	req.Header.Set("Accept", "application/json")
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return errFinnhubUnavailable
	}
	defer response.Body.Close()
	status := response.StatusCode
	if status == 401 || status == 403 || status == 429 {
		key := s.finnhubKey("cooldown")
		// A forbidden endpoint does not establish that other products reject the credential.
		if status == http.StatusForbidden {
			key = s.finnhubKey("cooldown:" + scope)
		}
		cooldown := time.Hour
		if status == 401 || status == 403 {
			failures := 0
			_, _ = s.store().Get(ctx, key+":failures", &failures)
			failures = min(6, failures+1)
			cooldown = min(24*time.Hour, time.Hour<<(failures-1))
			_ = s.store().SetShared(ctx, key+":failures", failures, 7*24*time.Hour)
		}
		if status == 429 {
			cooldown = time.Minute
			value := response.Header.Get("Retry-After")
			if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds > 0 {
				cooldown = max(cooldown, time.Duration(min(seconds, 86400))*time.Second)
			} else if at, err := http.ParseTime(value); err == nil {
				cooldown = max(cooldown, min(at.Sub(s.now()), 24*time.Hour))
			}
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		until := iso(s.now().Add(cooldown))
		_ = s.store().SetShared(saveCtx, key, M{"until": until, "status": status}, cooldown)
		logScope := "credential"
		if status == http.StatusForbidden {
			logScope = scope
		}
		slog.Warn("finnhub_cooldown", "status", status, "scope", logScope, "until", until)
	}
	if status != http.StatusOK {
		return errFinnhubUnavailable
	}
	data, err := readLimited(response.Body, 8<<20)
	if err != nil || json.Unmarshal(data, out) != nil {
		return errFinnhubUnavailable
	}
	for _, suffix := range []string{"cooldown", "cooldown:" + scope} {
		_ = s.app.Cache.Delete(ctx, s.finnhubKey(suffix)+":failures")
	}
	return nil
}

const usStockTypesKey = "public:finnhub:us-stock-types:v1"

// USStockTypes maps the US listings Finnhub types "Common Stock" or "ADR" to that type. The scan and the daily picks
// share this one weekly download; each passes its own paced Finnhub reader for a cache miss.
func USStockTypes(ctx context.Context, app *core.App, read func(context.Context, string, url.Values, any) error) (map[string]string, error) {
	var types map[string]string
	if hit, err := app.Cache.Get(ctx, usStockTypesKey, &types); err != nil || hit {
		return types, err
	}
	var listed []struct {
		Symbol string `json:"symbol"`
		Type   string `json:"type"`
	}
	if err := read(ctx, "/stock/symbol", url.Values{"exchange": {"US"}}, &listed); err != nil {
		return nil, err
	}
	types = map[string]string{}
	for _, row := range listed {
		if row.Type == "Common Stock" || row.Type == "ADR" {
			types[row.Symbol] = row.Type
		}
	}
	if len(types) == 0 {
		return nil, errFinnhubUnavailable
	}
	return types, app.Cache.SetShared(ctx, usStockTypesKey, types, 7*24*time.Hour)
}

// FinnhubJSON lets scheduled research jobs share this credential's pacing and cooldowns.
func (s *Service) FinnhubJSON(ctx context.Context, path string, params url.Values, out any) error {
	return s.finnhubJSON(ctx, path, params, out)
}
