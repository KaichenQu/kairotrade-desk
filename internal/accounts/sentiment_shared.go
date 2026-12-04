package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

const sentimentMaxEntries = 128
const sentimentItemBytes = 96 << 10
const sentimentTTL = 72 * time.Hour

var sentimentIndexKey = core.PublicKey("sentiment", "index")
var sentimentDemandKey = core.PublicKey("sentiment", "demand")

func sentimentEmptyKey(symbol string) string { return core.PublicKey("sentiment-empty", symbol) }

var sentimentBaseKey = core.PublicKey("sentiment", "base")

func sentimentItemKey(symbol string) string { return core.PublicKey("sentiment", symbol) }

// The lock serializes the bounded index and demand queue across API processes.
func (s *Service) sentimentLocked(ctx context.Context, work func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	key := core.PublicKey("sentiment", "mutation")
	for {
		token, acquired, err := s.app.Cache.Acquire(ctx, key, 10*time.Second)
		if err != nil {
			return err
		}
		if acquired {
			defer s.app.Cache.Release(context.WithoutCancel(ctx), key, token)
			return work(ctx)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (s *Service) storeSentiment(ctx context.Context, digest sentimentDigest, ttl time.Duration) error {
	return s.sentimentLocked(ctx, func(ctx context.Context) error {
		index := map[string]string{}
		if _, err := s.app.Cache.Get(ctx, sentimentIndexKey, &index); err != nil {
			return err
		}
		pending := map[string]time.Time{}
		if _, err := s.app.Cache.Get(ctx, sentimentDemandKey, &pending); err != nil {
			return err
		}
		for _, item := range digest.Items {
			if !market.ValidPublicSymbol(item.Symbol) {
				return core.Copy("请输入有效的标的代码。", "invalid sentiment symbol")
			}
			entry := sentimentDigest{GeneratedAt: digest.GeneratedAt, Items: []sentimentItem{item}}
			raw, err := json.Marshal(entry)
			if err != nil {
				return err
			}
			if len(raw) > sentimentItemBytes {
				return errors.New("sentiment item too large")
			}
			if err := s.app.Cache.SetShared(ctx, sentimentItemKey(item.Symbol), entry, ttl); err != nil {
				return err
			}
			// The index is only for enumeration; each symbol's Redis TTL owns its freshness.
			index[item.Symbol] = time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
			delete(pending, item.Symbol)
			if len(item.Posts) == 0 {
				if err := s.app.Cache.SetShared(ctx, sentimentEmptyKey(item.Symbol), true, 7*24*time.Hour); err != nil {
					return err
				}
			} else if err := s.app.Cache.Delete(ctx, sentimentEmptyKey(item.Symbol)); err != nil {
				return err
			}
		}
		ordered := slices.SortedFunc(maps.Keys(index), func(a, b string) int {
			if c := strings.Compare(index[a], index[b]); c != 0 {
				return c
			}
			return strings.Compare(a, b)
		})
		for _, symbol := range ordered[:max(0, len(ordered)-sentimentMaxEntries)] {
			if err := s.app.Cache.Delete(ctx, sentimentItemKey(symbol)); err != nil {
				return err
			}
			delete(index, symbol)
		}
		if err := s.app.Cache.SetShared(ctx, sentimentIndexKey, index, sentimentTTL); err != nil {
			return err
		}
		if err := s.app.Cache.SetShared(ctx, sentimentDemandKey, pending, 7*24*time.Hour); err != nil {
			return err
		}
		return nil
	})
}

func (s *Service) sentimentBase(ctx context.Context) ([]string, error) {
	var base []string
	if hit, err := s.app.Cache.Get(ctx, sentimentBaseKey, &base); err != nil {
		return nil, err
	} else if hit {
		return base, nil
	}
	base, err := market.SentimentBase(ctx, s.app.Cache)
	if err != nil {
		return nil, err
	}
	return base, s.app.Cache.SetShared(ctx, sentimentBaseKey, base, 5*time.Minute)
}

func (s *Service) sentimentDemand(ctx context.Context, symbols []string, enqueue bool) ([]string, error) {
	// Enumeration is machine-only; reading pending targets never needs a mutation lock.
	pending := map[string]time.Time{}
	if _, err := s.app.Cache.Get(ctx, sentimentDemandKey, &pending); err != nil {
		return nil, err
	}
	if !enqueue {
		result := []string{}
		for _, symbol := range slices.Sorted(maps.Keys(pending)) {
			if !market.ValidPublicSymbol(symbol) || !pending[symbol].Add(7*24*time.Hour).After(s.now()) {
				continue
			}
			if hit, err := s.app.Cache.Get(ctx, sentimentEmptyKey(symbol), nil); err != nil {
				return nil, err
			} else if hit {
				continue
			}
			if hit, err := s.app.Cache.Get(ctx, sentimentItemKey(symbol), nil); err != nil {
				return nil, err
			} else if !hit {
				result = append(result, symbol)
			}
		}
		return result, nil
	}
	user := core.UserFrom(ctx).ID
	if user == "" {
		return nil, nil
	}
	for symbol, at := range pending {
		if !at.Add(7*24*time.Hour).After(s.now()) || !market.ValidPublicSymbol(symbol) {
			delete(pending, symbol)
		}
	}
	if len(pending) >= 20 {
		return nil, nil
	}
	quotaKey, err := core.PrivateKey(user, "sentiment", "enqueue:"+s.now().UTC().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	var used int
	if _, err := s.app.Cache.Get(ctx, quotaKey, &used); err != nil {
		return nil, err
	}
	if used >= 10 {
		return nil, nil
	}
	candidate := ""
	for _, symbol := range symbols {
		if !market.ValidPublicSymbol(symbol) || !pending[symbol].IsZero() {
			continue
		}
		if hit, err := s.app.Cache.Get(ctx, sentimentEmptyKey(symbol), nil); err != nil {
			return nil, err
		} else if hit {
			continue
		}
		if !slices.Contains(sentimentFutureRoots, symbol) && !market.SentimentEligible(ctx, s.app.Cache, symbol) {
			continue
		}
		base, err := s.sentimentBase(ctx)
		if err != nil {
			return nil, err
		}
		if slices.Contains(base, symbol) {
			continue
		}
		candidate = symbol
		break
	}
	if candidate == "" {
		return nil, nil
	}
	err = s.sentimentLocked(ctx, func(ctx context.Context) error {
		pending = map[string]time.Time{}
		if _, err := s.app.Cache.Get(ctx, sentimentDemandKey, &pending); err != nil {
			return err
		}
		for symbol, at := range pending {
			if !market.ValidPublicSymbol(symbol) || !at.Add(7*24*time.Hour).After(s.now()) {
				delete(pending, symbol)
			}
		}
		if len(pending) >= 20 || !pending[candidate].IsZero() {
			return nil
		}
		if hit, err := s.app.Cache.Get(ctx, sentimentEmptyKey(candidate), nil); err != nil {
			return err
		} else if hit {
			return nil
		}
		if hit, err := s.app.Cache.Get(ctx, sentimentItemKey(candidate), nil); err != nil {
			return err
		} else if hit {
			return nil
		}
		used = 0
		if _, err := s.app.Cache.Get(ctx, quotaKey, &used); err != nil {
			return err
		}
		if used >= 10 {
			return nil
		}
		until := s.now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		if err := s.app.Cache.SetShared(ctx, quotaKey, used+1, until.Sub(s.now())); err != nil {
			return err
		}
		pending[candidate] = s.now()
		return s.app.Cache.SetShared(ctx, sentimentDemandKey, pending, 7*24*time.Hour)
	})
	return nil, err
}

var sentimentFutureRE = regexp.MustCompile(`^(?:[A-Z0-9_]+:)?([A-Z0-9]+?)\d*!$`)
var sentimentFutureRoots = strings.Fields("ES MES NQ MNQ RTY M2K YM MYM CL MCL GC MGC")

func sentimentSymbol(symbol string) string {
	symbol = strings.TrimSuffix(symbol, "=F")
	if match := sentimentFutureRE.FindStringSubmatch(symbol); match != nil && slices.Contains(sentimentFutureRoots, match[1]) {
		return match[1]
	}
	if exchange, bare, ok := strings.Cut(symbol, ":"); ok && slices.Contains([]string{"US", "NASDAQ", "NYSE", "AMEX", "CBOE"}, exchange) {
		return bare
	}
	return symbol
}

func sentimentSymbols(r *http.Request) ([]string, error) {
	out := []string{}
	raw := r.URL.Query().Get("symbols")
	if len(raw) > 128*48 {
		return nil, core.Copy("请选择更少的标的。", "too many sentiment symbols")
	}
	for _, symbol := range strings.Split(raw, ",") {
		symbol = strings.ToUpper(strings.TrimSpace(symbol))
		if symbol == "" {
			continue
		}
		if !market.ValidPublicSymbol(symbol) {
			return nil, core.Copy("请输入有效的标的代码。", "invalid sentiment symbol")
		}
		// Exchange prefixes and continuous futures share the collector's root spelling.
		symbol = sentimentSymbol(symbol)
		if !market.ValidPublicSymbol(symbol) {
			return nil, core.Copy("请输入有效的标的代码。", "invalid sentiment symbol")
		}
		if !slices.Contains(out, symbol) {
			out = append(out, symbol)
		}
	}
	if len(out) > sentimentMaxEntries {
		return nil, core.Copy("请选择更少的标的。", "too many sentiment symbols")
	}
	return out, nil
}

func (s *Service) sharedSentiment(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Authorization")
	w.Header().Add("Vary", "Cookie")
	w.Header().Set("Cache-Control", "no-store")
	symbols, err := sentimentSymbols(r)
	if err != nil {
		fail(w, 400, core.ErrorText(core.RequestLanguage(r), err))
		return
	}
	owner := s.app.IsOwner(core.UserFrom(r.Context()))
	if !owner && len(symbols) > 10 {
		fail(w, 400, core.RequestLanguage(r).Text("请选择更少的标的。", "too many sentiment symbols"))
		return
	}
	if len(symbols) == 0 && !owner {
		core.JSON(w, 200, sentimentDigest{Items: []sentimentItem{}})
		return
	}
	if len(symbols) == 0 {
		index := map[string]string{}
		if _, err = s.app.Cache.Get(r.Context(), sentimentIndexKey, &index); err != nil {
			fail(w, 503, core.RequestLanguage(r).Text("市场情绪暂不可用。", "Sentiment is unavailable"))
			return
		}
		symbols = slices.SortedFunc(maps.Keys(index), func(a, b string) int {
			if c := strings.Compare(index[a], index[b]); c != 0 {
				return c
			}
			return strings.Compare(a, b)
		})
	}
	digest := sentimentDigest{Items: []sentimentItem{}}
	missing := []string{}
	for _, symbol := range symbols {
		var entry sentimentDigest
		hit, err := s.app.Cache.Get(r.Context(), sentimentItemKey(symbol), &entry)
		if err != nil {
			fail(w, 503, core.RequestLanguage(r).Text("市场情绪暂不可用。", "Sentiment is unavailable"))
			return
		}
		if !hit {
			missing = append(missing, symbol)
			continue
		}
		digest.Items = append(digest.Items, entry.Items...)
		if entry.GeneratedAt > digest.GeneratedAt {
			digest.GeneratedAt = entry.GeneratedAt
		}
	}
	if len(digest.Items) == 0 && s.app.IsOwner(core.UserFrom(r.Context())) {
		key, keyErr := s.sentimentKey()
		if keyErr == nil {
			var old sentimentDigest
			hit, readErr := s.app.Cache.Get(r.Context(), key, &old)
			if readErr == nil && !hit {
				_, readErr = s.app.Cache.Get(r.Context(), legacySentimentKey, &old)
			}
			if readErr == nil {
				for _, item := range old.Items {
					if !r.URL.Query().Has("symbols") || slices.Contains(symbols, sentimentSymbol(strings.ToUpper(item.Symbol))) {
						digest.Items = append(digest.Items, item)
					}
				}
				digest.GeneratedAt = old.GeneratedAt
			}
		}
	}
	if r.Method == http.MethodGet && r.URL.Query().Has("symbols") && core.UserFrom(r.Context()).ID != "" && len(missing) > 0 {
		if _, err := s.sentimentDemand(r.Context(), missing, true); err != nil {
			core.Logger(s.app).Warn("sentiment_demand_failed", "cause", logCause(err))
		}
	}
	if len(digest.Items) > 0 && core.UserFrom(r.Context()).ID == "" && r.Header.Get("Authorization") == "" && r.Header.Get("Cookie") == "" {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	w.Header().Add("Vary", "Accept-Language")
	digest.localize(core.RequestLanguage(r))
	core.JSON(w, 200, digest)
}
