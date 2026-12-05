package market

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func dailyChart(times ...int64) M {
	q := M{}
	for key, value := range map[string]float64{"open": 100, "high": 103, "low": 99, "close": 102, "volume": 200} {
		values := []any{}
		for range times {
			values = append(values, value)
		}
		q[key] = values
	}
	timestamps := []any{}
	for _, at := range times {
		timestamps = append(timestamps, at)
	}
	return M{"chart": M{"result": []any{M{"meta": M{"instrumentType": "EQUITY", "regularMarketPrice": 102, "regularMarketTime": times[len(times)-1] + 6*3600}, "timestamp": timestamps, "indicators": M{"quote": []any{q}}}}}}
}

// pipeCache connects to redis over in-memory pipes: loopback TCP and the client's per-call socket check were about
// half of this package's race-test time. A test that closes redis keeps core.NewCache.
func pipeCache(redis *miniredis.Miniredis) *core.Cache {
	cache := core.NewCache("redis://" + redis.Addr())
	cache.Redis().Options().Dialer = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		redis.Server().ServeConn(server)
		return client, nil
	}
	return cache
}

func dailyFixture(t *testing.T, transport roundTripper) (*Service, *miniredis.Miniredis, *time.Time) {
	t.Helper()
	redis := miniredis.RunT(t)
	cache := pipeCache(redis)
	t.Cleanup(func() { cache.Close() })
	s := New(&core.App{Cache: cache, Env: map[string]string{}, Client: &http.Client{Transport: transport}})
	now := time.Date(2026, 10, 23, 20, 30, 0, 0, marketLocation)
	s.now = func() time.Time { return now }
	s.ohlcvSleep = func(ctx context.Context, d time.Duration) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now = now.Add(d)
		redis.FastForward(d)
		return nil
	}
	return s, redis, &now
}

func sharedDaily(t *testing.T, s *Service, key string, value any) {
	t.Helper()
	if err := s.store().SetShared(context.Background(), ohlcvPrefix+key, value, ohlcvTTL); err != nil {
		t.Fatal(err)
	}
}

func TestDailyUniverseSync(t *testing.T) {
	data, err := os.ReadFile("../../web/src/lib/companyLogos.ts")
	if err != nil {
		t.Fatal(err)
	}
	set := strings.Split(strings.Split(string(data), "export const COMPANY_LOGOS = new Set([")[1], "]);")[0]
	tickers := []string{}
	for _, match := range regexp.MustCompile(`"([A-Z0-9]+)"`).FindAllStringSubmatch(set, -1) {
		tickers = append(tickers, match[1])
	}
	for _, ticker := range dailyUniverse {
		if !slices.Contains(tickers, ticker) {
			t.Fatalf("dailyUniverse ticker %s has no COMPANY_LOGOS entry", ticker)
		}
	}
	s, _, _ := dailyFixture(t, nil)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	s.registerPublic(ctx, kindBars, []string{"US:ZZTEST:1d"}, 30)
	s.registerPublic(ctx, kindBars, []string{"NASDAQ:OTHER:1d"}, 30)
	s.registerPublic(ctx, kindBars, []string{"US:NVDA:5m"}, 30)
	universe := s.dailyTickers(ctx)
	if !slices.Contains(universe, "ZZTEST") || slices.Contains(universe, "OTHER") || len(universe) != len(slices.Compact(universe)) {
		t.Fatal(universe)
	}
	for _, ticker := range append(slices.Clone(dailyUniverse), homeDailyUniverse()...) {
		if !slices.Contains(universe, ticker) {
			t.Fatal("missing universe ticker", ticker)
		}
	}
	t.Logf("company=%d home union=%d", len(tickers), len(universe)-1)
}

func TestOHLCVBackfillSpacingBudgetAndRestart(t *testing.T) {
	for _, interval := range []string{"2s", "7s", "invalid", "0s"} {
		t.Run(interval, func(t *testing.T) {
			var calls []time.Time
			var s *Service
			s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("range") != "1y" || r.URL.Query().Get("interval") != "1d" {
					t.Fatal(r.URL)
				}
				calls = append(calls, s.now())
				return jsonResponse(dailyChart(s.now().Add(-12 * time.Hour).Unix())), nil
			})
			s.app.Env["OHLCV_REQUEST_INTERVAL"] = interval
			tickers := slices.Clone(dailyUniverse[:40])
			sharedDaily(t, s, "backfill:universe", tickers)
			started := *now
			s.syncDailyOHLCV(context.Background())
			wantInterval := 2 * time.Second
			wantCalls := 25
			if interval == "7s" {
				wantInterval, wantCalls = 7*time.Second, 8
			}
			if len(calls) != wantCalls || now.Sub(started) >= 50*time.Second {
				t.Fatal("tick budget", len(calls), now.Sub(started))
			}
			for i := 1; i < len(calls); i++ {
				if calls[i].Sub(calls[i-1]) != wantInterval {
					t.Fatal("request spacing", calls)
				}
			}
			var cursor int
			_, _ = s.store().Get(context.Background(), ohlcvPrefix+"backfill:cursor", &cursor)
			if cursor != wantCalls || redis.Exists(physicalCacheKey("lock:"+ohlcvPrefix+"backfill:lock")) {
				t.Fatal("cursor or unreleased lock", cursor)
			}
			otherCache := pipeCache(redis)
			defer otherCache.Close()
			other := New(&core.App{Cache: otherCache, Env: s.app.Env, Client: s.app.Client})
			other.now, other.ohlcvSleep = s.now, s.ohlcvSleep
			for cursor < len(tickers) {
				*now = now.Add(time.Minute)
				other.syncDailyOHLCV(context.Background())
				_, _ = other.store().Get(context.Background(), ohlcvPrefix+"backfill:cursor", &cursor)
			}
			var status M
			_, _ = other.store().Get(context.Background(), ohlcvPrefix+"status", &status)
			if len(calls) != len(tickers) || n(status["count"]) != float64(len(tickers)) || status["backfilledAt"] == nil || len(arr(status["failed"])) != 0 {
				t.Fatal("completion", len(calls), status)
			}
		})
	}
}

func TestOHLCVBackfillStopResumeAndFailure(t *testing.T) {
	for _, circuit := range []bool{false, true} {
		t.Run(map[bool]string{false: "429", true: "circuit"}[circuit], func(t *testing.T) {
			calls := []string{}
			limited := true
			var s *Service
			s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				ticker := strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/")
				calls = append(calls, ticker)
				if ticker == "B" && limited {
					if circuit {
						return nil, core.ErrCircuitOpen
					}
					resp := htmlResponse("slow down", 429)
					resp.Header.Set("Retry-After", "900")
					return resp, nil
				}
				if ticker == "C" {
					return htmlResponse("missing", 404), nil
				}
				return jsonResponse(dailyChart(s.now().Add(-12 * time.Hour).Unix())), nil
			})
			sharedDaily(t, s, "backfill:universe", []string{"A", "B", "C", "D"})
			s.syncDailyOHLCV(context.Background())
			var cursor int
			_, _ = s.store().Get(context.Background(), ohlcvPrefix+"backfill:cursor", &cursor)
			if cursor != 1 || redis.TTL(physicalCacheKey(ohlcvPrefix+"stopped")) != 15*time.Minute {
				t.Fatal("stop marker or cursor", cursor)
			}
			s.syncDailyOHLCV(context.Background())
			stoppedCalls := []string{"A", "B"}
			if circuit {
				stoppedCalls = append(stoppedCalls, "B", "B")
			}
			if !slices.Equal(calls, stoppedCalls) {
				t.Fatal("stopped pass fetched", calls)
			}
			redis.FastForward(15 * time.Minute)
			*now = now.Add(15 * time.Minute)
			limited = false
			s.syncDailyOHLCV(context.Background())
			var status M
			_, _ = s.store().Get(context.Background(), ohlcvPrefix+"status", &status)
			if !slices.Equal(calls, append(stoppedCalls, "B", "C", "D")) || n(status["count"]) != 3 || len(arr(status["failed"])) != 1 || arr(status["failed"])[0] != "C" || status["backfilledAt"] == nil {
				t.Fatal(calls, status)
			}
		})
	}
}

func TestOHLCVMergeRetentionAndTTL(t *testing.T) {
	s, redis, now := dailyFixture(t, nil)
	ctx := context.Background()
	base := now.Add(-24 * time.Hour)
	old, err := parseDailyBars(dailyChart(base.Unix(), now.Add(-370*24*time.Hour).Unix(), now.Add(-371*24*time.Hour).Unix(), base.Add(-24*time.Hour).Unix()), 1000, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveDaily(ctx, "AAPL", old); err != nil {
		t.Fatal(err)
	}
	initial, _ := s.dailySeries(ctx, "AAPL")
	if len(initial.T) != 3 || initial.T[0] != now.Add(-370*24*time.Hour).Unix() {
		t.Fatal("370-day boundary", initial.T)
	}
	redis.FastForward(24 * time.Hour)
	*now = now.Add(24 * time.Hour)
	update, _ := parseDailyBars(dailyChart(base.Unix(), base.Add(24*time.Hour).Unix()), 1000, false)
	obj(arr(update["bars"])[0])["close"] = float64(101)
	if err := s.saveDaily(ctx, "AAPL", update); err != nil {
		t.Fatal(err)
	}
	series, ok := s.dailySeries(ctx, "AAPL")
	if !ok || !slices.Equal(series.T, []int64{base.Add(-24 * time.Hour).Unix(), base.Unix(), base.Add(24 * time.Hour).Unix()}) || series.C[1] != 101 || series.AsOf != update["asOf"] || series.UpdatedAt != iso(*now) {
		t.Fatal(series)
	}
	if ttl := redis.TTL(physicalCacheKey(dailyKey("AAPL"))); ttl != ohlcvTTL {
		t.Fatal("TTL was not renewed", ttl)
	}
	wire, err := redis.Get(physicalCacheKey(dailyKey("AAPL")))
	if err != nil || strings.Contains(wire, `"bars"`) || !strings.Contains(wire, `"t":[`) {
		t.Fatal("not column arrays", wire, err)
	}
}

func TestOHLCVDailySlotMissingAndResume(t *testing.T) {
	var requests []string
	var s *Service
	s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.Path+"?"+r.URL.RawQuery)
		return jsonResponse(dailyChart(s.now().Add(-12 * time.Hour).Unix())), nil
	})
	sharedDaily(t, s, "status", M{"backfilledAt": iso(*now), "count": 2, "failed": []string{}})
	sharedDaily(t, s, "daily:cursor", dailyCursor{Date: "2026-10-23", Tickers: []string{"AAPL", "ZZTEST"}, Failed: []string{}})
	value, _ := parseDailyBars(dailyChart(now.Add(-24*time.Hour).Unix()), 1000, false)
	if err := s.saveDaily(context.Background(), "AAPL", value); err != nil {
		t.Fatal(err)
	}
	s.syncDailyOHLCV(context.Background())
	if !slices.Equal(requests, []string{"/v8/finance/chart/AAPL?range=5d&interval=1d", "/v8/finance/chart/ZZTEST?range=1y&interval=1d"}) {
		t.Fatal(requests)
	}
	var status M
	_, _ = s.store().Get(context.Background(), ohlcvPrefix+"status", &status)
	if status["dailyAt"] == nil || status["backfilledAt"] == nil {
		t.Fatal(status)
	}
	otherCache := pipeCache(redis)
	defer otherCache.Close()
	other := New(&core.App{Cache: otherCache, Env: s.app.Env, Client: s.app.Client})
	other.now, other.ohlcvSleep = s.now, s.ohlcvSleep
	other.syncDailyOHLCV(context.Background())
	if len(requests) != 2 {
		t.Fatal("same ET date repeated", requests)
	}
	for _, key := range redis.Keys() {
		if redis.TTL(key) <= 0 {
			t.Fatal("TTL-less key", key)
		}
	}
}

func TestOHLCVExpectedDailyPass(t *testing.T) {
	for _, tc := range []struct{ at, date string }{
		{"2026-10-23T20:29:59-04:00", "2026-10-22"},
		{"2026-10-23T20:30:00-04:00", "2026-10-23"},
		{"2026-10-24T22:00:00-04:00", "2026-10-23"},
		{"2026-10-26T08:00:00-04:00", "2026-10-23"},
		{"2026-11-02T20:30:00-05:00", "2026-11-02"},
		// Christmas is a NYSE closure; the December 24 early-close session is the latest completed one.
		{"2026-12-25T20:30:00-05:00", "2026-12-24"},
		{"2026-11-26T20:30:00-05:00", "2026-11-25"},
		{"2026-11-27T17:30:00-05:00", "2026-11-25"},
		{"2026-11-27T18:59:00-05:00", "2026-11-25"},
		{"2026-11-27T20:29:59-05:00", "2026-11-25"},
		{"2026-11-27T20:30:00-05:00", "2026-11-27"},
		{"2026-12-24T17:30:00-05:00", "2026-12-23"},
		{"2026-12-24T18:59:00-05:00", "2026-12-23"},
		{"2026-12-24T20:29:59-05:00", "2026-12-23"},
		{"2026-12-24T20:30:00-05:00", "2026-12-24"},
	} {
		t.Run(tc.at, func(t *testing.T) {
			at := parseISO(tc.at)
			if got := expectedDailyPass(at).Format("2006-01-02"); got != tc.date {
				t.Fatal(got, tc.date)
			}
			if dailyStale(at, tc.date+"T16:00:00-04:00") || !dailyStale(at, "2026-10-21T16:00:00-04:00") {
				t.Fatal("session date freshness")
			}
		})
	}
}

func TestOHLCVBarsReadAndLongHistoryIsolation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		live  bool
	}{
		{"trim", 1, false}, {"short_partial", 250, false}, {"long", 300, true}, {"max", 1000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			var s *Service
			s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Query().Get("range") != "5y" {
					t.Fatal(r.URL)
				}
				return jsonResponse(dailyChart(s.now().Add(-700*24*time.Hour).Unix(), s.now().Add(-12*time.Hour).Unix())), nil
			})
			value, _ := parseDailyBars(dailyChart(now.Add(-48*time.Hour).Unix(), now.Add(-24*time.Hour).Unix()), 1000, false)
			value["asOf"] = iso(now.Add(-24 * time.Hour))
			if err := s.saveDaily(context.Background(), "AAPL", value); err != nil {
				t.Fatal(err)
			}
			before, _ := s.dailySeries(context.Background(), "AAPL")
			mux := http.NewServeMux()
			s.Register(mux)
			target := "/api/bars?symbol=AAPL&exchange=US&interval=1d&nBars=" + decimal(float64(tc.count))
			code, result := request(t, mux, target)
			if code != 200 || result["source"] != "Yahoo Finance" || result["delayed"] != true || result["cached"] != true || result["asOf"] == nil || len(arr(result["bars"])) != min(tc.count, 2) {
				t.Fatal(code, result)
			}
			if tc.live {
				if calls != 0 || result["partial"] != true {
					t.Fatal("anonymous long read fetched", calls, result)
				}
				if code, v := signedInRequest(t, mux, target); code != 200 || len(s.kicks) != 1 || calls != 0 {
					t.Fatal("signed-in long read did not defer to a kick", code, v, calls)
				}
				s.runKick(context.Background(), <-s.kicks)
				_, result = request(t, mux, target)
				if calls != 1 || len(arr(result["bars"])) != 3 || !strings.Contains(str(obj(arr(result["bars"])[0])["time"]), "2024") {
					t.Fatal("missing long history", calls, result)
				}
				request(t, mux, target)
				signedInRequest(t, mux, target)
				if calls != 1 || len(s.kicks) != 0 {
					t.Fatal("long snapshot not reused", calls, len(s.kicks))
				}
			} else if calls != 0 || result["stale"] != true {
				t.Fatal("store read contacted upstream or freshness", calls, result)
			}
			after, _ := s.dailySeries(context.Background(), "AAPL")
			b, _ := json.Marshal(before)
			a, _ := json.Marshal(after)
			if string(a) != string(b) {
				t.Fatal("long history changed store", string(a), string(b))
			}
		})
	}
}

func TestOHLCVNonUniverseRegistryFetchStored(t *testing.T) {
	calls := 0
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("range") != "1y" {
			t.Fatal(r.URL)
		}
		return jsonResponse(dailyChart(s.now().Add(-400*24*time.Hour).Unix(), s.now().Add(-12*time.Hour).Unix())), nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	target := "/api/bars?symbol=ZZTEST&exchange=US&interval=1d&nBars=200"
	if code, v := signedInRequest(t, mux, target); code != 503 || v["code"] != "SNAPSHOT_PENDING" || calls != 0 {
		t.Fatal(code, v, calls)
	}
	ctx := context.Background()
	if !slices.Contains(s.barIDs(ctx), "US:ZZTEST:1d") {
		t.Fatal("missing registry fetch")
	}
	s.syncPublicItem(ctx, publicSlot(*now), providerFor(t, s, kindBars), "US:ZZTEST:1d")
	if code, v := request(t, mux, target); code != 200 || len(arr(v["bars"])) != 1 || calls != 1 {
		t.Fatal(code, v, calls)
	}
	if slices.Contains(s.barIDs(ctx), "US:ZZTEST:1d") || !slices.Contains(s.dailyTickers(ctx), "ZZTEST") {
		t.Fatal("ticker not transferred to daily pass")
	}
}

func TestOHLCVLeaderLockAndCancellation(t *testing.T) {
	s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("unowned or canceled tick contacted Yahoo")
		return nil, errors.New("unexpected upstream")
	})
	ctx := context.Background()
	token, _, err := s.store().Acquire(ctx, ohlcvPrefix+"backfill:lock", 90*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s.syncDailyOHLCV(ctx)
	_ = s.store().Release(ctx, ohlcvPrefix+"backfill:lock", token)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.syncDailyOHLCV(canceled)
	if redis.Exists(physicalCacheKey(ohlcvPrefix + "backfill:cursor")) {
		t.Fatal("canceled tick advanced")
	}
}

func TestOHLCVStoreSatisfiesLargeRead(t *testing.T) {
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("sufficient year store fetched long history")
		return nil, nil
	})
	times := []int64{}
	for i := 300; i > 0; i-- {
		times = append(times, now.Add(-time.Duration(i)*24*time.Hour).Unix())
	}
	value, err := parseDailyBars(dailyChart(times...), 1000, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveDaily(context.Background(), "AAPL", value); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	code, result := request(t, mux, "/api/bars?symbol=AAPL&exchange=US&interval=1d&nBars=251")
	if code != 200 || len(arr(result["bars"])) != 251 || result["partial"] != false {
		t.Fatal(code, result)
	}
}

func TestOHLCVDailyBudgetStopAndRestart(t *testing.T) {
	var requests []string
	limited := true
	var s *Service
	s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/C") && limited {
			resp := htmlResponse("slow down", 429)
			resp.Header.Set("Retry-After", "900")
			return resp, nil
		}
		return jsonResponse(dailyChart(s.now().Add(-12 * time.Hour).Unix())), nil
	})
	s.app.Env["OHLCV_REQUEST_INTERVAL"] = "49s"
	sharedDaily(t, s, "status", M{"backfilledAt": iso(*now)})
	sharedDaily(t, s, "daily:cursor", dailyCursor{Date: "2026-10-23", Tickers: []string{"A", "B", "C"}, Failed: []string{}})
	s.syncDailyOHLCV(context.Background())
	var pass dailyCursor
	_, _ = s.store().Get(context.Background(), ohlcvPrefix+"daily:cursor", &pass)
	if pass.Index != 2 || len(requests) != 2 {
		t.Fatal("daily tick budget", pass, requests)
	}
	*now = now.Add(time.Minute)
	s.syncDailyOHLCV(context.Background())
	_, _ = s.store().Get(context.Background(), ohlcvPrefix+"daily:cursor", &pass)
	if pass.Index != 2 || len(requests) != 3 {
		t.Fatal("rate-limited daily cursor advanced", pass, requests)
	}
	redis.FastForward(15 * time.Minute)
	*now = now.Add(15 * time.Minute)
	limited = false
	otherCache := pipeCache(redis)
	defer otherCache.Close()
	other := New(&core.App{Cache: otherCache, Env: s.app.Env, Client: s.app.Client})
	other.now, other.ohlcvSleep = s.now, s.ohlcvSleep
	other.syncDailyOHLCV(context.Background())
	other.syncDailyOHLCV(context.Background())
	var done bool
	_, _ = other.store().Get(context.Background(), ohlcvPrefix+"daily:complete:2026-10-23", &done)
	if !done || !slices.Equal(requests, []string{"/v8/finance/chart/A", "/v8/finance/chart/B", "/v8/finance/chart/C", "/v8/finance/chart/C"}) {
		t.Fatal(done, requests)
	}
	// A new ET weekday reserves its own date and freezes the then-current universe.
	*now = time.Date(2026, 10, 26, 20, 30, 0, 0, marketLocation)
	other.syncDailyOHLCV(context.Background())
	_, _ = other.store().Get(context.Background(), ohlcvPrefix+"daily:cursor", &pass)
	if pass.Date != "2026-10-26" || pass.Index != 2 || len(pass.Tickers) != len(s.dailyTickers(context.Background())) {
		t.Fatal("new daily slot", pass)
	}
}

func TestOHLCVColdLongHistoryStaysOutOfYearStore(t *testing.T) {
	var ranges []string
	var s *Service
	s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		ranges = append(ranges, r.URL.Query().Get("range"))
		return jsonResponse(dailyChart(s.now().Add(-700*24*time.Hour).Unix(), s.now().Add(-24*time.Hour).Unix())), nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	target := "/api/bars?symbol=ZZTEST&exchange=US&interval=1d&nBars=1000"
	if code, pending := signedInRequest(t, mux, target); code != 503 || pending["code"] != "SNAPSHOT_PENDING" || n(pending["retryAfterSeconds"]) != 5 || len(ranges) != 0 {
		t.Fatal(code, pending, ranges)
	}
	s.runKick(core.WithUser(context.Background(), core.User{ID: "alice"}), <-s.kicks)
	code, long := signedInRequest(t, mux, target)
	if code != 200 || len(arr(long["bars"])) != 2 || !slices.Equal(ranges, []string{"5y"}) {
		t.Fatal(code, long, ranges)
	}
	if _, stored := s.dailySeries(context.Background(), "ZZTEST"); stored {
		t.Fatal("cold five-year fetch entered year store")
	}
	if ttl := redis.TTL(physicalCacheKey(longDailyKey("ZZTEST"))); ttl < 24*time.Hour || ttl >= 8*24*time.Hour || ttl%longDailyTTL != longDailyPhase("ZZTEST", *now) {
		t.Fatal("long snapshot TTL", ttl)
	}
	s.syncPublicItem(context.Background(), publicSlot(*now), providerFor(t, s, kindBars), "US:ZZTEST:1d")
	series, ok := s.dailySeries(context.Background(), "ZZTEST")
	if !ok || len(series.T) != 1 || !slices.Equal(ranges, []string{"5y", "1y"}) {
		t.Fatal("first scheduled fetch did not prune year store", series, ranges)
	}
	if code, cached := signedInRequest(t, mux, target); code != 200 || len(arr(cached["bars"])) != 2 || len(ranges) != 2 {
		t.Fatal("year fetch overwrote long snapshot", code, cached, ranges)
	}
}

func TestOHLCVAnonymousLongReadNeverFetchesOrWrites(t *testing.T) {
	calls := 0
	s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("unexpected", 500), nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	if StoredTicker("ZZANON") {
		t.Fatal("fixture ticker is stored")
	}
	before := redis.Keys()
	for _, count := range []string{"300", "1000"} {
		code, v := request(t, mux, "/api/bars?symbol=ZZANON&exchange=US&interval=1d&nBars="+count)
		// Not a store ticker, so nothing fills it for a signed-out read.
		if code != 401 || v["code"] != "AUTH_REQUIRED" {
			t.Fatal(count, code, v)
		}
	}
	if calls != 0 || !slices.Equal(redis.Keys(), before) {
		t.Fatal("anonymous long read reached upstream or wrote keys", calls, redis.Keys())
	}
}

func TestOHLCVLongDailyMergesFresherStoreTail(t *testing.T) {
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("seeded long read contacted upstream")
		return nil, nil
	})
	ctx := context.Background()
	day := func(d int) time.Time { return now.Add(-time.Duration(d) * 24 * time.Hour) }
	long, _ := parseDailyBars(dailyChart(day(10).Unix(), day(5).Unix(), day(2).Unix()), 1000, false)
	long["fetchedAt"] = iso(day(5))
	obj(arr(long["bars"])[1])["close"] = 50.0 // corrected history the stale store must not overwrite
	if err := s.store().SetShared(ctx, longDailyKey("AAPL"), long, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	tail, _ := parseDailyBars(dailyChart(day(5).Unix(), day(2).Add(time.Hour).Unix(), day(1).Unix()), 1000, false)
	obj(arr(tail["bars"])[0])["close"] = 100.0
	obj(arr(tail["bars"])[1])["close"] = 101.0
	tail["asOf"] = iso(day(1))
	if err := s.saveDaily(ctx, "AAPL", tail); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	code, v := request(t, mux, "/api/bars?symbol=AAPL&exchange=US&interval=1d&nBars=300")
	bars := arr(v["bars"])
	if code != 200 || !StoredTicker("AAPL") || len(bars) != 4 || v["partial"] != true || v["asOf"] != iso(day(1)) {
		t.Fatal(code, v)
	}
	if obj(bars[0])["time"] != iso(day(10)) || obj(bars[1])["close"] != 50.0 || obj(bars[2])["close"] != 101.0 || obj(bars[3])["time"] != obj(arr(tail["bars"])[2])["time"] {
		t.Fatal("store tail did not win, snapshot history was overwritten, or long bars were dropped", bars)
	}
}

func TestOHLCVUnknownLongTickerIsNegativeCached(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response func() *http.Response
		negative bool
	}{
		{"not_found", func() *http.Response { return htmlResponse("missing", 404) }, true},
		{"rejected", func() *http.Response {
			return jsonResponse(M{"chart": M{"result": []any{M{"meta": M{"instrumentType": "EQUITY", "regularMarketPrice": 10.0}, "timestamp": []any{}, "indicators": M{"quote": []any{}}}}}})
		}, false},
		{"server_error", func() *http.Response { return htmlResponse("down", 500) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) { calls++; return tc.response(), nil })
			mux := http.NewServeMux()
			s.Register(mux)
			target := "/api/bars?symbol=ZZNONE&exchange=US&interval=1d&nBars=300"
			if code, v := signedInRequest(t, mux, target); code != 503 || n(v["retryAfterSeconds"]) != 5 || len(s.kicks) != 1 {
				t.Fatal(code, v)
			}
			s.runKick(core.WithUser(context.Background(), core.User{ID: "alice"}), <-s.kicks)
			key := physicalCacheKey(feedNegativeKey(barInput{"ZZNONE", "US", "1d", 0}))
			if calls == 0 || redis.Exists(key) != tc.negative {
				t.Fatal("negative cache", calls, redis.Exists(key))
			}
			if !tc.negative {
				return
			}
			if ttl := redis.TTL(key); ttl != feedNegativeTTL {
				t.Fatal("negative TTL", ttl)
			}
			if code, v := signedInRequest(t, mux, target); code != 503 || n(v["retryAfterSeconds"]) != 60 || len(s.kicks) != 0 || calls != 1 {
				t.Fatal("negative ticker kicked again", code, v, calls)
			}
		})
	}
}

func TestOHLCVProvenTickerBypassesNegativeCache(t *testing.T) {
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("kick admission contacted upstream")
		return nil, nil
	})
	ctx := context.Background()
	if err := s.store().SetShared(ctx, feedNegativeKey(barInput{"AAPL", "US", "1d", 0}), true, feedNegativeTTL); err != nil {
		t.Fatal(err)
	}
	kick := barKick{ID: "US:AAPL:1d", Long: true}
	if s.kickReady(ctx, kick) {
		t.Fatal("negative ticker admitted")
	}
	bars, _ := parseDailyBars(dailyChart(now.Add(-24*time.Hour).Unix()), 1000, false)
	if err := s.saveDaily(ctx, "AAPL", bars); err != nil {
		t.Fatal(err)
	}
	if !s.kickReady(ctx, kick) {
		t.Fatal("proven ticker still blocked by the negative key")
	}
}
