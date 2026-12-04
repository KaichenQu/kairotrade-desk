package market

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

const sessionDate = "2026-10-23"

var (
	thursdayBar = time.Date(2026, 10, 22, 9, 30, 0, 0, marketLocation)
	fridayBar   = time.Date(2026, 10, 23, 9, 30, 0, 0, marketLocation)
	fridayClose = time.Date(2026, 10, 23, 16, 0, 0, 0, marketLocation)
)

// sessionChart is the payload the 20:30 pass really saw: Friday's quote time, with or without Friday's row.
func sessionChart(withRow bool) M {
	times := []int64{thursdayBar.Unix()}
	if withRow {
		times = append(times, fridayBar.Unix())
	}
	chart := dailyChart(times...)
	obj(arr(obj(chart["chart"])["result"])[0])["meta"].(M)["regularMarketTime"] = fridayClose.Unix()
	return chart
}

type sessionCall struct {
	ticker string
	at     time.Time
}

type sessionRig struct {
	t     *testing.T
	s     *Service
	redis *miniredis.Miniredis
	now   *time.Time
	calls []sessionCall
	// respond overrides the upstream answer; by default a chart whose Friday row follows hasRow.
	respond func(ticker string) *http.Response
	hasRow  func(ticker string) bool
}

func newSessionRig(t *testing.T) *sessionRig {
	t.Helper()
	rig := &sessionRig{t: t, hasRow: func(string) bool { return false }}
	var s *Service
	s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		ticker := strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/")
		rig.calls = append(rig.calls, sessionCall{ticker, s.now()})
		if rig.respond != nil {
			if resp := rig.respond(ticker); resp != nil {
				return resp, nil
			}
		}
		return jsonResponse(sessionChart(rig.hasRow(ticker))), nil
	})
	rig.s, rig.redis, rig.now = s, redis, now
	sharedDaily(t, s, "status", M{"backfilledAt": iso(*now), "count": 1, "failed": []string{}})
	return rig
}

// seedPass reserves the slot's pass over a fixed universe, as a started slot would.
func (rig *sessionRig) seedPass(tickers ...string) {
	rig.t.Helper()
	sharedDaily(rig.t, rig.s, "daily:cursor", dailyCursor{Date: sessionDate, Tickers: tickers, Failed: []string{}})
}

// seedBar stores a one-bar series so the ticker counts as present at that date.
func (rig *sessionRig) seedBar(ticker string, at time.Time) {
	rig.t.Helper()
	value, err := parseDailyBars(dailyChart(at.Unix()), 1000, false)
	if err != nil {
		rig.t.Fatal(err)
	}
	if err := rig.s.saveDaily(context.Background(), ticker, value); err != nil {
		rig.t.Fatal(err)
	}
}

// minutes runs the minute worker's daily sync for the given number of minutes.
func (rig *sessionRig) minutes(count int) {
	for range count {
		rig.s.syncDailyOHLCV(context.Background())
		rig.advance(time.Minute)
	}
}

func (rig *sessionRig) advance(d time.Duration) {
	*rig.now = rig.now.Add(d)
	rig.redis.FastForward(d)
}

// restart swaps in a second service over the same Redis, as a redeploy would.
func (rig *sessionRig) restart() {
	cache := core.NewCache("redis://" + rig.redis.Addr())
	rig.t.Cleanup(func() { cache.Close() })
	other := New(&core.App{Cache: cache, Env: rig.s.app.Env, Client: rig.s.app.Client})
	other.now, other.ohlcvSleep = rig.s.now, rig.s.ohlcvSleep
	rig.s = other
}

func (rig *sessionRig) complete() bool {
	var done bool
	_, _ = rig.s.store().Get(context.Background(), ohlcvPrefix+"daily:complete:"+sessionDate, &done)
	return done
}

func (rig *sessionRig) lastDate(ticker string) string {
	series, ok := rig.s.dailySeries(context.Background(), ticker)
	if !ok || len(series.T) == 0 {
		return ""
	}
	return time.Unix(series.T[len(series.T)-1], 0).In(marketLocation).Format("2006-01-02")
}

func (rig *sessionRig) callsFor(ticker string) []time.Time {
	out := []time.Time{}
	for _, call := range rig.calls {
		if call.ticker == ticker {
			out = append(out, call.at)
		}
	}
	return out
}

func captureLogs(t *testing.T) func(event string) []M {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func(event string) []M {
		lines := []M{}
		for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			var line M
			if strings.Contains(raw, event) && json.Unmarshal([]byte(raw), &line) == nil {
				lines = append(lines, line)
			}
		}
		return lines
	}
}

func TestDailyPassRetriesLateSessionRow(t *testing.T) {
	rig := newSessionRig(t)
	rig.seedPass("AAA", "BBB", "CCC")
	arrived := false
	rig.hasRow = func(ticker string) bool { return ticker == "AAA" || arrived }
	rig.minutes(1)
	if len(rig.calls) != 3 || rig.complete() {
		t.Fatal("first round", rig.calls, rig.complete())
	}
	firstRoundEnd := rig.calls[2].at
	rig.minutes(58)
	if len(rig.calls) != 3 {
		t.Fatal("retried inside the hour", rig.calls)
	}
	arrived = true
	rig.minutes(4)
	if len(rig.calls) != 5 || rig.calls[3].ticker != "BBB" || rig.calls[4].ticker != "CCC" {
		t.Fatal("retry was not limited to missing tickers", rig.calls)
	}
	if gap := rig.calls[3].at.Sub(firstRoundEnd); gap < time.Hour {
		t.Fatal("retry ran early", gap)
	}
	if !rig.complete() {
		t.Fatal("pass did not complete once the row arrived")
	}
	for _, ticker := range []string{"AAA", "BBB", "CCC"} {
		if got := rig.lastDate(ticker); got != sessionDate {
			t.Fatal("session bar missing", ticker, got)
		}
	}
	calls := len(rig.calls)
	rig.minutes(240)
	if len(rig.calls) != calls {
		t.Fatal("completed pass fetched again", rig.calls[calls:])
	}
}

func TestDailyPassCapsRetriesAndWarnsOnce(t *testing.T) {
	logs := captureLogs(t)
	rig := newSessionRig(t)
	rig.seedPass("AAA", "NEVER")
	rig.hasRow = func(ticker string) bool { return ticker == "AAA" }
	rig.minutes(400)
	never := rig.callsFor("NEVER")
	if len(never) != 4 || len(rig.callsFor("AAA")) != 1 {
		t.Fatal("want one first fetch and exactly three retries", never, rig.callsFor("AAA"))
	}
	for i := 1; i < len(never); i++ {
		if never[i].Sub(never[i-1]) < time.Hour {
			t.Fatal("retries closer than an hour", never)
		}
	}
	warnings := logs("ohlcv_daily_session_missing")
	if !rig.complete() || len(warnings) != 1 || warnings[0]["level"] != "WARN" || warnings[0]["date"] != sessionDate || n(warnings[0]["count"]) != 1 {
		t.Fatal("completion or warning", rig.complete(), warnings)
	}
	var status M
	_, _ = rig.s.store().Get(context.Background(), ohlcvPrefix+"status", &status)
	if status["dailyAt"] == nil {
		t.Fatal("completion did not stamp status", status)
	}
}

func TestDailyPassRetryResumesAfterRestart(t *testing.T) {
	rig := newSessionRig(t)
	tickers := []string{}
	for i := range 30 {
		tickers = append(tickers, "T"+string(rune('A'+i/26))+string(rune('A'+i%26)))
	}
	rig.seedPass(tickers...)
	rig.minutes(2) // 30 tickers at 25 a tick
	if len(rig.calls) != 30 {
		t.Fatal("first round", len(rig.calls))
	}
	rig.restart() // a restart during the wait must not shorten it
	rig.minutes(55)
	if len(rig.calls) != 30 {
		t.Fatal("restart lost the retry time", len(rig.calls))
	}
	for range 10 {
		if len(rig.calls) == 30 {
			rig.minutes(1)
		}
	}
	if len(rig.calls) != 55 {
		t.Fatal("first retry tick", len(rig.calls))
	}
	rig.restart() // a restart inside a retry round resumes its cursor
	rig.minutes(1)
	if len(rig.calls) != 60 {
		t.Fatal("restart re-fetched or lost the round", len(rig.calls))
	}
	for _, ticker := range tickers {
		if got := len(rig.callsFor(ticker)); got != 2 {
			t.Fatal("per-ticker calls across the restart", ticker, got)
		}
	}
	rig.restart()
	rig.minutes(300)
	for _, ticker := range tickers {
		if got := len(rig.callsFor(ticker)); got != 4 {
			t.Fatal("restart reset the retry count", ticker, got)
		}
	}
	if !rig.complete() {
		t.Fatal("pass never completed")
	}
}

func TestDailyPassRateLimitDuringRetryTripsSharedStop(t *testing.T) {
	rig := newSessionRig(t)
	rig.seedPass("AAA", "BBB", "CCC")
	rig.minutes(1)
	limited := true
	rig.respond = func(string) *http.Response {
		if !limited {
			return nil
		}
		resp := htmlResponse("slow down", 429)
		resp.Header.Set("Retry-After", "900")
		return resp
	}
	rig.advance(time.Hour)
	before := len(rig.calls)
	rig.s.syncDailyOHLCV(context.Background())
	if len(rig.calls) != before+1 || rig.calls[before].ticker != "AAA" {
		t.Fatal("429 made more than one call", rig.calls[before:])
	}
	if !rig.redis.Exists(physicalCacheKey(ohlcvPrefix + "stopped")) {
		t.Fatal("429 did not set the shared stop")
	}
	rig.minutes(10)
	if len(rig.calls) != before+1 {
		t.Fatal("stopped retry fetched", rig.calls[before:])
	}
	limited = false
	rig.advance(15 * time.Minute)
	rig.minutes(1)
	if got := rig.calls[before+1:]; len(got) != 3 || got[0].ticker != "AAA" {
		t.Fatal("retry did not resume at the limited ticker", got)
	}
}

func TestDailyPassDoneUnderOldKeyRerunsMissingOnce(t *testing.T) {
	logs := captureLogs(t)
	rig := newSessionRig(t)
	*rig.now = time.Date(2026, 10, 24, 3, 0, 0, 0, marketLocation) // the weekend after the slot
	sharedDaily(t, rig.s, "daily:"+sessionDate, true)
	sharedDaily(t, rig.s, "daily:cursor", dailyCursor{Date: sessionDate, Index: 3, Tickers: []string{"HAVE", "LATE", "GONE"}, Failed: []string{}})
	rig.seedBar("HAVE", fridayBar)
	rig.seedBar("LATE", thursdayBar)
	rig.seedBar("GONE", thursdayBar)
	rig.hasRow = func(ticker string) bool { return ticker == "LATE" }
	rig.minutes(1)
	if len(rig.calls) != 2 || rig.calls[0].ticker != "LATE" || rig.calls[1].ticker != "GONE" {
		t.Fatal("self-heal fetched", rig.calls)
	}
	rig.minutes(300)
	if len(rig.calls) != 2 || !rig.complete() || rig.lastDate("LATE") != sessionDate {
		t.Fatal("self-heal ran more than once or did not finish", rig.calls, rig.complete(), rig.lastDate("LATE"))
	}
	if warnings := logs("ohlcv_daily_session_missing"); len(warnings) != 1 || n(warnings[0]["count"]) != 1 {
		t.Fatal("self-heal warning", warnings)
	}
}

func TestDailyPassDoneUnderOldKeyWithNothingMissingCostsNothing(t *testing.T) {
	rig := newSessionRig(t)
	*rig.now = time.Date(2026, 10, 24, 3, 0, 0, 0, marketLocation)
	sharedDaily(t, rig.s, "daily:"+sessionDate, true)
	for _, ticker := range rig.s.dailyTickers(context.Background()) {
		rig.seedBar(ticker, fridayBar)
	}
	rig.minutes(1)
	if len(rig.calls) != 0 || !rig.complete() {
		t.Fatal("a healthy date re-fetched", len(rig.calls), rig.complete())
	}
}

func TestDailyPassAllCurrentCompletesAtOnce(t *testing.T) {
	logs := captureLogs(t)
	rig := newSessionRig(t)
	rig.seedPass("AAA", "BBB")
	rig.hasRow = func(string) bool { return true }
	rig.s.syncDailyOHLCV(context.Background())
	if len(rig.calls) != 2 || !rig.complete() {
		t.Fatal("healthy night", rig.calls, rig.complete())
	}
	rig.minutes(300)
	if len(rig.calls) != 2 || len(logs("ohlcv_daily_session_missing")) != 0 {
		t.Fatal("healthy night cost extra", rig.calls, logs("ohlcv_daily_session_missing"))
	}
}

func TestDailyPassNewerSlotEndsRetries(t *testing.T) {
	rig := newSessionRig(t)
	rig.seedPass("AAA")
	rig.minutes(1)
	*rig.now = time.Date(2026, 10, 26, 20, 30, 0, 0, marketLocation) // Monday's slot; the 5d fetch covers Friday anyway
	rig.s.syncDailyOHLCV(context.Background())
	if len(rig.calls) != 1 || !rig.complete() {
		t.Fatal("old retries were not ended by the newer slot", rig.calls, rig.complete())
	}
	rig.advance(time.Minute)
	rig.s.syncDailyOHLCV(context.Background())
	var pass dailyCursor
	_, _ = rig.s.store().Get(context.Background(), ohlcvPrefix+"daily:cursor", &pass)
	if pass.Date != "2026-10-26" || len(rig.calls) < 2 {
		t.Fatal("the next slot did not start", pass.Date, len(rig.calls))
	}
}

func TestDailyPassLogsRejectedRows(t *testing.T) {
	logs := captureLogs(t)
	rig := newSessionRig(t)
	rig.seedPass("NULLROW", "BADROW", "ABSENT", "FINE")
	rig.respond = func(ticker string) *http.Response {
		chart := sessionChart(ticker != "ABSENT")
		q := obj(arr(obj(obj(arr(obj(chart["chart"])["result"])[0])["indicators"])["quote"])[0])
		switch ticker {
		case "NULLROW":
			for _, key := range []string{"open", "high", "low", "close", "volume"} {
				arr(q[key])[1] = nil
			}
		case "BADROW":
			arr(q["high"])[1] = 1.0
		}
		return jsonResponse(chart)
	}
	rig.minutes(400)
	lines := logs("ohlcv_daily_pass")
	if len(lines) != 1 {
		t.Fatal("want one summary per pass", lines)
	}
	line := lines[0]
	// Each of the two bad tickers is fetched four times and loses one row each time.
	if line["date"] != sessionDate || n(line["rows_dropped"]) != 8 || n(line["tickers_dropped"]) != 2 || n(line["session_rejected"]) != 2 || n(line["first_missing"]) != 3 || n(line["missing"]) != 3 || n(line["retries"]) != 3 {
		t.Fatal("summary", line)
	}
	if rows := logs(`"ticker"`); len(rows) != 0 {
		t.Fatal("per-row noise", rows)
	}
}

func TestParseDailyBarsHonestAsOf(t *testing.T) {
	missing, err := parseDailyBars(sessionChart(false), 1000, false)
	if err != nil || missing["asOf"] != iso(thursdayBar) {
		t.Fatal("quote time ahead of the bars", missing, err)
	}
	present, err := parseDailyBars(sessionChart(true), 1000, false)
	if err != nil || present["asOf"] != iso(fridayClose) {
		t.Fatal("quote time on the last bar's date", present, err)
	}
	// Shanghai's close falls on the next ET date after its open, so the session date is the exchange's own.
	open := time.Date(2026, 10, 23, 9, 30, 0, 0, time.FixedZone("CST", 8*3600))
	shanghai := dailyChart(open.Unix())
	meta := obj(arr(obj(shanghai["chart"])["result"])[0])["meta"].(M)
	meta["regularMarketTime"], meta["exchangeTimezoneName"] = open.Add(5*time.Hour+30*time.Minute).Unix(), "Asia/Shanghai"
	value, err := parseDailyBars(shanghai, 1000, false)
	if err != nil || value["asOf"] != iso(open.Add(5*time.Hour+30*time.Minute)) {
		t.Fatal("exchange session", value, err)
	}
}

func TestDailyResponsesAgreeWhenSessionRowIsMissing(t *testing.T) {
	rig := newSessionRig(t)
	*rig.now = time.Date(2026, 10, 24, 3, 0, 0, 0, marketLocation)
	save := func(withRow bool) {
		t.Helper()
		value, err := parseDailyBars(sessionChart(withRow), 1000, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := rig.s.saveDaily(context.Background(), "AAPL", value); err != nil {
			t.Fatal(err)
		}
	}
	save(false)
	mux := http.NewServeMux()
	rig.s.Register(mux)
	us := "/api/bars?symbol=AAPL&exchange=US&interval=1d&nBars=1"
	for _, target := range []string{
		us,
		"/api/bars?symbol=AAPL&exchange=US&interval=1d&nBars=300",   // long merge
		"/api/bars?symbol=AAPL&exchange=NASDAQ&interval=1d&nBars=1", // storedListedDaily
	} {
		code, v := request(t, mux, target)
		if code != 200 || v["stale"] != true || v["asOf"] != iso(thursdayBar) {
			t.Fatal(target, code, v)
		}
	}
	save(true)
	if code, v := request(t, mux, us); code != 200 || v["stale"] != false || v["asOf"] != iso(fridayClose) {
		t.Fatal("after arrival", code, v)
	}
	// A later fetch that lost the row cannot walk asOf back behind the stored bar.
	save(false)
	if code, v := request(t, mux, us); code != 200 || v["stale"] != false || v["asOf"] != iso(fridayClose) {
		t.Fatal("regressed fetch", code, v)
	}
}

func TestLongPrewarmRunsAfterFirstRoundDuringRetries(t *testing.T) {
	rig := newSessionRig(t)
	rig.seedPass("AAA", "BBB")
	ctx := context.Background()
	long := func() int {
		count := 0
		for _, ticker := range prewarmUniverse() {
			if slices.ContainsFunc(rig.calls, func(c sessionCall) bool { return c.ticker == ticker }) {
				count++
			}
		}
		return count
	}
	rig.s.prewarmLongDaily(ctx)
	if long() != 0 {
		t.Fatal("pre-warm ran ahead of the first round")
	}
	rig.s.syncDailyOHLCV(ctx)
	if rig.complete() {
		t.Fatal("fixture expected retries to be pending")
	}
	rig.s.prewarmLongDaily(ctx)
	if long() == 0 {
		t.Fatal("pre-warm starved while retries were pending")
	}
}

func TestDailyPassPoisonedSeriesDoesNotBlockNextSlot(t *testing.T) {
	logs := captureLogs(t)
	rig := newSessionRig(t)
	rig.seedPass("BAD", "AAA")
	rig.hasRow = func(string) bool { return true }
	rig.respond = func(ticker string) *http.Response {
		if ticker == "BAD" {
			return htmlResponse("down", 500)
		}
		return nil
	}
	if err := rig.redis.Set(physicalCacheKey(dailyKey("BAD")), "not json"); err != nil {
		t.Fatal(err)
	}
	rig.minutes(1)
	if rig.complete() {
		t.Fatal("an unreadable series counted as current")
	}
	if len(logs("ohlcv_daily_series_unreadable")) == 0 {
		t.Fatal("unreadable series was silent")
	}
	*rig.now = time.Date(2026, 10, 26, 20, 30, 0, 0, marketLocation)
	rig.s.syncDailyOHLCV(context.Background())
	if !rig.complete() {
		t.Fatal("superseded pass did not complete")
	}
	rig.advance(time.Minute)
	rig.s.syncDailyOHLCV(context.Background())
	var pass dailyCursor
	_, _ = rig.s.store().Get(context.Background(), ohlcvPrefix+"daily:cursor", &pass)
	if pass.Date != "2026-10-26" {
		t.Fatal("poisoned key held the cursor on the old date", pass.Date)
	}
}

func TestDailyPassPoisonedSeriesStillFinishesItsRetries(t *testing.T) {
	rig := newSessionRig(t)
	rig.seedPass("BAD")
	rig.respond = func(string) *http.Response { return htmlResponse("missing", 404) }
	if err := rig.redis.Set(physicalCacheKey(dailyKey("BAD")), "not json"); err != nil {
		t.Fatal(err)
	}
	rig.minutes(400)
	if got := len(rig.callsFor("BAD")); got != 4 || !rig.complete() {
		t.Fatal("want the first fetch and three retries, then completion", got, rig.complete())
	}
}

// hongKongChart has Friday's 09:30 HKT row and its 16:08 HKT quote, which fall on different ET dates.
func hongKongChart() M {
	hkt := time.FixedZone("HKT", 8*3600)
	chart := dailyChart(time.Date(2026, 10, 22, 9, 30, 0, 0, hkt).Unix(), time.Date(2026, 10, 23, 9, 30, 0, 0, hkt).Unix())
	meta := obj(arr(obj(chart["chart"])["result"])[0])["meta"].(M)
	meta["regularMarketTime"], meta["exchangeTimezoneName"] = time.Date(2026, 10, 23, 16, 8, 0, 0, hkt).Unix(), "Asia/Hong_Kong"
	return chart
}

func TestDailyHongKongNameStaysCurrentAndCostsNoRetries(t *testing.T) {
	rig := newSessionRig(t)
	rig.seedPass("0700.HK")
	rig.respond = func(string) *http.Response { return jsonResponse(hongKongChart()) }
	rig.minutes(1)
	if len(rig.calls) != 1 || !rig.complete() {
		t.Fatal("a current Hong Kong name was retried", rig.calls, rig.complete())
	}
	*rig.now = time.Date(2026, 10, 25, 12, 0, 0, 0, marketLocation) // Sunday
	mux := http.NewServeMux()
	rig.s.Register(mux)
	code, v := request(t, mux, "/api/bars?symbol=0700.HK&exchange=US&interval=1d&nBars=1")
	if code != 200 || v["stale"] != false || v["asOf"] != iso(time.Date(2026, 10, 23, 16, 8, 0, 0, time.FixedZone("HKT", 8*3600))) {
		t.Fatal("Hong Kong session over the weekend", code, v)
	}
}

// futuresChart carries Yahoo's real stamps as read for MES=F and MCL=F on 2026-10-31.
func futuresChart(quote time.Time, rows ...time.Time) M {
	times := []int64{}
	for _, row := range rows {
		times = append(times, row.Unix())
	}
	chart := dailyChart(times...)
	meta := obj(arr(obj(chart["chart"])["result"])[0])["meta"].(M)
	meta["instrumentType"], meta["exchangeTimezoneName"], meta["regularMarketTime"] = "FUTURE", "America/New_York", quote.Unix()
	return chart
}

func TestDailyFuturesStampsCountAsCurrent(t *testing.T) {
	quote := time.Date(2026, 10, 30, 20, 59, 59, 0, time.UTC)
	midnight := func(day int) time.Time { return time.Date(2026, 10, day, 4, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name, ticker, date string
		now                time.Time
		chart              M
	}{
		{"MES_session", "MES=F", "2026-10-30", time.Date(2026, 10, 30, 20, 30, 0, 0, marketLocation), futuresChart(quote, midnight(28), midnight(29), midnight(30))},
		{"MCL_single_close_row", "MCL=F", "2026-10-30", time.Date(2026, 10, 30, 20, 30, 0, 0, marketLocation), futuresChart(quote, quote)},
		// Globex opens at 18:00 ET, so at 20:30 Thursday the newest row may already carry Friday's date.
		{"MES_row_ahead_of_pass", "MES=F", "2026-10-29", time.Date(2026, 10, 29, 20, 30, 0, 0, marketLocation), futuresChart(quote, midnight(29), midnight(30))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSessionRig(t)
			*rig.now = tc.now
			sharedDaily(t, rig.s, "daily:cursor", dailyCursor{Date: tc.date, Tickers: []string{tc.ticker}, Failed: []string{}})
			rig.respond = func(string) *http.Response { return jsonResponse(tc.chart) }
			rig.s.syncDailyOHLCV(context.Background())
			var done bool
			_, _ = rig.s.store().Get(context.Background(), ohlcvPrefix+"daily:complete:"+tc.date, &done)
			if len(rig.calls) != 1 || !done {
				t.Fatal("futures counted as missing", rig.calls, done)
			}
			series, _ := rig.s.dailySeries(context.Background(), tc.ticker)
			if dailyStale(tc.now, series.AsOf) {
				t.Fatal("futures answer stale", series.AsOf)
			}
		})
	}
}

func TestDailyPassRetryRoundResetsFailures(t *testing.T) {
	rig := newSessionRig(t)
	rig.seedPass("AAA")
	failing := true
	arrived := false
	rig.hasRow = func(string) bool { return arrived }
	rig.respond = func(string) *http.Response {
		if failing {
			return htmlResponse("down", 500)
		}
		return nil
	}
	rig.minutes(1)
	failing, arrived = false, true
	rig.minutes(70)
	var status M
	_, _ = rig.s.store().Get(context.Background(), ohlcvPrefix+"status", &status)
	if !rig.complete() || status["dailyAt"] == nil || len(arr(status["dailyFailed"])) != 0 {
		t.Fatal("a ticker that recovered stayed failed", rig.complete(), status)
	}
}

func TestDailyPassSummaryKeepsFirstRoundMissing(t *testing.T) {
	logs := captureLogs(t)
	rig := newSessionRig(t)
	rig.seedPass("AAA", "BBB", "CCC")
	arrived := false
	rig.hasRow = func(ticker string) bool { return arrived && ticker != "CCC" }
	rig.minutes(1)
	arrived = true
	rig.minutes(400)
	lines := logs("ohlcv_daily_pass")
	if len(lines) != 1 || n(lines[0]["first_missing"]) != 3 || n(lines[0]["missing"]) != 1 {
		t.Fatal("summary", lines)
	}
}

func TestLongPrewarmIgnoresAnEarlierSlotsRetries(t *testing.T) {
	rig := newSessionRig(t)
	*rig.now = time.Date(2026, 10, 26, 20, 31, 0, 0, marketLocation)
	sharedDaily(t, rig.s, "daily:cursor", dailyCursor{Date: sessionDate, Tickers: []string{"AAA"}, Failed: []string{}, Round: 1, RetryAt: iso(*rig.now)})
	rig.s.prewarmLongDaily(context.Background())
	if len(rig.calls) != 0 {
		t.Fatal("an older slot's retries opened the pre-warm", rig.calls[:1])
	}
}

func TestDailyLateRowKeepsObservedAsOf(t *testing.T) {
	rig := newSessionRig(t)
	ctx := context.Background()
	present, _ := parseDailyBars(sessionChart(true), 1000, false)
	if err := rig.s.saveDaily(ctx, "AAPL", present); err != nil {
		t.Fatal(err)
	}
	// The row's own fetch owns asOf, and a later fetch without it keeps that observation rather than the 09:30 stamp.
	lost, _ := parseDailyBars(sessionChart(false), 1000, false)
	if err := rig.s.saveDaily(ctx, "AAPL", lost); err != nil {
		t.Fatal(err)
	}
	series, _ := rig.s.dailySeries(ctx, "AAPL")
	if series.AsOf != iso(fridayClose) {
		t.Fatal("asOf moved back", series.AsOf)
	}
	// A stored asOf that was never on the last bar's session is not kept.
	lying := ohlcvSeries{T: []int64{thursdayBar.Unix()}, O: []float64{100}, H: []float64{103}, L: []float64{99}, C: []float64{102}, V: []float64{200}, AsOf: iso(fridayClose)}
	if err := rig.s.store().SetShared(ctx, dailyKey("MSFT"), lying, ohlcvTTL); err != nil {
		t.Fatal(err)
	}
	earlier, _ := parseDailyBars(dailyChart(thursdayBar.Add(-24*time.Hour).Unix()), 1000, false)
	if err := rig.s.saveDaily(ctx, "MSFT", earlier); err != nil {
		t.Fatal(err)
	}
	series, _ = rig.s.dailySeries(ctx, "MSFT")
	if series.AsOf != iso(thursdayBar) {
		t.Fatal("kept an asOf ahead of the bars", series.AsOf)
	}
}
