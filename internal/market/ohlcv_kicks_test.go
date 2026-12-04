package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestOHLCVKickPendingAuthenticationRateAndAttempt(t *testing.T) {
	calls := 0
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	mux := http.NewServeMux()
	s.Register(mux)
	get := func(user, symbol string) M {
		r := httptest.NewRequest("GET", "/api/bars?exchange=NASDAQ&symbol="+symbol+"&interval=5m", nil)
		if user != "" {
			r = r.WithContext(core.WithUser(r.Context(), core.User{ID: user}))
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 503 {
			t.Fatal(w.Code, w.Body.String())
		}
		var body M
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return body
	}
	anonymous := httptest.NewRecorder()
	mux.ServeHTTP(anonymous, httptest.NewRequest("GET", "/api/bars?exchange=NASDAQ&symbol=ZZANON&interval=5m", nil))
	if anonymous.Code != 401 || len(s.kicks) != 0 {
		t.Fatal(anonymous.Code, anonymous.Body.String())
	}
	for i := range 7 {
		body := get(fmt.Sprint("user", i/2), fmt.Sprint("ZZ", i))
		want := 5
		if i == 6 {
			want = 60
		}
		if n(body["retryAfterSeconds"]) != float64(want) {
			t.Fatal(i, body)
		}
	}
	if len(s.kicks) != 6 || calls != 0 {
		t.Fatal(len(s.kicks), calls)
	}
	id := (<-s.kicks).ID
	s.syncKick(context.Background(), id)
	s.syncKick(context.Background(), id)
	if calls != 1 {
		t.Fatal("duplicate attempt fetched", calls)
	}
	if saved := s.publicSnapshot(context.Background(), kindBars, id); saved == nil {
		t.Fatal("kick did not fetch in same clock")
	}
	*now = now.Add(time.Minute)
	if !s.enqueueKick(core.WithUser(context.Background(), core.User{ID: "alice"}), "NASDAQ:NEXT:5m") {
		t.Fatal("next minute blocked")
	}
	// A full channel drops immediately even when the admission counter has room.
	for len(s.kicks) < cap(s.kicks) {
		s.kicks <- barKick{ID: "NASDAQ:FILL:5m"}
	}
	if s.enqueueKick(core.WithUser(context.Background(), core.User{ID: "alice"}), "NASDAQ:FULL:5m") {
		t.Fatal("full channel accepted")
	}
}

func TestOHLCVKickSeriesAndFailureReservation(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		t.Run(fmt.Sprint(scheduled), func(t *testing.T) {
			calls := 0
			s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { calls++; return htmlResponse("missing", 500), nil })
			*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
			id := "NASDAQ:ZZFAIL:5m"
			if scheduled {
				id = "CME_MINI:MES1!:15m"
			}
			ctx := context.Background()
			s.syncKick(ctx, id)
			s.syncKick(ctx, id)
			if calls != 1 {
				t.Fatal("failure fanned out", calls)
			}
			if scheduled {
				if s.seriesIndex(ctx)[id].Fails != 1 {
					t.Fatal("series failure not indexed")
				}
			} else if ttl := redis.TTL(physicalCacheKey(publicKey(kindBars, id) + ":attempt")); ttl != publicRetryDelay {
				t.Fatal(ttl)
			}
		})
	}
}

func TestOHLCVKickDrainAndCancellation(t *testing.T) {
	var calls atomic.Int32
	s, _, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(M{"bars": []any{seriesBar(time.Now(), 102)}}), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.runKicks(ctx) }()
	user := core.WithUser(ctx, core.User{ID: "alice"})
	if !s.enqueueKick(user, "NASDAQ:ZZNOW:5m") {
		t.Fatal("not enqueued")
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if s.publicSnapshot(ctx, kindBars, "NASDAQ:ZZNOW:5m") != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if calls.Load() != 1 || s.publicSnapshot(context.Background(), kindBars, "NASDAQ:ZZNOW:5m") == nil {
		t.Fatal("drain did not complete")
	}
}

func TestOHLCVShortKickDoesNotBlockLongHistory(t *testing.T) {
	calls := 0
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	*now = time.Date(2026, 10, 26, 12, 15, 0, 0, marketLocation)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	id := "CME_MINI:MES1!:5m"
	s.syncKick(ctx, id)
	if _, ok := s.storedSeries(ctx, ohlcvPrefix+id); !ok {
		t.Fatal("short kick failed")
	}
	s.registerPublic(ctx, registryLongBars, []string{id}, 30)
	s.syncKick(ctx, id)
	s.syncPublicItem(ctx, publicSlot(s.now()), providerFor(t, s, kindBars), id)
	if calls != 2 || s.publicSnapshot(ctx, kindBars, id) == nil {
		t.Fatal("short kick blocked long history", calls)
	}
	if _, ok := s.storedSeries(ctx, ohlcvPrefix+id); !ok {
		t.Fatal("long kick removed short series")
	}
}

func TestOHLCVDailyKickRespectsAndSharesCooldown(t *testing.T) {
	for _, limited := range []bool{false, true} {
		t.Run(fmt.Sprint(limited), func(t *testing.T) {
			calls := 0
			s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
				calls++
				resp := htmlResponse("rate limited", 429)
				resp.Header.Set("Retry-After", "900")
				return resp, nil
			})
			ctx := context.Background()
			if !limited {
				if err := s.store().SetShared(ctx, ohlcvPrefix+"stopped", true, 15*time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			s.syncKick(ctx, "US:ZZCOLD:1d")
			want := 0
			if limited {
				want = 1
			}
			if calls != want {
				t.Fatal("daily cooldown bypassed", calls)
			}
			if ttl := redis.TTL(physicalCacheKey(ohlcvPrefix + "stopped")); ttl != 15*time.Minute {
				t.Fatal("shared cooldown missing", ttl)
			}
			s.syncKick(ctx, "US:ZZNEXT:1d")
			if calls != want {
				t.Fatal("other ticker bypassed shared cooldown", calls)
			}
		})
	}
}

func TestOHLCVDailyCursorStopsWhenKickStartsCooldown(t *testing.T) {
	calls := 0
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(dailyChart(time.Date(2026, 10, 23, 12, 0, 0, 0, marketLocation).Unix())), nil
	})
	ctx := context.Background()
	sharedDaily(t, s, "backfill:universe", []string{"AAA", "BBB"})
	sleep := s.ohlcvSleep
	s.ohlcvSleep = func(ctx context.Context, d time.Duration) error {
		if err := sleep(ctx, d); err != nil {
			return err
		}
		return s.store().SetShared(ctx, ohlcvPrefix+"stopped", true, 15*time.Minute)
	}
	s.syncDailyOHLCV(ctx)
	var cursor int
	_, _ = s.store().Get(ctx, ohlcvPrefix+"backfill:cursor", &cursor)
	if calls != 1 || cursor != 1 {
		t.Fatal("cooldown advanced daily cursor", calls, cursor, *now)
	}
}

// A read while the kick is queued behind a busy worker comes back soon, and never queues a second fetch.
func TestOHLCVKickBusyOrQueuedRetriesSoonWithoutASecondKick(t *testing.T) {
	calls := 0
	var s *Service
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	get := func() (int, M) {
		r := httptest.NewRequest("GET", "/api/bars?symbol=MES1!&exchange=CME_MINI&interval=5m&nBars=1", nil).WithContext(ctx)
		w := httptest.NewRecorder()
		s.bars(w, r)
		var body M
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	token, _, _ := s.store().Acquire(ctx, seriesLock, 90*time.Second)
	for range 6 {
		code, body := get()
		if code != 503 || n(body["retryAfterSeconds"]) != kickedRetrySeconds || len(s.kicks) != 1 || s.kickCount != 1 || s.kickUsers["alice"] != 1 {
			t.Fatal("busy worker", code, body, len(s.kicks), s.kickCount)
		}
	}
	_ = s.store().Release(ctx, seriesLock, token)
	_, body := get()
	_, body = get()
	if n(body["retryAfterSeconds"]) != kickedRetrySeconds || len(s.kicks) != 1 || s.kickCount != 1 {
		t.Fatal("queued duplicate", body, len(s.kicks), s.kickCount)
	}
	id := (<-s.kicks).ID
	s.syncKick(ctx, id)
	s.completeKick(id)
	code, body := get()
	if code != 200 || calls != 1 {
		t.Fatal(code, body, calls)
	}
}

func TestOHLCVKickAdmissionSharesReservationsAndCooldowns(t *testing.T) {
	s, _, now := dailyFixture(t, nil)
	*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	id := "NASDAQ:ZZBUSY:5m"
	key := publicKey(kindBars, id)
	token, _, _ := s.store().Acquire(ctx, key+":sync", 40*time.Second)
	_ = s.store().SetShared(ctx, key+":attempt", M{"slot": publicSlot(*now)}, publicRetryDelay)
	if s.enqueueKick(ctx, id) {
		t.Fatal("active fetch was queued")
	}
	_ = s.store().Release(ctx, key+":sync", token)
	_ = s.store().SetShared(ctx, key+":attempt", M{"slot": publicSlot(*now)}, publicRetryDelay)
	if s.enqueueKick(ctx, id) {
		t.Fatal("reserved attempt was queued")
	}
	sharedDaily(t, s, "stopped", true)
	if s.enqueueKick(ctx, "US:ZZCOLD:1d") {
		t.Fatal("daily cooldown was queued")
	}
	sharedDaily(t, s, "feed:paused", true)
	if s.enqueueKick(ctx, "CME_MINI:MES1!:5m") {
		t.Fatal("paused feed was queued")
	}
}

// The desk's 4小时 and 周线 on a listed exchange: nothing schedules them, so a signed-in read kicks a fetch of that interval
// and then reads its bars; a signed-out read of an id nobody registered is the sign-in answer.
func TestOHLCVKickServesFourHourAndWeeklyBars(t *testing.T) {
	for _, interval := range []string{"4h", "1w"} {
		t.Run(interval, func(t *testing.T) {
			var asked []string
			var s *Service
			s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
				asked = append(asked, r.URL.Query().Get("interval"))
				return jsonResponse(M{"bars": []any{seriesBar(s.now().Add(-14*24*time.Hour), 101), seriesBar(s.now().Add(-7*24*time.Hour), 102)}}), nil
			})
			*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
			mux := http.NewServeMux()
			s.Register(mux)
			get := func(user string) (int, M) {
				r := httptest.NewRequest("GET", "/api/bars?exchange=NASDAQ&symbol=ZZQ&interval="+interval, nil)
				if user != "" {
					r = r.WithContext(core.WithUser(r.Context(), core.User{ID: user}))
				}
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				var body M
				_ = json.Unmarshal(w.Body.Bytes(), &body)
				return w.Code, body
			}
			if code, body := get(""); code != 401 || body["code"] != "AUTH_REQUIRED" || len(s.kicks) != 0 {
				t.Fatal(code, body)
			}
			if code, body := get("alice"); code != 503 || n(body["retryAfterSeconds"]) != 5 || len(s.kicks) != 1 {
				t.Fatal(code, body)
			}
			id := (<-s.kicks).ID
			if id != "NASDAQ:ZZQ:"+interval {
				t.Fatal(id)
			}
			s.syncKick(context.Background(), id)
			if len(asked) != 1 || asked[0] != interval {
				t.Fatal("feed asked for", asked)
			}
			code, body := get("alice")
			if code != 200 || len(arr(body["bars"])) != 2 || body["source"] != "TradingView" {
				t.Fatal(code, body)
			}
		})
	}
}

// A tile root's 4小时 and 周线 come from the same feed session as its intraday tiles: signed-in reads only, on both
// routes, even after a signed-in read registered and filled the id.
func TestTileRootFourHourAndWeeklyStaySignedIn(t *testing.T) {
	for _, interval := range []string{"4h", "1w"} {
		t.Run(interval, func(t *testing.T) {
			var s *Service
			s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
				return jsonResponse(M{"bars": []any{seriesBar(s.now().Add(-14*24*time.Hour), 101), seriesBar(s.now().Add(-7*24*time.Hour), 102)}}), nil
			})
			*now = time.Date(2026, 10, 26, 12, 0, 0, 0, marketLocation)
			mux := http.NewServeMux()
			s.Register(mux)
			query := "?exchange=NASDAQ&symbol=TSLA&interval=" + interval
			get := func(path, user string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("GET", path+query, nil)
				if user != "" {
					r = r.WithContext(core.WithUser(r.Context(), core.User{ID: user}))
				}
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				return w
			}
			if w := get("/api/bars", "alice"); w.Code != 503 || len(s.kicks) != 1 {
				t.Fatal(w.Code, w.Body.String())
			}
			s.syncKick(context.Background(), (<-s.kicks).ID)
			if w := get("/api/bars", "alice"); w.Code != 200 {
				t.Fatal("signed-in read", w.Code, w.Body.String())
			}
			for _, path := range []string{"/api/bars", "/api/price-action/structures"} {
				w := get(path, "")
				var body M
				_ = json.Unmarshal(w.Body.Bytes(), &body)
				if w.Code != 401 || body["code"] != "AUTH_REQUIRED" || w.Header().Get("Cache-Control") != "private, no-store" {
					t.Fatal(path, w.Code, w.Header().Get("Cache-Control"), w.Body.String())
				}
			}
		})
	}
}
