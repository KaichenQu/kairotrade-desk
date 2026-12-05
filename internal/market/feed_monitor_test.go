package market

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// feedMonitorFixture serves a fake feed; tick runs one check a minute.
type feedMonitorFixture struct {
	s            *Service
	redis        *miniredis.Miniredis
	now          *time.Time
	health       M
	healthStatus int
	monitor      *feedMonitor
}

func newFeedMonitorFixture(t *testing.T) *feedMonitorFixture {
	t.Helper()
	f := &feedMonitorFixture{health: M{"status": "ok", "state": "ok"}, healthStatus: 200}
	f.s, f.redis, f.now = dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/health" {
			if f.healthStatus != 200 {
				return htmlResponse("down", f.healthStatus), nil
			}
			return jsonResponse(f.health), nil
		}
		return htmlResponse("down", 500), nil
	})
	f.s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	f.monitor = f.s.newFeedMonitor(context.Background())
	return f
}

func (f *feedMonitorFixture) tick(minutes int) {
	for range minutes {
		f.s.checkFeed(context.Background(), f.monitor)
		*f.now = f.now.Add(time.Minute)
	}
}

func (f *feedMonitorFixture) active(name string) bool {
	return slices.Contains(f.s.app.ActiveAlerts(), name)
}

// fail makes one history call that finds the feed unavailable.
func (f *feedMonitorFixture) fail(t *testing.T) {
	t.Helper()
	f.redis.Del(physicalCacheKey(feedPausedKey))
	if _, err := f.s.loadFeedBars(context.Background(), barInput{"MES1!", "CME_MINI", "5m", 5}); err == nil {
		t.Fatal("failed call answered")
	}
}

func TestFeedAlertAfterFifteenUnhealthyMinutesClearsOnFirstHealthyCheck(t *testing.T) {
	f := newFeedMonitorFixture(t)
	for name, trouble := range map[string]func(){
		"degraded":    func() { f.health["state"] = "degraded" },
		"unreachable": func() { f.healthStatus = 503 },
		"history":     func() { f.fail(t) },
	} {
		for minute := range 16 {
			trouble()
			f.s.checkFeed(context.Background(), f.monitor)
			if f.active("feed") != (minute == 15) {
				t.Fatal(name, minute, f.s.app.ActiveAlerts())
			}
			*f.now = f.now.Add(time.Minute)
		}
		f.health["state"], f.healthStatus = "ok", 200
		f.redis.Del(physicalCacheKey(feedPausedKey))
		*f.now = f.now.Add(feedFailRecent)
		f.tick(1)
		if f.active("feed") {
			t.Fatal(name, "first healthy check kept the alert")
		}
	}
}

// A long history outage cycles the pause: the lanes pause, resume with failing calls (here after the check of that
// minute, the worst order) and pause again, while /health reads ok.
func TestFeedAlertKeepsItsClockAcrossPauseCycles(t *testing.T) {
	f := newFeedMonitorFixture(t)
	failing := func() {
		for range 3 {
			if _, err := f.s.loadFeedBars(context.Background(), barInput{"MES1!", "CME_MINI", "5m", 5}); err == nil {
				t.Fatal("failed call answered")
			}
		}
		if !f.redis.Exists(physicalCacheKey(feedPausedKey)) {
			t.Fatal("failing calls did not pause the feed")
		}
	}
	failing()
	start := *f.now
	resumed := 0
	for minute := range 20 {
		*f.now = start.Add(time.Duration(minute) * time.Minute)
		f.s.checkFeed(context.Background(), f.monitor)
		if f.active("feed") != (minute >= 15) {
			t.Fatal(minute, f.s.app.ActiveAlerts())
		}
		if !f.redis.Exists(physicalCacheKey(feedPausedKey)) {
			resumed++
			failing()
		}
		f.redis.FastForward(time.Minute)
	}
	if resumed < 2 {
		t.Fatal("the pause never cycled", resumed)
	}
}

func TestFeedAlertForgetsOneOldFailure(t *testing.T) {
	f := newFeedMonitorFixture(t)
	f.fail(t)
	for range 16 {
		f.tick(1)
		if f.active("feed") {
			t.Fatal("one failure then quiet minutes alerted")
		}
	}
}

// A feed that restarts itself after ten degraded minutes reads healthy for a few minutes after each start, so the
// feed alert never reaches 15 minutes; the restart count catches the loop. One deploy never alerts.
func TestFeedRestartsAlertOnARestartLoopNotOnOneDeploy(t *testing.T) {
	f := newFeedMonitorFixture(t)
	f.health["startedAt"] = "2026-10-23T20:00:00Z"
	f.tick(3)
	f.health["startedAt"] = "2026-10-23T20:33:00Z"
	f.tick(int(feedRestartWindow / time.Minute))
	if len(f.s.app.ActiveAlerts()) != 0 {
		t.Fatal("one deploy alerted", f.s.app.ActiveAlerts())
	}
	for cycle := range 8 {
		f.health["startedAt"], f.health["state"] = fmt.Sprint("2026-10-23T22:", 10+cycle, ":00Z"), "starting"
		for range 3 {
			f.tick(1)
			if f.active("feed") {
				t.Fatal("feed alert inside the loop")
			}
		}
		f.health["state"] = "degraded"
		for range 10 {
			f.tick(1)
			if f.active("feed") {
				t.Fatal("feed alert inside the loop")
			}
		}
		if f.active("feedRestarts") != (cycle >= 2) {
			t.Fatal("restart loop", cycle, f.s.app.ActiveAlerts())
		}
	}
	f.health["state"] = "ok"
	f.tick(int(feedRestartWindow / time.Minute))
	if f.active("feedRestarts") {
		t.Fatal("restarts older than the window kept the alert")
	}
}

// A loop slow enough that each cycle's feed alert stays short, restarting once an hour.
func TestFeedRestartsAlertOnAnHourlyLoop(t *testing.T) {
	f := newFeedMonitorFixture(t)
	for hour := range 3 {
		f.health["startedAt"] = fmt.Sprint("2026-10-23T", 20+hour, ":00:00Z")
		f.tick(60)
		if f.active("feedRestarts") {
			t.Fatal("alert before the third restart", hour)
		}
	}
	f.health["startedAt"] = "2026-10-23T23:00:00Z"
	f.tick(1)
	if !f.active("feedRestarts") {
		t.Fatal("restarts at 0, 60 and 120 minutes did not alert")
	}
}

// The API restarts on every deploy: a new monitor on the same store keeps the restarts and the last startedAt.
func TestFeedRestartsSurviveAnAPIRestart(t *testing.T) {
	f := newFeedMonitorFixture(t)
	for i := range 3 {
		f.health["startedAt"] = fmt.Sprint("2026-10-23T20:0", i, ":00Z")
		f.tick(10)
	}
	f.monitor = f.s.newFeedMonitor(context.Background())
	f.s.app.SetAlert("feedRestarts", false)
	f.tick(10)
	if f.active("feedRestarts") {
		t.Fatal("the restarted API counted the current startedAt as a restart")
	}
	f.health["startedAt"] = "2026-10-23T20:03:00Z"
	f.tick(1)
	if !f.active("feedRestarts") {
		t.Fatal("two restarts before the API restart were lost")
	}
}

func TestFeedAlertIgnoresOneSymbolWithoutDataAndIdlesWithoutFeed(t *testing.T) {
	healthCalls := 0
	s, _, _ := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/health" {
			healthCalls++
			return jsonResponse(M{"status": "ok"}), nil
		}
		return emptyHistory(r), nil
	})
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	if _, err := s.loadFeedBars(context.Background(), barInput{"MES1!", "CME_MINI", "5m", 5}); err == nil {
		t.Fatal("empty answer returned bars")
	}
	if s.feedFailAt.Load() != 0 {
		t.Fatal("one symbol without data counted as a feed failure")
	}
	delete(s.app.Env, "TV_SERVICE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s.RunFeedMonitor(ctx)
	if healthCalls != 0 {
		t.Fatal("watched a feed that is not configured")
	}
}

func TestFeedRecoveryWakesBackedOffSeries(t *testing.T) {
	history := 500
	var now *time.Time
	s, redis, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if history != 200 {
			return htmlResponse("down", history), nil
		}
		return bytesResponse(tileBarsBody(t, r.URL.Query().Get("interval"), *now)), nil
	})
	now = clock
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	ctx := context.Background()
	future, tile, unknown, dead := "CME_MINI:MES1!:5m", tileSeriesRoots[3]+":1h", tileSeriesRoots[4]+":1h", tileSeriesRoots[5]+":1h"
	day, hour := iso(now.Add(24*time.Hour)), iso(now.Add(time.Hour))
	sharedDaily(t, s, "index", ohlcvIndex{
		future:  {Fails: 5, RetryAt: hour},
		tile:    {Fails: 6, Empties: 3, RetryAt: day},
		unknown: {Fails: 1, Negative: true, RetryAt: hour},
		dead:    {Fails: 2, Empties: tileDeadEmpties, RetryAt: day},
	})
	in := barInput{"MES1!", "CME_MINI", "5m", 5}
	for range 3 {
		_, _ = s.loadFeedBars(ctx, in)
	}
	if !redis.Exists(physicalCacheKey(feedOutageKey)) || !redis.Exists(physicalCacheKey(feedPausedKey)) {
		t.Fatal("pause marked no outage", redis.Keys())
	}
	index := s.seriesIndex(ctx)
	s.applyFeedRecovery(ctx, index)
	if index[future].RetryAt != hour {
		t.Fatal("woken before the feed answered with bars")
	}
	redis.Del(physicalCacheKey(feedPausedKey))
	history = 200
	if _, err := s.loadFeedBars(ctx, in); err != nil {
		t.Fatal(err)
	}
	if redis.Exists(physicalCacheKey(feedOutageKey)) || !redis.Exists(physicalCacheKey(feedRecoveredKey)) {
		t.Fatal("answer with bars kept the outage", redis.Keys())
	}
	// The series pass applies the recovery: a woken series is fetched or waits due with no retry time.
	s.syncSeriesOHLCV(ctx)
	index = s.seriesIndex(ctx)
	for _, id := range []string{future, tile} {
		if index[id].RetryAt != "" {
			t.Fatal("backed-off series not woken", id, index[id])
		}
	}
	if index[future].Fails != 0 || index[future].N == 0 {
		t.Fatal("woken future not fetched", index[future])
	}
	if !index[unknown].Negative || index[unknown].RetryAt != hour {
		t.Fatal("never-seen root lost its backoff", index[unknown])
	}
	if index[dead].RetryAt != day {
		t.Fatal("dead tile lost its daily retry", index[dead])
	}
	if redis.Exists(physicalCacheKey(feedRecoveredKey)) {
		t.Fatal("recovery applied twice")
	}
}
