package market

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"kairotrade/internal/core"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// doubleBottomSeries walks one unit per daily bar through 104 → 100 → 110 → 100.3 → 105, a double bottom with its
// neckline at the 110.5 high; extra bars follow it, and the final bar opens at last.
// shortcut: priceaction's zigzag test helper is package-private, so this walks the same pivots without its wicks.
func doubleBottomSeries(last time.Time, extra ...float64) ohlcvSeries {
	path := []float64{}
	pivots := []float64{104, 100, 110, 100.3, 105}
	for k := 1; k < len(pivots); k++ {
		from, to := pivots[k-1], pivots[k]
		steps := int(math.Ceil(math.Abs(to - from)))
		for s := 1; s <= steps; s++ {
			path = append(path, from+(to-from)*float64(s)/float64(steps))
		}
	}
	path = append(path, extra...)
	var series ohlcvSeries
	for i, p := range path {
		series.T = append(series.T, last.AddDate(0, 0, i-len(path)+1).Unix())
		series.O, series.H, series.L, series.C, series.V = append(series.O, p), append(series.H, p+0.5), append(series.L, p-0.5), append(series.C, p), append(series.V, 1000)
	}
	series.UpdatedAt, series.Source, series.AsOf = iso(last), "fixture", iso(last)
	return series
}

func structuresFixture(t *testing.T) (*Service, http.Handler, *miniredis.Miniredis, *atomic.Int32) {
	t.Helper()
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { t.Error("structures called upstream"); return nil, nil })
	calls := &atomic.Int32{}
	detect := detectStructures
	detectStructures = func(raw []any) (M, error) { calls.Add(1); return detect(raw) }
	t.Cleanup(func() { detectStructures = detect })
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux, redis, calls
}

func getStructures(t *testing.T, mux http.Handler, target, body string) (*httptest.ResponseRecorder, M) {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, strings.NewReader(body)))
	var v M
	if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(w.Body.String(), e)
	}
	return w, v
}

const nvdaStructures = "/api/price-action/structures?symbol=NVDA&exchange=US&interval=1d"

// A US daily bar opens at 13:30 UTC in October and its session closes at 16:00 New York, 20:00 UTC.
var thursday = time.Date(2026, 10, 15, 13, 30, 0, 0, time.UTC)

func seedNVDA(t *testing.T, s *Service, series ohlcvSeries, captured time.Time) {
	t.Helper()
	series.UpdatedAt = iso(captured)
	sharedDaily(t, s, "US:NVDA:1d", series)
}

func TestStructuresRouteReadsTheServersClosedBars(t *testing.T) {
	s, mux, _, calls := structuresFixture(t)
	now := thursday.Add(90 * time.Minute)
	s.now = func() time.Time { return now }
	seedNVDA(t, s, doubleBottomSeries(thursday, 105.5), now)
	w, v := getStructures(t, mux, nvdaStructures, "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || calls.Load() != 1 {
		t.Fatal(w.Code, calls.Load(), v)
	}
	structures, _ := v["structures"].([]any)
	plans, _ := v["plans"].([]any)
	// Wednesday's bar is the last closed one, so the next can close with Thursday's session at 16:00 New York.
	if len(structures) == 0 || len(plans) != 1 || n(v["asOf"]) != float64(thursday.AddDate(0, 0, -1).Unix()) || n(v["recheckAt"]) != float64(thursday.Add(390*time.Minute).Unix()) {
		t.Fatal(v)
	}
	first, plan := obj(structures[0]), obj(plans[0])
	anchor, line := obj(arr(first["anchors"])[0]), obj(arr(first["lines"])[0])
	if first["kind"] != "double_bottom" || anchor["side"] != "low" || anchor["time"] == nil || obj(line["from"])["price"] == nil || plan["side"] != "long" || n(plan["entry"]) != 110.5 || plan["stop"] == nil || plan["target"] == nil {
		t.Fatal(v)
	}
	// The forming bar breaks the neckline, yet it neither changes the answer nor costs a computation.
	seedNVDA(t, s, doubleBottomSeries(thursday, 140), now)
	if _, again := getStructures(t, mux, nvdaStructures, ""); calls.Load() != 1 || !jsonEqual(again, v) {
		t.Fatal("forming bar changed the result", calls.Load(), again)
	}
	// A crafted body and extra parameters read the same cached answer.
	crafted := `{"bars":[{"time":1,"open":1,"high":2,"low":0,"close":1}],"short":true}`
	if _, again := getStructures(t, mux, nvdaStructures+"&nBars=5&short=1&bars=1", crafted); calls.Load() != 1 || !jsonEqual(again, v) {
		t.Fatal("request content reached the cache", calls.Load(), again)
	}
	// The same evening, after the 16:00 close and the store's read of the finished bar, that bar is the new asOf and,
	// above the neckline, there is no long plan.
	now = time.Date(2026, 10, 15, 21, 0, 0, 0, time.UTC)
	seedNVDA(t, s, doubleBottomSeries(thursday, 140), now.Add(-15*time.Minute))
	w, next := getStructures(t, mux, nvdaStructures, "")
	if w.Code != 200 || calls.Load() != 2 || n(next["asOf"]) != float64(thursday.Unix()) || n(next["recheckAt"]) != float64(thursday.Add(24*time.Hour+390*time.Minute).Unix()) || len(arr(next["plans"])) != 0 {
		t.Fatal(w.Code, calls.Load(), next)
	}
}

// The reviewer's probe: the store read the newest bar an hour into its session and has not read it since.
func TestStructuresRouteDropsABarTheStoreSawForming(t *testing.T) {
	s, mux, _, _ := structuresFixture(t)
	seedNVDA(t, s, doubleBottomSeries(thursday, 140), thursday.Add(time.Hour))
	s.now = func() time.Time { return thursday.Add(36 * time.Hour) }
	w, v := getStructures(t, mux, nvdaStructures, "")
	if w.Code != 200 || n(v["asOf"]) != float64(thursday.AddDate(0, 0, -1).Unix()) || len(arr(v["plans"])) != 1 {
		t.Fatal(w.Code, v)
	}
}

// Same asOf, same count, other prices: another store's bars or a bar restated in place never share a result.
func TestStructuresRouteKeysTheBarsItComputed(t *testing.T) {
	s, mux, _, calls := structuresFixture(t)
	now := thursday.Add(9 * time.Hour)
	s.now = func() time.Time { return now }
	seedNVDA(t, s, doubleBottomSeries(thursday), now)
	_, base := getStructures(t, mux, nvdaStructures, "")
	if _, again := getStructures(t, mux, nvdaStructures, ""); calls.Load() != 1 || !jsonEqual(again, base) {
		t.Fatal("asked twice computed twice", calls.Load())
	}
	shifted := doubleBottomSeries(thursday)
	for i := range shifted.T {
		shifted.O[i], shifted.H[i], shifted.L[i], shifted.C[i] = shifted.O[i]+50, shifted.H[i]+50, shifted.L[i]+50, shifted.C[i]+50
	}
	seedNVDA(t, s, shifted, now)
	_, other := getStructures(t, mux, nvdaStructures, "")
	if calls.Load() != 2 || jsonEqual(other, base) || n(other["asOf"]) != n(base["asOf"]) {
		t.Fatal("another bar set shared the result", calls.Load(), other)
	}
	restated := doubleBottomSeries(thursday)
	restated.C[3] += 0.25
	seedNVDA(t, s, restated, now)
	if _, _ = getStructures(t, mux, nvdaStructures, ""); calls.Load() != 3 {
		t.Fatal("a restated bar kept its key", calls.Load())
	}
}

// A scheduled series answers the chart's default read with what it holds, fewer than the default included, so it
// answers this one too, and nothing asks for long history.
func TestStructuresRouteReadsNoMoreThanTheChartsDefault(t *testing.T) {
	for _, tc := range []struct{ stored, fed int }{{220, structureBars}, {150, 150}} {
		s, mux, _, _ := structuresFixture(t)
		id := "CME_MINI:MES1!:15m"
		if !defaultSeries(id) || tileSeries(id) {
			t.Fatal("fixture series is not a scheduled non-tile series", id)
		}
		last := time.Date(2026, 10, 15, 18, 0, 0, 0, time.UTC)
		var series ohlcvSeries
		for i := 0; i < tc.stored; i++ {
			p := 5000 + 40*math.Sin(float64(i)/9)
			series.T = append(series.T, last.Add(time.Duration(i-tc.stored+1)*15*time.Minute).Unix())
			series.O, series.H, series.L, series.C, series.V = append(series.O, p), append(series.H, p+3), append(series.L, p-3), append(series.C, p+1), append(series.V, 10)
		}
		s.now = func() time.Time { return last.Add(20 * time.Minute) }
		series.UpdatedAt, series.Source, series.AsOf = iso(s.now()), "fixture", iso(last)
		sharedDaily(t, s, id, series)
		fed := 0
		counted := detectStructures
		detectStructures = func(raw []any) (M, error) { fed = len(raw); return counted(raw) }
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/price-action/structures?symbol=MES1!&exchange=CME_MINI&interval=15m", nil)
		mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: "trader"})))
		var registry []string
		registered, _ := s.store().Get(context.Background(), publicKey("registry", registryLongBars), &registry)
		if w.Code != 200 || fed != tc.fed || registered {
			t.Fatal(tc.stored, w.Code, fed, registry, w.Body.String())
		}
	}
}

func TestBarEndFollowsTheSession(t *testing.T) {
	at := func(text string) time.Time { v, _ := time.Parse(time.RFC3339, text); return v }
	for _, tc := range []struct{ name, start, interval, instrument, end string }{
		{"daily bar closes at 16:00 New York", "2026-10-15T13:30:00Z", "1d", "US:NVDA", "2026-10-15T20:00:00Z"},
		{"early-close day closes at 13:00", "2026-11-27T14:30:00Z", "1d", "NASDAQ:NVDA", "2026-11-27T18:00:00Z"},
		{"week closes with Friday's session", "2026-11-16T14:30:00Z", "1w", "NASDAQ:NVDA", "2026-11-20T21:00:00Z"},
		{"Thanksgiving week closes at Friday's early close", "2026-11-23T14:30:00Z", "1w", "NASDAQ:NVDA", "2026-11-27T18:00:00Z"},
		{"Labor Day week, stamped on its Tuesday, closes that Friday", "2026-09-08T13:30:00Z", "1w", "NASDAQ:NVDA", "2026-09-11T20:00:00Z"},
		{"month closes with its last session", "2026-11-02T14:30:00Z", "1M", "NASDAQ:NVDA", "2026-11-30T21:00:00Z"},
		{"month stamped at UTC midnight on the 1st closes with that month's last session", "2026-10-01T00:00:00Z", "1M", "NASDAQ:NVDA", "2026-10-30T20:00:00Z"},
		{"week stamped at UTC midnight on its Monday closes that Friday", "2026-11-16T00:00:00Z", "1w", "NASDAQ:NVDA", "2026-11-20T21:00:00Z"},
		{"day stamped at UTC midnight closes with that day's session", "2026-10-15T00:00:00Z", "1d", "US:NVDA", "2026-10-15T20:00:00Z"},
		{"last hour bar of a session ends at the close", "2026-10-15T19:30:00Z", "1h", "NASDAQ:NVDA", "2026-10-15T20:00:00Z"},
		{"hour bar inside the session runs its hour", "2026-10-15T17:30:00Z", "1h", "NASDAQ:NVDA", "2026-10-15T18:30:00Z"},
		{"a future's day bar opened at the 18:00 Globex open ends at 17:00 the next day", "2026-10-15T22:00:00Z", "1d", "CME_MINI:MES1!", "2026-10-16T21:00:00Z"},
		{"a future's day bar stamped at UTC midnight of its session ends at 17:00 that day", "2026-10-16T00:00:00Z", "1d", "COMEX_MINI:MGC1!", "2026-10-16T21:00:00Z"},
		{"a future's week opened Sunday evening ends Friday at 17:00", "2026-11-15T23:00:00Z", "1w", "CME_MINI:MNQ1!", "2026-11-20T22:00:00Z"},
		{"a future's month ends with its last weekday session", "2026-10-01T00:00:00Z", "1M", "NYMEX:MCL1!", "2026-10-30T21:00:00Z"},
		// Production's MES1! daily bars run Sun 09-06 18:00, then Tue 09-08 18:00: Labor Day has no CME trade date, so
		// the session that opened for it trades on into Tuesday's close; Juneteenth and Thanksgiving read the same way.
		{"a future's day bar opened for Labor Day ends at Tuesday's close", "2026-09-06T22:00:00Z", "1d", "CME_MINI:MES1!", "2026-09-08T21:00:00Z"},
		{"a future's day bar opened for the Juneteenth Friday ends at Monday's close", "2026-06-18T22:00:00Z", "1d", "COMEX_MINI:MGC1!", "2026-06-22T21:00:00Z"},
		{"a future's day bar opened for Thanksgiving ends at Friday's close", "2026-11-25T23:00:00Z", "1d", "CME_MINI:MES1!", "2026-11-27T22:00:00Z"},
		// A future's week or month ends with the last weekday CME may trade: on Good Friday 2026 MES had a trade date,
		// and on the Juneteenth Friday and Memorial Day Globex trades a short session.
		{"a future's Good Friday week ends Friday at 17:00", "2026-03-29T22:00:00Z", "1w", "CME_MINI:MES1!", "2026-04-03T21:00:00Z"},
		{"a future's Juneteenth week ends Friday at 17:00", "2026-06-14T22:00:00Z", "1w", "NYMEX:MCL1!", "2026-06-19T21:00:00Z"},
		{"a future's week whose Friday is Christmas ends Thursday", "2026-12-20T23:00:00Z", "1w", "NYMEX:MCL1!", "2026-12-24T22:00:00Z"},
		{"a future's week whose Friday is New Year's Day ends Thursday", "2026-12-27T23:00:00Z", "1w", "CME_MINI:MES1!", "2026-12-31T22:00:00Z"},
		{"a future's month ending on Memorial Day ends that Monday at 17:00", "2027-05-01T00:00:00Z", "1M", "CME_MINI:MES1!", "2027-05-31T21:00:00Z"},
		{"a future's day bar for the Thursday before Good Friday ends Thursday at 17:00", "2026-04-01T22:00:00Z", "1d", "CME_MINI:MES1!", "2026-04-02T21:00:00Z"},
		{"a future's day bar opened for Good Friday ends at Monday's close", "2026-04-02T22:00:00Z", "1d", "CME_MINI:MES1!", "2026-04-06T21:00:00Z"},
		{"a future's day bar for the Friday before Memorial Day ends that Friday at 17:00", "2027-05-27T22:00:00Z", "1d", "CME_MINI:MES1!", "2027-05-28T21:00:00Z"},
		{"an SSE day bar, with no session table, runs its plain day", "2026-10-19T01:30:00Z", "1d", "SSE:600519", "2026-10-20T01:30:00Z"},
		{"an ARCA listing closes with the NYSE session", "2026-10-15T13:30:00Z", "1d", "ARCA:SPY", "2026-10-15T20:00:00Z"},
		{"a BATS listing closes with the NYSE session", "2026-11-27T14:30:00Z", "1d", "BATS:IBIT", "2026-11-27T18:00:00Z"},
	} {
		if got := barEnd(at(tc.start), tc.interval, tc.instrument); !got.Equal(at(tc.end)) {
			t.Errorf("%s: %s, want %s", tc.name, got.UTC().Format(time.RFC3339), tc.end)
		}
	}
}

func TestRecheckAtIsTheNextBarsEnd(t *testing.T) {
	at := func(text string) time.Time { v, _ := time.Parse(time.RFC3339, text); return v }
	for _, tc := range []struct{ name, last, interval, instrument, recheck string }{
		{"a Friday daily bar asks again at Monday's close", "2026-10-16T13:30:00Z", "1d", "US:NVDA", "2026-10-19T20:00:00Z"},
		{"a Friday before Labor Day asks again at Tuesday's close", "2026-09-04T13:30:00Z", "1d", "NASDAQ:NVDA", "2026-09-08T20:00:00Z"},
		{"the day before Thanksgiving asks again at Friday's early close", "2026-11-25T14:30:00Z", "1d", "NASDAQ:NVDA", "2026-11-27T18:00:00Z"},
		{"a week asks again at the next week's last session", "2026-11-16T14:30:00Z", "1w", "NASDAQ:NVDA", "2026-11-27T18:00:00Z"},
		{"a week stamped at UTC midnight asks again at the next week's last session", "2026-11-16T00:00:00Z", "1w", "NASDAQ:NVDA", "2026-11-27T18:00:00Z"},
		{"a month asks again at the next month's last session", "2026-10-01T13:30:00Z", "1M", "NASDAQ:NVDA", "2026-11-30T21:00:00Z"},
		{"a future's Friday asks again at Monday's 17:00", "2026-10-15T22:00:00Z", "1d", "CME_MINI:MES1!", "2026-10-19T21:00:00Z"},
		{"a future's Thursday before Good Friday asks again at Monday's 17:00", "2026-04-01T22:00:00Z", "1d", "CME_MINI:MES1!", "2026-04-06T21:00:00Z"},
		{"a future's week asks again at the Good Friday week's Friday", "2026-03-22T22:00:00Z", "1w", "CME_MINI:MES1!", "2026-04-03T21:00:00Z"},
		{"a 5m bar asks again at the next bar's end", "2026-10-15T14:00:00Z", "5m", "NASDAQ:NVDA", "2026-10-15T14:10:00Z"},
		{"the session's last hour bar asks again an hour after the close, early", "2026-10-15T19:30:00Z", "1h", "NASDAQ:NVDA", "2026-10-15T21:00:00Z"},
		{"an SSE day bar asks again at the plain next day's end", "2026-10-19T01:30:00Z", "1d", "SSE:600519", "2026-10-21T01:30:00Z"},
	} {
		if got := recheckAt(at(tc.last), tc.interval, tc.instrument); !got.Equal(at(tc.recheck)) {
			t.Errorf("%s: %s, want %s", tc.name, got.UTC().Format(time.RFC3339), tc.recheck)
		}
	}
}

// Never late: across the calendar, no bar of a later day, week or month ends before the time its predecessor names.
func TestRecheckAtIsNeverLaterThanTheNextBarsEnd(t *testing.T) {
	period := map[string]func(time.Time) time.Time{
		"1d": func(d time.Time) time.Time { return d },
		"1w": func(d time.Time) time.Time { return d.AddDate(0, 0, (7-int(d.Weekday()))%7) },
		"1M": func(d time.Time) time.Time { return time.Date(d.Year(), d.Month()+1, 0, 12, 0, 0, 0, marketLocation) },
	}
	for _, instrument := range []string{"NASDAQ:NVDA", "CME_MINI:MES1!"} {
		for interval, closing := range period {
			for last := time.Date(2026, 1, 2, 12, 0, 0, 0, marketLocation); last.Year() == 2026; last = last.AddDate(0, 0, 1) {
				if _, ok := EquityClose(last); !ok {
					continue
				}
				recheck := recheckAt(last, interval, instrument)
				for next := last.AddDate(0, 0, 1); next.Before(last.AddDate(0, 0, 70)); next = next.AddDate(0, 0, 1) {
					if _, ok := EquityClose(next); !ok && interval == "1d" && instrument == "NASDAQ:NVDA" || !closing(next).After(closing(last)) {
						continue
					}
					if end := barEnd(next, interval, instrument); end.Before(recheck) {
						t.Fatalf("%s %s: after %s recheckAt %s, but the bar of %s ends %s", instrument, interval, last.Format("2006-01-02"), recheck, next.Format("2006-01-02"), end)
					}
				}
			}
		}
	}
}

func TestCalendarBarIsTheDayWeekAndMonth(t *testing.T) {
	for interval, want := range map[string]bool{"1d": true, "1w": true, "1M": true, "1m": false, "4h": false, "15m": false} {
		if calendarBar(interval) != want {
			t.Errorf("calendarBar(%q) = %v", interval, !want)
		}
	}
}

func TestStructuresRouteComputesOnceForConcurrentMisses(t *testing.T) {
	s, mux, _, calls := structuresFixture(t)
	seedNVDA(t, s, doubleBottomSeries(thursday), thursday.Add(9*time.Hour))
	s.now = func() time.Time { return thursday.Add(10 * time.Hour) }
	release := make(chan struct{})
	counted := detectStructures
	detectStructures = func(raw []any) (M, error) { <-release; return counted(raw) }
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, nvdaStructures, nil))
			codes[i] = w.Code
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	for _, code := range codes {
		if code != 200 {
			t.Fatal(codes)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("concurrent misses computed", calls.Load())
	}
}

func TestStructuresRouteAnswersThroughARedisFailure(t *testing.T) {
	s, mux, redis, calls := structuresFixture(t)
	seedNVDA(t, s, doubleBottomSeries(thursday), thursday.Add(9*time.Hour))
	s.now = func() time.Time { return thursday.Add(10 * time.Hour) }
	redis.SetError("fixture outage")
	w, v := getStructures(t, mux, nvdaStructures, "")
	if w.Code != 200 || len(arr(v["structures"])) == 0 || calls.Load() != 1 {
		t.Fatal(w.Code, calls.Load(), v)
	}
}

func TestStructuresRouteChecksTheQueryLikeBars(t *testing.T) {
	_, mux, _, calls := structuresFixture(t)
	for _, target := range []string{
		"/api/price-action/structures",
		"/api/price-action/structures?symbol=NVDA&exchange=US&interval=2d",
		"/api/price-action/structures?symbol=NV%20DA&exchange=US&interval=1d",
		"/api/price-action/structures?symbol=NVDA&exchange=US&interval=5m",
	} {
		if w, v := getStructures(t, mux, target, ""); w.Code != 400 {
			t.Fatal(target, w.Code, v)
		}
	}
	tile := ""
	for id := range tileSeriesSet {
		if !strings.HasSuffix(id, ":1d") {
			tile = id
			break
		}
	}
	parts := strings.Split(tile, ":")
	w, v := getStructures(t, mux, "/api/price-action/structures?exchange="+parts[0]+"&symbol="+parts[1]+"&interval="+parts[2], "")
	if tile == "" || w.Code != 401 || v["code"] != "AUTH_REQUIRED" || w.Header().Get("Cache-Control") != "private, no-store" || calls.Load() != 0 {
		t.Fatal(tile, w.Code, v)
	}
}

func jsonEqual(a, b M) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// A leader whose browser goes away mid-computation still stores the answer, so another instance reads it instead of
// computing again, and the request that went away gets no answer.
func TestStructuresRouteStoresTheAnswerAfterTheLeaderLeaves(t *testing.T) {
	s, mux, redis, calls := structuresFixture(t)
	seedNVDA(t, s, doubleBottomSeries(thursday), thursday.Add(9*time.Hour))
	s.now = func() time.Time { return thursday.Add(10 * time.Hour) }
	ctx, cancel := context.WithCancel(context.Background())
	counted := detectStructures
	detectStructures = func(raw []any) (M, error) { cancel(); return counted(raw) }
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, nvdaStructures, nil).WithContext(ctx))
	if calls.Load() != 1 || w.Body.Len() != 0 {
		t.Fatal("answered a request that went away", calls.Load(), w.Code, w.Body.String())
	}
	other := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { t.Error("structures called upstream"); return nil, nil })
	other.now = s.now
	otherMux := http.NewServeMux()
	other.Register(otherMux)
	if w, v := getStructures(t, otherMux, nvdaStructures, ""); w.Code != 200 || calls.Load() != 1 || len(arr(v["structures"])) == 0 {
		t.Fatal("the departed leader's answer was not stored", w.Code, calls.Load(), v)
	}
}

// A viewer that leaves while waiting on another request's computation is not a server failure.
func TestStructuresRouteWaiterThatLeavesGetsNoFailure(t *testing.T) {
	s, mux, _, _ := structuresFixture(t)
	seedNVDA(t, s, doubleBottomSeries(thursday), thursday.Add(9*time.Hour))
	s.now = func() time.Time { return thursday.Add(10 * time.Hour) }
	entered, release := make(chan struct{}), make(chan struct{})
	counted := detectStructures
	detectStructures = func(raw []any) (M, error) { close(entered); <-release; return counted(raw) }
	leader := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, nvdaStructures, nil))
		leader <- w.Code
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	w, waited := httptest.NewRecorder(), make(chan struct{})
	go func() {
		defer close(waited)
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, nvdaStructures, nil).WithContext(ctx))
	}()
	awaitFlightWaiter(t)
	cancel()
	<-waited
	close(release)
	if code := <-leader; code != 200 || w.Body.Len() != 0 {
		t.Fatal(code, w.Code, w.Body.String())
	}
}

// awaitFlightWaiter returns once a goroutine waits on a flight's leader: the route parks a second viewer of a key
// nowhere else, so its cancel then lands while it waits.
func awaitFlightWaiter(t *testing.T) {
	t.Helper()
	stacks := make([]byte, 1<<20)
	for range 5000 {
		if bytes.Contains(stacks[:runtime.Stack(stacks, true)], []byte("kairotrade/internal/core.waitFlight")) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no request parked on the flight")
}

// The daily store keeps the time its last bar was read in asOf, and keeps it when a later write no longer carries that
// bar: a bar read an hour into its session stays out although the series was written again after the close.
func TestStructuresRouteDropsABarReadFormingThatALaterWriteKept(t *testing.T) {
	s, mux, _, _ := structuresFixture(t)
	series := doubleBottomSeries(thursday, 140)
	series.AsOf = iso(thursday.Add(time.Hour))
	seedNVDA(t, s, series, thursday.Add(8*time.Hour))
	s.now = func() time.Time { return thursday.Add(9 * time.Hour) }
	w, v := getStructures(t, mux, nvdaStructures, "")
	if w.Code != 200 || n(v["asOf"]) != float64(thursday.AddDate(0, 0, -1).Unix()) || len(arr(v["plans"])) != 1 {
		t.Fatal(w.Code, v)
	}
}

// The daily store's asOf is the last regular trade, which can print before the close; what counts is when the store
// read the bar's values. A write after the close keeps the bar however early its last trade printed, and a later write
// that no longer carries the bar keeps the earlier write's read time, so a bar read mid-session stays out.
func TestStructuresRouteDatesADailyBarByItsRead(t *testing.T) {
	closing := thursday.Add(6*time.Hour + 29*time.Minute + 59*time.Second) // 15:59:59 New York, a second before the close
	full := doubleBottomSeries(thursday)
	rows := full.bars(len(full.T))
	rows["asOf"] = iso(closing)
	carried := arr(rows["bars"])
	forming := M{"bars": carried, "source": "fixture", "asOf": iso(thursday.Add(time.Hour))}
	earlier := M{"bars": carried[:len(carried)-1], "source": "fixture", "asOf": iso(thursday.AddDate(0, 0, -1).Add(6 * time.Hour))}
	for _, tc := range []struct {
		name   string
		writes []time.Time
		values []M
		asOf   time.Time
	}{
		{"written after the close with an earlier last trade", []time.Time{thursday.Add(11 * time.Hour)}, []M{rows}, thursday},
		{"read mid-session, then written again without the bar", []time.Time{thursday.Add(time.Hour), thursday.Add(11 * time.Hour)}, []M{forming, earlier}, thursday.AddDate(0, 0, -1)},
		// Its last trade printed before the close, so only the kept read time, not asOf, holds the bar closed.
		{"read after the close, then written again without the bar", []time.Time{thursday.Add(11 * time.Hour), thursday.Add(12 * time.Hour)}, []M{rows, earlier}, thursday},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, mux, _, _ := structuresFixture(t)
			for i, at := range tc.writes {
				s.now = func() time.Time { return at }
				if err := s.saveDaily(context.Background(), "NVDA", tc.values[i]); err != nil {
					t.Fatal(err)
				}
			}
			s.now = func() time.Time { return thursday.Add(12 * time.Hour) }
			w, v := getStructures(t, mux, nvdaStructures, "")
			if w.Code != 200 || n(v["asOf"]) != float64(tc.asOf.Unix()) {
				t.Fatal(w.Code, v["asOf"], tc.asOf.Unix())
			}
		})
	}
}

// SSE has no session table, so its daily bar runs the plain day; the read the store made before the next session, on a
// later UTC day, already holds the final values and counts, while a read made during the session does not.
func TestStructuresRouteCountsAVenueWithoutSessionTimesOnTheNextDaysRead(t *testing.T) {
	monday := time.Date(2026, 10, 19, 1, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		read time.Time
		asOf time.Time
	}{
		{"read before the next session", time.Date(2026, 10, 20, 0, 5, 0, 0, time.UTC), monday},
		{"read during the session", monday.Add(3 * time.Hour), monday.AddDate(0, 0, -1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, mux, _, _ := structuresFixture(t)
			series := doubleBottomSeries(monday, 140)
			snapshot := series.bars(len(series.T))
			snapshot["fetchedAt"], snapshot["slot"] = iso(tc.read), publicSlot(tc.read)
			if err := s.store().SetShared(context.Background(), publicKey(kindBars, "SSE:600519:1d"), snapshot, time.Hour); err != nil {
				t.Fatal(err)
			}
			s.now = func() time.Time { return time.Date(2026, 10, 20, 2, 0, 0, 0, time.UTC) }
			w, v := getStructures(t, mux, "/api/price-action/structures?symbol=600519&exchange=SSE&interval=1d", "")
			if w.Code != 200 || n(v["asOf"]) != float64(tc.asOf.Unix()) {
				t.Fatal(w.Code, v)
			}
		})
	}
}

// A signed-in read that just queued the bars' fetch is told to come back in seconds, not in a minute.
func TestStructuresRoutePendingAfterAKickRetriesSoon(t *testing.T) {
	_, mux, _, calls := structuresFixture(t)
	code, v := signedInRequest(t, mux, "/api/price-action/structures?symbol=ZZNONE&exchange=US&interval=1d")
	if code != 503 || v["code"] != "SNAPSHOT_PENDING" || n(v["retryAfterSeconds"]) != kickedRetrySeconds || calls.Load() != 0 {
		t.Fatal(code, v, calls.Load())
	}
}

// With only a forming bar there is nothing closed to date the answer by: asOf is null, not the epoch.
func TestStructuresRouteWithOnlyAFormingBarHasNoAsOf(t *testing.T) {
	s, mux, _, calls := structuresFixture(t)
	only := ohlcvSeries{T: []int64{thursday.Unix()}, O: []float64{100}, H: []float64{101}, L: []float64{99}, C: []float64{100.5}, V: []float64{10}, Source: "fixture", AsOf: iso(thursday)}
	seedNVDA(t, s, only, thursday.Add(time.Hour))
	s.now = func() time.Time { return thursday.Add(time.Hour) }
	w, v := getStructures(t, mux, nvdaStructures, "")
	asOf, present := v["asOf"]
	recheck, recheckPresent := v["recheckAt"]
	if w.Code != 200 || !present || asOf != nil || !recheckPresent || recheck != nil || len(arr(v["structures"])) != 0 || calls.Load() != 0 {
		t.Fatal(w.Code, v, calls.Load())
	}
}

// A daily answer is kept a day: long enough to serve every viewer of that bar, short of a stale week.
func TestStructuresRouteCachesADailyAnswerForADay(t *testing.T) {
	s, mux, redis, _ := structuresFixture(t)
	seedNVDA(t, s, doubleBottomSeries(thursday), thursday.Add(9*time.Hour))
	s.now = func() time.Time { return thursday.Add(10 * time.Hour) }
	before := map[string]bool{}
	for _, key := range redis.Keys() {
		before[key] = true
	}
	if w, _ := getStructures(t, mux, nvdaStructures, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	written := []string{}
	for _, key := range redis.Keys() {
		if !before[key] {
			written = append(written, key)
		}
	}
	if len(written) != 1 || redis.TTL(written[0]) != 24*time.Hour {
		t.Fatal(written, redis.TTL(written[0]))
	}
}

func TestStructuresRouteLogsAFailureButNotACancelledWait(t *testing.T) {
	s, mux, _, _ := structuresFixture(t)
	seedNVDA(t, s, doubleBottomSeries(thursday), thursday.Add(9*time.Hour))
	s.now = func() time.Time { return thursday.Add(10 * time.Hour) }
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	entered, release := make(chan struct{}), make(chan struct{})
	detectStructures = func([]any) (M, error) { close(entered); <-release; return nil, errors.New("detector failed") }
	leader := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, nvdaStructures, nil))
		leader <- w.Code
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	waited := make(chan struct{})
	go func() {
		defer close(waited)
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, nvdaStructures, nil).WithContext(ctx))
	}()
	awaitFlightWaiter(t)
	cancel()
	<-waited
	close(release)
	if code := <-leader; code != 502 {
		t.Fatal(code)
	}
	if strings.TrimSpace(logs.String()) == "" {
		t.Fatal("the 502 logged nothing")
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one failure line for the leader and none for the viewer that left, got %q", lines)
	}
	var line M
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatal(err, lines[0])
	}
	if line["msg"] != "request_failed" || line["code"] != "STRUCTURES_UNAVAILABLE" || line["instrument"] != "US:NVDA" || line["interval"] != "1d" {
		t.Fatal(lines[0])
	}
}
