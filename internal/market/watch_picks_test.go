package market

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"kairotrade/internal/core"
)

const watchPickDate = "2026-11-24"

var watchPickNow = time.Date(2026, 11, 25, 2, 0, 0, 0, time.UTC) // 21:00 ET, after the 20:30 daily pass

// watchPickSeriesFor builds daily bars ending on end: a geometric base trend, then the given last 20 daily returns in percent.
func watchPickSeriesFor(end string, bars int, slope float64, window []float64) ohlcvSeries {
	dates := append(watchPickSessionDates(end, bars-1), end)
	slices.Sort(dates)
	series := ohlcvSeries{}
	price := 100.0
	for i, date := range dates {
		if j := i - (len(dates) - len(window)); j >= 0 {
			price *= 1 + window[j]/100
		} else if i > 0 {
			price *= 1 + slope
		}
		day, _ := time.Parse("2006-01-02", date)
		series.T = append(series.T, day.Add(14*time.Hour+30*time.Minute).Unix())
		series.O, series.H, series.L, series.C, series.V = append(series.O, price), append(series.H, price), append(series.L, price), append(series.C, price), append(series.V, 1e6)
	}
	series.AsOf, series.UpdatedAt, series.Source = iso(time.Unix(series.T[len(series.T)-1], 0)), iso(watchPickNow), "fixture"
	return series
}

func repeat(values []float64, times int) []float64 {
	out := []float64{}
	for range times {
		out = append(out, values...)
	}
	return out
}

func flat(value float64) []float64 { return repeat([]float64{value}, 20) }

var (
	// SPY: five down days in the first half of the window, then a 4% drop to a 20-day closing low.
	watchSPY     = append(repeat([]float64{-1, 1.5}, 5), append([]float64{-4}, repeat([]float64{0.5, -0.5}, 5)[:9]...)...)
	watchUpFail  = flat(0.1)                                                                                                // with a falling base
	watchResFail = append(repeat([]float64{-2, 2.5}, 5), append([]float64{-1, 1.2}, repeat([]float64{-0.6, 0.6}, 4)...)...) // falls harder on SPY's down days
	watchLowFail = append(repeat([]float64{0.1}, 10), append([]float64{-5}, repeat([]float64{0.3}, 9)...)...)               // new low beside SPY's
	watchLowLate = append(repeat([]float64{0.1}, 15), append([]float64{-5}, repeat([]float64{0.3}, 4)...)...)               // new low five sessions after SPY's, on an up day
)

type watchPickFixture struct {
	t        *testing.T
	s        *Service
	redis    *miniredis.Miniredis
	mu       sync.Mutex
	rows     map[string]json.RawMessage
	posts    []*http.Request
	dupes    int // rows a table without the conflict rule would hold twice
	calls    map[string]int
	status   map[string]int
	metrics  map[string]M
	ratings  map[string]M
	types    map[string]string
	stopPace chan struct{}
}

func newWatchPickFixture(t *testing.T) *watchPickFixture {
	t.Helper()
	f := &watchPickFixture{t: t, redis: miniredis.RunT(t), rows: map[string]json.RawMessage{}, calls: map[string]int{}, status: map[string]int{}, metrics: map[string]M{}, ratings: map[string]M{}, types: map[string]string{}}
	cache := core.NewCache("redis://" + f.redis.Addr())
	t.Cleanup(func() { cache.Close() })
	f.s = New(&core.App{Env: map[string]string{"FINNHUB_API_KEY": "fixture-key", "SUPABASE_URL": "https://supabase.test", "SUPABASE_SERVICE_ROLE_KEY": "service-key"}, Cache: cache, Client: &http.Client{Transport: roundTripper(f.roundTrip)}})
	f.s.now = func() time.Time { return watchPickNow }
	ctx := context.Background()
	stocks := map[string][]float64{
		"AAPL": flat(0.5), "MSFT": flat(0.4), "NVDA": flat(0.3), // all six rules hold
		"AMD": flat(0.9), "META": flat(0.8), "GOOG": flat(0.7), "AMZN": flat(0.6), // technicals hold, one fundamental fails
		"ORCL": watchResFail, "CRM": watchLowFail, "QQQ": flat(1.0), // QQQ is an ETP
	}
	_ = f.s.store().SetShared(ctx, dailyKey("SPY"), watchPickSeriesFor(watchPickDate, 250, 0.001, watchSPY), ohlcvTTL)
	for symbol, window := range stocks {
		slope := 0.002
		if symbol == "CRM" {
			slope = 0.003
		}
		_ = f.s.store().SetShared(ctx, dailyKey(symbol), watchPickSeriesFor(watchPickDate, 250, slope, window), ohlcvTTL)
		f.metrics[symbol] = M{"epsTTM": 2.5, "revenueGrowthTTMYoy": 8.1}
		f.ratings[symbol] = M{"strongBuy": 5, "buy": 10, "hold": 4, "sell": 1, "strongSell": 0}
	}
	_ = f.s.store().SetShared(ctx, dailyKey("TSLA"), watchPickSeriesFor(watchPickDate, 250, -0.003, watchUpFail), ohlcvTTL)
	_ = f.s.store().SetShared(ctx, dailyKey("CAT"), watchPickSeriesFor(watchPickDate, 150, 0.002, flat(2)), ohlcvTTL) // too few bars
	f.metrics["TSLA"], f.metrics["CAT"] = M{"epsTTM": 1.0, "revenueGrowthTTMYoy": 1.0}, M{"epsTTM": 1.0, "revenueGrowthTTMYoy": 1.0}
	f.metrics["AMD"]["epsTTM"] = -0.4
	f.metrics["META"]["revenueGrowthTTMYoy"] = -2.0
	f.ratings["GOOG"] = M{"strongBuy": 1, "buy": 2, "hold": 9, "sell": 2, "strongSell": 1}
	delete(f.metrics["AMZN"], "epsTTM")
	_ = f.s.store().SetShared(ctx, dailyDoneKey(watchPickDate), true, ohlcvTTL)
	return f
}

// pace expires the shared 1.1 s Finnhub request lease so a run does not wait in real time.
func (f *watchPickFixture) pace() func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				f.redis.FastForward(1200 * time.Millisecond)
			}
		}
	}()
	return func() { close(stop); <-done }
}

func (f *watchPickFixture) run() {
	stop := f.pace()
	defer stop()
	f.s.refreshWatchPicks(context.Background())
}

func (f *watchPickFixture) roundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Host == "supabase.test" {
		if r.Header.Get("Authorization") != "Bearer service-key" || r.URL.Path != "/rest/v1/watch_picks" {
			f.t.Error("store boundary", r.URL)
		}
		if r.Method == http.MethodPost {
			f.posts = append(f.posts, r)
			var row struct {
				Date  string          `json:"pick_date"`
				Picks json.RawMessage `json:"picks"`
			}
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &row)
			// Only a request that names the conflict target and asks to ignore duplicates keeps the first row alone.
			if _, held := f.rows[row.Date]; !held {
				f.rows[row.Date] = row.Picks
			} else if r.URL.Query().Get("on_conflict") != "pick_date" || !strings.Contains(r.Header.Get("Prefer"), "resolution=ignore-duplicates") {
				f.dupes++
			}
			return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		out := []M{}
		for date, picks := range f.rows {
			keep := true
			for _, filter := range r.URL.Query()["pick_date"] {
				op, value, _ := strings.Cut(filter, ".")
				keep = keep && map[string]bool{"eq": date == value, "gte": date >= value, "lt": date < value}[op]
			}
			if keep {
				out = append(out, M{"pick_date": date, "picks": picks})
			}
		}
		slices.SortFunc(out, func(a, b M) int { return strings.Compare(str(b["pick_date"]), str(a["pick_date"])) })
		return jsonResponse(out), nil
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	symbol := r.URL.Query().Get("symbol")
	f.calls[path]++
	if status := f.status[path]; status != 0 {
		return htmlResponse("denied", status), nil
	}
	switch path {
	case "/stock/symbol":
		listed := []M{{"symbol": "SPY", "type": "ETP"}, {"symbol": "QQQ", "type": "ETP"}}
		for symbol := range f.metrics {
			if kind := f.types[symbol]; kind != "" {
				listed = append(listed, M{"symbol": symbol, "type": kind})
			} else if symbol != "QQQ" {
				listed = append(listed, M{"symbol": symbol, "type": "Common Stock"})
			}
		}
		return jsonResponse(listed), nil
	case "/stock/metric":
		if r.URL.Query().Get("metric") != "all" {
			f.t.Error("metric query", r.URL)
		}
		return jsonResponse(M{"symbol": symbol, "metric": f.metrics[symbol]}), nil
	case "/stock/recommendation":
		row := M{"symbol": symbol, "period": "2026-11-01"}
		for key, value := range f.ratings[symbol] {
			row[key] = value
		}
		return jsonResponse([]M{row}), nil
	}
	f.t.Error("unexpected upstream", r.URL)
	return nil, io.EOF
}

func (f *watchPickFixture) stored(date string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, held := f.rows[date]
	if !held {
		return nil
	}
	var picks []struct {
		Symbol string  `json:"symbol"`
		Close  float64 `json:"close"`
	}
	_ = json.Unmarshal(raw, &picks)
	symbols := []string{}
	for _, pick := range picks {
		symbols = append(symbols, pick.Symbol)
	}
	return symbols
}

func TestWatchPickTechnicalRulesFailOneAtATime(t *testing.T) {
	spy := watchPickSeriesFor(watchPickDate, 250, 0.001, watchSPY)
	cases := []struct {
		name   string
		series ohlcvSeries
		want   watchPickChecks
	}{
		{"all hold", watchPickSeriesFor(watchPickDate, 250, 0.002, flat(0.5)), watchPickChecks{Uptrend: true, Resilient: true, HeldLow: true}},
		{"no uptrend", watchPickSeriesFor(watchPickDate, 250, -0.003, watchUpFail), watchPickChecks{Uptrend: false, Resilient: true, HeldLow: true}},
		{"falls harder than SPY", watchPickSeriesFor(watchPickDate, 250, 0.002, watchResFail), watchPickChecks{Uptrend: true, Resilient: false, HeldLow: true}},
		{"new low beside SPY", watchPickSeriesFor(watchPickDate, 250, 0.003, watchLowFail), watchPickChecks{Uptrend: true, Resilient: true, HeldLow: false}},
		{"new low on another session", watchPickSeriesFor(watchPickDate, 250, 0.003, watchLowLate), watchPickChecks{Uptrend: true, Resilient: true, HeldLow: false}},
	}
	for _, tc := range cases {
		got, ok := watchPickTechnical(tc.series, spy, watchPickDate)
		if !ok || got.Uptrend != tc.want.Uptrend || got.Resilient != tc.want.Resilient || got.HeldLow != tc.want.HeldLow {
			t.Fatal(tc.name, got, ok)
		}
	}
	good := watchPickSeriesFor(watchPickDate, 250, 0.002, flat(0.5))
	// A sharp pullback before a rebound leaves price above both averages while SMA50 sits below its level 20 sessions ago.
	pullback := watchPickSeriesFor(watchPickDate, 250, 0.003, append(repeat([]float64{-1}, 30), repeat([]float64{1.5}, 20)...))
	c := pullback.C
	if got, ok := watchPickTechnical(pullback, spy, watchPickDate); !ok || got.Uptrend || !got.Resilient || !got.HeldLow || !(c[len(c)-1] > movingAverage(c, len(c)-1, 50) && movingAverage(c, len(c)-1, 50) > movingAverage(c, len(c)-1, 200)) {
		t.Fatal("falling SMA50 counted as an uptrend", got)
	}
	if _, ok := watchPickTechnical(watchPickSeriesFor(watchPickDate, 199, 0.002, flat(0.5)), spy, watchPickDate); ok {
		t.Fatal("199 bars evaluated")
	}
	if _, ok := watchPickTechnical(good, spy, "2026-11-25"); ok {
		t.Fatal("series not current for the session evaluated")
	}
	// Fewer than five SPY down days in 20 sessions: the down-day rule cannot hold.
	calm := watchPickSeriesFor(watchPickDate, 250, 0.001, append(repeat([]float64{0.2}, 16), -0.1, -0.1, -0.1, -0.1))
	if got, ok := watchPickTechnical(good, calm, watchPickDate); !ok || got.Resilient {
		t.Fatal("four down days accepted", got)
	}
	// A missing SPY session in the stock's series disqualifies it.
	gap := watchPickSeriesFor(watchPickDate, 250, 0.002, flat(0.5))
	i := len(gap.T) - 5
	gap.T, gap.O, gap.H, gap.L, gap.C, gap.V = slices.Delete(gap.T, i, i+1), slices.Delete(gap.O, i, i+1), slices.Delete(gap.H, i, i+1), slices.Delete(gap.L, i, i+1), slices.Delete(gap.C, i, i+1), slices.Delete(gap.V, i, i+1)
	if _, ok := watchPickTechnical(gap, spy, watchPickDate); ok {
		t.Fatal("misaligned series evaluated")
	}
}

func TestWatchPicksSelectAtMostTwoByEdgeAfterFundamentals(t *testing.T) {
	f := newWatchPickFixture(t)
	f.run()
	if got := f.stored(watchPickDate); !slices.Equal(got, []string{"AAPL", "MSFT"}) {
		t.Fatal(got)
	}
	// Seven technical candidates ranked AMD, META, GOOG, AMZN, AAPL, MSFT, NVDA: the four fundamental failures are checked
	// first (only GOOG passes the metric rules and reaches the ratings), and NVDA is never reached once two picks hold.
	if f.calls["/stock/metric"] != 6 || f.calls["/stock/recommendation"] != 3 || f.calls["/stock/symbol"] != 1 {
		t.Fatal(f.calls)
	}
	picks, err := f.s.currentWatchPicks(context.Background())
	if err != nil || len(picks) != 2 || picks[0] != (WatchPick{"AAPL", watchPickDate, picks[0].Close}) || picks[0].Close <= 0 {
		t.Fatal(picks, err)
	}
	series, _ := f.s.dailySeries(context.Background(), "AAPL")
	if math.Abs(picks[0].Close-series.C[len(series.C)-1]) > 1e-9 {
		t.Fatal("pick close is not the session close", picks[0])
	}
	// The stored row is the done marker: later ticks and a lost cache marker call nothing and write nothing.
	before := len(f.posts)
	f.run()
	_ = f.s.store().Delete(context.Background(), watchPicksDoneKey+watchPickDate)
	f.run()
	if len(f.posts) != before || f.calls["/stock/metric"] != 6 {
		t.Fatal("same-session rerun", len(f.posts), f.calls)
	}
	// A rerun that reaches the store cannot add a second row for the session.
	stop := f.pace()
	err = f.s.executeWatchPicks(context.Background(), watchPickDate)
	stop()
	if err != nil || len(f.posts) != before+1 || f.dupes != 0 || !slices.Equal(f.stored(watchPickDate), []string{"AAPL", "MSFT"}) {
		t.Fatal(err, len(f.posts), f.dupes)
	}
}

func TestWatchPicksSkipOwnerWatchlistOnlySymbols(t *testing.T) {
	f := newWatchPickFixture(t)
	ctx := context.Background()
	// ZZOW passes every rule with the widest margin but is only on the owner watchlist; AAPL is on it and on a public list.
	_ = f.s.store().SetShared(ctx, dailyKey("ZZOW"), watchPickSeriesFor(watchPickDate, 250, 0.002, flat(1.2)), ohlcvTTL)
	f.metrics["ZZOW"], f.ratings["ZZOW"] = M{"epsTTM": 2.5, "revenueGrowthTTMYoy": 8.1}, M{"strongBuy": 5, "buy": 10, "hold": 4, "sell": 1, "strongSell": 0}
	_ = f.s.store().SetShared(ctx, seriesIndexKey, ohlcvIndex{"watchlist": {Watchlist: [][2]string{{"ZZOW", "NASDAQ"}, {"AAPL", "NASDAQ"}}}}, ohlcvTTL)
	if !slices.Contains(f.s.dailyTickers(ctx), "ZZOW") {
		t.Fatal("fixture: the owner symbol has no daily bars scheduled")
	}
	if checks, ok := watchPickTechnical(watchPickSeriesFor(watchPickDate, 250, 0.002, flat(1.2)), watchPickSeriesFor(watchPickDate, 250, 0.001, watchSPY), watchPickDate); !ok || !checks.passed() {
		t.Fatal("fixture: the owner symbol fails a technical rule", checks)
	}
	f.run()
	if got := f.stored(watchPickDate); !slices.Equal(got, []string{"AAPL", "MSFT"}) {
		t.Fatal(got)
	}
}

func TestWatchPicksWaitForTheDailyPassAndSkipRecentPicks(t *testing.T) {
	f := newWatchPickFixture(t)
	_ = f.s.store().Delete(context.Background(), dailyDoneKey(watchPickDate))
	f.run()
	if len(f.calls) != 0 || len(f.posts) != 0 {
		t.Fatal("ran before the daily pass completed", f.calls)
	}
	_ = f.s.store().SetShared(context.Background(), dailyDoneKey(watchPickDate), true, ohlcvTTL)
	sessions := watchPickSessionDates(watchPickDate, 11)
	f.rows[sessions[2]] = json.RawMessage(`[{"symbol":"AAPL","close":90}]`)  // 3 sessions back: skipped
	f.rows[sessions[9]] = json.RawMessage(`[{"symbol":"NVDA","close":70}]`)  // 10 sessions back: still skipped
	f.rows[sessions[10]] = json.RawMessage(`[{"symbol":"MSFT","close":80}]`) // 11 sessions back: eligible again
	f.run()
	if got := f.stored(watchPickDate); !slices.Equal(got, []string{"MSFT"}) {
		t.Fatal(got)
	}
	picks, _ := f.s.currentWatchPicks(context.Background())
	got := []string{}
	for _, pick := range picks {
		got = append(got, pick.Date+":"+pick.Symbol)
	}
	if !slices.Equal(got, []string{watchPickDate + ":MSFT", sessions[2] + ":AAPL"}) {
		t.Fatal("listed window", got)
	}
}

func TestWatchPicksBackOffWhileTheTableIsMissing(t *testing.T) {
	f := newWatchPickFixture(t)
	reads := 0
	f.s.app.Client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		reads++
		return htmlResponse(`{"code":"42P01"}`, 404), nil
	})
	f.run()
	f.run()
	if reads != 1 {
		t.Fatal("store read every tick", reads)
	}
	_ = f.s.store().Delete(context.Background(), watchPicksRetryKey)
	f.run()
	if reads != 2 {
		t.Fatal("no retry after the backoff", reads)
	}
}

func TestWatchPicksStoreAnEmptySessionOnce(t *testing.T) {
	f := newWatchPickFixture(t)
	for symbol := range f.metrics {
		f.metrics[symbol] = M{"epsTTM": 1.0} // revenue growth missing everywhere
	}
	f.run()
	f.run()
	if got := f.stored(watchPickDate); got == nil || len(got) != 0 || len(f.posts) != 1 {
		t.Fatal(got, len(f.posts))
	}
	if hit, _ := f.s.store().Get(context.Background(), watchPicksListKey, nil); !hit {
		t.Fatal("empty session not published")
	}
}

func TestWatchPicksFundamentalsDeniedKeepOtherFinnhubCallsOpen(t *testing.T) {
	f := newWatchPickFixture(t)
	f.status["/stock/metric"] = 403
	f.run()
	ctx := context.Background()
	if got := f.stored(watchPickDate); got == nil || len(got) != 0 {
		t.Fatal("denied run kept picks", got)
	}
	if f.calls["/stock/metric"] != 1 {
		t.Fatal("denied endpoint retried", f.calls)
	}
	if f.s.finnhubCooldown(ctx, watchPickMetricPath) == nil {
		t.Fatal("metric scope not cooled")
	}
	if hit, _ := f.s.store().Get(ctx, f.s.finnhubKey("cooldown"), nil); hit || f.s.finnhubCooldown(ctx, "/stock/recommendation") != nil || f.s.finnhubCooldown(ctx, "/news:general") != nil {
		t.Fatal("credential cooldown set")
	}
	stop := f.pace()
	_, err := f.s.fetchAnalyst(ctx, "AAPL")
	stop()
	if err != nil || f.calls["/stock/recommendation"] != 1 {
		t.Fatal("other endpoint blocked", err, f.calls)
	}
}

// Finnhub answers 401 for a bad key: the attempt fails and waits from the failure, and nothing is stored.
func TestWatchPicksRevokedKeyRetriesFromTheFailure(t *testing.T) {
	f := newWatchPickFixture(t)
	f.status["/stock/metric"] = 401
	clock := watchPickNow
	f.s.now = func() time.Time { return clock }
	f.s.app.Client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "supabase.test" {
			clock = clock.Add(time.Minute) // each upstream call takes a minute
		}
		return f.roundTrip(r)
	})
	f.run()
	ctx := context.Background()
	if f.stored(watchPickDate) != nil || len(f.posts) != 0 {
		t.Fatal("revoked key stored a session")
	}
	if hit, _ := f.s.store().Get(ctx, watchPicksDoneKey+watchPickDate, nil); hit {
		t.Fatal("done marker set")
	}
	var attempt watchPickAttempt
	_, _ = f.s.store().Get(ctx, watchPicksAttemptKey+watchPickDate, &attempt)
	if clock.Equal(watchPickNow) || attempt.Count != 1 || !attempt.NextAt.Equal(clock.Add(watchPickRetryDelay)) {
		t.Fatal(attempt, clock)
	}
}

func TestWatchPickRatingsMustBeFromTheMonthBeforeThePickOrLater(t *testing.T) {
	f := newWatchPickFixture(t)
	f.ratings["AAPL"]["period"] = "2026-09-01" // newest row two months before the November pick
	f.ratings["MSFT"]["period"] = "2026-10-01" // the month before: current
	f.run()
	if got := f.stored(watchPickDate); !slices.Equal(got, []string{"MSFT", "NVDA"}) {
		t.Fatal(got)
	}
}

func TestWatchPicksTakeCommonStocksAndADRsFromTheSharedList(t *testing.T) {
	f := newWatchPickFixture(t)
	f.types["AAPL"], f.types["NVDA"] = "Closed-End Fund", "ADR"
	f.run()
	if got := f.stored(watchPickDate); !slices.Equal(got, []string{"MSFT", "NVDA"}) {
		t.Fatal(got)
	}
	// One download, kept for the scan too: it holds the two allowed types and nothing else.
	var types map[string]string
	if hit, _ := f.s.store().Get(context.Background(), usStockTypesKey, &types); !hit || f.calls["/stock/symbol"] != 1 || types["NVDA"] != "ADR" || types["MSFT"] != "Common Stock" || types["AAPL"] != "" || types["QQQ"] != "" {
		t.Fatal(types, f.calls)
	}
}

func TestWatchPicksOtherFinnhubDenialsRetryInsteadOfStoringEmpty(t *testing.T) {
	for _, path := range []string{"/stock/recommendation", "/stock/symbol"} {
		f := newWatchPickFixture(t)
		f.status[path] = 403
		f.run()
		if f.stored(watchPickDate) != nil || len(f.posts) != 0 {
			t.Fatal(path, "stored a session it could not evaluate")
		}
		var attempt watchPickAttempt
		_, _ = f.s.store().Get(context.Background(), watchPicksAttemptKey+watchPickDate, &attempt)
		if attempt.Count != 1 {
			t.Fatal(path, attempt)
		}
	}
}

func TestWatchPicksRouteIsPublicAndCacheOnly(t *testing.T) {
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		t.Error("route contacted upstream", r.URL)
		return nil, io.EOF
	})
	s.now = func() time.Time { return watchPickNow }
	// Through the production auth boundary, so a signed-out read is shown to pass it.
	s.app.Env["NODE_ENV"], s.app.Env["SUPABASE_JWT_SECRET"] = "production", "dummy-secret"
	handler := core.Handler(s.app, mux)
	get := func() (int, M, http.Header) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/watch-picks?lang=zh", nil))
		var body M
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body, w.Header()
	}
	// No list published yet (026 not applied, first session not run): an empty list, not an error.
	// It is never cached: a cache outage also reads as no list.
	if code, body, header := get(); code != 200 || len(body) != 1 || body["picks"] == nil || len(arr(body["picks"])) != 0 || header.Get("Cache-Control") != "no-store" {
		t.Fatal(code, body, header)
	}
	// A list that cannot be read is an error the visitor can retry.
	_ = s.store().SetShared(context.Background(), watchPicksListKey, "corrupt", watchPickListTTL)
	if code, body, header := get(); code != 503 || body["code"] != "WATCH_PICKS_UNAVAILABLE" || body["error"] != "观察仓暂不可用，请稍后再试。" || !strings.Contains(header.Get("Cache-Control"), "no-store") {
		t.Fatal(code, body, header)
	}
	old := watchPickSessionDates(watchPickDate, 10)[9] // 11th session counting the pick date
	_ = s.store().SetShared(context.Background(), watchPicksListKey, []WatchPick{{"OLD", old, 5}, {"MSFT", "2026-11-20", 420.5}, {"AAPL", watchPickDate, 231.25}}, watchPickListTTL)
	code, body, header := get()
	want := []any{M{"symbol": "AAPL", "date": watchPickDate, "close": 231.25}, M{"symbol": "MSFT", "date": "2026-11-20", "close": 420.5}}
	raw, _ := json.Marshal(body["picks"])
	expected, _ := json.Marshal(want)
	if code != 200 || string(raw) != string(expected) || len(body) != 1 || !strings.Contains(header.Get("Cache-Control"), "public") {
		t.Fatal(code, body, header)
	}
}

func TestWatchPickSymbolsJoinTheQuoteSparkAndDailyBarLists(t *testing.T) {
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		t.Error("guest read contacted upstream", r.URL)
		return nil, io.EOF
	})
	s.now = func() time.Time { return watchPickNow }
	ctx := context.Background()
	if slices.Contains(s.quoteIDs(ctx), "ZZPK") || slices.Contains(s.dailyTickers(ctx), "ZZPK") {
		t.Fatal("fixture already scheduled")
	}
	_ = s.store().SetShared(ctx, watchPicksListKey, []WatchPick{{"ZZPK", watchPickDate, 10}, {"BRK-B", "2026-11-20", 500}}, watchPickListTTL)
	for _, symbol := range []string{"ZZPK", "BRK-B"} {
		if !slices.Contains(s.quoteIDs(ctx), symbol) || !slices.Contains(s.intradaySparkIDs(ctx), symbol+":1d") || !slices.Contains(s.dailyTickers(ctx), symbol) {
			t.Fatal("pick missing from an id list", symbol)
		}
	}
}
