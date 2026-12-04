package market

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const optionTTL = 5 * time.Minute
const optionBodyLimit = 8 << 20

var optionUnderlying = regexp.MustCompile(`^[A-Z]{1,5}(\.[A-Z]{1,2})?$`)
var optionSymbol = regexp.MustCompile(`^[A-Z0-9.]{1,12}[0-9]{6}[CP][0-9]{8}$`)

type optionContract struct {
	Symbol           string   `json:"symbol"`
	Expiration       string   `json:"expiration"`
	Type             string   `json:"type"`
	Strike           float64  `json:"strike"`
	Multiplier       *float64 `json:"multiplier"`
	Bid              *float64 `json:"bid"`
	Ask              *float64 `json:"ask"`
	QuoteTime        *string  `json:"quoteTime"`
	IV               *float64 `json:"iv"`
	Gamma            *float64 `json:"gamma"`
	OpenInterest     *float64 `json:"openInterest"`
	OpenInterestDate *string  `json:"openInterestDate"`
}

type optionChainResponse struct {
	Symbol      string           `json:"symbol"`
	Indicative  bool             `json:"indicative"`
	FetchedAt   string           `json:"fetchedAt"`
	Partial     bool             `json:"partial"`
	Expirations []string         `json:"expirations"`
	Contracts   []optionContract `json:"contracts"`
}

type optionFailure struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Until  int64  `json:"until"`
}

func (f *optionFailure) Error() string { return f.Code }

// strikeFrom and strikeTo bound the strike window; zero leaves that side off.
type optionSelection struct {
	symbol, expiration, from, to string
	strikeFrom, strikeTo         int
}

// optionStrikeWindow rounds spot to 2 significant digits so small moves share a cache entry, then widens it by a quarter each way.
func optionStrikeWindow(spot float64) (int, int) {
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(spot, 'g', 2, 64), 64)
	return int(math.Floor(rounded * 0.75)), int(math.Ceil(rounded * 1.25))
}

func (s *Service) optionChain(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	user := core.UserFrom(r.Context())
	if user.ID == "" {
		core.JSON(w, 401, M{"code": "AUTH_REQUIRED", "error": core.RequestLanguage(r).Text("请先登录。", "Please sign in.")})
		return
	}
	if s.app.Get("OWNER_USER_ID", "") == "" && strings.TrimSpace(s.app.Get("OWNER_EMAIL", "")) == "" {
		s.optionError(w, r, &optionFailure{Status: 503, Code: "OPTIONS_NOT_CONFIGURED"})
		return
	}
	if !s.owner(user) {
		s.optionError(w, r, &optionFailure{Status: 403, Code: "OPTIONS_OWNER_ONLY"})
		return
	}
	if s.app.Get("APCA_API_KEY_ID", "") == "" || s.app.Get("APCA_API_SECRET_KEY", "") == "" || s.app.Cache == nil {
		s.optionError(w, r, &optionFailure{Status: 503, Code: "OPTIONS_NOT_CONFIGURED"})
		return
	}
	selection, ok := s.optionSelection(r)
	if !ok {
		core.JSON(w, 400, M{"code": "INVALID_OPTION_QUERY", "error": core.RequestLanguage(r).Text("请输入有效股票代码和 180 天内的到期日。", "Enter a valid ticker and an expiry within 180 days.")})
		return
	}
	// The verified owner is part of every private key; no browser credentials enter it.
	ownerKey := "private:options:v1:" + hash(user.ID)
	key := ownerKey + ":" + selection.symbol + ":" + selection.from + ":" + selection.to
	if selection.strikeTo > 0 {
		key += ":" + strconv.Itoa(selection.strikeFrom) + "-" + strconv.Itoa(selection.strikeTo)
	}
	value, err := s.options.Detached(r.Context(), key, 16, func() (optionChainResponse, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return s.loadOptionChain(ctx, ownerKey, key, selection)
	})
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, core.ErrFlightBusy) {
		err = &optionFailure{Status: 503, Code: "OPTIONS_BUSY"}
	}
	if err != nil {
		s.optionError(w, r, err)
		return
	}
	core.JSON(w, 200, value)
}

func (s *Service) optionSelection(r *http.Request) (optionSelection, bool) {
	symbol, ok := query(r, "symbol", "")
	if !ok || !optionUnderlying.MatchString(symbol) {
		return optionSelection{}, false
	}
	expiration, ok := query(r, "expiration", "")
	if !ok {
		return optionSelection{}, false
	}
	// US option expiry dates are calendar dates in the exchange's timezone.
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		return optionSelection{}, false
	}
	today, _ := time.Parse("2006-01-02", s.now().In(zone).Format("2006-01-02"))
	selection := optionSelection{symbol: symbol, from: today.Format("2006-01-02"), to: today.AddDate(0, 0, 45).Format("2006-01-02")}
	if expiration != "" {
		date, err := time.Parse("2006-01-02", expiration)
		if err != nil || date.Before(today) || date.After(today.AddDate(0, 0, 180)) {
			return optionSelection{}, false
		}
		selection.expiration, selection.from, selection.to = expiration, expiration, expiration
	}
	spotText, ok := query(r, "spot", "")
	if !ok {
		return optionSelection{}, false
	}
	if _, present := r.URL.Query()["spot"]; present {
		spot, err := strconv.ParseFloat(spotText, 64)
		if err != nil || math.IsNaN(spot) || math.IsInf(spot, 0) || spot <= 0 || spot > 10000000 {
			return optionSelection{}, false
		}
		selection.strikeFrom, selection.strikeTo = optionStrikeWindow(spot)
	}
	return selection, true
}

func (s *Service) optionError(w http.ResponseWriter, r *http.Request, err error) {
	failure := &optionFailure{Status: 503, Code: "OPTIONS_UNAVAILABLE"}
	var upstream *optionFailure
	if errors.As(err, &upstream) {
		failure = upstream
	}
	lang := core.RequestLanguage(r)
	messages := map[string]string{
		"OPTIONS_NOT_CONFIGURED": lang.Text("期权数据尚未配置。", "Options data is not configured."), "OPTIONS_OWNER_ONLY": lang.Text("此数据仅限指定账户使用。", "Options data is available to authorized accounts."),
		"OPTIONS_RATE_LIMITED": lang.Text("请求次数已达上限，请稍后重试。", "Too many requests. Please try again later."), "OPTIONS_CREDENTIALS_INVALID": lang.Text("期权数据凭据无效。", "Options data credentials are invalid."),
		"OPTIONS_ACCESS_DENIED": lang.Text("期权数据权限不足。", "Access to options data was denied."), "OPTIONS_BUSY": lang.Text("期权数据正在更新，请稍后重试。", "Options data is being updated. Check back shortly."),
	}
	message := messages[failure.Code]
	if message == "" {
		message = lang.Text("期权数据暂时不可用。", "Options data is temporarily unavailable.")
	}
	if failure.Status == 429 {
		seconds := int64(math.Ceil(time.UnixMilli(failure.Until).Sub(s.now()).Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	}
	core.JSON(w, failure.Status, M{"code": failure.Code, "error": message})
}

func (s *Service) loadOptionChain(ctx context.Context, ownerKey, key string, selection optionSelection) (optionChainResponse, error) {
	var saved optionChainResponse
	if hit, err := s.store().Get(ctx, key, &saved); err == nil && hit {
		return saved, nil
	}
	cooldownKey := ownerKey + ":cooldown"
	cooldown := func() error {
		var failure optionFailure
		if hit, _ := s.store().Get(ctx, cooldownKey, &failure); hit && failure.Until > s.now().UnixMilli() {
			return &failure
		}
		return nil
	}
	if err := cooldown(); err != nil {
		return saved, err
	}
	// A strict distributed lock keeps a Redis outage from multiplying personal-plan calls.
	token, acquired, err := s.store().Acquire(ctx, key+":load", 15*time.Second)
	if err != nil {
		return saved, err
	}
	if !acquired {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return saved, &optionFailure{Status: 503, Code: "OPTIONS_BUSY"}
			case <-ticker.C:
				if hit, err := s.store().Get(ctx, key, &saved); err == nil && hit {
					return saved, nil
				}
				if err := cooldown(); err != nil {
					return saved, err
				}
			}
		}
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.store().Release(releaseCtx, key+":load", token)
	}()
	if hit, err := s.store().Get(ctx, key, &saved); err == nil && hit {
		return saved, nil
	}
	if err := cooldown(); err != nil {
		return saved, err
	}
	value, err := s.fetchOptionChain(ctx, selection)
	if err != nil {
		failure := &optionFailure{Status: 503, Code: "OPTIONS_UNAVAILABLE", Until: s.now().Add(15 * time.Second).UnixMilli()}
		var upstream *optionFailure
		if errors.As(err, &upstream) {
			failure = upstream
		}
		_ = s.store().Set(ctx, cooldownKey, failure, time.UnixMilli(failure.Until).Sub(s.now()))
		return saved, failure
	}
	if err := s.store().Set(ctx, key, value, optionTTL); err != nil {
		return saved, err
	}
	return value, nil
}

func (s *Service) optionJSON(ctx context.Context, host, path string, query url.Values) (M, error) {
	if !((host == "data.alpaca.markets" && strings.HasPrefix(path, "/v1beta1/options/snapshots/")) || (host == "paper-api.alpaca.markets" && path == "/v2/options/contracts")) {
		return nil, errors.New("invalid option endpoint")
	}
	if until, err := alpacaCooldownUntil(ctx, s.app); err != nil {
		return nil, errors.New("option source unavailable")
	} else if remaining := time.Until(time.UnixMilli(until)); remaining > 0 {
		return nil, &optionFailure{Status: 429, Code: "OPTIONS_RATE_LIMITED", Until: s.now().Add(remaining).UnixMilli()}
	}
	if err := WaitAlpaca(ctx, s.app); err != nil {
		return nil, errors.New("option source unavailable")
	}
	target := url.URL{Scheme: "https", Host: host, Path: path, RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("APCA-API-KEY-ID", s.app.Get("APCA_API_KEY_ID", ""))
	req.Header.Set("APCA-API-SECRET-KEY", s.app.Get("APCA_API_SECRET_KEY", ""))
	req.Header.Set("Accept", "application/json")
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return nil, errors.New("option source unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		failure := &optionFailure{Status: 503, Code: "OPTIONS_UNAVAILABLE", Until: s.now().Add(time.Minute).UnixMilli()}
		switch response.StatusCode {
		case 401:
			failure.Code = "OPTIONS_CREDENTIALS_INVALID"
		case 403:
			failure.Code = "OPTIONS_ACCESS_DENIED"
		case 429:
			if err := CooldownAlpaca(ctx, s.app, response.Header.Get("Retry-After")); err != nil {
				return nil, errors.New("option source unavailable")
			}
			failure.Status, failure.Code = 429, "OPTIONS_RATE_LIMITED"
			delay := time.Minute
			if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 && seconds <= 86400 {
				delay = time.Duration(seconds) * time.Second
			} else if date, err := http.ParseTime(response.Header.Get("Retry-After")); err == nil && date.After(s.now()) {
				delay = date.Sub(s.now())
				if delay > 24*time.Hour {
					delay = 24 * time.Hour
				}
			}
			failure.Until = s.now().Add(delay).UnixMilli()
		}
		return nil, failure
	}
	if response.ContentLength > optionBodyLimit {
		return nil, errors.New("option source too large")
	}
	raw, err := readLimited(response.Body, optionBodyLimit)
	if err != nil {
		return nil, errors.New("option source unavailable")
	}
	var value M
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil || value == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid option data")
	}
	return value, nil
}

func (s *Service) fetchOptionChain(ctx context.Context, selection optionSelection) (optionChainResponse, error) {
	filter := url.Values{"limit": {"1000"}}
	if selection.expiration != "" {
		filter.Set("expiration_date", selection.expiration)
	} else {
		filter.Set("expiration_date_gte", selection.from)
		filter.Set("expiration_date_lte", selection.to)
	}
	if selection.strikeFrom > 0 {
		filter.Set("strike_price_gte", strconv.Itoa(selection.strikeFrom))
	}
	if selection.strikeTo > 0 {
		filter.Set("strike_price_lte", strconv.Itoa(selection.strikeTo))
	}
	filter.Set("feed", "indicative")
	snapshotPage, err := s.optionJSON(ctx, "data.alpaca.markets", "/v1beta1/options/snapshots/"+selection.symbol, filter)
	if err != nil {
		return optionChainResponse{}, err
	}
	filter.Del("feed")
	filter.Set("underlying_symbols", selection.symbol)
	filter.Set("status", "active")
	contractPage, err := s.optionJSON(ctx, "paper-api.alpaca.markets", "/v2/options/contracts", filter)
	if err != nil {
		return optionChainResponse{}, err
	}
	return normalizeOptionChain(selection, snapshotPage, contractPage, s.now())
}

func optionNumber(value any, numericString, integer bool) *float64 {
	if text, ok := value.(string); ok && numericString {
		value = json.Number(text)
	}
	number, ok := number(value)
	if !ok || number < 0 || (integer && math.Trunc(number) != number) || number > 9007199254740991 {
		return nil
	}
	return &number
}

func optionDate(value any) *string {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	if parsed, err := time.Parse("2006-01-02", text); err == nil && parsed.Format("2006-01-02") == text {
		return &text
	}
	return nil
}

func normalizeOptionChain(selection optionSelection, snapshots, metadata M, now time.Time) (optionChainResponse, error) {
	result := optionChainResponse{Symbol: selection.symbol, Indicative: true, FetchedAt: iso(now), Expirations: []string{}, Contracts: []optionContract{}}
	quotes, quotesOK := snapshots["snapshots"].(map[string]any)
	contracts, contractsOK := metadata["option_contracts"].([]any)
	if !quotesOK || !contractsOK || len(quotes) > 1000 || len(contracts) > 1000 {
		return result, errors.New("invalid option pages")
	}
	result.Partial = str(snapshots["next_page_token"]) != "" || str(metadata["next_page_token"]) != ""
	seen, expirations := map[string]bool{}, map[string]bool{}
	for _, value := range contracts {
		meta := obj(value)
		symbol, side := str(meta["symbol"]), str(meta["type"])
		expiry := optionDate(meta["expiration_date"])
		strike := optionNumber(meta["strike_price"], true, false)
		if !optionSymbol.MatchString(symbol) || seen[symbol] || str(meta["underlying_symbol"]) != selection.symbol || str(meta["status"]) != "active" || expiry == nil || *expiry < selection.from || *expiry > selection.to || strike == nil || *strike <= 0 || (side != "call" && side != "put") {
			result.Partial = true
			continue
		}
		// Contract identity must agree with metadata; do not infer missing metadata from OCC symbols.
		tail := symbol[len(symbol)-15:]
		expectedSide := byte('C')
		if side == "put" {
			expectedSide = 'P'
		}
		encodedStrike, err := strconv.ParseFloat(tail[7:], 64)
		if err != nil || tail[:6] != strings.ReplaceAll((*expiry)[2:], "-", "") || tail[6] != expectedSide || math.Abs(encodedStrike/1000-*strike) > 0.000001 {
			result.Partial = true
			continue
		}
		seen[symbol], expirations[*expiry] = true, true
		row := optionContract{Symbol: symbol, Expiration: *expiry, Type: side, Strike: *strike, Multiplier: optionNumber(meta["multiplier"], true, false), OpenInterest: optionNumber(meta["open_interest"], true, true), OpenInterestDate: optionDate(meta["open_interest_date"])}
		if row.Multiplier != nil && *row.Multiplier == 0 {
			row.Multiplier = nil
		}
		if row.OpenInterestDate != nil && *row.OpenInterestDate > now.UTC().Format("2006-01-02") {
			row.OpenInterestDate = nil
		}
		snapshot := obj(quotes[symbol])
		quote := obj(snapshot["latestQuote"])
		row.Bid, row.Ask = optionNumber(quote["bp"], false, false), optionNumber(quote["ap"], false, false)
		if stamp, err := time.Parse(time.RFC3339Nano, str(quote["t"])); err == nil && !stamp.After(now.Add(time.Minute)) {
			text := stamp.UTC().Format(time.RFC3339Nano)
			row.QuoteTime = &text
		}
		row.IV = optionNumber(snapshot["impliedVolatility"], false, false)
		row.Gamma = optionNumber(obj(snapshot["greeks"])["gamma"], false, false)
		result.Contracts = append(result.Contracts, row)
	}
	for symbol := range quotes {
		if !seen[symbol] {
			result.Partial = true
		}
	}
	for expiry := range expirations {
		result.Expirations = append(result.Expirations, expiry)
	}
	sort.Strings(result.Expirations)
	sort.Slice(result.Contracts, func(i, j int) bool {
		a, b := result.Contracts[i], result.Contracts[j]
		if a.Expiration != b.Expiration {
			return a.Expiration < b.Expiration
		}
		if a.Strike != b.Strike {
			return a.Strike < b.Strike
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.Symbol < b.Symbol
	})
	return result, nil
}
