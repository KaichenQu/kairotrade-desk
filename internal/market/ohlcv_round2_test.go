package market

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func storedFixtureBars(now time.Time, count int) []any {
	bars := make([]any, 0, count)
	for i := count - 1; i >= 0; i-- {
		bars = append(bars, seriesBar(now.Add(-time.Duration(i)*5*time.Minute), 102))
	}
	return bars
}
func barRequest(t *testing.T, s *Service, ctx context.Context, id string, count int) (int, M) {
	t.Helper()
	parts := strings.Split(id, ":")
	r := httptest.NewRequest("GET", "/api/bars?exchange="+parts[0]+"&symbol="+parts[1]+"&interval="+parts[2]+"&nBars="+strconv.Itoa(count), nil).WithContext(ctx)
	w := httptest.NewRecorder()
	s.bars(w, r)
	body := M{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return w.Code, body
}

func TestOHLCVNoDataIsNegativeNotFeedFailure(t *testing.T) {
	calls, futuresCalls := 0, 0
	empty, missing := true, false
	var s *Service
	s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if q := r.URL.Query(); !tileSeries(q.Get("exchange") + ":" + q.Get("symbol") + ":" + q.Get("interval")) {
			futuresCalls++
		}
		if missing {
			return htmlResponse("not found", 404), nil
		}
		if empty {
			return jsonResponse(M{"bars": []any{}}), nil
		}
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	ctx := context.Background()
	// The four futures roots alone stay under the 8-root empty streak (TestFeedEmptyStreak covers the trip).
	s.syncSeriesOHLCV(ctx, seriesIDsFrom(ohlcvIndex{})[:16]...)
	if redis.Exists(physicalCacheKey(feedPausedKey)) {
		t.Fatal("empty symbols paused healthy transport")
	}
	if futuresCalls != 16 || calls != 16 {
		t.Fatal("empty results blocked other series", futuresCalls)
	}
	base := calls
	// Empty results for the default futures are the sidecar's transient flake, not unknown symbols.
	for id, entry := range s.seriesIndex(ctx) {
		if id == "universe" || tileSeries(id) {
			continue
		}
		if entry.Negative || entry.Fails != 1 || parseISO(entry.RetryAt).Sub(*now) > 5*time.Minute {
			t.Fatal("empty default result treated as negative", id, entry)
		}
	}
	mes := barInput{"MES1!", "CME_MINI", "5m", 5}
	if redis.Exists(physicalCacheKey(feedNegativeKey(mes))) {
		t.Fatal("default root negative-cached")
	}
	// Another lane (the fixed default snapshot writers) still reaches the sidecar.
	if _, err := s.loadBars(ctx, mes); !errors.Is(err, errFeedEmpty) || calls != base+1 {
		t.Fatal("default lane inherited a negative result", calls, err)
	}
	// A stale negative key from an earlier release is ignored for the default roots.
	sharedDaily(t, s, "feed:negative:CME_MINI:MES1!:5m", true)
	if _, err := s.loadBars(ctx, mes); errors.Is(err, errNoBars) || calls != base+2 {
		t.Fatal("stale negative key blocked a default root", calls, err)
	}
	// An answer with bars ends the empty streak, as healthy traffic does between bad symbols.
	known := barInput{"GC1!", "COMEX", "5m", 5}
	empty = false
	if _, err := s.loadBars(ctx, known); err != nil {
		t.Fatal(err)
	}
	empty = true
	// A root that has never returned bars is an unknown symbol and is negative-cached for an hour.
	unknown := barInput{"ZZ1!", "COMEX", "5m", 5}
	if _, err := s.loadBars(ctx, unknown); !errors.Is(err, errNoBars) {
		t.Fatal(err)
	}
	if ttl := redis.TTL(physicalCacheKey(feedNegativeKey(unknown))); ttl <= 59*time.Minute || ttl > time.Hour {
		t.Fatal(ttl)
	}
	if _, err := s.loadBars(ctx, unknown); !errors.Is(err, errNoBars) || calls != base+4 {
		t.Fatal("negative cache missed", calls, err)
	}
	// Once a root has returned bars, a later empty result is transient for it too.
	if _, err := s.loadBars(ctx, known); !errors.Is(err, errFeedEmpty) || redis.Exists(physicalCacheKey(feedNegativeKey(known))) {
		t.Fatal("known root negative-cached", err)
	}
	missing = true
	if _, err := s.loadBars(ctx, known); !errors.Is(err, errFeedEmpty) || redis.Exists(physicalCacheKey(feedNegativeKey(known))) {
		t.Fatal("known root negative-cached on a 404", err)
	}
}

func TestOHLCVFailedLongSeriesRetriesWithinFiveMinutes(t *testing.T) {
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { return htmlResponse("bad", 500), nil })
	*now = time.Date(2026, 10, 29, 6, 55, 0, 0, marketLocation)
	ctx := context.Background()
	for _, tf := range []string{"5m", "15m", "1h", "1d"} {
		failures := ohlcvPrefix + "feed:failures"
		_ = s.store().SetShared(ctx, failures, 0, time.Minute)
		entry, err := s.refreshSeries(ctx, "CME_MINI:MES1!:"+tf, seriesEntry{})
		if err == nil || entry.Fails != 1 || parseISO(entry.RetryAt).Sub(*now) > 5*time.Minute {
			t.Fatal("first failure left a long hole", tf, entry)
		}
		for range 6 {
			entry, _ = s.refreshSeries(ctx, "CME_MINI:MES1!:"+tf, entry)
			_ = s.store().SetShared(ctx, failures, 0, time.Minute)
		}
		if parseISO(entry.RetryAt).Sub(*now) != time.Hour {
			t.Fatal("backoff did not reach the hour cap", tf, entry)
		}
	}
}

func TestOHLCVFeedTimeoutOutlastsSidecarRetries(t *testing.T) {
	var s *Service
	var remaining []time.Duration
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		deadline, _ := r.Context().Deadline()
		remaining = append(remaining, time.Until(deadline))
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	// A 10 s owner watchlist read plus a full call from another lane still leaves room for one call.
	s.SetOHLCVWatchlist(func(context.Context) ([][2]string, error) {
		*now = now.Add(31 * time.Second)
		return nil, nil
	})
	s.syncSeriesOHLCV(context.Background())
	if len(remaining) == 0 {
		t.Fatal("a slow start left no budget for a sidecar call")
	}
	// The sidecar's own worst case is three 5 s lock waits plus 0.3 s pauses (about 15.6 s).
	if remaining[0] < 18*time.Second {
		t.Fatal("client gives up before the sidecar finishes its retries", remaining[0])
	}
}

func TestOHLCVWatchlistRootProbePrecedesAdmission(t *testing.T) {
	requests := map[string][]int{}
	var s *Service
	s, _, _ = dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		count, _ := strconv.Atoi(q.Get("n_bars"))
		symbol := q.Get("symbol")
		requests[symbol] = append(requests[symbol], count)
		if symbol == "BAD1!" {
			return jsonResponse(M{"bars": []any{}}), nil
		}
		return jsonResponse(M{"bars": storedFixtureBars(s.now(), min(count, 600))}), nil
	})
	ctx := context.Background()
	s.SetOHLCVWatchlist(func(context.Context) ([][2]string, error) {
		return [][2]string{{"BAD1!", "COMEX"}, {"GOOD1!", "COMEX"}}, nil
	})
	s.syncSeriesOHLCV(ctx)
	if !slices.Equal(requests["BAD1!"], []int{5}) || !slices.Equal(requests["GOOD1!"], []int{5}) {
		t.Fatal("root admitted without five-bar probe", requests)
	}
	ids := s.seriesIDs(ctx)
	if slices.Contains(ids, "COMEX:BAD1!:5m") || !slices.Contains(ids, "COMEX:GOOD1!:1h") {
		t.Fatal(ids)
	}
	s.syncSeriesOHLCV(ctx)
	if len(requests["BAD1!"]) != 1 || !slices.Equal(requests["GOOD1!"], []int{5, 600, 600, 600, 600}) {
		t.Fatal(requests)
	}
}

func TestOHLCVWatchlistRefreshUsesExistingPassLease(t *testing.T) {
	var s *Service
	s, _, _ = dailyFixture(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	calls := 0
	s.SetOHLCVWatchlist(func(ctx context.Context) ([][2]string, error) {
		calls++
		token, acquired, err := s.store().Acquire(ctx, seriesLock, time.Minute)
		if acquired {
			_ = s.store().Release(ctx, seriesLock, token)
		}
		if acquired || err != nil {
			t.Fatal("watchlist refresh is outside series pass lease", acquired, err)
		}
		return [][2]string{{"AAPL", "US"}}, nil
	})
	ctx := context.Background()
	s.syncSeriesOHLCV(ctx)
	if calls != 1 || len(s.ownerOHLCVWatchlist(ctx)) != 1 {
		t.Fatal(calls)
	}
	_ = s.app.Cache.Delete(ctx, seriesKey("CME_MINI", "MES1!", "5m"))
	token, _, _ := s.store().Acquire(ctx, seriesLock, time.Minute)
	defer s.store().Release(ctx, seriesLock, token)
	if !s.enqueueKick(core.WithUser(ctx, core.User{ID: "alice"}), "CME_MINI:MES1!:5m") {
		t.Fatal("kick admission still probes the pass lease")
	}
}

func TestOHLCVWatchlistErrorRetriesAndLogsCause(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(logger)
	var s *Service
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	calls := 0
	s.SetOHLCVWatchlist(func(context.Context) ([][2]string, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("watchlist fixture offline")
		}
		return [][2]string{{"ZZRETRY", "US"}}, nil
	})
	ctx := context.Background()
	s.syncSeriesOHLCV(ctx)
	entry := s.seriesIndex(ctx)["watchlist"]
	if entry.CheckedAt != "" || entry.RetryAt == "" || !strings.Contains(logs.String(), "watchlist fixture offline") {
		t.Fatal(entry, logs.String())
	}
	*now = now.Add(9 * time.Minute)
	s.syncSeriesOHLCV(ctx)
	if calls != 1 {
		t.Fatal("retry too early", calls)
	}
	*now = now.Add(time.Minute)
	s.syncSeriesOHLCV(ctx)
	if calls != 2 || !slices.Contains(s.dailyTickers(ctx), "ZZRETRY") {
		t.Fatal("failed lookup held for twelve hours", calls)
	}
}

func TestOHLCVUniverseCapWarnsOnce(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(logger)
	var s *Service
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	rows := [][2]string{}
	for i := range 20 {
		rows = append(rows, [2]string{fmt.Sprintf("ZZ%d1!", i), "COMEX"})
	}
	sharedDaily(t, s, "index", ohlcvIndex{"watchlist": seriesEntry{Watchlist: rows, VerifiedRoots: rootNames(rows)}})
	for range 3 {
		s.syncSeriesOHLCV(context.Background())
		*now = now.Add(time.Minute)
	}
	if n := strings.Count(logs.String(), "ohlcv_universe_capped"); n != 1 {
		t.Fatal("cap warning repeated", n)
	}
}

func TestOHLCVAllHistoryLanesShareSemaphoreAndSpacing(t *testing.T) {
	var active, maxActive atomic.Int32
	var mu sync.Mutex
	var starts []time.Time
	var s *Service
	s, redis, _ := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := maxActive.Load(); n > old && !maxActive.CompareAndSwap(old, n); old = maxActive.Load() {
		}
		mu.Lock()
		starts = append(starts, s.now())
		mu.Unlock()
		select {
		case <-time.After(10 * time.Millisecond):
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	// The fake clock moves only through the limiter's own sleep, so starts are the reserved times, not scheduler-dependent arrivals.
	var clock sync.Mutex
	fake := s.now()
	s.now = func() time.Time { clock.Lock(); defer clock.Unlock(); return fake }
	s.ohlcvSleep = func(_ context.Context, d time.Duration) error {
		clock.Lock()
		fake = fake.Add(d)
		clock.Unlock()
		redis.FastForward(d)
		return nil
	}
	s.app.Env["OHLCV_FEED_INTERVAL"] = "25ms"
	ctx := context.Background()
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, work := range []func(){
		func() { s.syncSeriesOHLCV(ctx, "CME_MINI:MES1!:5m") },
		func() { s.syncKick(ctx, "NASDAQ:BBB:5m") },
		func() { s.syncPublicItem(ctx, publicSlot(s.now()), providerFor(t, s, kindBars), "NASDAQ:CCC:5m") },
	} {
		workers.Add(1)
		go func() { defer workers.Done(); <-start; work() }()
	}
	close(start)
	workers.Wait()
	if len(starts) != 3 || maxActive.Load() != 1 {
		t.Fatal("history paths ran concurrently", len(starts), maxActive.Load())
	}
	for i := 1; i < len(starts); i++ {
		if starts[i].Sub(starts[i-1]) < 25*time.Millisecond {
			t.Fatal("shared spacing bypassed", starts)
		}
	}
}

func TestOHLCVAllHistoryLanesRespectPauseAndUserQuota(t *testing.T) {
	calls := 0
	s, _, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("must not call") })
	ctx := context.Background()
	sharedDaily(t, s, "feed:paused", true)
	s.syncSeriesOHLCV(ctx, "CME_MINI:MES1!:5m")
	s.syncKick(ctx, "NASDAQ:BBB:5m")
	s.syncPublicItem(ctx, publicSlot(s.now()), providerFor(t, s, kindBars), "NASDAQ:CCC:5m")
	if calls != 0 {
		t.Fatal("pause bypassed by other history lane", calls)
	}
	_ = s.app.Cache.Delete(ctx, feedPausedKey)
	alice := core.WithUser(ctx, core.User{ID: "alice"})
	for i := range 3 {
		accepted := s.enqueueKick(alice, fmt.Sprintf("NASDAQ:ALICE%d:5m", i))
		if accepted != (i < 2) {
			t.Fatal("per-user quota bypassed", i, accepted)
		}
	}
	for _, user := range []string{"bob", "carol"} {
		for i := range 2 {
			if !s.enqueueKick(core.WithUser(ctx, core.User{ID: user}), fmt.Sprintf("NASDAQ:%s%d:5m", strings.ToUpper(user), i)) {
				t.Fatal("other user quota consumed")
			}
		}
	}
	if s.enqueueKick(core.WithUser(ctx, core.User{ID: "dave"}), "NASDAQ:LAST:5m") {
		t.Fatal("global quota bypassed")
	}
}

func TestOHLCVWatchlistStoreIsOwnerOnlyAndMetadataMatches(t *testing.T) {
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { t.Fatal("read called upstream"); return nil, nil })
	s.app.Env["OWNER_USER_ID"] = "owner"
	ctx := context.Background()
	id := "COMEX:SI1!:5m"
	rows := [][2]string{{"SI1!", "COMEX"}}
	sharedDaily(t, s, "index", ohlcvIndex{"watchlist": seriesEntry{Watchlist: rows, VerifiedRoots: rootNames(rows)}})
	series := mergeSeries(ohlcvSeries{}, M{"bars": storedFixtureBars(*now, 600), "source": "TradingView"}, 600, *now, false)
	sharedDaily(t, s, id, series)
	for _, user := range []string{"", "bob"} {
		requestCtx := ctx
		if user != "" {
			requestCtx = core.WithUser(ctx, core.User{ID: user})
		}
		beforeHits := s.app.Cache.Status()["hits"].(uint64)
		code, body := barRequest(t, s, requestCtx, id, 10)
		if afterHits := s.app.Cache.Status()["hits"].(uint64); afterHits != beforeHits {
			t.Fatal("non-owner touched private cached series", user, beforeHits, afterHits)
		}
		// A guest is asked to sign in: nothing fills a non-default series for a signed-out read.
		want := M{"": "AUTH_REQUIRED", "bob": "SNAPSHOT_PENDING"}[user]
		if body["code"] != want || len(arr(body["bars"])) != 0 {
			t.Fatal("private stored universe exposed", user, code, body)
		}
	}
	code, body := barRequest(t, s, core.WithUser(ctx, core.User{ID: "owner"}), id, 10)
	if code != 200 || body["fetchedAt"] != series.UpdatedAt || body["slot"] == nil || body["partial"] != false {
		t.Fatal("store response metadata differs", code, body)
	}
	snapshot := series.bars(10)
	snapshot["fetchedAt"], snapshot["slot"] = series.UpdatedAt, publicSlot(*now)
	_ = s.store().SetShared(ctx, publicKey(kindBars, id), snapshot, publicSnapshotTTL)
	code, body = barRequest(t, s, ctx, id, 10)
	if code != 200 || body["fetchedAt"] == nil || body["slot"] == nil {
		t.Fatal("public snapshot path changed", code, body)
	}
}

func TestOHLCVDefaultShortSeriesPrecedeDeferredLongs(t *testing.T) {
	requests := []string{}
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		requests = append(requests, q.Get("exchange")+":"+q.Get("symbol")+":"+q.Get("interval"))
		return jsonResponse(M{"bars": storedFixtureBars(s.now(), 600)}), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	rows := [][2]string{}
	for i := range 20 {
		rows = append(rows, [2]string{fmt.Sprintf("ZZ%d1!", i), "COMEX"})
	}
	index := ohlcvIndex{"watchlist": seriesEntry{Watchlist: rows, VerifiedRoots: rootNames(rows)}}
	sharedDaily(t, s, "index", index)
	// The cap covers the futures and owner set; the tile series follow it uncapped.
	ids := withoutTiles(s.seriesIDs(context.Background()))
	if len(ids) != 48 {
		t.Fatal("scheduled cap exceeds serial feed capacity", len(ids))
	}
	short, long := "CME_MINI:MES1!:5m", "COMEX:ZZ01!:1h"
	for _, id := range []string{short, long} {
		old := mergeSeries(ohlcvSeries{}, M{"bars": storedFixtureBars(*now, 600), "source": "TradingView"}, 600, now.Add(-2*time.Hour), false)
		sharedDaily(t, s, id, old)
		index[id] = seriesEntry{At: old.UpdatedAt, FullAt: iso(*now)}
	}
	e := index[long]
	e.PendingAt = iso(now.Add(-time.Hour))
	index[long] = e
	sharedDaily(t, s, "index", index)
	s.syncSeriesOHLCV(context.Background(), short, long)
	if len(requests) != 2 || requests[0] != short {
		t.Fatal("deferred long starved default short", requests)
	}
	offsets := map[int64]bool{}
	for _, id := range ids[:16] {
		if strings.HasSuffix(id, ":1h") || strings.HasSuffix(id, ":1d") {
			offsets[seriesSlot(id, *now)%time.Hour.Milliseconds()] = true
		}
	}
	if len(offsets) < 4 {
		t.Fatal("hourly refreshes still bunch at the hour", offsets)
	}
}

func TestOHLCVKickWorkerRecoversAndRestarts(t *testing.T) {
	var history atomic.Int32
	s, _, _ := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/history" {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		if history.Add(1) == 1 {
			panic("fixture history parser")
		}
		return jsonResponse(M{"bars": []any{seriesBar(time.Now(), 102)}}), nil
	})
	s.now = time.Now
	s.ohlcvSleep = sleepOHLCV
	s.app.Env["OHLCV_FEED_INTERVAL"] = "1ms"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); s.RunPublicSync(ctx) }()
	for _, symbol := range []string{"PANIC", "AFTER"} {
		if !s.enqueueKick(core.WithUser(ctx, core.User{ID: "alice"}), "NASDAQ:"+symbol+":5m") {
			t.Fatal("kick not admitted")
		}
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && s.publicSnapshot(ctx, kindBars, "NASDAQ:AFTER:5m") == nil; {
		time.Sleep(time.Millisecond)
	}
	success := s.publicSnapshot(context.Background(), kindBars, "NASDAQ:AFTER:5m") != nil
	cancel()
	<-done
	if !success || history.Load() != 2 {
		t.Fatal("kick worker did not recover and restart", history.Load())
	}
}

func TestOHLCVShortSeriesBackfillsAndFallsBackToSnapshot(t *testing.T) {
	counts := []int{}
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		count, _ := strconv.Atoi(r.URL.Query().Get("n_bars"))
		counts = append(counts, count)
		return jsonResponse(M{"bars": storedFixtureBars(s.now(), 600)}), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	ctx := context.Background()
	id := "CME_MINI:MES1!:5m"
	old := mergeSeries(ohlcvSeries{}, M{"bars": storedFixtureBars(*now, 80), "source": "TradingView"}, 600, *now, false)
	sharedDaily(t, s, id, old)
	sharedDaily(t, s, "index", ohlcvIndex{id: seriesEntry{At: iso(*now), FullAt: iso(now.Add(-13 * time.Hour)), N: 80}})
	snap := mergeSeries(ohlcvSeries{}, M{"bars": storedFixtureBars(*now, 300), "source": "TradingView"}, 600, now.Add(-time.Minute), false).bars(300)
	snap["fetchedAt"], snap["slot"] = iso(now.Add(-time.Minute)), publicSlot(*now)
	_ = s.store().SetShared(ctx, publicKey(kindBars, id), snap, publicSnapshotTTL)
	code, body := barRequest(t, s, ctx, id, 300)
	if code != 200 || len(arr(body["bars"])) != 300 || body["fetchedAt"] != snap["fetchedAt"] {
		t.Fatal("short store bypassed fallback", code, len(arr(body["bars"])))
	}
	s.syncSeriesOHLCV(ctx, id)
	s.syncSeriesOHLCV(ctx, id)
	if !slices.Equal(counts, []int{600}) {
		t.Fatal("missing bounded backfill or repeated full fetch", counts)
	}
	*now = now.Add(time.Hour)
	s.syncSeriesOHLCV(ctx, id)
	if !slices.Equal(counts, []int{600, 15}) {
		t.Fatal("filled series did not resume incremental refresh", counts)
	}
}

func TestOHLCVPassReservesCallBudgetAndIgnoresCancellation(t *testing.T) {
	calls := 0
	var now *time.Time
	s, _, clock := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		*now = now.Add(seriesBudget - feedCallBudget + time.Second)
		return jsonResponse(M{"bars": []any{seriesBar(*now, 102)}}), nil
	})
	now = clock
	s.syncSeriesOHLCV(context.Background())
	if calls != 1 {
		t.Fatal("sidecar started with less than feedCallBudget remaining", calls)
	}
	for _, entry := range s.seriesIndex(context.Background()) {
		if entry.Fails != 0 {
			t.Fatal("budget cutoff counted as failure", entry)
		}
	}
	var cancel context.CancelFunc
	var canceled *Service
	canceled, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		cancel()
		return jsonResponse(M{"bars": []any{seriesBar(time.Now(), 102)}}), nil
	})
	ctx, stop := context.WithCancel(context.Background())
	cancel = stop
	defer stop()
	original := seriesEntry{Fails: 1, PendingAt: "2026-10-23T00:00:00Z", FullAt: "2026-10-22T00:00:00Z"}
	entry, err := canceled.refreshSeries(ctx, "CME_MINI:MES1!:5m", original)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(entry, original) || redis.Exists(physicalCacheKey(feedPausedKey)) {
		t.Fatal("cancellation recorded as feed failure", entry, err)
	}
	if hit, _ := canceled.store().Get(context.Background(), ohlcvPrefix+"feed:failures", nil); hit {
		t.Fatal("cancellation changed global failure state")
	}
}

func TestOHLCVDailyKicksRespectSharedRequestSpacing(t *testing.T) {
	starts := []time.Time{}
	var s *Service
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		starts = append(starts, s.now())
		return jsonResponse(dailyChart(s.now().Unix())), nil
	})
	ctx := context.Background()
	base := *now
	sharedDaily(t, s, "requestAt", iso(base))
	s.syncKick(ctx, "US:ZZAAA:1d")
	s.syncKick(ctx, "US:ZZBBB:1d")
	s.runKick(ctx, barKick{ID: "US:ZZCCC:1d", Long: true})
	if len(starts) != 3 || starts[0].Sub(base) != 2*time.Second || starts[1].Sub(starts[0]) != 2*time.Second || starts[2].Sub(starts[1]) != 2*time.Second {
		t.Fatal("daily kick bypassed shared request gate", starts)
	}
}

func TestOHLCVAnonymousDefaultFallbackIsPrewarmed(t *testing.T) {
	for _, tc := range []struct{ stored, count int }{{600, 1000}, {80, 300}} {
		t.Run(fmt.Sprint(tc.stored), func(t *testing.T) {
			calls := 0
			var s *Service
			s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Query().Get("n_bars") != "1000" {
					t.Fatal(r.URL)
				}
				return jsonResponse(M{"bars": storedFixtureBars(s.now(), 1000)}), nil
			})
			ctx := context.Background()
			id := "CME_MINI:MES1!:5m"
			old := mergeSeries(ohlcvSeries{}, M{"bars": storedFixtureBars(*now, tc.stored), "source": "TradingView"}, 600, *now, false)
			sharedDaily(t, s, id, old)
			code, _ := barRequest(t, s, ctx, id, tc.count)
			if code != 503 || calls != 0 {
				t.Fatal("anonymous request contacted upstream", code, calls)
			}
			if !slices.Contains(s.barIDs(ctx), id) {
				t.Fatal("anonymous fallback has no scheduled writer")
			}
			s.syncPublicItem(ctx, publicSlot(s.now()), providerFor(t, s, kindBars), id)
			code, body := barRequest(t, s, ctx, id, tc.count)
			if code != 200 || len(arr(body["bars"])) != tc.count {
				t.Fatal("anonymous fallback remains pending", code, len(arr(body["bars"])))
			}
			if len(s.publicEntries(ctx, kindBars, nil)) != 0 || len(s.publicEntries(ctx, registryLongBars, nil)) != 0 || len(s.kicks) != 0 {
				t.Fatal("anonymous read grew registry or kicked")
			}
		})
	}
}

func TestOHLCVSeriesStopReasonLogsOncePerChange(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(logger)
	var s *Service
	s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	ctx := context.Background()
	stops := func() int { return strings.Count(logs.String(), `"msg":"ohlcv_series_stopped","reason":"feed_paused"`) }
	sharedDaily(t, s, "feed:paused", true)
	for range 3 {
		s.syncSeriesOHLCV(ctx)
		*now = now.Add(time.Minute)
	}
	if stops() != 1 {
		t.Fatal("a repeated stop reason must log once", logs.String())
	}
	redis.Del(physicalCacheKey(feedPausedKey))
	s.syncSeriesOHLCV(ctx)
	sharedDaily(t, s, "feed:paused", true)
	s.syncSeriesOHLCV(ctx)
	if stops() != 2 {
		t.Fatal("a stop after a completed pass must log again", logs.String())
	}
	redis.Del(physicalCacheKey(feedPausedKey))
	healthy := s.app.Client.Transport
	s.app.Client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		*now = now.Add(20 * time.Second)
		return healthy.RoundTrip(r)
	})
	*now = now.Add(13 * time.Hour)
	s.syncSeriesOHLCV(ctx)
	sharedDaily(t, s, "feed:paused", true)
	s.syncSeriesOHLCV(ctx)
	if stops() != 3 {
		t.Fatal("a stop after a budget-limited pass must log again", logs.String())
	}
	token, _, _ := s.store().Acquire(ctx, seriesLock, time.Minute)
	defer s.store().Release(ctx, seriesLock, token)
	s.syncSeriesOHLCV(ctx)
	if !strings.Contains(logs.String(), `"reason":"locked"`) {
		t.Fatal("lock contention not reported", logs.String())
	}
}
