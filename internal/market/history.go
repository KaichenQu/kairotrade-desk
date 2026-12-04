package market

import (
	"context"
	"errors"
	"fmt"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var intervals = map[string]string{"1m": "1m", "3m": "3m", "5m": "5m", "15m": "15m", "30m": "30m", "45m": "45m", "1h": "1h", "2h": "2h", "3h": "3h", "4h": "4h", "1d": "1d", "1w": "1w", "1M": "1M", "in_1_minute": "1m", "in_3_minute": "3m", "in_5_minute": "5m", "in_15_minute": "15m", "in_30_minute": "30m", "in_45_minute": "45m", "in_1_hour": "1h", "in_2_hour": "2h", "in_3_hour": "3h", "in_4_hour": "4h", "in_daily": "1d", "in_weekly": "1w", "in_monthly": "1M"}

var instrumentRE = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._!-]{0,23}$`)

var exchangeRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,19}$`)

var fallbackRE = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,19}$`)

var fallbackExchanges = map[string]bool{"US": true, "NASDAQ": true, "NYSE": true, "AMEX": true, "SSE": true, "SZSE": true}

type barInput struct {
	symbol, exchange, interval string
	count                      int
}

func (s *Service) dailyFallback(ctx context.Context, in barInput) (M, error) {
	if in.interval != "1d" || !fallbackExchanges[in.exchange] || !fallbackRE.MatchString(in.symbol) {
		return nil, core.Copy("此标的或周期没有可用的日线备用数据源。", "No alternative daily feed is available for this symbol or interval.")
	}
	ticker := YahooTicker(in.exchange, in.symbol)
	period := "2y"
	if in.count > 500 || in.exchange == "US" {
		period = "5y"
	}
	var data M
	var policy []core.UpstreamCall
	if in.exchange == "US" {
		release, err := s.reserveDailyRequest(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
		policy = append(policy, core.UpstreamCall{SkipRateLimitRetry: true})
	}
	if e := s.getJSON(ctx, "https://query1.finance.yahoo.com/v8/finance/chart/"+url.PathEscape(ticker)+"?range="+period+"&interval=1d", 8*time.Second, &data, policy...); e != nil {
		return nil, e
	}
	return parseDailyBars(data, in.count, false)
}

func parseDailyBars(data M, count int, allowFutures bool) (M, error) {
	value, _, err := parseDailyRows(data, count, allowFutures)
	return value, err
}

// sameSession compares calendar dates in the session's own zone; a nil zone or a zero time never matches.
func sameSession(a, b time.Time, zone *time.Location) bool {
	return zone != nil && !a.IsZero() && a.In(zone).Format("2006-01-02") == b.In(zone).Format("2006-01-02")
}

// parseDailyRows also returns the times of the rows it rejected, kept out of the value because snapshots store and serve it.
func parseDailyRows(data M, count int, allowFutures bool) (M, []int64, error) {
	results := arr(obj(data["chart"])["result"])
	if len(results) == 0 {
		return nil, nil, core.Copy("备用行情没有返回可验证的股票日线。", "The alternative feed did not return verified daily stock bars.")
	}
	result := obj(results[0])
	meta := obj(result["meta"])
	quotes := arr(obj(result["indicators"])["quote"])
	price, ok := number(meta["regularMarketPrice"])
	if (meta["instrumentType"] != "EQUITY" && meta["instrumentType"] != "ETF" && !(allowFutures && meta["instrumentType"] == "FUTURE")) || !ok || price <= 0 || arr(result["timestamp"]) == nil || len(quotes) == 0 {
		return nil, nil, core.Copy("备用行情没有返回可验证的股票日线。", "The alternative feed did not return verified daily stock bars.")
	}
	q := obj(quotes[0])
	byTime := map[float64]M{}
	rejected := []int64{}
	for i, v := range arr(result["timestamp"]) {
		t, valid := number(v)
		if !valid || t <= 0 || t*1000 > 8.64e15 {
			rejected = append(rejected, 0)
			continue
		}
		bar := M{"time": iso(time.UnixMilli(int64(t * 1000)))}
		valid = true
		for _, k := range []string{"open", "high", "low", "close", "volume"} {
			a := arr(q[k])
			if i >= len(a) {
				valid = false
				break
			}
			n, ok := number(a[i])
			if !ok {
				valid = false
				break
			}
			bar[k] = n
		}
		if !valid || n(bar["volume"]) < 0 || n(bar["low"]) <= 0 || n(bar["low"]) > math.Min(n(bar["open"]), n(bar["close"])) || n(bar["high"]) < math.Max(n(bar["open"]), n(bar["close"])) || n(bar["low"]) > n(bar["high"]) {
			rejected = append(rejected, int64(t))
			continue
		}
		byTime[t] = bar
	}
	times := []float64{}
	for t := range byTime {
		times = append(times, t)
	}
	sort.Float64s(times)
	if len(times) > count {
		times = times[len(times)-count:]
	}
	bars := []any{}
	for _, t := range times {
		bars = append(bars, byTime[t])
	}
	if len(bars) == 0 {
		return nil, rejected, core.Copy("备用行情没有返回有效的日线记录。", "The alternative feed did not return valid daily bars.")
	}
	asOf := obj(bars[len(bars)-1])["time"]
	if t, ok := number(meta["regularMarketTime"]); ok && t > 0 && t*1000 <= 8.64e15 {
		// The quote clock runs ahead of the rows, so it only dates the bars when it falls on the last bar's session.
		quote := time.UnixMilli(int64(t * 1000))
		zone := marketLocation
		if name := str(meta["exchangeTimezoneName"]); name != "" {
			if local, err := time.LoadLocation(name); err == nil {
				zone = local
			}
		}
		if sameSession(quote, parseISO(asOf), zone) {
			asOf = iso(quote)
		}
	}
	return M{"bars": bars, "source": "Yahoo Finance", "delayed": true, "asOf": asOf}, rejected, nil
}

func (s *Service) loadBars(ctx context.Context, in barInput) (M, error) {
	if in.exchange == "US" {
		if in.interval != "1d" {
			return nil, core.Copy("美股自动市场仅支持日线；分钟行情请选择实际交易所。", "Automatic exchange selection supports daily bars only. Select an exchange for intraday bars.")
		}
		return s.dailyFallback(ctx, in)
	}
	value, err := s.loadFeedBars(ctx, in)
	if err == nil {
		return value, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if in.interval == "1d" && fallbackExchanges[in.exchange] && !errors.Is(err, errOHLCVBudget) && !errors.Is(err, core.ErrCacheBusy) && !errors.Is(err, core.ErrSourceCooldown) {
		return s.dailyFallback(ctx, in)
	}
	return nil, err
}

func barsText(in barInput, bars []any) string {
	lines := []string{fmt.Sprintf("%s:%s %s — %d bars (UTC)", in.exchange, in.symbol, in.interval, len(bars))}
	for _, b := range bars {
		m := obj(b)
		lines = append(lines, fmt.Sprintf("%v  O:%v  H:%v  L:%v  C:%v  V:%v", m["time"], m["open"], m["high"], m["low"], m["close"], m["volume"]))
	}
	return strings.Join(lines, "\n")
}

const kickedRetrySeconds = 5

func snapshotPending(w http.ResponseWriter, lang core.Language, kicked bool) {
	retry := 60
	if kicked {
		retry = kickedRetrySeconds
	}
	core.JSON(w, 503, M{"code": "SNAPSHOT_PENDING", "error": lang.Text("行情正在准备，请稍后再试。", "Market data is being updated. Check back shortly."), "retryAfterSeconds": retry})
}

// withKickRetry marks a store answer whose fresher snapshot was just queued, so the client re-reads once.
func withKickRetry(result M, kicked bool) M {
	if kicked {
		result["retryAfterSeconds"] = kickedRetrySeconds
	}
	return result
}

// barsPending answers a read with no bars yet. Only a signed-in read registers or fetches an id, so a signed-out read of
// an id nothing else fills would wait for ever: it gets the sign-in answer instead.
func (s *Service) barsPending(w http.ResponseWriter, r *http.Request, in barInput, kicked bool) {
	if core.UserFrom(r.Context()).ID == "" && !s.barsFilledForAll(r.Context(), in) {
		// The same answer as a signed-out tile interval (barQuery).
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Authorization")
		core.JSON(w, 401, M{"error": core.RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "code": "AUTH_REQUIRED"})
		return
	}
	snapshotPending(w, core.RequestLanguage(r), kicked)
}

// barsFilledForAll: the scheduler fills the id without a signed-in read. A default series, an id in its bar set (the
// defaults plus what signed-in reads registered), or a daily the US store keeps, which a listing's daily reads too.
func (s *Service) barsFilledForAll(ctx context.Context, in barInput) bool {
	id := in.exchange + ":" + in.symbol + ":" + in.interval
	if defaultSeries(id) || slices.Contains(s.barIDs(ctx), id) {
		return true
	}
	return in.interval == "1d" && (in.exchange == "US" || usListedExchanges[in.exchange]) && slices.Contains(s.dailyTickers(ctx), in.symbol)
}

// usListedExchanges name the same US ticker the daily store keeps under US:<ticker>:1d, so a listed instrument with no
// snapshot of its own reads those bars; only a signed-in read can create an exchange-keyed snapshot.
// The watchlist's daily rows, these store fallbacks and the session checks read this one list on purpose: ARCA and BATS
// list the same US tickers.
var usListedExchanges = map[string]bool{"NASDAQ": true, "NYSE": true, "AMEX": true, "CBOE": true, "ARCA": true, "BATS": true}

// storedListedDaily reads the store only: nil means nothing is stored, and the caller answers pending.
func (s *Service) storedListedDaily(ctx context.Context, in barInput) M {
	series, stored := s.dailySeries(ctx, in.symbol)
	stored = stored && len(series.T) > 0
	var long M
	// Same rule as the US path: anonymous reads only see long history for store tickers.
	if in.count > 250 && (core.UserFrom(ctx).ID != "" || StoredTicker(in.symbol)) {
		_, _ = s.store().Get(ctx, longDailyKey(in.symbol), &long)
	}
	if !stored && long == nil {
		return nil
	}
	return s.longDailyResult(in, long, series, stored)
}

// barQuery reads and checks /api/bars' instrument query, writing the error itself.
// A tile interval answers signed-out requests 401 here, before anything is read.
func barQuery(w http.ResponseWriter, r *http.Request) (barInput, bool) {
	w.Header().Set("Cache-Control", "no-store")
	symbol, a := query(r, "symbol", "")
	exchange, b := query(r, "exchange", "")
	rawInterval, c := query(r, "interval", "5m")
	interval := intervals[rawInterval]
	if !a || !b || !c || !instrumentRE.MatchString(symbol) || !exchangeRE.MatchString(exchange) || interval == "" {
		errJSON(w, 400, core.RequestLanguage(r).Text("请输入有效的标的、交易所和 K 线周期。", "Enter a valid symbol, exchange, and chart interval."))
		return barInput{}, false
	}
	if exchange == "US" && interval != "1d" {
		errJSON(w, 400, core.RequestLanguage(r).Text("美股自动市场仅支持日线；分钟行情请选择实际交易所。", "Automatic exchange selection supports daily bars only. Select an exchange for intraday bars."))
		return barInput{}, false
	}
	// Tile intraday, 4h and 1w bars come from a personal feed session with no entitlements: signed-in reads only, never
	// shared-cached.
	if tileSignedIn(exchange + ":" + symbol + ":" + interval) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Authorization")
		if core.UserFrom(r.Context()).ID == "" {
			core.JSON(w, 401, M{"error": core.RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "code": "AUTH_REQUIRED"})
			return barInput{}, false
		}
	}
	return barInput{symbol: symbol, exchange: exchange, interval: interval}, true
}

func (s *Service) bars(w http.ResponseWriter, r *http.Request) {
	in, ok := barQuery(w, r)
	if !ok {
		return
	}
	raw, d := query(r, "nBars", strconv.Itoa(defaultBarCount))
	count, e := strconv.Atoi(raw)
	if !d || e != nil || count < 1 || count > 1000 {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("K 线数量需要在 1–1000 之间。", "Request between 1 and 1,000 bars."), "code": "INVALID_BAR_COUNT"})
		return
	}
	in.count = count
	result, kicked := s.barsResult(r.Context(), in)
	if result == nil {
		s.barsPending(w, r, in, kicked)
		return
	}
	core.JSON(w, 200, result)
}

// defaultBarCount is the count /api/bars reads when a request names none; the desk names 300.
const defaultBarCount = 200

// barsResult is what /api/bars answers for a checked query: the bars result, or nil while the snapshot is pending
// (kicked when a fetch was just queued). The structures route reads its bars through it too.
func (s *Service) barsResult(ctx context.Context, in barInput) (M, bool) {
	symbol, exchange, interval, count := in.symbol, in.exchange, in.interval, in.count
	id := exchange + ":" + symbol + ":" + interval
	scheduled := s.canUseSeries(ctx, id)
	if scheduled && count <= seriesKeep {
		// A tile serves whatever its store holds, marked partial, rather than waiting up to 12 h; so does a series still
		// short of the chart's default read, which is no request for long history.
		if series, ok := s.storedSeries(ctx, ohlcvPrefix+id); ok && (len(series.T) >= count || (tileSeries(id) || count <= defaultBarCount) && len(series.T) > 0) {
			result := series.bars(count)
			result["cached"] = true
			result["fetchedAt"] = series.UpdatedAt
			result["slot"] = seriesSlot(id, parseISO(series.UpdatedAt))
			observedStale := observationStale(exchange+":"+symbol, parseISO(result["asOf"]), s.now(), interval)
			if tileSeries(id) {
				observedStale = sessionStale(exchange+":"+symbol, parseISO(result["asOf"]), parseISO(series.UpdatedAt))
			}
			result["stale"] = s.now().Sub(parseISO(series.UpdatedAt)) > 2*seriesCadenceFor(id, s.now()) || observedStale
			result["partial"] = len(arr(result["bars"])) < count
			result["text"] = barsText(in, arr(result["bars"]))
			return result, false
		}
	}
	if scheduled {
		stored, exists := s.storedSeries(ctx, ohlcvPrefix+id)
		if count > seriesKeep || (exists && len(stored.T) < count) {
			s.registerPublic(ctx, registryLongBars, []string{id}, 30)
		}
	}
	if !scheduled {
		s.registerPublic(ctx, kindBars, []string{id}, 30)
	}
	if exchange == "US" && interval == "1d" {
		series, stored := s.dailySeries(ctx, symbol)
		if stored && (len(series.T) >= count || count <= 250) {
			result := series.bars(count)
			result["cached"] = true
			result["fetchedAt"] = series.UpdatedAt
			result["readAt"] = series.lastRead()
			result["slot"] = publicSlot(parseISO(series.UpdatedAt))
			result["stale"] = dailyStale(s.now(), series.AsOf)
			result["partial"] = len(arr(result["bars"])) < count
			result["text"] = barsText(in, arr(result["bars"]))
			return result, false
		}
		// Anonymous reads never fetch long history and only see it for store tickers.
		signedIn := core.UserFrom(ctx).ID != ""
		if count > 250 && (signedIn || StoredTicker(symbol)) {
			var long M
			_, _ = s.store().Get(ctx, longDailyKey(symbol), &long)
			kicked := long == nil && signedIn && s.enqueue(ctx, barKick{ID: id, Long: true})
			if long != nil || stored {
				return withKickRetry(s.longDailyResult(in, long, series, stored), kicked), false
			}
			if signedIn {
				return nil, kicked
			}
		}
	}
	saved := s.publicSnapshot(ctx, kindBars, id)
	if saved != nil && usListedExchanges[exchange] && interval == "1d" {
		if series, ok := s.dailySeries(ctx, symbol); ok && len(series.T) > 0 {
			last := time.Time{}
			for _, raw := range arr(saved["bars"]) {
				if at := parseISO(obj(raw)["time"]); at.After(last) {
					last = at
				}
			}
			if rowDate(time.Unix(series.T[len(series.T)-1], 0)) > rowDate(last) {
				if result := s.storedListedDaily(ctx, in); result != nil {
					older := mergeSeries(ohlcvSeries{}, saved, 0, s.now(), false)
					byDate := map[string]any{}
					for _, rows := range [][]any{arr(older.bars(len(older.T))["bars"]), arr(result["bars"])} {
						for _, raw := range rows {
							if at := parseISO(obj(raw)["time"]); !at.IsZero() {
								byDate[rowDate(at)] = raw
							}
						}
					}
					dates := make([]string, 0, len(byDate))
					for date := range byDate {
						dates = append(dates, date)
					}
					sort.Strings(dates)
					bars := []any{}
					for _, date := range dates[max(0, len(dates)-in.count):] {
						bars = append(bars, byDate[date])
					}
					result["bars"], result["partial"], result["text"] = bars, len(bars) < in.count, barsText(in, bars)
					return result, false
				}
			}
		}
	}
	if saved == nil {
		kicked := s.enqueueKick(ctx, id)
		if usListedExchanges[exchange] && interval == "1d" {
			if result := s.storedListedDaily(ctx, in); result != nil {
				return withKickRetry(result, kicked), false
			}
		}
		return nil, kicked
	}
	result := M{}
	for k, v := range saved {
		result[k] = v
	}
	bars := arr(saved["bars"])
	if len(bars) > in.count {
		bars = bars[len(bars)-in.count:]
	}
	result["bars"] = bars
	result["cached"] = true
	result["stale"] = int64(n(saved["slot"])) < publicSlot(s.now())
	if interval == "1d" && usListedExchanges[exchange] {
		result["stale"] = result["stale"] == true || dailyStale(s.now(), str(result["asOf"]))
	} else if len(bars) > 0 {
		observed := parseISO(obj(bars[len(bars)-1])["time"])
		observedStale := sessionStale(exchange+":"+symbol, observed, s.now())
		if interval == "1w" || interval == "1M" {
			observedStale = observationStale(exchange+":"+symbol, observed, s.now(), interval)
		}
		result["stale"] = result["stale"] == true || observedStale
	}
	result["partial"] = len(bars) < in.count
	result["text"] = barsText(in, arr(result["bars"]))
	return result, false
}
