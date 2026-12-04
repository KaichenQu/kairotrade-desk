package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

var symbolRE = regexp.MustCompile(`^(?:[A-Z][A-Z0-9_]{0,19}:)?[A-Z0-9^][A-Z0-9.^=!-]{0,23}$`)

func symbols(r *http.Request, limit int) ([]string, error) {
	raw, ok := query(r, "symbols", "")
	if !ok || len(raw) > limit*48 {
		return nil, errors.New(core.RequestLanguage(r).Text("股票代码列表无效。", "Enter a valid list of stock tickers."))
	}
	seen := map[string]bool{}
	out := []string{}
	count := 0
	for _, s := range strings.Split(raw, ",") {
		s = strings.ToUpper(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		count++
		if count > limit || !symbolRE.MatchString(s) {
			return nil, fmt.Errorf(core.RequestLanguage(r).Text("请输入最多 %d 个有效股票代码。", "Enter up to %d valid stock tickers."), limit)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

var yahooClassRE = regexp.MustCompile(`^[A-Z]+\.[A-Z]$`)

// YahooTicker maps an exchange and symbol (optionally EXCHANGE:SYMBOL) to Yahoo's spelling.
func YahooTicker(exchange, symbol string) string {
	if parts := strings.SplitN(symbol, ":", 2); len(parts) == 2 {
		exchange, symbol = parts[0], parts[1]
	}
	if strings.HasSuffix(symbol, ".HK") || strings.HasSuffix(symbol, ".SS") || strings.HasSuffix(symbol, ".SZ") {
		return symbol
	}
	switch exchange {
	case "SSE":
		return symbol + ".SS"
	case "SZSE":
		return symbol + ".SZ"
	}
	switch exchange {
	case "", "US", "NASDAQ", "NYSE", "AMEX":
		if yahooClassRE.MatchString(symbol) {
			return strings.Replace(symbol, ".", "-", 1)
		}
	}
	return symbol
}

func toYahoo(symbol string) string { return YahooTicker("", symbol) }

func (s *Service) config(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	core.JSON(w, 200, M{"apiVersion": 1, "auth": core.PublicAuthConfig(s.app), "capabilities": M{"optionsChain": s.optionsAvailable(core.UserFrom(r.Context()))}})
}

func (s *Service) picks(w http.ResponseWriter, r *http.Request) {
	dir := s.app.Get("PICKS_DIR", filepath.Join(s.app.Root, "data", "picks"))
	entries, e := os.ReadDir(dir)
	if errors.Is(e, os.ErrNotExist) {
		core.JSON(w, 200, M{"picks": []any{}, "file": nil, "date": nil})
		return
	}
	if e != nil {
		errJSON(w, 500, core.RequestLanguage(r).Text("暂时无法读取选股文件。", "Stock picks are temporarily unavailable."))
		return
	}
	type file struct {
		name string
		info os.FileInfo
	}
	files := []file{}
	for _, v := range entries {
		if !strings.HasPrefix(v.Name(), "Selected-") || !strings.HasSuffix(v.Name(), ".json") {
			continue
		}
		i, e := v.Info()
		if e == nil && i.Mode().IsRegular() {
			files = append(files, file{v.Name(), i})
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].info.ModTime().After(files[j].info.ModTime()) })
	if len(files) == 0 {
		core.JSON(w, 200, M{"picks": []any{}, "file": nil, "date": nil})
		return
	}
	f := files[0]
	key := "public:picks:" + hash([]any{dir, f.name, f.info.ModTime().UnixMilli(), f.info.Size()})
	result, e := core.Remember(r.Context(), s.app.Cache, key, core.CacheOptions{TTL: 30 * time.Second}, func(ctx context.Context) (M, error) {
		b, e := os.ReadFile(filepath.Join(dir, f.name))
		if e != nil {
			return nil, e
		}
		var picks any
		if e = json.Unmarshal(b, &picks); e != nil {
			return nil, e
		}
		date := strings.TrimSuffix(strings.TrimPrefix(f.name, "Selected-"), ".json")
		if _, err := time.Parse("2006-01-02", date); err != nil {
			date = ""
		}
		var dateValue any
		if date != "" {
			dateValue = date
		}
		return M{"picks": picks, "file": f.name, "date": dateValue}, nil
	})
	if e != nil {
		errJSON(w, 500, core.RequestLanguage(r).Text("暂时无法读取选股文件。", "Stock picks are temporarily unavailable."))
		return
	}
	core.JSON(w, 200, result.Value)
}

// yahooExchanges maps Yahoo's chart exchangeName to the desk's exchange codes; anything else is unknown.
var yahooExchanges = map[string]string{"NMS": "NASDAQ", "NGM": "NASDAQ", "NCM": "NASDAQ", "NYQ": "NYSE", "ASE": "AMEX", "PCX": "AMEX", "SHH": "SSE", "SHZ": "SZSE"}

var errChartEmpty = errors.New("Invalid quote")

// yahooChartMeta reads one ticker's chart meta, the call the quote feed and the listing lookup share. Without a
// policy the call stays off the shared per-host circuit and concurrency gate.
func (s *Service) yahooChartMeta(ctx context.Context, ticker string, policy ...core.UpstreamCall) (M, error) {
	var data M
	if e := s.getJSON(ctx, "https://query1.finance.yahoo.com/v8/finance/chart/"+url.PathEscape(ticker)+"?range=1d&interval=1d", 6*time.Second, &data, policy...); e != nil {
		return nil, e
	}
	results := arr(obj(data["chart"])["result"])
	if len(results) == 0 {
		return nil, errChartEmpty
	}
	return obj(obj(results[0])["meta"]), nil
}

func (s *Service) fetchQuote(ctx context.Context, ticker string) (M, error) {
	if stopped, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil {
		return nil, err
	} else if stopped {
		return nil, core.ErrSourceCooldown
	}
	meta, e := s.yahooChartMeta(ctx, ticker, core.UpstreamCall{SkipRateLimitRetry: true})
	if e != nil {
		if errors.Is(e, errOHLCVRateLimited) || errors.Is(e, core.ErrCircuitOpen) {
			s.stopYahoo(ctx, "quote", e)
		}
		return nil, e
	}
	price, p := number(meta["regularMarketPrice"])
	previous := meta["chartPreviousClose"]
	if previous == nil {
		previous = meta["previousClose"]
	}
	prev, q := number(previous)
	change := (price - prev) / prev * 100
	if !p || !q || price <= 0 || prev <= 0 || math.IsInf(change, 0) || math.IsNaN(change) || (str(meta["symbol"]) != "" && str(meta["symbol"]) != ticker) {
		return nil, errors.New("Invalid quote")
	}
	exchange := yahooExchanges[str(meta["exchangeName"])]
	var exchangeValue any
	if exchange != "" {
		exchangeValue = exchange
	}
	value := M{"exchange": exchangeValue, "price": price, "prevClose": prev, "changePct": change, "fetchedAt": iso(s.now())}
	if c, ok := meta["currency"].(string); ok {
		value["currency"] = c
	}
	if stamp, ok := number(meta["regularMarketTime"]); ok && stamp > 0 && stamp*1000 <= 8.64e15 {
		value["asOf"] = iso(time.UnixMilli(int64(stamp * 1000)))
	}
	return value, nil
}

func (s *Service) quotes(w http.ResponseWriter, r *http.Request) {
	list, e := symbols(r, 50)
	if e != nil {
		errJSON(w, 400, e.Error())
		return
	}
	out := M{}
	pending := []string{}
	defaults := quoteDefaults()
	register := []string{}
	for _, symbol := range list {
		ticker := toYahoo(symbol)
		if !slices.Contains(defaults, ticker) {
			register = append(register, ticker)
		}
		if v := s.publicSnapshot(r.Context(), kindQuote, ticker); v != nil {
			v["stale"] = missedWindow(v["slot"], s.now()) || sessionStale(symbol, parseISO(v["asOf"]), s.now())
			if _, ok := v["exchange"]; !ok {
				v["exchange"] = nil
			}
			out[symbol] = v
		} else {
			pending = append(pending, symbol)
			series, ok := s.dailySeries(r.Context(), ticker)
			last := len(series.C) - 1
			if !ok || last < 1 || series.C[last] <= 0 || series.C[last-1] <= 0 {
				continue
			}
			price, previous := series.C[last], series.C[last-1]
			change := (price - previous) / previous * 100
			if math.IsNaN(change) || math.IsInf(change, 0) {
				continue
			}
			if series.T[last] <= 0 {
				continue
			}
			asOf := iso(time.Unix(series.T[last], 0))
			out[symbol] = M{"exchange": nil, "price": price, "prevClose": previous, "changePct": change, "asOf": asOf, "fetchedAt": series.UpdatedAt, "stale": true}
		}
	}
	s.registerPublic(r.Context(), kindQuote, register, 50)
	if len(pending) > 0 {
		disableSnapshotCache(w)
	}
	core.JSON(w, 200, M{"quotes": out, "pending": pending, "retryAfterSeconds": 60})
}

var ranges = map[string]bool{"1d": true, "5d": true, "1mo": true, "3mo": true, "6mo": true, "1y": true, "2y": true, "5y": true, "10y": true, "ytd": true, "max": true}

func (s *Service) spark(w http.ResponseWriter, r *http.Request) {
	list, e := symbols(r, 20)
	interval, ok := query(r, "range", "1mo")
	if e != nil {
		errJSON(w, 400, e.Error())
		return
	}
	if !ok || !ranges[interval] {
		errJSON(w, 400, core.RequestLanguage(r).Text("走势图时间范围无效。", "Choose a valid chart range."))
		return
	}
	if len(list) == 0 {
		core.JSON(w, 200, M{"spark": M{"result": []any{}}})
		return
	}
	seen := map[string]bool{}
	out := M{}
	pending := []string{}
	var fetchedAt any
	stale := false
	intraday, scheduled := intradaySparkDefaults(), quoteScheduled()
	register := []string{}
	for _, v := range list {
		t := toYahoo(v)
		if !seen[t] {
			seen[t] = true
			id := t + ":" + interval
			// The 1d lane draws these tickers' sparklines, so their month spends no registry id: it comes from stored daily bars only.
			covered := (interval == "1d" || interval == "1mo") && slices.Contains(intraday, t+":1d")
			needsID := !slices.Contains(sparkDefaults, id) && !covered && !slices.Contains(scheduled, t)
			data := s.publicSnapshot(r.Context(), kindSpark, id)
			var daily M
			if interval == "1mo" && (needsID || data == nil) {
				daily = s.monthFromDaily(r.Context(), t)
			}
			if needsID && daily == nil {
				register = append(register, id)
			}
			if data != nil {
				if fetchedAt == nil || str(data["fetchedAt"]) < str(fetchedAt) {
					fetchedAt = data["fetchedAt"]
				}
				slotStale := missedWindow(data["slot"], s.now(), sparkCadence(s.now(), interval))
				stale = stale || slotStale
				if series := obj(data[t]); series != nil {
					seriesStale := slotStale
					if interval == "1d" {
						seriesStale = seriesStale || observedSparkStale(v, series, s.now())
					}
					series["stale"] = seriesStale
				}
				for k, value := range data {
					if k != "fetchedAt" && k != "slot" {
						out[k] = value
					}
				}
			} else if daily != nil {
				out[t] = daily
			} else {
				pending = append(pending, t)
			}
		}
	}
	s.registerPublic(r.Context(), kindSpark, register, 50)
	out["_snapshot"] = M{"pending": pending, "retryAfterSeconds": 60, "fetchedAt": fetchedAt, "stale": stale}
	if len(pending) > 0 {
		disableSnapshotCache(w)
	}
	core.JSON(w, 200, out)
}

// monthFromDaily serves a 1mo spark from the stored daily closes, the same bars a Yahoo 1mo/1d spark returns.
// It is nil for a symbol without a current daily series: a series that stopped updating would pass an old month off as
// this one, so that symbol registers its 1mo id instead. It never contacts upstream.
func (s *Service) monthFromDaily(ctx context.Context, ticker string) M {
	series, ok := s.dailySeries(ctx, ticker)
	if !ok || len(series.T) < 2 || dailyStale(s.now(), series.AsOf) {
		return nil
	}
	from := time.Unix(series.T[len(series.T)-1], 0).AddDate(0, -1, 0).Unix()
	timestamps, closes := []int64{}, []float64{}
	for i, at := range series.T {
		if at >= from && series.C[i] > 0 {
			timestamps = append(timestamps, at)
			closes = append(closes, series.C[i])
		}
	}
	if len(closes) < 2 {
		return nil
	}
	return M{"timestamp": timestamps, "close": closes, "stale": false}
}

func (s *Service) optionsAvailable(user core.User) bool {
	return s.owner(user) && s.app.Cache != nil && s.app.Get("APCA_API_KEY_ID", "") != "" && s.app.Get("APCA_API_SECRET_KEY", "") != ""
}
