package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"kairotrade/internal/core"
)

// sectorTileRoots reads every "EXCHANGE:TICKER" from the watchlist sector table, in file order.
func sectorTileRoots(t *testing.T) []string {
	t.Helper()
	roots := []string{}
	for _, m := range regexp.MustCompile(`([A-Z_]+):([A-Z0-9.]+)`).FindAllStringSubmatch(tileFile(t, "../../web/src/lib/sectors.ts", "export const SECTORS = {"), -1) {
		roots = append(roots, m[1]+":"+m[2])
	}
	return roots
}

// withoutTiles keeps the futures and owner series, the set the 48-series cap governs.
func withoutTiles(ids []string) []string {
	return slices.DeleteFunc(slices.Clone(ids), tileSeries)
}

// fullOwnerIndex verifies enough owner futures roots to fill the 48-series cap of the old set.
func fullOwnerIndex() ohlcvIndex {
	rows := [][2]string{}
	for i := range 70 {
		rows = append(rows, [2]string{fmt.Sprint("ZZ", i, "1!"), "CME_MINI"})
	}
	return ohlcvIndex{"watchlist": seriesEntry{Watchlist: rows, VerifiedRoots: rootNames(rows)}}
}

// tileBarsBody is a sidecar answer of 600 bars of one timeframe ending at end, with realistic two-decimal prices.
func tileBarsBody(t *testing.T, tf string, end time.Time) []byte {
	t.Helper()
	step := timeframeDuration(tf)
	bars := []any{}
	for i := range seriesKeep {
		price := math.Round((150+float64(i%200)*0.13)*100) / 100
		bars = append(bars, M{"time": iso(end.Truncate(step).Add(-time.Duration(seriesKeep-1-i) * step)), "open": price, "high": price + 0.87, "low": price - 0.64, "close": price + 0.21, "volume": float64(100000 + i*137)})
	}
	body, err := json.Marshal(M{"bars": bars})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// shortBarsBody is the last 10 bars of tileBarsBody; tests that only count calls store less with it.
func shortBarsBody(t *testing.T, tf string, end time.Time) []byte {
	t.Helper()
	body, err := json.Marshal(M{"bars": barsJSON(t, tileBarsBody(t, tf, end))[seriesKeep-10:]})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func bytesResponse(body []byte) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}
}

func TestTileSeriesUniverseSyncAndAnonymousReads(t *testing.T) {
	calls := 0
	s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("unexpected", 500), nil
	})
	roots := sectorTileRoots(t)
	if len(roots) != 178 || !slices.Equal(roots, tileSeriesRoots) {
		t.Fatal("tile series roots drift from sectors.ts", len(roots), len(tileSeriesRoots))
	}
	if !slices.Equal(tileTimeframes, []string{"5m", "15m", "1h"}) {
		t.Fatal(tileTimeframes)
	}
	ids := seriesIDsFrom(fullOwnerIndex())
	old := ids[:maxScheduledSeries]
	if len(ids) != maxScheduledSeries+178*3 || len(tileSeriesIDs) != 534 {
		t.Fatal("scheduled series", len(ids))
	}
	for _, id := range old {
		if tileSeries(id) {
			t.Fatal("tile inside the futures and owner cap", id)
		}
	}
	for _, root := range futuresSeries {
		for _, tf := range storedTimeframes {
			if !slices.Contains(old, root+":"+tf) {
				t.Fatal("futures series displaced", root, tf)
			}
		}
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatal("duplicate series", id)
		}
		seen[id] = true
	}
	for _, root := range roots {
		for _, tf := range tileTimeframes {
			if !slices.Contains(ids[maxScheduledSeries:], root+":"+tf) || !tileSeries(root+":"+tf) {
				t.Fatal("tile series not scheduled under its own exchange", root, tf)
			}
		}
		if tileSeries(root+":1d") || seen[root+":1d"] {
			t.Fatal("daily tile series scheduled; the daily store owns 1d", root)
		}
	}
	// Without an owner watchlist the old set is the 16 futures series, still first.
	if base := seriesIDsFrom(ohlcvIndex{}); len(base) != 16+534 || !slices.Equal(base[16:], tileSeriesIDs) {
		t.Fatal("base schedule", len(base))
	}
	mux := http.NewServeMux()
	s.Register(mux)
	before := redis.Keys()
	for _, id := range tileSeriesIDs {
		parts := strings.Split(id, ":")
		code, v := request(t, mux, "/api/bars?symbol="+parts[1]+"&exchange="+parts[0]+"&interval="+parts[2]+"&nBars=300")
		if code != 401 || v["code"] != "AUTH_REQUIRED" {
			t.Fatal(id, code, v)
		}
	}
	if calls != 0 || len(s.kicks) != 0 || !slices.Equal(redis.Keys(), before) {
		t.Fatal("anonymous tile read reached upstream, kicked or wrote", calls, len(s.kicks), len(redis.Keys())-len(before))
	}
}

func TestTileSeriesCadenceSlotsDueAndPriority(t *testing.T) {
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("due check fetched")
		return nil, nil
	})
	ctx := context.Background()
	open := time.Date(2026, 10, 26, 16, 55, 0, 0, marketLocation)
	closed := time.Date(2026, 10, 26, 17, 0, 0, 0, marketLocation)
	tile, future := "NASDAQ:NVDA:5m", "CME_MINI:MES1!:5m"
	for _, at := range []time.Time{open, closed} {
		if seriesCadenceFor(tile, at) != 12*time.Hour || seriesCadenceFor(future, at) != seriesCadence("5m", at) {
			t.Fatal("cadence", at)
		}
	}
	// Each tile comes due exactly once in a 12 h walk, a few per minute at most.
	ids := tileSeriesIDs
	start := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	perMinute := map[int]int{}
	for _, id := range ids {
		changes := 0
		for m := 1; m <= 720; m++ {
			if seriesSlot(id, start.Add(time.Duration(m)*time.Minute)) > seriesSlot(id, start.Add(time.Duration(m-1)*time.Minute)) {
				changes++
				perMinute[m]++
			}
		}
		if changes != 1 {
			t.Fatal("tile slot changes per 12 h", id, changes)
		}
	}
	busiest := 0
	for _, count := range perMinute {
		busiest = max(busiest, count)
	}
	t.Logf("tile slot minutes=%d busiest_minute=%d", len(perMinute), busiest)
	if len(perMinute) < 300 || busiest > 6 {
		t.Fatal("tile slots not spread", len(perMinute), busiest)
	}
	// The index alone decides a tile: no stored key here, yet a refreshed entry is neither missing nor due.
	*now = open
	fresh := seriesEntry{At: iso(open), N: seriesKeep, LastT: open.Unix()}
	if ready, missing := s.seriesDue(ctx, tile, fresh); ready || missing {
		t.Fatal("refreshed tile due", ready, missing)
	}
	if ready, missing := s.seriesDue(ctx, tile, seriesEntry{}); !ready || !missing {
		t.Fatal("unfilled tile not due")
	}
	if ready, _ := s.seriesDue(ctx, tile, seriesEntry{RetryAt: iso(open.Add(time.Minute))}); ready {
		t.Fatal("tile backoff ignored")
	}
	// The globex close brings futures due, never the tiles.
	*now = closed
	if ready, _ := s.seriesDue(ctx, tile, fresh); ready {
		t.Fatal("tile due at the globex close")
	}
	sharedDaily(t, s, future, mergeSeries(ohlcvSeries{}, M{"bars": []any{seriesBar(open, 101)}}, seriesKeep, open, false))
	if ready, _ := s.seriesDue(ctx, future, fresh); !ready {
		t.Fatal("futures close catch-up lost")
	}
	next := open
	for seriesSlot(tile, next) == seriesSlot(tile, open) {
		next = next.Add(time.Minute)
	}
	*now = next.Add(-time.Minute)
	if ready, _ := s.seriesDue(ctx, tile, fresh); ready {
		t.Fatal("tile due before its slot")
	}
	*now = next
	if ready, _ := s.seriesDue(ctx, tile, fresh); !ready {
		t.Fatal("tile not due at its slot")
	}
	// Futures defaults, then owner series, then tiles.
	order := []string{tile, "CME_MINI:ZZ11!:5m", future}
	slices.SortStableFunc(order, func(a, b string) int {
		return strings.Compare(strings.Join(seriesPriority(a, seriesEntry{}, true, false), "|"), strings.Join(seriesPriority(b, seriesEntry{}, true, false), "|"))
	})
	if !slices.Equal(order, []string{future, "CME_MINI:ZZ11!:5m", tile}) {
		t.Fatal("priority", order)
	}
}

// emptyHistory is the sidecar's real answer to a refused, throttled or unknown fetch: HTTP 200 without bars.
func emptyHistory(r *http.Request) *http.Response {
	q := r.URL.Query()
	return jsonResponse(M{"symbol": q.Get("symbol"), "exchange": q.Get("exchange"), "interval": q.Get("interval"), "bars": []any{}})
}

func callRoot(r *http.Request) string {
	return r.URL.Query().Get("exchange") + ":" + r.URL.Query().Get("symbol")
}

func TestTileSeriesRateLimitStopsThePass(t *testing.T) {
	t.Run("429", func(t *testing.T) {
		calls := 0
		s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { calls++; return htmlResponse("slow down", 429), nil })
		*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
		s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
		ctx := context.Background()
		s.syncSeriesOHLCV(ctx)
		if calls != 1 || redis.TTL(physicalCacheKey(feedPausedKey)) != 5*time.Minute {
			t.Fatal("429 pass", calls, redis.TTL(physicalCacheKey(feedPausedKey)))
		}
		*now = now.Add(time.Minute)
		redis.FastForward(time.Minute)
		s.syncSeriesOHLCV(ctx)
		if calls != 1 {
			t.Fatal("paused pass fetched", calls)
		}
		if _, err := s.loadFeedBars(ctx, barInput{"NVDA", "NASDAQ", "5m", 5}); err != core.ErrSourceCooldown || calls != 1 {
			t.Fatal("pause not shared by the feed lane", err, calls)
		}
	})
	// The sidecar never answers 429: a refused session comes back as 200 without bars.
	t.Run("empty refusal", func(t *testing.T) {
		calls := []string{}
		s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
			calls = append(calls, callRoot(r))
			return emptyHistory(r), nil
		})
		*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
		s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
		ctx := context.Background()
		for round, pause := range []time.Duration{5, 10, 20, 40, 60, 60} {
			pause *= time.Minute
			before := len(calls)
			s.syncSeriesOHLCV(ctx)
			batch := calls[before:]
			distinct := slices.Compact(slices.Sorted(slices.Values(batch)))
			if len(distinct) != feedEmptyTrip || slices.Contains(batch[:len(batch)-1], batch[len(batch)-1]) {
				t.Fatal("refusal pass did not stop at the eighth distinct root", round, len(distinct), batch)
			}
			if ttl := redis.TTL(physicalCacheKey(feedPausedKey)); ttl != pause {
				t.Fatal("pause duration", round, ttl, pause)
			}
			for _, root := range distinct {
				parts := strings.Split(root, ":")
				for _, tf := range storedTimeframes {
					if redis.Exists(physicalCacheKey(feedNegativeKey(barInput{parts[1], parts[0], tf, 0}))) {
						t.Fatal("refusal left a negative key", root, tf)
					}
				}
			}
			*now = now.Add(time.Minute)
			redis.FastForward(time.Minute)
			s.syncSeriesOHLCV(ctx)
			if len(calls) != before+len(batch) {
				t.Fatal("paused pass fetched", round, calls[before+len(batch):])
			}
			*now = now.Add(pause - time.Minute)
			redis.FastForward(pause - time.Minute)
		}
	})
}

// Only the series pass speaks for the session. One bad tile never pauses; eight distinct default-future or tile
// series that answer empty in a row do, clearing the negative key the streak wrote. Any other call keeps the
// hour-long negative path and neither advances nor resets the streak. A future's bars reset the streak, not the doubling.
func TestFeedEmptyStreak(t *testing.T) {
	var now *time.Time
	calls := []string{}
	s, redis, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		calls = append(calls, callRoot(r))
		if notFuture(callRoot(r)) {
			return emptyHistory(r), nil
		}
		return bytesResponse(tileBarsBody(t, "5m", *now)), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	input := func(id string) barInput {
		parts := strings.Split(id, ":")
		return barInput{parts[1], parts[0], parts[2], 5}
	}
	// series loads id as refreshSeries does; other loads it as a registry, probe or signal call does.
	series := func(id string) error {
		_, err := s.loadFeedBars(context.WithValue(ctx, seriesRefreshKey{}, id), input(id))
		return err
	}
	other := func(id string) error {
		_, err := s.loadFeedBars(ctx, input(id))
		return err
	}
	paused := func() bool { return redis.Exists(physicalCacheKey(feedPausedKey)) }
	good, bad := "CME_MINI:MES1!:5m", tileSeriesRoots[100]+":5m"
	if err := s.store().SetShared(ctx, feedSeenKey(input(bad)), true, ohlcvTTL); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if err := series(bad); !errors.Is(err, errFeedEmpty) {
			t.Fatal("bad tile", err)
		}
		if err := series(good); err != nil {
			t.Fatal("good future", err)
		}
	}
	for range 20 {
		if err := series(bad); !errors.Is(err, errFeedEmpty) {
			t.Fatal("bad tile alone", err)
		}
	}
	if paused() {
		t.Fatal("one bad tile paused the feed")
	}
	if err := series(good); err != nil {
		t.Fatal(err)
	}
	refuse := func(roots []string, pause time.Duration) {
		t.Helper()
		for i, root := range roots[:feedEmptyTrip-1] {
			id := root + ":5m"
			want := errFeedEmpty
			if i == 0 {
				want = errNoBars
			}
			if err := series(id); !errors.Is(err, want) {
				t.Fatal("empty answer", i, err)
			}
			if negative := redis.Exists(physicalCacheKey(feedNegativeKey(input(id)))); negative != (i == 0) {
				t.Fatal("negative key inside the streak", i, negative)
			}
			// Another call's answer, empty or with bars, leaves the streak as it was; a never-seen root is negative-cached.
			unknown := fmt.Sprintf("NYSE:ZZ%s%d:5m", strings.ReplaceAll(root, ":", ""), i)
			if err := other(unknown); !errors.Is(err, errNoBars) || !redis.Exists(physicalCacheKey(feedNegativeKey(input(unknown)))) {
				t.Fatal("unknown root", unknown, err)
			}
			if err := other(good); err != nil {
				t.Fatal("future outside the series pass", err)
			}
		}
		if paused() {
			t.Fatal("paused before the eighth root")
		}
		if err := series(roots[feedEmptyTrip-1] + ":5m"); err != core.ErrSourceCooldown {
			t.Fatal("eighth root", err)
		}
		if ttl := redis.TTL(physicalCacheKey(feedPausedKey)); ttl != pause {
			t.Fatal("pause", ttl, pause)
		}
		if redis.Exists(physicalCacheKey(feedNegativeKey(input(roots[0] + ":5m")))) {
			t.Fatal("streak negative key kept after the trip")
		}
		before := len(calls)
		if err := series(good); err != core.ErrSourceCooldown || len(calls) != before {
			t.Fatal("paused feed called", err)
		}
		*now = now.Add(pause)
		redis.FastForward(pause)
	}
	refuse(tileSeriesRoots[0:8], 5*time.Minute)
	refuse(tileSeriesRoots[8:16], 10*time.Minute)
	if err := series(good); err != nil {
		t.Fatal(err)
	}
	refuse(tileSeriesRoots[16:24], 20*time.Minute)
	// Empty answers outside the series pass alone never pause, from unknown roots or tile roots.
	for i := range feedEmptyTrip + 2 {
		if err := other(fmt.Sprint("NYSE:ZZONLY", i, ":5m")); !errors.Is(err, errNoBars) {
			t.Fatal("unknown root", i, err)
		}
		if err := other(tileSeriesRoots[40+i] + ":5m"); err == nil {
			t.Fatal("tile root outside the series pass answered bars", i)
		}
	}
	if paused() {
		t.Fatal("answers outside the series pass paused the feed")
	}
}

// A signed-in reader can register any number of roots and intervals that pass the regex. Their empty answers keep
// the hour-long negative path and never pause the feed, even for roots that returned bars on 1M first (feed:seen),
// so the futures keep being fetched.
func TestFeedEmptyIgnoresRegisteredRoots(t *testing.T) {
	t.Parallel() // its own store and clock; the heavy tile tests overlap
	for _, seen := range []bool{false, true} {
		t.Run(fmt.Sprint("seen_on_1M=", seen), func(t *testing.T) {
			var now *time.Time
			empties := map[string]int{}
			futures := 0
			s, redis, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "sidecar.test" {
					return htmlResponse("unexpected", 500), nil
				}
				q := r.URL.Query()
				if strings.HasPrefix(q.Get("symbol"), "ZZBOGUS") && q.Get("interval") != "1M" {
					empties[q.Get("symbol")]++
					return emptyHistory(r), nil
				}
				if defaultRoot(barInput{q.Get("symbol"), q.Get("exchange"), "", 0}) {
					futures++
				}
				return bytesResponse(shortBarsBody(t, q.Get("interval"), *now)), nil
			})
			now = clock
			*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
			s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
			mux := http.NewServeMux()
			s.Register(mux)
			ctx := context.Background()
			// Fresh tiles keep the series passes to the futures this test watches.
			index := ohlcvIndex{}
			for _, id := range tileSeriesIDs {
				index[id] = seriesEntry{At: iso(*now), N: seriesKeep, LastT: now.Unix()}
			}
			sharedDaily(t, s, "index", index)
			register := func(interval string) {
				for i := range 10 {
					r := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/bars?exchange=NYSE&symbol=ZZBOGUS%d&interval=%s", i, interval), nil)
					mux.ServeHTTP(httptest.NewRecorder(), r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"})))
				}
			}
			registered := 10
			if seen {
				register("1M")
				s.refreshScheduledPublic(ctx)
				if !redis.Exists(physicalCacheKey(feedSeenKey(barInput{"ZZBOGUS0", "NYSE", "1M", 0}))) {
					t.Fatal("1M bars did not mark the root seen")
				}
				registered = 20
			}
			register("5m")
			if ids := s.publicEntries(ctx, kindBars, nil); len(ids) != registered {
				t.Fatal("registry", ids)
			}
			// 70 minutes of 10-minute registry retries, past the hour-long negative keys.
			for pass := range 8 {
				s.refreshScheduledPublic(ctx)
				before := futures
				s.syncSeriesOHLCV(ctx)
				if redis.Exists(physicalCacheKey(feedPausedKey)) {
					t.Fatal("registered roots paused the feed", pass, empties)
				}
				if futures == before {
					t.Fatal("futures series not fetched", pass)
				}
				*now = now.Add(10 * time.Minute)
				redis.FastForward(10 * time.Minute)
			}
			if len(empties) != 10 || empties["ZZBOGUS0"] < 2 {
				t.Fatal("registered roots not retried", empties)
			}
		})
	}
}

// A running streak moves only on series-pass answers: a tile root on an interval it is not scheduled on, and a
// registered root that answers bars, both read through the registry, neither advance nor reset it.
func TestFeedEmptyStreakIgnoresRegistryAnswers(t *testing.T) {
	var now *time.Time
	s, redis, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("symbol") == "ZZBARS" {
			return bytesResponse(tileBarsBody(t, "5m", *now)), nil
		}
		return emptyHistory(r), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	mux := http.NewServeMux()
	s.Register(mux)
	ctx := context.Background()
	register := func(path string) {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		mux.ServeHTTP(httptest.NewRecorder(), r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"})))
	}
	streak := func() []string {
		var v feedEmptyStreak
		_, _ = s.store().Get(ctx, feedEmptyKey, &v)
		return v.Roots
	}
	if _, err := s.refreshSeries(ctx, tileSeriesIDs[0], seriesEntry{}); !errors.Is(err, errNoBars) {
		t.Fatal("first tile", err)
	}
	want := []string{tileSeriesRoots[0]}
	if !slices.Equal(streak(), want) {
		t.Fatal("streak", streak())
	}
	for i, root := range tileSeriesRoots[1:11] {
		parts := strings.Split(root, ":")
		register("/api/bars?exchange=" + parts[0] + "&symbol=" + parts[1] + "&interval=" + []string{"2h", "1M"}[i%2])
	}
	s.refreshScheduledPublic(ctx)
	if got := streak(); !slices.Equal(got, want) || redis.Exists(physicalCacheKey(feedPausedKey)) {
		t.Fatal("tile roots on other intervals moved the streak", got)
	}
	register("/api/bars?exchange=NYSE&symbol=ZZBARS&interval=5m")
	s.refreshScheduledPublic(ctx)
	if saved := s.publicSnapshot(ctx, kindBars, "NYSE:ZZBARS:5m"); saved == nil {
		t.Fatal("registered root not fetched")
	}
	if got := streak(); !slices.Equal(got, want) {
		t.Fatal("registered bars reset the streak", got)
	}
}

// refusalFixture is a throttle that admits the default futures and answers every other root empty.
func refusalFixture(t *testing.T, refused func(root string) bool) (*Service, *miniredis.Miniredis, *time.Time) {
	t.Helper()
	var now *time.Time
	s, redis, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if refused(callRoot(r)) {
			return emptyHistory(r), nil
		}
		return bytesResponse(shortBarsBody(t, r.URL.Query().Get("interval"), *now)), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	return s, redis, now
}

func notFuture(root string) bool {
	return !slices.Contains(futuresSeries, root)
}

// The futures run first after every pause and answer; the tiles are refused. The pause still doubles,
// keeps its count through a 60-minute pause and starts again at 5 minutes 2 hours after the last trip.
func TestFeedEmptyPauseDoublesWhileFuturesAnswer(t *testing.T) {
	s, redis, now := refusalFixture(t, notFuture)
	ctx := context.Background()
	pass := func(round int, pause time.Duration) {
		t.Helper()
		s.syncSeriesOHLCV(ctx)
		if ttl := redis.TTL(physicalCacheKey(feedPausedKey)); ttl != pause {
			t.Fatal("pause", round, ttl, pause)
		}
		*now = now.Add(pause)
		redis.FastForward(pause)
	}
	for round, minutes := range []time.Duration{5, 10, 20, 40, 60, 60} {
		pass(round, minutes*time.Minute)
	}
	*now = now.Add(61 * time.Minute)
	redis.FastForward(61 * time.Minute)
	pass(6, 5*time.Minute)
}

// A tripped streak lifts what its refused answers charged: no negative flag, no hour-long retry, no
// failure count toward the 24 h backoff. A tile that fails on its own still reaches the 24 h backoff.
func TestFeedEmptyTripRollsBackTileCharges(t *testing.T) {
	s, redis, now := refusalFixture(t, notFuture)
	ctx := context.Background()
	for round := range 8 {
		s.syncSeriesOHLCV(ctx)
		pause := redis.TTL(physicalCacheKey(feedPausedKey))
		if pause <= 0 {
			t.Fatal("refusal did not pause", round)
		}
		index := s.seriesIndex(ctx)
		for _, id := range tileSeriesIDs {
			if entry := index[id]; entry.Fails != 0 || entry.Negative || entry.RetryAt != "" {
				t.Fatal("refused tile charged after the trip", round, id, entry)
			}
		}
		*now = now.Add(pause)
		redis.FastForward(pause)
	}
	bad := tileSeriesRoots[0]
	s, redis, now = refusalFixture(t, func(root string) bool { return root == bad })
	id := bad + ":5m"
	for i := range 6 {
		s.syncSeriesOHLCV(ctx, id)
		entry := s.seriesIndex(ctx)[id]
		if entry.Fails != i+1 {
			t.Fatal("bad tile fails", i, entry)
		}
		if i == 5 && parseISO(entry.RetryAt).Sub(*now) != 24*time.Hour {
			t.Fatal("bad tile did not back off a day", entry)
		}
		redis.FastForward(parseISO(entry.RetryAt).Sub(*now))
		*now = parseISO(entry.RetryAt)
	}
}

// Ten dead tile roots (empty on every interval) ahead of twenty healthy ones in sectors order. The first pass knows
// nothing and trips on the dead roots; after that a root with an empty answer sorts behind the healthy tiles, so
// they fill with no further trip. Trips roll back the dead series' failures but never their Empties, so they reach
// the 24 h backoff; after the fill the test lifts them to one answer short of the limit instead of simulating the
// day it takes (TestTileSeriesFullRefusalKeepsTilesRetrying runs a day).
func TestTileSeriesDeadTilesBackOffBehindHealthy(t *testing.T) {
	t.Parallel() // its own store and clock; the heavy tile tests overlap
	dead, healthy := []string{}, []string{}
	for i, root := range tileSeriesRoots[:30] {
		for _, tf := range tileTimeframes {
			if i < 10 {
				dead = append(dead, root+":"+tf)
			} else {
				healthy = append(healthy, root+":"+tf)
			}
		}
	}
	s, redis, now := refusalFixture(t, func(root string) bool { return slices.Contains(dead, root+":5m") })
	ctx := context.Background()
	// The other tiles are fresh, so only these 30 roots are due at first.
	index := ohlcvIndex{}
	for _, id := range tileSeriesIDs[90:] {
		index[id] = seriesEntry{At: iso(*now), N: seriesKeep, LastT: now.Unix()}
	}
	sharedDaily(t, s, "index", index)
	start := *now
	trips, filled, settled, empties := 0, -1, map[string]int{}, map[string]int{}
	pass := 0
	for ; len(settled) < len(dead); pass++ {
		if pass > 120 {
			t.Fatal("dead tiles never backed off a day", len(settled), trips)
		}
		s.syncSeriesOHLCV(ctx)
		index := s.seriesIndex(ctx)
		pause := redis.TTL(physicalCacheKey(feedPausedKey))
		if pause > 0 {
			trips++
		}
		for _, id := range dead {
			entry := index[id]
			if entry.Empties < empties[id] {
				t.Fatal("a trip rolled back Empties", id, entry, empties[id])
			}
			empties[id] = entry.Empties
			retry := parseISO(entry.RetryAt).Sub(*now)
			if _, ok := settled[id]; !ok && retry > 23*time.Hour {
				settled[id] = entry.Empties
			} else if !ok && entry.Empties >= tileDeadEmpties {
				t.Fatal("dead tile at the empty limit without the daily backoff", id, entry, retry)
			}
		}
		if filled < 0 && !slices.ContainsFunc(healthy, func(id string) bool { return index[id].N == 0 }) {
			filled = pass
			if trips > 1 {
				t.Fatal("dead tiles tripped the brake again before the healthy tiles filled", trips, pass)
			}
			for _, id := range dead {
				entry := index[id]
				entry.Empties = tileDeadEmpties - 1
				index[id] = entry
				empties[id] = entry.Empties
			}
			sharedDaily(t, s, "index", index)
		}
		step := max(pause, time.Minute)
		*now = now.Add(step)
		redis.FastForward(step)
	}
	t.Logf("healthy_filled_pass=%d dead_backed_off_pass=%d minutes=%.0f trips=%d empties_at_backoff=%v", filled, pass, now.Sub(start).Minutes(), trips, slices.Sorted(maps.Values(settled)))
}

// A first fill under full refusal must not back off the universe: every tile answers empty for a simulated day
// of passes and trips. Each trip charges at most seven tiles and charged tiles sort behind, so the refusal spreads
// across the 534 tiles and none comes near the empty limit.
func TestTileSeriesFullRefusalKeepsTilesRetrying(t *testing.T) {
	t.Parallel() // its own store and clock; the heavy tile tests overlap
	s, redis, now := refusalFixture(t, notFuture)
	ctx := context.Background()
	start := *now
	passes, trips := 0, 0
	for now.Sub(start) < 24*time.Hour {
		s.syncSeriesOHLCV(ctx)
		passes++
		pause := redis.TTL(physicalCacheKey(feedPausedKey))
		if pause > 0 {
			trips++
		}
		step := max(pause, time.Minute)
		*now = now.Add(step)
		redis.FastForward(step)
	}
	// A day-long backoff set at any point of the run would still lie ahead of the clock here.
	most, charged, index := 0, 0, s.seriesIndex(ctx)
	for _, id := range tileSeriesIDs {
		entry := index[id]
		if retry := parseISO(entry.RetryAt).Sub(*now); retry > time.Hour {
			t.Fatal("refused tile backed off", id, entry, retry)
		}
		most = max(most, entry.Empties)
		if entry.Empties > 0 {
			charged++
		}
	}
	t.Logf("passes=%d trips=%d max_empties=%d tiles_charged=%d", passes, trips, most, charged)
	if trips == 0 || most > 3 {
		t.Fatal("empties under full refusal", trips, most)
	}
}

// Twelve tile calls a pass at most; a failed cold future goes first and a failed owner series still runs.
func TestTileSeriesCapKeepsFuturesAndOwnerSeries(t *testing.T) {
	var now *time.Time
	calls := []string{}
	bodies := map[string][]byte{}
	s, _, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		calls = append(calls, callRoot(r)+":"+q.Get("interval"))
		return bytesResponse(bodies[q.Get("interval")]), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	for _, tf := range storedTimeframes {
		bodies[tf] = tileBarsBody(t, tf, *now)
	}
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	rows := [][2]string{{"ZZ01!", "CME_MINI"}}
	future, owner := "CME_MINI:MES1!:5m", "CME_MINI:ZZ01!:5m"
	failed := seriesEntry{Fails: 1, RetryAt: iso(*now)}
	sharedDaily(t, s, "index", ohlcvIndex{"watchlist": seriesEntry{Watchlist: rows, VerifiedRoots: rootNames(rows)}, future: failed, owner: failed})
	s.syncSeriesOHLCV(ctx)
	firstTile := slices.IndexFunc(calls, tileSeries)
	tiles := len(slices.DeleteFunc(slices.Clone(calls), func(id string) bool { return !tileSeries(id) }))
	if tiles != tileCallsPerPass {
		t.Fatal("tile calls per pass", tiles, calls)
	}
	if at := slices.Index(calls, future); at < 0 || at > firstTile {
		t.Fatal("failed cold future waited behind the tile fill", at, firstTile, calls)
	}
	for _, id := range seriesIDsFrom(s.seriesIndex(ctx)) {
		if !tileSeries(id) && !slices.Contains(calls, id) {
			t.Fatal("futures or owner series skipped by the tile cap", id, calls)
		}
	}
}

// A tile stores only closed bars; futures keep the forming one.
func TestTileSeriesDropFormingBars(t *testing.T) {
	var now *time.Time
	s, _, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		return bytesResponse(tileBarsBody(t, r.URL.Query().Get("interval"), *now)), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 14, 3, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	forming := time.Date(2026, 10, 26, 14, 0, 0, 0, marketLocation)
	for _, tf := range tileTimeframes {
		tile, future := "NASDAQ:NVDA:"+tf, "CME_MINI:MES1!:"+tf
		s.syncSeriesOHLCV(ctx, tile)
		s.syncSeriesOHLCV(ctx, future)
		saved, _ := s.storedSeries(ctx, ohlcvPrefix+tile)
		if len(saved.T) == 0 || saved.T[len(saved.T)-1] != forming.Add(-timeframeDuration(tf)).Unix() {
			t.Fatal("tile kept a forming bar", tf, saved.T[len(saved.T)-1:])
		}
		if entry := s.seriesIndex(ctx)[tile]; entry.LastT != saved.T[len(saved.T)-1] {
			t.Fatal("tile index", tf, entry)
		}
		if saved, _ = s.storedSeries(ctx, ohlcvPrefix+future); len(saved.T) == 0 || saved.T[len(saved.T)-1] != forming.Unix() {
			t.Fatal("future lost its forming bar", tf)
		}
	}
}

// Stock sessions open at 9:30, so 1h bars sit on the half hour. At 14:40 ET the 14:30 1h and 15m bars
// are still forming and stay out, while the 5m bar to 14:40 is closed and stays in.
func TestTileSeriesDropFormingHalfHourBars(t *testing.T) {
	last := map[string]time.Time{
		"5m":  time.Date(2026, 10, 26, 14, 40, 0, 0, marketLocation),
		"15m": time.Date(2026, 10, 26, 14, 30, 0, 0, marketLocation),
		"1h":  time.Date(2026, 10, 26, 14, 30, 0, 0, marketLocation),
	}
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		tf := r.URL.Query().Get("interval")
		bars := []any{}
		for i := range 10 {
			bars = append(bars, M{"time": iso(last[tf].Add(-time.Duration(9-i) * timeframeDuration(tf))), "open": 150.0, "high": 151.0, "low": 149.0, "close": 150.5, "volume": 1000.0})
		}
		return jsonResponse(M{"bars": bars}), nil
	})
	*now = time.Date(2026, 10, 26, 14, 40, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	for tf, want := range map[string]time.Time{"5m": last["5m"].Add(-5 * time.Minute), "15m": last["15m"].Add(-15 * time.Minute), "1h": last["1h"].Add(-time.Hour)} {
		tile := "NASDAQ:NVDA:" + tf
		s.syncSeriesOHLCV(ctx, tile)
		saved, _ := s.storedSeries(ctx, ohlcvPrefix+tile)
		if len(saved.T) != 9 || saved.T[len(saved.T)-1] != want.Unix() {
			t.Fatal("forming half-hour bar", tf, len(saved.T), time.Unix(saved.T[len(saved.T)-1], 0).In(marketLocation))
		}
	}
}

// A failing tile retries within 5 min, doubling to the hourly cap, then once a day after six failures.
func TestTileSeriesBadTileBacksOffADay(t *testing.T) {
	var now *time.Time
	empty := true
	s, _, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if empty {
			return emptyHistory(r), nil
		}
		return bytesResponse(tileBarsBody(t, "5m", *now)), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	id := "NASDAQ:NVDA:5m"
	if err := s.store().SetShared(ctx, feedSeenKey(barInput{"NVDA", "NASDAQ", "", 0}), true, ohlcvTTL); err != nil {
		t.Fatal(err)
	}
	entry := seriesEntry{}
	for i, want := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, 24 * time.Hour, 24 * time.Hour} {
		var err error
		if entry, err = s.refreshSeries(ctx, id, entry); !errors.Is(err, errFeedEmpty) {
			t.Fatal(i, err)
		}
		if got := parseISO(entry.RetryAt).Sub(s.now()); entry.Fails != i+1 || entry.Empties != i+1 || got != want {
			t.Fatal("tile backoff", entry.Fails, got, want)
		}
		if ready, _ := s.seriesDue(ctx, id, entry); ready {
			t.Fatal("backed-off tile due")
		}
		*now = parseISO(entry.RetryAt)
	}
	empty = false
	entry, err := s.refreshSeries(ctx, id, entry)
	if err != nil || entry.Fails != 0 || entry.Empties != 0 || entry.RetryAt != "" || entry.N == 0 {
		t.Fatal("success did not clear the backoff", err, entry)
	}
}

// Each pass logs the failing tile series, at most 20 ids, so a wrong exchange in sectors.ts shows up.
func TestTileSeriesFailingSummaryLog(t *testing.T) {
	logs := captureLogs(t)
	var now *time.Time
	s, _, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		return bytesResponse(tileBarsBody(t, r.URL.Query().Get("interval"), *now)), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	s.syncSeriesOHLCV(ctx)
	if lines := logs("ohlcv_tile_series_failing"); len(lines) != 0 {
		t.Fatal("summary logged without failing tiles", lines)
	}
	index := s.seriesIndex(ctx)
	failing := tileSeriesIDs[500:]
	for _, id := range failing {
		index[id] = seriesEntry{Fails: 6, RetryAt: iso(now.Add(24 * time.Hour))}
	}
	sharedDaily(t, s, "index", index)
	*now = now.Add(time.Minute)
	s.syncSeriesOHLCV(ctx)
	lines := logs("ohlcv_tile_series_failing")
	if len(lines) != 1 || n(lines[0]["count"]) != float64(len(failing)) || len(arr(lines[0]["ids"])) != 20 || arr(lines[0]["ids"])[0] != failing[0] {
		t.Fatal("failing summary", lines)
	}
}

// A tile's public kick slot follows its 12 h cadence, not the timeframe's.
func TestTileSeriesKickSlot(t *testing.T) {
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { return htmlResponse("unexpected", 500), nil })
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	p, slot, series := s.kickProvider(context.Background(), "NASDAQ:NVDA:5m")
	if !series || p.kind != "ohlcv-series" || slot != publicSlot(*now, 12*time.Hour) {
		t.Fatal("tile kick slot", series, p.kind, slot)
	}
}

func TestTileSeriesSignedInStoreReads(t *testing.T) {
	calls := 0
	s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("unexpected", 500), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	mux := http.NewServeMux()
	s.Register(mux)
	full := mergeSeries(ohlcvSeries{}, M{"bars": barsJSON(t, tileBarsBody(t, "1h", *now)), "source": "TradingView"}, seriesKeep, *now, false)
	short := mergeSeries(ohlcvSeries{}, M{"bars": barsJSON(t, tileBarsBody(t, "15m", *now))[500:], "source": "TradingView"}, seriesKeep, *now, false)
	sharedDaily(t, s, "NASDAQ:NVDA:1h", full)
	sharedDaily(t, s, "NYSE:TSM:15m", short)
	before := redis.Keys()
	code, v := signedRequest(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1h&nBars=300")
	if code != 200 || len(arr(v["bars"])) != 300 || v["cached"] != true || v["partial"] != false || v["stale"] != false || v["fetchedAt"] != full.UpdatedAt || int64(n(v["slot"])) != seriesSlot("NASDAQ:NVDA:1h", *now) || v["source"] != "TradingView" {
		t.Fatal("filled tile", code, v["code"], v["partial"], v["stale"])
	}
	code, v = signedRequest(t, mux, "/api/bars?symbol=TSM&exchange=NYSE&interval=15m&nBars=300")
	if code != 200 || len(arr(v["bars"])) != 100 || v["partial"] != true {
		t.Fatal("partial tile", code, len(arr(v["bars"])), v["partial"])
	}
	code, v = signedRequest(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=5m&nBars=300")
	if code != 503 || v["code"] != "SNAPSHOT_PENDING" || n(v["retryAfterSeconds"]) != kickedRetrySeconds || len(s.kicks) != 1 {
		t.Fatal("unfilled tile kicks a refresh", code, v)
	}
	// 13 h later a tile is within twice its 12 h cadence (a futures 1h series would be stale); 25 h later it is stale.
	*now = now.Add(13 * time.Hour)
	if _, v = signedRequest(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1h&nBars=300"); v["stale"] != false {
		t.Fatal("tile stale within its cadence", v["stale"])
	}
	*now = now.Add(12 * time.Hour)
	if _, v = signedRequest(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1h&nBars=300"); v["stale"] != true {
		t.Fatal("stale tile", v["stale"])
	}
	if calls != 0 || len(s.kicks) != 1 || !slices.Equal(redis.Keys(), before) {
		t.Fatal("signed-in store read reached upstream, kicked twice or wrote", calls, len(s.kicks))
	}
	if hit, _ := s.store().Get(context.Background(), publicKey("registry", kindBars), nil); hit {
		t.Fatal("signed-in store read registered a tile")
	}
}

// signedRequest is request with a signed-in user attached, as core.Handler does for a valid Bearer.
func signedRequest(t *testing.T, mux http.Handler, target string) (int, M) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"})))
	var v M
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(w.Body.String(), err)
	}
	return w.Code, v
}

func barsJSON(t *testing.T, body []byte) []any {
	t.Helper()
	var value M
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatal(err)
	}
	return arr(value["bars"])
}

// A due tile merges its new bars into the stored ones, capped at the keep, under the 400-day TTL.
func TestTileSeriesRetentionAccumulates(t *testing.T) {
	var s *Service
	requested := []int{}
	s, redis, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		count, _ := strconv.Atoi(r.URL.Query().Get("n_bars"))
		requested = append(requested, count)
		return bytesResponse(tileBarsBody(t, "1h", s.now())), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	id := "NASDAQ:NVDA:1h"
	start := *now
	old := mergeSeries(ohlcvSeries{}, M{"bars": barsJSON(t, tileBarsBody(t, "1h", start.Add(-12*time.Hour))), "source": "TradingView"}, seriesKeep, start.Add(-12*time.Hour), false)
	sharedDaily(t, s, id, old)
	sharedDaily(t, s, "index", ohlcvIndex{id: seriesEntry{At: old.UpdatedAt, N: len(old.T), LastT: old.T[len(old.T)-1], FullAt: old.UpdatedAt}})
	s.syncSeriesOHLCV(ctx, id)
	saved, ok := s.storedSeries(ctx, ohlcvPrefix+id)
	// The 12:00 bar is still forming at 12:00 and stays out; 01:00..11:00 join the stored 600.
	if !ok || len(requested) != 1 || requested[0] != 15 || len(saved.T) != seriesKeep || saved.T[len(saved.T)-1] != start.Truncate(time.Hour).Add(-time.Hour).Unix() || saved.T[0] != old.T[11] {
		t.Fatal("tile merge", requested, len(saved.T))
	}
	if ttl := redis.TTL(physicalCacheKey(ohlcvPrefix + id)); ttl != ohlcvTTL {
		t.Fatal("tile retention", ttl)
	}
	if entry := s.seriesIndex(ctx)[id]; entry.N != seriesKeep || entry.At != iso(s.now()) {
		t.Fatal(entry)
	}
}

// First fill of all 534 tile series at the default 1 s spacing, 12 tile calls a pass at most, with the futures served first throughout.
func TestTileSeriesFillBudgetAndStorage(t *testing.T) {
	t.Parallel() // its own store and clock; the heavy tile tests overlap
	for _, latency := range []time.Duration{time.Second, 3 * time.Second} {
		t.Run(latency.String(), func(t *testing.T) {
			t.Parallel() // each latency has its own store and clock
			var now *time.Time
			var s *Service
			calls := []string{}
			bodies := map[string][]byte{}
			s, redis, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				q := r.URL.Query()
				calls = append(calls, q.Get("exchange")+":"+q.Get("symbol")+":"+q.Get("interval"))
				*now = now.Add(latency)
				return bytesResponse(bodies[q.Get("interval")]), nil
			})
			now = clock
			*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
			for _, tf := range storedTimeframes {
				// Closed bars only, so every tile stores the full 600.
				bodies[tf] = tileBarsBody(t, tf, now.Add(-timeframeDuration(tf)))
			}
			s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
			ctx := context.Background()
			filled := func() int {
				count := 0
				for id, entry := range s.seriesIndex(ctx) {
					if tileSeries(id) && entry.N > 0 {
						count++
					}
				}
				return count
			}
			passes, perPass, tilesPerPass := 0, []int{}, []int{}
			started := *now
			for filled() < 534 {
				if passes > 120 {
					t.Fatal("fill did not finish", filled())
				}
				passStart, before := *now, len(calls)
				index := s.seriesIndex(ctx)
				due := []string{}
				for _, id := range seriesIDsFrom(index) {
					if ready, _ := s.seriesDue(ctx, id, index[id]); ready && !tileSeries(id) {
						due = append(due, id)
					}
				}
				s.syncSeriesOHLCV(ctx)
				batch := calls[before:]
				if len(batch) == 0 || now.Sub(passStart) >= seriesBudget {
					t.Fatal("pass", len(batch), now.Sub(passStart))
				}
				firstTile := slices.IndexFunc(batch, tileSeries)
				for i, id := range batch {
					if !tileSeries(id) && firstTile >= 0 && i > firstTile {
						t.Fatal("futures call after a tile call", passes, batch)
					}
				}
				for _, id := range due {
					if firstTile >= 0 && !slices.Contains(batch[:firstTile], id) {
						t.Fatal("tile fetched while a due futures series waited", passes, id)
					}
				}
				tiles := len(slices.DeleteFunc(slices.Clone(batch), func(id string) bool { return !tileSeries(id) }))
				if tiles > tileCallsPerPass {
					t.Fatal("tile calls over the per-pass cap", passes, tiles)
				}
				perPass = append(perPass, len(batch))
				tilesPerPass = append(tilesPerPass, tiles)
				passes++
				next := passStart.Add(time.Minute)
				redis.FastForward(next.Sub(*now))
				*now = next
			}
			tileCalls, fetched := 0, map[string]bool{}
			for _, id := range calls {
				if tileSeries(id) {
					tileCalls++
					fetched[id] = true
				}
			}
			// A tile filled before its 12 h slot boundary falls inside the fill window refreshes once more.
			rollovers := 0
			for _, id := range tileSeriesIDs {
				if seriesSlot(id, *now) > seriesSlot(id, started) {
					rollovers++
				}
			}
			if len(fetched) != 534 || tileCalls > 534+rollovers {
				t.Fatal("tile calls", len(fetched), tileCalls, rollovers)
			}
			// 534 tiles at 12 a pass need 45 minutely passes; slower calls leave fewer tile calls in a pass.
			if passes < 45 || latency == time.Second && passes != 45 {
				t.Fatal("fill passes", passes)
			}
			keys, bytes, seen := 0, 0, 0
			for _, id := range tileSeriesIDs {
				key := physicalCacheKey(ohlcvPrefix + id)
				value, err := redis.Get(key)
				if err != nil {
					t.Fatal(id, err)
				}
				if ttl := redis.TTL(key); ttl > ohlcvTTL || ttl < ohlcvTTL-now.Sub(started) {
					t.Fatal("tile retention", id, ttl)
				}
				if saved, _ := s.storedSeries(ctx, ohlcvPrefix+id); len(saved.T) != seriesKeep {
					t.Fatal("tile bars", id, len(saved.T))
				}
				keys++
				bytes += len(key) + len(value)
			}
			for _, root := range tileSeriesRoots {
				parts := strings.Split(root, ":")
				key := physicalCacheKey(feedSeenKey(barInput{parts[1], parts[0], "", 0}))
				value, err := redis.Get(key)
				if err != nil {
					t.Fatal(root, err)
				}
				seen += len(key) + len(value)
			}
			indexKey := physicalCacheKey(seriesIndexKey)
			indexValue, _ := redis.Get(indexKey)
			if bytes > 32<<20 {
				t.Fatalf("tile series use %d bytes, over the 32 MB rule", bytes)
			}
			t.Logf("latency=%s tile_series=%d passes=%d minutes=%.0f calls=%d tile_calls=%d slot_rollovers=%d calls_per_pass=%v tile_calls_per_pass=%v", latency, len(tileSeriesIDs), passes, now.Sub(started).Minutes(), len(calls), tileCalls, rollovers, perPass, tilesPerPass)
			t.Logf("tile_keys=%d tile_bytes=%d per_series=%d seen_keys=%d seen_bytes=%d index_bytes=%d", keys, bytes, bytes/keys, len(tileSeriesRoots), seen, len(indexKey)+len(indexValue))
		})
	}
}

// The ohlcv-series freshness row follows the futures and owner lane; fresh 12 h tile entries cannot mask it.
func TestTileSeriesDoNotMaskSeriesFreshness(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) { return htmlResponse("unexpected", 500), nil })
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	s.now = func() time.Time { return now }
	old := now.Add(-time.Hour)
	index := ohlcvIndex{"CME_MINI:MES1!:5m": seriesEntry{At: iso(old), N: 1}, "NASDAQ:NVDA:5m": seriesEntry{At: iso(now), N: 1}}
	if err := s.store().SetShared(context.Background(), seriesIndexKey, index, ohlcvTTL); err != nil {
		t.Fatal(err)
	}
	_, body := request(t, mux, "/api/data-sources")
	for _, raw := range arr(body["sources"]) {
		if row := obj(raw); row["id"] == "ohlcv-series" {
			if row["updatedAt"] != iso(old) || row["stale"] != true {
				t.Fatal(row)
			}
			return
		}
	}
	t.Fatal("missing ohlcv-series row")
}

// Tile intraday bars come from a personal feed session with no entitlements, so only signed-in reads see them;
// futures and daily bars stay public.
func TestTileSeriesIntradaySignedInOnly(t *testing.T) {
	calls := 0
	s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("unexpected", 500), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	mux := http.NewServeMux()
	s.Register(mux)
	stored := func(tf string) ohlcvSeries {
		return mergeSeries(ohlcvSeries{}, M{"bars": barsJSON(t, tileBarsBody(t, tf, *now)), "source": "TradingView"}, seriesKeep, *now, false)
	}
	for _, tf := range tileTimeframes {
		sharedDaily(t, s, "NASDAQ:NVDA:"+tf, stored(tf))
	}
	sharedDaily(t, s, "CME_MINI:MES1!:5m", stored("5m"))
	sharedDaily(t, s, "US:NVDA:1d", mergeSeries(ohlcvSeries{}, M{"bars": barsJSON(t, tileBarsBody(t, "1d", *now))}, seriesKeep, *now, true))
	serve := func(h http.Handler, target, user string) (*httptest.ResponseRecorder, M) {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if user != "" {
			r = r.WithContext(core.WithUser(r.Context(), core.User{ID: user}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var v M
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(w.Body.String(), err)
		}
		return w, v
	}
	anonymous := func(h http.Handler, target string) {
		t.Helper()
		w, v := serve(h, target+"&lang=zh", "")
		if w.Code != 401 || v["code"] != "AUTH_REQUIRED" || v["error"] != "请先登录工作台。" || v["bars"] != nil || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("anonymous tile read", target, w.Code, v, w.Header().Get("Cache-Control"))
		}
	}
	before := redis.Keys()
	for _, tf := range tileTimeframes {
		for _, count := range []string{"300", "1000"} {
			anonymous(mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval="+tf+"&nBars="+count)
		}
	}
	if calls != 0 || len(s.kicks) != 0 || !slices.Equal(redis.Keys(), before) {
		t.Fatal("anonymous tile read reached upstream, kicked or wrote", calls, len(s.kicks), len(redis.Keys())-len(before))
	}
	for _, tf := range tileTimeframes {
		target := "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=" + tf + "&nBars=300"
		w, v := serve(mux, target, "alice")
		if w.Code != 200 || len(arr(v["bars"])) != 300 || w.Header().Get("Cache-Control") != "private, no-store" || !slices.Contains(w.Header().Values("Vary"), "Authorization") {
			t.Fatal("signed-in tile read", tf, w.Code, len(arr(v["bars"])), w.Header())
		}
		// The same URL read anonymously right after, directly and behind the shared snapshot cache wrapper.
		anonymous(mux, target)
		anonymous(s.publicRead(s.bars), target)
	}
	w, v := serve(mux, "/api/bars?symbol=MES1!&exchange=CME_MINI&interval=5m&nBars=300", "")
	if w.Code != 200 || len(arr(v["bars"])) != 300 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("anonymous futures read", w.Code, v["code"], w.Header().Get("Cache-Control"))
	}
	w, v = serve(mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1d&nBars=200", "")
	if w.Code != 200 || len(arr(v["bars"])) != 200 {
		t.Fatal("anonymous tile daily read", w.Code, v["code"])
	}
}
