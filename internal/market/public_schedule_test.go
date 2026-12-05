package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestPublicSyncTwiceDailyAcrossInstancesAndColdReads(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Host == "query1.finance.yahoo.com" {
			if strings.Contains(r.URL.Path, "/spark") {
				ticker := r.URL.Query().Get("symbols")
				values := M{}
				for _, symbol := range strings.Split(ticker, ",") {
					values[symbol] = M{"timestamp": []any{1}, "close": []any{100}}
				}
				return jsonResponse(values), nil
			}
			if r.URL.Query().Get("range") != "1d" {
				return jsonResponse(yahooBars()), nil
			}
			return jsonResponse(quoteValue()), nil
		}
		return jsonResponse(M{"bars": []any{M{"time": "2026-10-17T00:00:00.000Z", "open": 100, "high": 102, "low": 99, "close": 101, "volume": 1000}}}), nil
	})
	cache := pipeCache(redis)
	otherCache := pipeCache(redis)
	defer cache.Close()
	defer otherCache.Close()
	app := &core.App{Root: t.TempDir(), Env: map[string]string{}, Cache: cache, Client: &http.Client{Transport: transport}}
	otherApp := &core.App{Root: app.Root, Env: app.Env, Cache: otherCache, Client: app.Client}
	s, other := New(app), New(otherApp)
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	s.now, other.now = func() time.Time { return now }, func() time.Time { return now }
	// The feed spacing waits on the test clock, not real time.
	s.ohlcvSleep = func(ctx context.Context, d time.Duration) error {
		now = now.Add(d)
		redis.FastForward(d)
		return ctx.Err()
	}
	other.ohlcvSleep = s.ohlcvSleep
	mux := http.NewServeMux()
	s.Register(mux)
	if _, cold := signedInRequest(t, mux, "/api/quotes?symbols=AAPL"); len(obj(cold["quotes"])) != 0 || calls.Load() != 0 {
		t.Fatal(cold, calls.Load())
	}
	s.refreshScheduledPublic(context.Background())
	first := calls.Load()
	if first < 15 {
		t.Fatal("default and active universe was not collected", first)
	}
	_, warm := request(t, mux, "/api/quotes?symbols=AAPL")
	if obj(obj(warm["quotes"])["AAPL"])["price"] != float64(105) || calls.Load() != first {
		t.Fatal(warm, calls.Load(), first)
	}
	other.refreshScheduledPublic(context.Background())
	if calls.Load() != first {
		t.Fatal("duplicate same-window collection", calls.Load(), first)
	}
	now = now.Add(12 * time.Hour)
	redis.FastForward(12 * time.Hour)
	other.refreshScheduledPublic(context.Background())
	if calls.Load() <= first {
		t.Fatal("next window was not collected", calls.Load())
	}
}

func TestDefaultPublicRegistryIncludesVIXTermStructure(t *testing.T) {
	cache := core.NewCache("")
	defer cache.Close()
	s := New(&core.App{Cache: cache})
	registered := map[string]bool{}
	for _, symbol := range s.publicEntries(context.Background(), "quote", defaultPublicSymbols) {
		registered[symbol] = true
	}
	for _, symbol := range []string{"^VIX", "^VIX9D", "^VIX3M", "^VVIX"} {
		if !registered[symbol] {
			t.Fatal("missing scheduled quote", symbol)
		}
	}
}

func signedInRequest(t *testing.T, mux http.Handler, target string) (int, M) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"})))
	var v M
	if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(w.Body.String(), e)
	}
	return w.Code, v
}

func TestOnlySignedInReadsRegisterPublicSymbols(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Error("public read contacted an upstream")
		return nil, errors.New("forbidden")
	})
	registered := func(ticker string) bool {
		for _, entry := range s.publicEntries(context.Background(), kindQuote, nil) {
			if entry == ticker {
				return true
			}
		}
		return false
	}
	if status, v := request(t, mux, "/api/quotes?symbols=ZZTEST"); status != 200 || registered("ZZTEST") {
		t.Fatal("anonymous read registered a symbol", status, v)
	}
	if status, v := signedInRequest(t, mux, "/api/quotes?symbols=ZZTEST"); status != 200 || !registered("ZZTEST") {
		t.Fatal("signed-in read did not register", status, v)
	}
}

func TestScheduledDefaultsAreNotRegistered(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Error("public read contacted an upstream")
		return nil, errors.New("forbidden")
	})
	for kind, target := range map[string]string{kindQuote: "/api/quotes?symbols=AAPL,ZZTEST", kindSpark: "/api/spark?symbols=AAPL,SHOP&range=1d"} {
		signedInRequest(t, mux, target)
		want := map[string]string{kindQuote: "ZZTEST", kindSpark: "SHOP:1d"}[kind]
		if got := s.publicEntries(context.Background(), kind, nil); !slices.Equal(got, []string{want}) {
			t.Fatal(kind, got)
		}
	}
}

func TestScheduledTickersSkipRegistrationAtAnyRange(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) { return nil, errors.New("forbidden") })
	signedInRequest(t, mux, "/api/spark?symbols=AAPL,SHOP&range=1mo")
	if got := s.publicEntries(context.Background(), kindSpark, nil); !slices.Equal(got, []string{"SHOP:1mo"}) {
		t.Fatal(got)
	}
}

func TestPublicSyncRetriesFailureAfterTenMinutes(t *testing.T) {
	redis := miniredis.RunT(t)
	cache := pipeCache(redis)
	defer cache.Close()
	s := New(&core.App{Cache: cache})
	s.now = func() time.Time { return time.Date(2026, 10, 17, 1, 0, 0, 0, time.UTC) }
	calls := 0
	p := publicProvider{"test", time.Hour, onlyID("us"), func(context.Context, string) (M, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("offline")
		}
		return M{"ok": true}, nil
	}, nil}
	slot := publicSlot(s.now())
	s.syncPublicItem(context.Background(), slot, p, "us")
	redis.FastForward(9 * time.Minute)
	s.syncPublicItem(context.Background(), slot, p, "us")
	if calls != 1 {
		t.Fatal("failure retried before ten minutes", calls)
	}
	redis.FastForward(2 * time.Minute)
	s.syncPublicItem(context.Background(), slot, p, "us")
	if calls != 2 || s.publicSnapshot(context.Background(), "test", "us")["ok"] != true {
		t.Fatal("failure was not retried within the window", calls)
	}
	s.syncPublicItem(context.Background(), slot, p, "us")
	if calls != 2 {
		t.Fatal("success did not hold the window", calls)
	}
}

func TestMonthlySectorSparksStayScheduledAfterRegistryExpires(t *testing.T) {
	s, _ := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("scheduled IDs must not fetch upstream")
		return nil, nil
	})
	ids := s.sparkIDs(context.Background())
	for _, sector := range sectors {
		if !slices.Contains(ids, sector.ticker+":1mo") {
			t.Fatalf("missing %s:1mo from persistent schedule: %v", sector.ticker, ids)
		}
	}
}

func TestIntradaySparkCadenceBoundaries(t *testing.T) {
	for _, tc := range []struct {
		at   string
		want time.Duration
	}{
		{"2026-10-23T07:59:59Z", 15 * time.Minute},
		{"2026-10-23T08:00:00Z", 150 * time.Second},
		{"2026-10-23T23:59:59Z", 150 * time.Second},
		{"2026-10-24T00:00:00Z", 15 * time.Minute},
		{"2026-10-24T14:00:00Z", 15 * time.Minute},
		{"2026-10-25T14:00:00Z", 15 * time.Minute},
		{"2026-11-02T08:59:59Z", 15 * time.Minute},
		{"2026-11-02T09:00:00Z", 150 * time.Second},
		// Holidays use the weekday clock, without an exchange calendar.
		{"2026-12-25T15:00:00Z", 150 * time.Second},
	} {
		at, err := time.Parse(time.RFC3339, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := intradaySparkCadence(at); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.at, got, tc.want)
		}
	}
}

func TestIntradaySparkDefaultsAndRegistration(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("cache read contacted upstream")
		return nil, nil
	})
	ctx := context.Background()
	coreIDs := []string{"NVDA:1d", "SPY:1d", "QQQ:1d", "DIA:1d", "IWM:1d", "VTI:1d", "RSP:1d", "MES=F:1d", "MNQ=F:1d", "MGC=F:1d", "MCL=F:1d",
		"XLK:1d", "XLF:1d", "XLV:1d", "XLY:1d", "XLP:1d", "XLE:1d", "XLI:1d", "XLB:1d", "XLU:1d", "XLRE:1d", "XLC:1d"}
	want := slices.Clone(coreIDs)
	for _, ticker := range leaderTickers() {
		if ticker != "NVDA" {
			want = append(want, ticker+":1d")
		}
	}
	if got := s.intradaySparkIDs(ctx); !slices.Equal(got, want) {
		t.Fatal("default home universe", got)
	}
	request(t, mux, "/api/spark?symbols=SHOP&range=1d")
	if got := s.intradaySparkIDs(ctx); !slices.Equal(got, want) {
		t.Fatal("anonymous read changed defaults", got)
	}
	signedInRequest(t, mux, "/api/spark?symbols=SHOP,QQQ,XLK,AAPL&range=1d")
	signedInRequest(t, mux, "/api/spark?symbols=SHOP&range=1mo")
	// Registered ids sit between the core set and the leaders, which are shed first on a 429.
	got := s.intradaySparkIDs(ctx)
	if !slices.Equal(got, append(append(slices.Clone(coreIDs), "SHOP:1d"), want[len(coreIDs):]...)) {
		t.Fatal("registered intraday symbols or dedupe", got)
	}
	if slices.Index(got, "SHOP:1d") >= slices.Index(got, "AAPL:1d") {
		t.Fatal("favorite after leader", got)
	}
}

func TestIntradaySparkRefreshesWithoutRefreshingDailySources(t *testing.T) {
	redis := miniredis.RunT(t)
	s, all := scheduledFixture(t, redis)
	// News keeps its own 2-minute window (TestNewsCadenceThrottlesFinnhubCalls); this test is about sparks.
	requests := func() []string {
		return slices.DeleteFunc(all(), func(url string) bool { return strings.Contains(url, "/api/v1/news?") })
	}
	now := time.Date(2026, 10, 23, 14, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ctx := context.Background()
	s.refreshScheduledPublic(ctx)
	first := len(requests())
	now = now.Add(149 * time.Second)
	s.refreshScheduledPublic(ctx)
	if len(requests()) != first {
		t.Fatal("refreshed before the 150-second boundary")
	}
	now = now.Add(time.Second)
	s.refreshScheduledPublic(ctx)
	got := requests()[first:]
	if len(got) != 6 {
		t.Fatalf("next short slot contacted %d sources: %v", len(got), got)
	}
	for _, url := range got {
		if !strings.HasSuffix(url, "range=1d&interval=5m") {
			t.Fatal("daily source refreshed in short slot", url)
		}
	}
	for _, id := range s.intradaySparkIDs(ctx) {
		if saved := s.publicSnapshot(ctx, kindSpark, id); int64(n(saved["slot"])) != publicSlot(now, 150*time.Second) {
			t.Fatal("intraday slot", saved)
		}
	}
	if saved := s.publicSnapshot(ctx, kindSpark, "NVDA:1mo"); int64(n(saved["slot"])) != publicSlot(now) {
		t.Fatal("monthly slot", saved)
	}
	if saved := s.publicSnapshot(ctx, kindQuote, "NVDA"); int64(n(saved["slot"])) != publicSlot(now) {
		t.Fatal("quote slot", saved)
	}
}

func TestIntradaySparkYahooShapeAndRegistration(t *testing.T) {
	for _, withPrevious := range []bool{false, true} {
		t.Run(fmt.Sprintf("previous=%t", withPrevious), func(t *testing.T) {
			now := time.Date(2026, 10, 29, 18, 10, 20, 0, time.UTC)
			s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
				q := r.URL.Query()
				if q.Get("range") != "1d" || q.Get("interval") != "5m" || q.Has("includePrePost") {
					t.Fatal("intraday query", r.URL)
				}
				series := M{"timestamp": []any{now.Add(-15 * time.Minute).Unix(), now.Add(-10 * time.Minute).Unix(), now.Add(-5 * time.Minute).Unix()}, "close": []any{100, nil, 103}, "previousClose": nil}
				meta := M{}
				if withPrevious {
					meta["chartPreviousClose"] = 99
				}
				if withPrevious {
					series["chartPreviousClose"] = 99
				}
				series["meta"] = meta
				return jsonResponse(M{"SHOP": series}), nil
			})
			s.now = func() time.Time { return now }
			target := "/api/spark?symbols=SHOP&range=1d"
			_, cold := request(t, mux, target)
			if len(s.publicEntries(context.Background(), kindSpark, nil)) != 0 || len(arr(obj(cold["_snapshot"])["pending"])) != 1 {
				t.Fatal("anonymous registration or pending changed", cold)
			}
			signedInRequest(t, mux, target)
			entries := s.publicEntries(context.Background(), kindSpark, nil)
			if len(entries) != 1 || entries[0] != "SHOP:1d" {
				t.Fatal("intraday registration", entries)
			}
			slot := publicSlot(s.now(), intradaySparkCadence(s.now()))
			s.syncPublicItem(context.Background(), slot, providerFor(t, s, kindSpark), "SHOP:1d")
			_, warm := request(t, mux, target)
			series := obj(warm["SHOP"])
			if series["interval"] != "5m" || len(arr(series["timestamp"])) != 3 || len(arr(series["close"])) != 3 || arr(series["close"])[1] != nil {
				t.Fatal("series shape changed", warm)
			}
			if _, present := series["meta"]; present {
				t.Fatal("meta leaked into series", warm)
			}
			previous, present := series["previousClose"]
			if present != withPrevious || withPrevious && n(previous) != 99 {
				t.Fatal("previous close", warm)
			}
			if obj(warm["_snapshot"])["stale"] != false {
				t.Fatal("short slot marked stale", warm)
			}
		})
	}
}

// The minute tick lands a 150 s slot up to a minute late; the previous slot's snapshot is still current until then.
func TestIntradaySparkStaleOnlyAfterMissedSlot(t *testing.T) {
	start := time.Date(2026, 10, 29, 18, 10, 20, 0, time.UTC) // 14:10 ET, regular session
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(M{"SPY": M{"timestamp": []any{start.Add(-10 * time.Minute).Unix(), start.Add(-5 * time.Minute).Unix()}, "close": []any{100, 101}, "previousClose": 99}}), nil
	})
	s.now = func() time.Time { return start }
	cadence := intradaySparkCadence(start)
	s.syncPublicItem(context.Background(), publicSlot(start, cadence), providerFor(t, s, kindSpark), "SPY:1d")
	for _, tc := range []struct {
		after time.Duration
		stale bool
	}{{0, false}, {cadence + 15*time.Second, false}, {2*cadence + 15*time.Second, true}} {
		s.now = func() time.Time { return start.Add(tc.after) }
		_, body := request(t, mux, "/api/spark?symbols=SPY&range=1d")
		if obj(body["_snapshot"])["stale"] != tc.stale {
			t.Fatal("stale after", tc.after, body["_snapshot"])
		}
	}
}

func TestIntradaySparkEmptyFuturesBatch(t *testing.T) {
	calls := 0
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls++
		q := r.URL.Query()
		if q.Get("symbols") != "MCL=F,MES=F,MGC=F,MNQ=F" || q.Get("range") != "1d" || q.Get("interval") != "5m" {
			t.Fatal("futures batch query", r.URL)
		}
		values := M{}
		for _, symbol := range strings.Split(q.Get("symbols"), ",") {
			values[symbol] = M{"timestamp": []any{}, "close": []any{}, "previousClose": 99}
		}
		return jsonResponse(values), nil
	})
	s.now = func() time.Time { return time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	ids := []string{"MES=F:1d", "MNQ=F:1d", "MGC=F:1d", "MCL=F:1d"}
	target := "/api/spark?symbols=MES%3DF,MNQ%3DF,MGC%3DF,MCL%3DF&range=1d"
	_, cold := request(t, mux, target)
	if len(arr(obj(cold["_snapshot"])["pending"])) != 4 || calls != 0 {
		t.Fatal("cold futures snapshot", cold, calls)
	}
	p := providerFor(t, s, kindSpark).(batchProvider)
	slot := publicSlot(s.now(), p.Cadence(s.now()))
	s.syncPublicBatches(ctx, slot, p, ids)
	status, warm := request(t, mux, target)
	if status != http.StatusOK || len(arr(obj(warm["_snapshot"])["pending"])) != 0 || obj(warm["_snapshot"])["stale"] != false {
		t.Fatal("empty futures stayed pending or stale", status, warm)
	}
	for _, id := range ids {
		ticker, _, _ := strings.Cut(id, ":")
		series := obj(warm[ticker])
		if timestamps, closes := arr(series["timestamp"]), arr(series["close"]); timestamps == nil || closes == nil || len(timestamps) != 0 || len(closes) != 0 {
			t.Fatal("empty arrays were not saved", ticker, warm)
		}
		if series["interval"] != "5m" || n(series["previousClose"]) != 99 {
			t.Fatal("empty series metadata", ticker, warm)
		}
		if saved := s.publicSnapshot(ctx, kindSpark, id); int64(n(saved["slot"])) != slot || saved["fetchedAt"] == nil {
			t.Fatal("empty series snapshot envelope", id, saved)
		}
	}
	s.syncPublicBatches(ctx, slot, p, ids)
	if calls != 1 {
		t.Fatal("saved empty batch was fetched again", calls)
	}
}

func TestIntradaySparkRegistrationCap(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) { t.Fatal("cache read contacted upstream"); return nil, nil })
	for i := 0; i < 55; i++ {
		signedInRequest(t, mux, fmt.Sprintf("/api/spark?symbols=A%d&range=1d", i))
	}
	entries := s.publicEntries(context.Background(), kindSpark, nil)
	if len(entries) != 50 || entries[0] != "A5:1d" || entries[49] != "A54:1d" {
		t.Fatal("spark registry cap", entries)
	}
}

func TestIntradaySparkBatchesAtMostTwentySymbols(t *testing.T) {
	redis := miniredis.RunT(t)
	s, requests := scheduledFixture(t, redis)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	for i := 0; i < 50; i++ {
		s.registerPublic(ctx, kindSpark, []string{fmt.Sprintf("A%d:1d", i)}, 50)
	}
	p := providerFor(t, s, kindSpark).(batchProvider)
	slot := publicSlot(s.now(), p.Cadence(s.now()))
	s.syncPublicBatches(ctx, slot, p, p.IDs(ctx))
	got, ids := requests(), p.IDs(ctx)
	if want := (len(ids) + 19) / 20; len(got) != want {
		t.Fatalf("%d symbols made %d requests, want %d", len(ids), len(got), want)
	}
	for _, request := range got {
		u, err := url.Parse(strings.TrimPrefix(request, "GET "))
		if err != nil {
			t.Fatal(err)
		}
		if count := len(strings.Split(u.Query().Get("symbols"), ",")); count > 20 {
			t.Fatal("batch limit", count)
		}
	}
	for _, id := range p.IDs(ctx) {
		ticker, _, _ := strings.Cut(id, ":")
		saved := s.publicSnapshot(ctx, kindSpark, id)
		if len(saved) != 3 || obj(saved[ticker]) == nil || int64(n(saved["slot"])) != slot {
			t.Fatal("batch snapshot not isolated by ticker", id, saved)
		}
		var attempted M
		if ok, _ := s.store().Get(ctx, publicKey(kindSpark, id)+":attempt", &attempted); !ok || int64(n(attempted["slot"])) != slot {
			t.Fatal("missing attempt", id, attempted)
		}
	}
	// Another instance and another tick cannot replay completed batches in the same slot.
	other, otherRequests := scheduledFixture(t, redis)
	q := providerFor(t, other, kindSpark).(batchProvider)
	other.syncPublicBatches(ctx, slot, q, q.IDs(ctx))
	if len(otherRequests()) != 0 {
		t.Fatal("batch repeated across instances")
	}
}

func TestIntradaySparkStopsRemainingBatchesOnRateLimitOrCircuit(t *testing.T) {
	for _, circuit := range []bool{false, true} {
		for _, failAt := range []int{1, 2} {
			t.Run(fmt.Sprintf("circuit=%t/batch=%d", circuit, failAt), func(t *testing.T) {
				redis := miniredis.RunT(t)
				cache := pipeCache(redis)
				defer cache.Close()
				calls := 0
				blocked := true
				client := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
					calls++
					if blocked && calls == failAt {
						if circuit {
							return nil, core.ErrCircuitOpen
						}
						return htmlResponse("limited", http.StatusTooManyRequests), nil
					}
					values := M{}
					for _, symbol := range strings.Split(r.URL.Query().Get("symbols"), ",") {
						values[symbol] = M{"timestamp": []any{1}, "close": []any{100}}
					}
					return jsonResponse(values), nil
				})}
				s := New(&core.App{Cache: cache, Client: client})
				ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
				for i := 0; i < 50; i++ {
					s.registerPublic(ctx, kindSpark, []string{fmt.Sprintf("A%d:1d", i)}, 50)
				}
				p := providerFor(t, s, kindSpark).(batchProvider)
				ids := p.IDs(ctx)
				now := time.Date(2026, 10, 23, 14, 0, 0, 0, time.UTC)
				slot := publicSlot(now, p.Cadence(now))
				s.syncPublicBatches(ctx, slot, p, ids)
				if calls != failAt {
					t.Fatal("continued after rate limit", calls)
				}
				for _, id := range ids[failAt*20:] {
					var attempted M
					if ok, _ := s.store().Get(ctx, publicKey(kindSpark, id)+":attempt", &attempted); ok {
						t.Fatal("skipped batch attempt changed", id, attempted)
					}
				}
				// The stop is shared and also covers the minute tick within the same slot.
				other := New(&core.App{Cache: cache, Client: client})
				q := providerFor(t, other, kindSpark).(batchProvider)
				other.syncPublicBatches(ctx, slot, q, ids)
				if calls != failAt {
					t.Fatal("rate-limited slot replayed", calls)
				}
				blocked = false
				now = now.Add(150 * time.Second)
				other.syncPublicBatches(ctx, publicSlot(now, q.Cadence(now)), q, ids)
				if batches := (len(ids) + 19) / 20; calls != failAt+batches {
					t.Fatal("next slot did not retry all batches", calls, batches)
				}
			})
		}
	}
}

func TestIntradaySparkMissingTimezoneUsesSlowCadence(t *testing.T) {
	previous := marketLocation
	marketLocation = nil
	defer func() { marketLocation = previous }()
	if got := intradaySparkCadence(time.Now()); got != 15*time.Minute {
		t.Fatal("missing zone cadence", got)
	}
}

func TestIntradaySparkOffHoursStopLastsWholeSlot(t *testing.T) {
	redis := miniredis.RunT(t)
	cache := pipeCache(redis)
	defer cache.Close()
	calls := 0
	limited := true
	s := New(&core.App{Cache: cache, Client: &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if limited {
			return htmlResponse("limited", http.StatusTooManyRequests), nil
		}
		values := M{}
		for _, symbol := range strings.Split(r.URL.Query().Get("symbols"), ",") {
			values[symbol] = M{"timestamp": []any{1}, "close": []any{100}}
		}
		return jsonResponse(values), nil
	})}})
	p := providerFor(t, s, kindSpark).(batchProvider)
	ids := []string{}
	for i := 0; i < 21; i++ {
		ids = append(ids, fmt.Sprintf("A%d:1d", i))
	}
	ctx := context.Background()
	now := time.Date(2026, 10, 24, 14, 0, 0, 0, time.UTC)
	slot := publicSlot(now, p.Cadence(now))
	s.syncPublicBatches(ctx, slot, p, ids)
	redis.FastForward(11 * time.Minute)
	s.syncPublicBatches(ctx, publicSlot(now.Add(11*time.Minute), p.Cadence(now)), p, ids)
	if calls != 1 {
		t.Fatal("off-hours slot resumed after ten minutes", calls)
	}
	limited = false
	s.syncPublicBatches(ctx, publicSlot(now.Add(15*time.Minute), p.Cadence(now)), p, ids)
	if calls != 3 {
		t.Fatal("next off-hours slot did not retry two batches", calls)
	}
}

func TestMonthlySparkDefaultsConcurrentReaders(t *testing.T) {
	s, _ := testService(t, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected upstream"); return nil, nil })
	ctx := context.Background()
	if err := s.store().SetShared(ctx, publicKey("registry", kindSpark), []string{"AAPL:1mo"}, publicRegistryTTL); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	for range 4 {
		go func() {
			for range 50 {
				s.sparkIDs(ctx)
			}
			done <- struct{}{}
		}()
	}
	for range 4 {
		<-done
	}
}

// Favourites no default schedule covers, neither quotes nor sparks.
var unscheduledFavourites = []string{"PDD", "JD", "BIDU", "NTES", "XPEV", "LI", "FUTU", "TIGR", "ZM", "DOCU",
	"TWLO", "U", "LYFT", "PYPL", "SQ", "ROKU", "ETSY", "EBAY", "ABNB", "TTD",
	"DKNG", "PENN", "MGM", "WYNN", "LVS"}

// The semiconductor group in web/src/lib/sectors.ts order, which the Watchlist drawer pads its first 30 symbols with.
var watchlistPadding = []string{"SMCI", "NVDA", "DELL", "TSM", "CAMT", "NXPI", "AVGO", "TXN", "ASML", "MU", "AMAT", "LRCX", "MRVL", "QCOM", "KLAC", "MPWR", "AMD", "INTC", "WDC", "SNDK", "ARM", "GFS", "ADI", "MCHP"}

func registryFixture(t *testing.T) (*Service, http.Handler, *time.Time) {
	t.Helper()
	redis := miniredis.RunT(t) // real SETNX over TCP, as in production
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		t.Error("a cache read contacted upstream", r.URL)
		return jsonResponse(M{}), nil
	})
	cache := pipeCache(redis)
	t.Cleanup(func() { cache.Close() })
	s := New(&core.App{Root: t.TempDir(), Env: map[string]string{}, Cache: cache, Client: &http.Client{Transport: transport}})
	now := time.Date(2026, 11, 25, 8, 25, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux, &now
}

// One IntradayStore refresh: every due batch in parallel, like its Promise.all.
func parallelPageLoad(t *testing.T, mux http.Handler, spark1d, spark1mo, quotes []string) {
	t.Helper()
	var wg sync.WaitGroup
	fire := func(target string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodGet, target, nil)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"})))
			if w.Code != http.StatusOK {
				t.Error(target, w.Code, w.Body.String())
			}
		}()
	}
	for batch := range slices.Chunk(spark1d, 20) {
		fire("/api/spark?range=1d&symbols=" + url.QueryEscape(strings.Join(batch, ",")))
	}
	for batch := range slices.Chunk(spark1mo, 20) {
		fire("/api/spark?range=1mo&symbols=" + url.QueryEscape(strings.Join(batch, ",")))
	}
	for batch := range slices.Chunk(quotes, 50) {
		fire("/api/quotes?symbols=" + url.QueryEscape(strings.Join(batch, ",")))
	}
	wg.Wait()
}

func missingFrom(s *Service, kind string, ids []string) []string {
	have := s.publicEntries(context.Background(), kind, nil)
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(have, id) })
}

func withRange(tickers []string, rangeName string) []string {
	ids := []string{}
	for _, ticker := range tickers {
		ids = append(ids, ticker+":"+rangeName)
	}
	return ids
}

func TestParallelPageLoadRegistersEveryID(t *testing.T) {
	favourites := unscheduledFavourites[:20]
	dropped := map[string]int{}
	for range 20 {
		s, mux, _ := registryFixture(t)
		parallelPageLoad(t, mux, favourites, favourites, favourites)
		dropped["1d"] += len(missingFrom(s, kindSpark, withRange(favourites, "1d")))
		dropped["1mo"] += len(missingFrom(s, kindSpark, withRange(favourites, "1mo")))
		dropped["quote"] += len(missingFrom(s, kindQuote, favourites))
	}
	if dropped["1d"]+dropped["1mo"]+dropped["quote"] > 0 {
		t.Fatalf("20 parallel page loads of 20 favourites dropped registrations (of 400 each): %v", dropped)
	}
}

// storeDaily saves a 45-session daily series ending at end, closing at 200 on the last bar.
func storeDaily(t *testing.T, s *Service, end time.Time, tickers ...string) {
	t.Helper()
	daily := ohlcvSeries{AsOf: iso(end), UpdatedAt: iso(end)}
	for day := 44; day >= 0; day-- {
		daily.T = append(daily.T, end.AddDate(0, 0, -day).Unix())
		daily.O, daily.H, daily.L, daily.V = append(daily.O, 100), append(daily.H, 100), append(daily.L, 100), append(daily.V, 1)
		daily.C = append(daily.C, float64(200-day))
	}
	for _, ticker := range tickers {
		if err := s.store().SetShared(context.Background(), dailyKey(ticker), daily, ohlcvTTL); err != nil {
			t.Fatal(err)
		}
	}
}

// The drawer's store sends 1d, 1mo and quotes for its first 30 symbols: favourites, the four futures, then padding.
func TestWatchlistDrawerKeepsEveryFavouriteRegistered(t *testing.T) {
	for _, count := range []int{2, 10, 20, 24} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, mux, _ := registryFixture(t)
			storeDaily(t, s, time.Date(2026, 11, 24, 21, 0, 0, 0, time.UTC), watchlistPadding...)
			favourites := unscheduledFavourites[:count] // no daily bars: each costs 1d and 1mo
			drawer := slices.Concat(favourites, []string{"MES=F", "MNQ=F", "MGC=F", "MCL=F"}, watchlistPadding)[:30]
			parallelPageLoad(t, mux, drawer, drawer, drawer)
			if missing := slices.Concat(missingFrom(s, kindSpark, withRange(favourites, "1d")), missingFrom(s, kindSpark, withRange(favourites, "1mo"))); len(missing) > 0 {
				t.Fatal("favourite spark ids missing", missing)
			}
			entries := s.publicEntries(context.Background(), kindSpark, nil)
			if len(entries) > 50 {
				t.Fatal("spark registry over its cap", len(entries))
			}
			for _, id := range entries {
				ticker, rangeName, _ := strings.Cut(id, ":")
				if rangeName == "1mo" && !slices.Contains(favourites, ticker) {
					t.Fatal("a symbol with daily bars or the 1d lane spent a 1mo id", id)
				}
			}
		})
	}
}

func TestStaleDailySeriesDoesNotStandInForTheMonth(t *testing.T) {
	s, mux, _ := registryFixture(t)
	storeDaily(t, s, time.Date(2026, 10, 30, 21, 0, 0, 0, time.UTC), "PDD") // stopped updating weeks ago
	_, got := signedInRequest(t, mux, "/api/spark?range=1mo&symbols=PDD")
	if obj(got["PDD"]) != nil || !slices.Equal(arr(obj(got["_snapshot"])["pending"]), []any{"PDD"}) {
		t.Fatal("an old month was served as current", got)
	}
	if entries := s.publicEntries(context.Background(), kindSpark, nil); !slices.Equal(entries, []string{"PDD:1mo"}) {
		t.Fatal("a stale daily series kept the 1mo id unregistered", entries)
	}
}

func TestRegistryEvictionFollowsUse(t *testing.T) {
	s, _, now := registryFixture(t)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	register := func(ids ...string) { s.registerPublic(ctx, kindSpark, ids, 50) }
	register("USED:1d")
	register("OLD:1d")
	for i := range 48 {
		register(fmt.Sprintf("F%d:1d", i))
	}
	*now = now.Add(30 * time.Minute)
	register("USED:1d") // inside the memo hour: no write
	if entries := s.publicEntries(ctx, kindSpark, nil); entries[0] != "USED:1d" {
		t.Fatal("a present id was rewritten inside the memo hour", entries[:2])
	}
	*now = now.Add(31 * time.Minute)
	register("USED:1d") // the memo expired: the id moves to the tail
	register("NEW:1d")  // the cap trims one id
	entries := s.publicEntries(ctx, kindSpark, nil)
	if len(entries) != 50 || !slices.Contains(entries, "USED:1d") || slices.Contains(entries, "OLD:1d") {
		t.Fatal("an id in use was evicted before an untouched older one", entries[:3], len(entries))
	}
}

func TestRegistryReadFailureKeepsTheRegistry(t *testing.T) {
	s, _, _ := registryFixture(t)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	key := publicKey("registry", kindSpark)
	if err := s.store().SetShared(ctx, key, M{"unreadable": true}, publicRegistryTTL); err != nil {
		t.Fatal(err)
	}
	s.registerPublic(ctx, kindSpark, []string{"PDD:1d"}, 50)
	var saved M
	if _, err := s.store().Get(ctx, key, &saved); err != nil || saved["unreadable"] != true {
		t.Fatal("a failed registry read rewrote the registry", saved, err)
	}
}

func TestCancelledRegistrationLogsAtDebug(t *testing.T) {
	s, _, _ := registryFixture(t)
	var logs strings.Builder
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(core.WithUser(context.Background(), core.User{ID: "alice"}))
	cancel()
	s.registerPublic(ctx, kindSpark, []string{"PDD:1d"}, 50)
	if out := logs.String(); !strings.Contains(out, "level=DEBUG") || !strings.Contains(out, "reason=cancelled") || strings.Contains(out, "level=WARN") {
		t.Fatal("a client abort logged like a cache outage", out)
	}
}

func TestMonthSparkServedFromStoredDailyBars(t *testing.T) {
	s, mux, _ := registryFixture(t)
	ctx := context.Background()
	storeDaily(t, s, time.Date(2026, 11, 24, 21, 0, 0, 0, time.UTC), "AAPL", "PDD")
	_, got := signedInRequest(t, mux, "/api/spark?range=1mo&symbols=AAPL,PDD,JD")
	if pending := arr(obj(got["_snapshot"])["pending"]); len(pending) != 1 || pending[0] != "JD" {
		t.Fatal("only the symbol without daily bars stays pending", got["_snapshot"])
	}
	for _, ticker := range []string{"AAPL", "PDD"} {
		series := obj(got[ticker])
		closes, timestamps := arr(series["close"]), arr(series["timestamp"])
		if len(closes) < 20 || len(closes) > 32 || len(closes) != len(timestamps) || closes[len(closes)-1] != float64(200) || series["stale"] != false {
			t.Fatal("month spark from daily closes", ticker, series)
		}
	}
	if entries := s.publicEntries(ctx, kindSpark, nil); !slices.Equal(entries, []string{"JD:1mo"}) {
		t.Fatal("a symbol with daily bars spent a registry id", entries)
	}
}
