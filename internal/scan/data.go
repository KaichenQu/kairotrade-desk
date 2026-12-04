package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

var ErrUnavailable = errors.New("scan unavailable")

type FinnhubReader func(context.Context, string, url.Values, any) error

type Data struct {
	failures           core.FailureLog
	app                *core.App
	finnhub            FinnhubReader
	tradingURL         string
	dataURL            string
	now                func() time.Time
	pace               func(context.Context) error
	sleep              func(context.Context, time.Duration) error
	marketCapWriteOnce sync.Once
}

func NewData(app *core.App, reader FinnhubReader) *Data {
	return &Data{app: app, finnhub: reader, tradingURL: "https://paper-api.alpaca.markets", dataURL: "https://data.alpaca.markets", now: time.Now, pace: func(ctx context.Context) error { return market.WaitAlpaca(ctx, app) }, sleep: waitContext}
}
func (d *Data) configured() bool {
	return d.app.Get("APCA_API_KEY_ID", "") != "" && d.app.Get("APCA_API_SECRET_KEY", "") != "" && d.app.Get("FINNHUB_API_KEY", "") != "" && d.finnhub != nil && d.app.Cache != nil
}
func waitContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (d *Data) readFinnhub(ctx context.Context, path string, q url.Values, out any) (resultErr error) {
	status := 0
	class := ""
	var failure error
	defer func() {
		if resultErr != nil {
			if errors.Is(resultErr, context.Canceled) || errors.Is(resultErr, context.DeadlineExceeded) {
				failure = resultErr
			}
			if failure == nil {
				failure = resultErr
			}
			d.failures.Log(d.app, "scan_data_failed", d.now(), dataOp(path), status, class, failure)
		}
	}()
	for attempt := 0; attempt < ProviderAttempts; attempt++ {
		if err := market.WaitFinnhub(ctx, d.app, path, q); err != nil {
			return err
		}
		call, cancel := context.WithTimeout(ctx, ProviderTimeout)
		var raw json.RawMessage
		err := d.finnhub(call, path, q, &raw)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			if err := json.Unmarshal(raw, out); err != nil {
				status, class, failure = 200, "", err
				return ErrUnavailable
			}
			return nil
		}
		var gatewayFailure finnhubFailure
		if errors.As(err, &gatewayFailure) && !gatewayFailure.attempted {
			if failure == nil {
				failure, class = err, "unavailable"
			}
		} else {
			failure, class, status = err, "", 0
			var provider interface{ StatusCode() int }
			if errors.As(err, &provider) {
				status = provider.StatusCode()
			}
		}
		if attempt+1 < ProviderAttempts {
			if err := d.sleep(ctx, RetryBackoff*time.Duration(1<<attempt)); err != nil {
				return err
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return ErrUnavailable
}
func (d *Data) get(ctx context.Context, base, path string, q url.Values, out any) (status int, resultErr error) {
	defer func() {
		if resultErr != nil {
			d.failures.Log(d.app, "scan_data_failed", d.now(), dataOp(path), status, "", resultErr)
		}
	}()
	for attempt := 0; attempt < ProviderAttempts; attempt++ {
		if err := d.pace(ctx); err != nil {
			return status, err
		}
		var err error
		status, err = d.getOnce(ctx, base, path, q, out)
		if err == nil {
			return status, nil
		}
		if ctx.Err() != nil {
			return status, ctx.Err()
		}
		if status != 0 && status != 429 && status < 500 {
			return status, err
		}
		if attempt+1 < ProviderAttempts {
			if err := d.sleep(ctx, RetryBackoff*time.Duration(1<<attempt)); err != nil {
				return status, err
			}
		}
	}
	return status, ErrUnavailable
}
func (d *Data) getOnce(ctx context.Context, base, path string, q url.Values, out any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, ProviderTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+q.Encode(), nil)
	if err != nil {
		return 0, ErrUnavailable
	}
	req.Header.Set("APCA-API-KEY-ID", d.app.Get("APCA_API_KEY_ID", ""))
	req.Header.Set("APCA-API-SECRET-KEY", d.app.Get("APCA_API_SECRET_KEY", ""))
	req.Header.Set("Accept", "application/json")
	client := *d.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return 0, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == 429 {
		if err := market.CooldownAlpaca(ctx, d.app, response.Header.Get("Retry-After")); err != nil {
			return 429, err
		}
	}
	if response.StatusCode != 200 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return response.StatusCode, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, MaxProviderBody+1))
	if err != nil {
		return 0, ErrUnavailable
	}
	if len(raw) > MaxProviderBody || json.Unmarshal(raw, out) != nil {
		return 200, ErrUnavailable
	}
	return 200, nil
}

type asset struct {
	Symbol   string `json:"symbol"`
	Name     string `json:"name"`
	Exchange string `json:"exchange"`
	Tradable bool   `json:"tradable"`
	Status   string `json:"status"`
	Class    string `json:"class"`
}

func (d *Data) universe(ctx context.Context) ([]asset, error) {
	types, err := market.USStockTypes(ctx, d.app, d.readFinnhub)
	if err != nil && !errors.Is(err, ErrUnavailable) {
		err = errors.Join(ErrUnavailable, err)
	}
	if err != nil {
		return nil, err
	}
	var assets []asset
	if _, err = d.get(ctx, d.tradingURL, "/v2/assets", url.Values{"status": {"active"}, "asset_class": {"us_equity"}}, &assets); err != nil {
		return nil, err
	}
	out := []asset{}
	seen := map[string]bool{}
	for _, a := range assets {
		if a.Tradable && a.Exchange != "OTC" && a.Status == "active" && a.Class == "us_equity" && types[a.Symbol] == "Common Stock" && !seen[a.Symbol] {
			out = append(out, a)
			seen[a.Symbol] = true
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out, nil
}

type tradePrint struct {
	Price float64   `json:"p"`
	Time  time.Time `json:"t"`
}

type snapshot struct {
	LatestTrade tradePrint `json:"latestTrade"`
	Daily       Bar        `json:"dailyBar"`
	Previous    Bar        `json:"prevDailyBar"`
}

func (d *Data) snapshots(ctx context.Context, symbols []string) (map[string]snapshot, int, error) {
	var out map[string]snapshot
	status, err := d.get(ctx, d.dataURL, "/v2/stocks/snapshots", url.Values{"symbols": {strings.Join(symbols, ",")}, "feed": {"delayed_sip"}}, &out)
	return out, status, err
}

// walkBars retains one symbol plus one response page. The provider orders by symbol then timestamp.
func (d *Data) walkBars(ctx context.Context, symbols []string, start, end time.Time, timeframe string, visit func(string, []Bar) error) error {
	err := d.walkBarsLimited(ctx, symbols, start, end, timeframe, MaxSymbolBars, visit)
	var rejected *RejectedRequest
	if errors.As(err, &rejected) {
		return ErrUnavailable
	}
	return err
}

// RejectedRequest is a non-retryable provider rejection that can be isolated by symbol.
type RejectedRequest struct{ Status int }

func (e *RejectedRequest) Error() string {
	return fmt.Sprintf("scan provider rejected request (%d)", e.Status)
}

// WalkStrategyBars shares pacing, pagination and unavailable mapping. Historical
// SIP uses feed=sip with a delayed end; delayed_sip is a latest/snapshot feed.
// https://docs.alpaca.markets/us/reference/stockbars-1
func (d *Data) WalkStrategyBars(ctx context.Context, symbols []string, start, end time.Time, visit func(string, []Bar) error) error {
	return d.walkBarsLimited(ctx, symbols, start, minTime(end, d.now().Add(-DelayedCutoff)), "30Min", 5000, visit)
}

func (d *Data) walkBarsLimited(ctx context.Context, symbols []string, start, end time.Time, timeframe string, maxBars int, visit func(string, []Bar) error) error {
	q := url.Values{"symbols": {strings.Join(symbols, ",")}, "start": {start.UTC().Format(time.RFC3339)}, "end": {end.UTC().Format(time.RFC3339)}, "timeframe": {timeframe}, "feed": {"sip"}, "adjustment": {"split"}, "limit": {fmt.Sprint(BarsPageSize)}, "sort": {"asc"}}
	requested := map[string]bool{}
	for _, v := range symbols {
		requested[v] = true
	}
	current := ""
	bars := []Bar{}
	seen := map[string]bool{}
	for pageNo := 0; pageNo < MaxBarsPages; pageNo++ {
		var page struct {
			Bars map[string][]Bar `json:"bars"`
			Next string           `json:"next_page_token"`
		}
		if status, err := d.get(ctx, d.dataURL, "/v2/stocks/bars", q, &page); err != nil {
			if status >= 400 && status < 500 && status != 429 {
				return &RejectedRequest{Status: status}
			}
			return err
		}
		keys := []string{}
		total := 0
		for key, rows := range page.Bars {
			keys = append(keys, key)
			total += len(rows)
		}
		if total > BarsPageSize {
			return ErrUnavailable
		}
		sort.Strings(keys)
		for _, symbol := range keys {
			if !requested[symbol] || symbol < current {
				return ErrUnavailable
			}
			if symbol != current {
				if current != "" {
					if err := visit(current, bars); err != nil {
						return err
					}
				}
				current = symbol
				bars = nil
			}
			bars = append(bars, page.Bars[symbol]...)
			if len(bars) > maxBars {
				return ErrUnavailable
			}
		}
		if page.Next == "" {
			if current != "" {
				return visit(current, bars)
			}
			return nil
		}
		if seen[page.Next] {
			return ErrUnavailable
		}
		seen[page.Next] = true
		q.Set("page_token", page.Next)
	}
	return ErrUnavailable
}
func (d *Data) bars(ctx context.Context, symbol string, start, end time.Time, timeframe string) ([]Bar, error) {
	var out []Bar
	err := d.walkBars(ctx, []string{symbol}, start, end, timeframe, func(_ string, bars []Bar) error { out = append(out, bars...); return nil })
	return out, err
}
func (d *Data) cutoff(day time.Time) time.Time {
	return minTime(d.now().Add(-DelayedCutoff), dayStart(day).AddDate(0, 0, 1))
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func dayStart(day time.Time) time.Time {
	y, m, v := day.Date()
	return time.Date(y, m, v, 0, 0, 0, 0, day.Location())
}
func sameDay(a, b time.Time) bool {
	return a.In(b.Location()).Format("2006-01-02") == b.Format("2006-01-02")
}

// Current-day fallback keeps all volume, but derives prices only from complete regular-session intervals.
// Its minute-derived VWAP remains flagged because daily trade-condition qualification can differ.
func (d *Data) delayedSnapshots(ctx context.Context, symbols []string, day time.Time) (map[string]snapshot, error) {
	out := map[string]snapshot{}
	start, cutoff := dayStart(day), d.cutoff(day)
	end := cutoff.Truncate(time.Minute).Add(-time.Second)
	if end.Before(start) {
		return nil, ErrUnavailable
	}
	close, open := market.EquityClose(day)
	if !open {
		return nil, ErrUnavailable
	}
	regularOpen := dayStart(close).Add(9*time.Hour + 30*time.Minute)
	err := d.walkBars(ctx, symbols, start, end, "1Min", func(symbol string, bars []Bar) error {
		b := Bar{Time: start}
		weighted := 0.0
		vwapKnown := true
		regularVolume := 0.0
		sort.Slice(bars, func(i, j int) bool { return bars[i].Time.Before(bars[j].Time) })
		var previous time.Time
		for _, v := range bars {
			if v.Time.IsZero() {
				return nil
			}
			if v.Time.Before(start) || v.Time.Add(time.Minute).After(cutoff) {
				continue
			}
			// An incomplete interval makes the whole daily range unknown, rather than silently understating it.
			if !validVolume(v.Volume) || (!previous.IsZero() && !v.Time.After(previous)) {
				return nil
			}
			previous = v.Time
			b.Volume += v.Volume
			if v.Time.Before(regularOpen) || !v.Time.Before(close) {
				continue
			}
			if !validBar(v) {
				return nil
			}
			if b.Open == 0 {
				b.Open = v.Open
				b.Low = v.Low
			}
			b.High = max(b.High, v.High)
			b.Low = min(b.Low, v.Low)
			b.Close = v.Close
			regularVolume += v.Volume
			if v.Volume > 0 {
				if positive(v.VWAP) {
					weighted += v.VWAP * v.Volume
				} else {
					vwapKnown = false
				}
			}
		}
		if regularVolume > 0 && vwapKnown {
			b.VWAP = weighted / regularVolume
		}
		if b.Open == 0 {
			return nil
		}
		out[symbol] = snapshot{Daily: b}
		return nil
	})
	return out, err
}
func (d *Data) delayedToday(ctx context.Context, symbol string, day time.Time) (Bar, error) {
	m, err := d.delayedSnapshots(ctx, []string{symbol}, day)
	return m[symbol].Daily, err
}

// TradeDate accepts a calendar date only: year/month/day are taken in the input location.
// UTC-midnight parsed dates are valid; callers holding an instant must use DateAt first.
func TradeDate(day time.Time) (time.Time, error) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, zone), nil
}

// DateAt converts an instant to its civil New York trading date before calendar lookup.
func DateAt(instant time.Time) (time.Time, error) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.Time{}, err
	}
	return TradeDate(instant.In(zone))
}

// Prefilter is necessary for either scan. Snapshots offer no split adjustment, so only split-adjusted history may reject on change.
func Prefilter(today Bar) bool {
	if !validBar(today) || today.Close < MomentumMinPrice || today.Volume < MinAverageVolume {
		return false
	}
	momentum := today.Close <= MomentumMaxPrice && positive(today.VWAP) && today.Close > today.VWAP
	reclaim := today.Close >= ReclaimMinPrice && today.Open < today.Close
	return momentum || reclaim
}
func (d *Data) earnings(ctx context.Context, day time.Time) (map[string]bool, error) {
	from, to := day.Format("2006-01-02"), day.AddDate(0, 0, EarningsDays).Format("2006-01-02")
	var data struct {
		Items []struct {
			Symbol string `json:"symbol"`
			Date   string `json:"date"`
		} `json:"earningsCalendar"`
	}
	if err := d.readFinnhub(ctx, "/calendar/earnings", url.Values{"from": {from}, "to": {to}}, &data); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, v := range data.Items {
		if v.Date >= from && v.Date <= to {
			out[v.Symbol] = true
		}
	}
	return out, nil
}

// Profile caches follow the UTC fetch day, independent of the requested historical trade date.
func (d *Data) marketCapKey(symbol string) string {
	return "public:scan:market-cap:v1:" + d.now().UTC().Format("2006-01-02") + ":" + symbol
}
func (d *Data) cachedMarketCap(ctx context.Context, symbol string) (*float64, bool, error) {
	var entry struct {
		Value *float64 `json:"value"`
	}
	hit, err := d.app.Cache.Get(ctx, d.marketCapKey(symbol), &entry)
	return entry.Value, hit, err
}
func (d *Data) marketCap(ctx context.Context, symbol string) (*float64, error) {
	if value, hit, err := d.cachedMarketCap(ctx, symbol); err != nil || hit {
		return value, err
	}
	value, err := d.fetchMarketCap(ctx, symbol)
	if err != nil {
		return nil, err
	}
	if err = d.app.Cache.SetShared(ctx, d.marketCapKey(symbol), struct {
		Value *float64 `json:"value"`
	}{value}, MarketCapTTL); err != nil {
		d.marketCapWriteOnce.Do(func() { core.Logger(d.app).Warn("scan_market_cap_cache_write_failed") })
	}
	return value, nil
}
func (d *Data) fetchMarketCap(ctx context.Context, symbol string) (*float64, error) {
	var p struct {
		Cap *float64 `json:"marketCapitalization"`
	}
	if err := d.readFinnhub(ctx, "/stock/profile2", url.Values{"symbol": {symbol}}, &p); err != nil {
		return nil, err
	}
	if p.Cap == nil || !positive(*p.Cap) {
		return nil, nil
	}
	dollars := *p.Cap * 1_000_000
	if !positive(dollars) {
		return nil, ErrUnavailable
	}
	return &dollars, nil
}

// Compute takes a civil date, not an instant; use DateAt(time.Now()) for the current New York day.
func (d *Data) Compute(ctx context.Context, day time.Time) (out Result, err error) {
	out = emptyResult()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if !d.configured() {
		return out, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, ComputeTimeout)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			out = emptyResult()
		}
	}()
	day, err = TradeDate(day)
	if err != nil {
		return out, err
	}
	current, err := DateAt(d.now())
	if err != nil {
		return out, err
	}
	if _, open := market.EquityClose(day); !open || day.After(current) {
		return out, fmt.Errorf("invalid trade date")
	}
	assets, err := d.universe(ctx)
	if err != nil {
		return out, err
	}
	earnings, err := d.earnings(ctx, day)
	if err != nil {
		return out, err
	}
	historical := day.Before(current)
	fallback := false
	out.Feed = "delayed_sip"
	// Keep only candidate inputs. Full history is requested only after the feed decision, so failover never repeats it.
	pending := []Input{}
	for start := 0; start < len(assets); {
		size := SnapshotBatchSize
		if fallback {
			size = FallbackBatchSize
		}
		batch := assets[start:min(len(assets), start+size)]
		symbols := []string{}
		bySymbol := map[string]asset{}
		for _, a := range batch {
			symbols = append(symbols, a.Symbol)
			bySymbol[a.Symbol] = a
		}
		var today map[string]snapshot
		if historical {
			out.Feed = "sip"
			today = map[string]snapshot{}
			err = d.walkBars(ctx, symbols, day, day.AddDate(0, 0, 1).Add(-time.Second), "1Day", func(symbol string, bars []Bar) error {
				for _, bar := range bars {
					if sameDay(bar.Time, day) {
						today[symbol] = snapshot{Daily: bar}
						break
					}
				}
				return nil
			})
			if err != nil {
				return out, err
			}
		} else if fallback {
			out.Feed = "sip"
			today, err = d.delayedSnapshots(ctx, symbols, day)
			if err != nil {
				return out, err
			}
		} else {
			var status int
			today, status, err = d.snapshots(ctx, symbols)
			if err != nil {
				if status != 400 && status != 403 && status != 422 {
					return out, err
				}
				fallback = true
				pending = nil
				start = 0
				continue
			}
		}
		for _, symbol := range symbols {
			snap := today[symbol]
			if sameDay(snap.Daily.Time, day) && Prefilter(snap.Daily) {
				pending = append(pending, Input{Ticker: symbol, Name: bySymbol[symbol].Name, Today: snap.Daily, Earnings: earnings[symbol], MinuteAggregate: fallback})
			}
		}
		start += len(batch)
	}
	momentum := []Input{}
	for start := 0; start < len(pending); start += HistoryBatchSize {
		batch := pending[start:min(len(pending), start+HistoryBatchSize)]
		symbols := []string{}
		bySymbol := map[string]Input{}
		for _, in := range batch {
			symbols = append(symbols, in.Ticker)
			bySymbol[in.Ticker] = in
		}
		err = d.walkBars(ctx, symbols, day.AddDate(0, 0, -400), day.Add(-time.Second), "1Day", func(symbol string, history []Bar) error {
			in := WithHistory(bySymbol[symbol], history)
			out.add(in)
			if momentumBeforeCap(in) {
				momentum = append(momentum, in)
			}
			return nil
		})
		if err != nil {
			return out, err
		}
	}
	sort.Slice(momentum, func(i, j int) bool {
		a, b := momentum[i], momentum[j]
		av, bv := a.Today.Volume/a.AvgVolume, b.Today.Volume/b.AvgVolume
		if av != bv {
			return av > bv
		}
		return a.Ticker < b.Ticker
	})
	qualified := 0
	for index, in := range momentum {
		var hit bool
		in.MarketCap, hit, err = d.cachedMarketCap(ctx, in.Ticker)
		if err != nil {
			return out, err
		}
		if !hit {
			if out.Coverage.MarketCapLookups >= MaxMarketCapLookups {
				out.Coverage.MarketCapSkipped = len(momentum) - index
				break
			}
			out.Coverage.MarketCapLookups++
			in.MarketCap, err = d.marketCap(ctx, in.Ticker)
			if err != nil {
				return out, err
			}
		}
		if in.MarketCap == nil || *in.MarketCap <= MomentumMinMarketCap {
			continue
		}
		out.add(in)
		qualified++
		if qualified == MaxCandidates {
			break
		}
	}
	return out, nil
}

func (d *Data) Headlines(ctx context.Context, ticker string, day time.Time) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, ProviderTimeout)
	defer cancel()
	var items []struct {
		Headline string `json:"headline"`
		At       int64  `json:"datetime"`
	}
	if err := d.readFinnhub(ctx, "/company-news", url.Values{"symbol": {ticker}, "from": {day.AddDate(0, 0, -7).Format("2006-01-02")}, "to": {day.Format("2006-01-02")}}, &items); err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].At > items[j].At })
	out := []string{}
	for _, item := range items {
		if item.Headline != "" && item.At <= minTime(d.now(), dayStart(day).AddDate(0, 0, 1)).Unix() {
			out = append(out, item.Headline)
			if len(out) == 5 {
				break
			}
		}
	}
	return out, nil
}

func dataOp(path string) string {
	switch path {
	case "/calendar/earnings", "/v1/corporate-actions", "/stock/symbol", "/stock/profile2", "/company-news", "/v2/assets", "/v2/stocks/snapshots", "/v2/stocks/bars":
		return "data " + path
	}
	return "data other"
}
