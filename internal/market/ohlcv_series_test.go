package market

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func seriesBar(at time.Time, close float64) M {
	return M{"time": iso(at), "open": 100.0, "high": 110.0, "low": 90.0, "close": close, "volume": 200.0}
}

func TestSeriesMergeValidationRetentionAndGaps(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	bars := []any{}
	for i := 0; i < 605; i++ {
		bars = append(bars, seriesBar(now.Add(time.Duration(i)*5*time.Minute), 101))
	}
	old := mergeSeries(ohlcvSeries{}, M{"bars": bars, "source": "TradingView"}, 600, now, false)
	if len(old.T) != 600 || old.T[0] != now.Add(25*time.Minute).Unix() {
		t.Fatal(old.T)
	}
	at := now.Add(604 * 5 * time.Minute)
	invalid := []any{}
	for _, pair := range []struct {
		key   string
		value any
	}{{"high", 80.0}, {"low", 105.0}, {"volume", -1.0}, {"open", math.NaN()}, {"close", math.Inf(1)}, {"volume", nil}, {"time", "invalid"}} {
		bar := seriesBar(at.Add(5*time.Minute), 102)
		bar[pair.key] = pair.value
		invalid = append(invalid, bar)
	}
	incoming := append(invalid, seriesBar(at, 109), seriesBar(at.Add(15*time.Minute), 103))
	merged := mergeSeries(old, M{"bars": incoming, "source": "TradingView"}, 600, now, false)
	if len(merged.T) != 600 || merged.C[598] != 109 || merged.T[599]-merged.T[598] != 900 || merged.Source != "TradingView" || merged.AsOf != iso(at.Add(15*time.Minute)) {
		t.Fatal(merged)
	}
}

func TestGlobexCadenceEdges(t *testing.T) {
	for _, tc := range []struct {
		at   string
		open bool
	}{
		{"2026-10-23T16:59:59-04:00", true}, {"2026-10-23T17:00:00-04:00", false},
		{"2026-10-24T18:00:00-04:00", false}, {"2026-10-25T17:59:59-04:00", false},
		{"2026-10-25T18:00:00-04:00", true}, {"2026-10-26T16:59:59-04:00", true},
		{"2026-10-26T17:00:00-04:00", false}, {"2026-10-26T18:00:00-04:00", true},
		{"2026-11-01T18:00:00-05:00", true},
	} {
		at := parseISO(tc.at)
		if globexOpen(at) != tc.open {
			t.Fatal(tc)
		}
		for _, tf := range storedTimeframes {
			want := 12 * time.Hour
			if tc.open {
				want = min(time.Hour, timeframeDuration(tf))
			}
			if seriesCadence(tf, at) != want {
				t.Fatal(tc, tf, seriesCadence(tf, at))
			}
		}
	}
	location := marketLocation
	marketLocation = nil
	defer func() { marketLocation = location }()
	if globexOpen(time.Now()) {
		t.Fatal("missing timezone")
	}
}

func TestSeriesWarmupBudgetRestartAndRefresh(t *testing.T) {
	for _, spacing := range []string{"1s", "7s", "invalid", "0s"} {
		t.Run(spacing, func(t *testing.T) {
			calls, counts := []time.Time{}, []int{}
			var s *Service
			s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/history" {
					t.Fatal(r.URL)
				}
				// The tile series fill the budget left after the futures; this test follows the futures only.
				if q := r.URL.Query(); tileSeries(q.Get("exchange") + ":" + q.Get("symbol") + ":" + q.Get("interval")) {
					return jsonResponse(M{"bars": []any{seriesBar(s.now().Truncate(5*time.Minute), 102)}}), nil
				}
				calls = append(calls, s.now())
				count, _ := strconv.Atoi(r.URL.Query().Get("n_bars"))
				counts = append(counts, count)
				return jsonResponse(M{"bars": []any{seriesBar(s.now().Truncate(5*time.Minute), 102)}}), nil
			})
			// 12:20 keeps the multi-pass warm-up clear of the hourly and daily minute offsets (:17, :29).
			*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
			s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
			s.app.Env["OHLCV_FEED_INTERVAL"] = spacing
			started := *now
			s.syncSeriesOHLCV(context.Background())
			want, interval := 16, time.Second
			if spacing == "7s" {
				// A call starts only while feedCallBudget remains in the pass.
				want, interval = int((seriesBudget-feedCallBudget)/(7*time.Second))+1, 7*time.Second
			}
			if len(calls) != want || now.Sub(started) >= seriesBudget {
				t.Fatal("budget", len(calls), now.Sub(started))
			}
			for i, count := range counts {
				if count != 600 || (i > 0 && calls[i].Sub(calls[i-1]) != interval) {
					t.Fatal(counts, calls)
				}
			}
			otherCache := core.NewCache("redis://" + redis.Addr())
			defer otherCache.Close()
			other := New(&core.App{Cache: otherCache, Env: s.app.Env, Client: s.app.Client})
			other.now, other.ohlcvSleep = s.now, s.ohlcvSleep
			warm := func() int {
				n := 0
				for id, entry := range other.seriesIndex(context.Background()) {
					if entry.N > 0 && !tileSeries(id) {
						n++
					}
				}
				return n
			}
			for warm() < 16 {
				*now = now.Add(time.Minute)
				other.syncSeriesOHLCV(context.Background())
			}
			if len(calls) != 16 {
				t.Fatal("restart refetched", len(calls))
			}
			before := len(calls)
			other.syncSeriesOHLCV(context.Background(), "CME_MINI:MES1!:5m")
			if len(calls) != before {
				t.Fatal("current slot refetched")
			}
			*now = now.Add(5 * time.Minute)
			other.syncSeriesOHLCV(context.Background(), "CME_MINI:MES1!:5m")
			if counts[len(counts)-1] >= 600 || counts[len(counts)-1] < 4 {
				t.Fatal("incremental count", counts)
			}
			if redis.Exists(physicalCacheKey("lock:" + seriesLock)) {
				t.Fatal("lock leaked")
			}
		})
	}
}

func TestSeriesRefreshCountFormingAndEviction(t *testing.T) {
	var requests []int
	var s *Service
	s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		count, _ := strconv.Atoi(r.URL.Query().Get("n_bars"))
		requests = append(requests, count)
		return jsonResponse(M{"bars": []any{seriesBar(s.now().Add(-5*time.Minute), 109), seriesBar(s.now(), 103)}}), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	id := "CME_MINI:MES1!:5m"
	old := mergeSeries(ohlcvSeries{}, M{"bars": []any{seriesBar(now.Add(-5*time.Minute), 101)}, "source": "TradingView"}, 600, *now, false)
	sharedDaily(t, s, id, old)
	sharedDaily(t, s, "index", ohlcvIndex{id: seriesEntry{FullAt: iso(*now)}})
	s.syncSeriesOHLCV(context.Background(), id)
	if !slices.Equal(requests, []int{4}) {
		t.Fatal(requests)
	}
	saved, ok := s.storedSeries(context.Background(), ohlcvPrefix+id)
	if !ok || len(saved.T) != 2 || saved.C[0] != 109 || saved.AsOf != iso(*now) {
		t.Fatal(saved)
	}
	redis.Del(physicalCacheKey(ohlcvPrefix + id))
	s.syncSeriesOHLCV(context.Background(), id)
	if !slices.Equal(requests, []int{4, 600}) {
		t.Fatal("eviction not repaired", requests)
	}
}

func TestSeriesFailuresPauseBackoffAndLease(t *testing.T) {
	calls := 0
	s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { calls++; return htmlResponse("bad", 500), nil })
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	ctx := context.Background()
	s.app.Env["TV_SERVICE_URL"] = ":invalid"
	s.syncSeriesOHLCV(ctx)
	if calls != 0 {
		t.Fatal("invalid URL fetched")
	}
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	token, _, _ := s.store().Acquire(ctx, seriesLock, time.Minute)
	s.syncSeriesOHLCV(ctx)
	if calls != 0 {
		t.Fatal("locked fetch")
	}
	_ = s.store().Release(ctx, seriesLock, token)
	s.syncSeriesOHLCV(ctx)
	if calls != 3 || redis.TTL(physicalCacheKey(feedPausedKey)) != 5*time.Minute {
		t.Fatal(calls, redis.Keys())
	}
	s.syncSeriesOHLCV(ctx)
	if calls != 3 {
		t.Fatal("paused fetch")
	}
	id := "CME_MINI:MES1!:5m"
	entry := s.seriesIndex(ctx)[id]
	if entry.Fails != 1 || parseISO(entry.RetryAt).Sub(*now) > 5*time.Minute {
		t.Fatal(entry)
	}
	ready, _ := s.seriesDue(ctx, id, entry)
	if ready {
		t.Fatal("backoff ignored")
	}
	redis.Del(physicalCacheKey(feedPausedKey))
	redis.Del(physicalCacheKey(ohlcvPrefix + "feed:failures"))
	entry, err := s.refreshSeries(ctx, id, entry)
	if err == nil || entry.Fails != 2 || parseISO(entry.RetryAt).Sub(*now) != 10*time.Minute {
		t.Fatal(entry, err)
	}
	entry.Fails = 20
	entry, _ = s.refreshSeries(ctx, id, entry)
	if parseISO(entry.RetryAt).Sub(*now) != time.Hour {
		t.Fatal(entry)
	}
	redis.Del(physicalCacheKey(feedPausedKey))
	redis.FastForward(time.Hour)
	*now = now.Add(time.Hour)
	s.app.Client.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
		return jsonResponse(M{"bars": []any{M{"time": iso(*now), "volume": -1}}}), nil
	})
	entry, err = s.refreshSeries(ctx, id, entry)
	if err == nil || entry.Fails != 22 {
		t.Fatal("invalid batch accepted", entry, err)
	}
}

func TestSeriesReadStoreFirstAndDataSources(t *testing.T) {
	s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("read fetched upstream")
		return nil, errors.New("unexpected")
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	id := "CME_MINI:MES1!:5m"
	series := mergeSeries(ohlcvSeries{}, M{"bars": []any{seriesBar(*now, 102)}, "source": "TradingView"}, 600, *now, false)
	sharedDaily(t, s, id, series)
	mux := http.NewServeMux()
	s.Register(mux)
	get := func(count int) (int, M) {
		r := httptest.NewRequest("GET", "/api/bars?exchange=CME_MINI&symbol=MES1!&interval=in_5_minute&nBars="+strconv.Itoa(count), nil)
		r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var body M
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return w.Code, body
	}
	for _, stale := range []bool{false, true} {
		code, body := get(1)
		if code != 200 || body["cached"] != true || body["stale"] != stale || body["partial"] != false || body["source"] != "TradingView" || !strings.Contains(str(body["text"]), "CME_MINI:MES1!") {
			t.Fatal(code, body)
		}
		*now = now.Add(11 * time.Minute)
	}
	if hit, _ := s.store().Get(context.Background(), publicKey("registry", kindBars), nil); hit {
		t.Fatal("scheduled id registered")
	}
	code, _ := get(1000)
	if !slices.Contains(s.barIDs(context.Background()), id) {
		t.Fatal("long history not scheduled")
	}
	if code != 503 {
		t.Fatal("long history did not fall through", code)
	}
	redis.Del(physicalCacheKey(ohlcvPrefix + id))
	code, _ = get(300)
	if code != 503 {
		t.Fatal("evicted series served", code)
	}
	ctx := context.Background()
	redis.Del(physicalCacheKey(publicKey("registry", registryLongBars)))
	s.registerPublic(core.WithUser(ctx, core.User{ID: "alice"}), kindBars, []string{id}, 30)
	if !slices.Contains(s.barIDs(ctx), id) {
		t.Fatal("default snapshot fallback missing")
	}
	sharedDaily(t, s, "index", ohlcvIndex{id: seriesEntry{At: iso(*now), N: 1}})
	_, body := request(t, mux, "/api/data-sources")
	found := false
	for _, raw := range arr(body["sources"]) {
		row := obj(raw)
		if row["id"] == "ohlcv-series" {
			found = true
			if row["updatedAt"] != iso(*now) || row["stale"] != false || row["enabled"] != true {
				t.Fatal(row)
			}
		}
	}
	if !found {
		t.Fatal("missing source row")
	}
}

func TestSeriesLongSnapshotAndDefaultSidecar(t *testing.T) {
	calls := []int{}
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "127.0.0.1:8001" {
			t.Fatal(r.URL)
		}
		count, _ := strconv.Atoi(r.URL.Query().Get("n_bars"))
		calls = append(calls, count)
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	id := "CME_MINI:MES1!:5m"
	s.syncSeriesOHLCV(context.Background(), id)
	if !slices.Equal(calls, []int{600}) {
		t.Fatal("default feed did not warm", calls)
	}
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	s.registerPublic(ctx, registryLongBars, []string{id}, 30)
	s.syncPublicItem(ctx, publicSlot(*now), providerFor(t, s, kindBars), id)
	if !slices.Equal(calls, []int{600, 1000}) {
		t.Fatal(calls)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	code, body := request(t, mux, "/api/bars?exchange=CME_MINI&symbol=MES1!&interval=5m&nBars=1000")
	if code != 200 || body["partial"] != true || body["source"] != "TradingView" {
		t.Fatal(code, body)
	}
}

func TestSeriesCatchupAfterSessionClose(t *testing.T) {
	for _, day := range []int{23, 26} {
		calls := 0
		var s *Service
		s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
			calls++
			return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
		})
		*now = time.Date(2026, 10, day, 16, 55, 0, 0, marketLocation)
		ctx := context.Background()
		id := "CME_MINI:MES1!:5m"
		s.syncSeriesOHLCV(ctx, id)
		*now = time.Date(2026, 10, day, 17, 0, 0, 0, marketLocation)
		s.syncSeriesOHLCV(ctx, id)
		s.syncSeriesOHLCV(ctx, id)
		if calls != 2 {
			t.Fatal("close catchup missing or duplicated", day, calls)
		}
	}
}

// When a pass runs out of budget, the series it skipped keep their place: the next pass refreshes
// them before the series that only became due since, so a 5m series misses at most one slot.
func TestSeriesBudgetSkippedRefreshFirstNextPass(t *testing.T) {
	requests := []string{}
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		requests = append(requests, q.Get("exchange")+":"+q.Get("symbol")+":"+q.Get("interval"))
		return jsonResponse(M{"bars": storedFixtureBars(s.now(), 600)}), nil
	})
	base := time.Date(2026, 10, 26, 10, 0, 0, 0, marketLocation)
	*now = base
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	// 7 s per call leaves room for six calls in a 60 s pass.
	s.app.Env["OHLCV_FEED_INTERVAL"] = "7s"
	rows := [][2]string{}
	for i := range 8 {
		rows = append(rows, [2]string{"ZZ" + strconv.Itoa(i) + "1!", "CME_MINI"})
	}
	ctx := context.Background()
	index := ohlcvIndex{"watchlist": seriesEntry{Watchlist: rows, VerifiedRoots: rootNames(rows)}}
	sharedDaily(t, s, "index", index)
	stale := []string{}
	for _, id := range withoutTiles(s.seriesIDs(ctx)) {
		old := mergeSeries(ohlcvSeries{}, M{"bars": storedFixtureBars(base, 600), "source": "TradingView"}, 600, base, false)
		sharedDaily(t, s, id, old)
		// Only the owner 5m series are due; the rest stay current through both passes.
		at := base.Add(5 * time.Minute)
		if !defaultSeries(id) && strings.HasSuffix(id, ":5m") {
			at = base.Add(-5 * time.Minute)
			stale = append(stale, id)
		}
		index[id] = seriesEntry{At: iso(at), LastT: base.Unix(), N: 600, FullAt: iso(base)}
	}
	sharedDaily(t, s, "index", index)
	if len(stale) != 8 {
		t.Fatal(stale)
	}
	s.syncSeriesOHLCV(ctx)
	if !slices.Equal(requests, stale[:6]) {
		t.Fatal("first pass", requests)
	}
	skipped := s.seriesIndex(ctx)
	for _, id := range stale[6:] {
		if skipped[id].PendingAt != iso(base) {
			t.Fatal("skipped series lost its wait", id, skipped[id])
		}
	}
	// 10:05 makes the six refreshed series due again; the two skipped at 10:00 have waited longest.
	requests = requests[:0]
	*now = base.Add(5 * time.Minute)
	s.syncSeriesOHLCV(ctx)
	if want := append(slices.Clone(stale[6:]), stale[:4]...); !slices.Equal(requests, want) {
		t.Fatal("second pass refreshed newer due series before the skipped ones", requests, want)
	}
}
