package market

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestAlpacaPaceAndCooldownAreSharedWithOptions(t *testing.T) {
	calls := 0
	s, _ := optionService(t, func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("must not call") })
	ctx := context.Background()
	if err := WaitAlpaca(ctx, s.app); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := s.optionJSON(short, "data.alpaca.markets", "/v1beta1/options/snapshots/SPY", url.Values{}); err == nil || calls != 0 {
		t.Fatal(err, calls)
	}
	if err := CooldownAlpaca(ctx, s.app, "10"); err != nil {
		t.Fatal(err)
	}
	short2, cancel2 := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel2()
	if err := WaitAlpaca(short2, s.app); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	var until int64
	if _, err := s.app.Cache.Get(ctx, alpacaPaceKey(s.app)+":cooldown", &until); err != nil || until <= time.Now().UnixMilli() {
		t.Fatal(until, err)
	}
	for _, header := range []string{"0", "invalid", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)} {
		if err := CooldownAlpaca(ctx, s.app, header); err != nil {
			t.Fatal(header, err)
		}
	}
	if err := WaitAlpaca(ctx, &core.App{}); !errors.Is(err, core.ErrCacheUnavailable) {
		t.Fatal(err)
	}
}

func TestAlpacaConcurrentCooldownUpdatesNeverShortenTheDeadline(t *testing.T) {
	app := &core.App{Env: map[string]string{"APCA_API_KEY_ID": "fixture"}, Cache: core.NewCache("")}
	defer app.Cache.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := CooldownAlpaca(ctx, app, "120"); err != nil {
		t.Fatal(err)
	}
	var before int64
	app.Cache.Get(ctx, alpacaPaceKey(app)+":cooldown", &before)
	var wg sync.WaitGroup
	for i := 1; i <= 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := CooldownAlpaca(ctx, app, strconv.Itoa(n)); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	var after int64
	app.Cache.Get(ctx, alpacaPaceKey(app)+":cooldown", &after)
	if after != before {
		t.Fatal("long cooldown was shortened", before, after)
	}
}

func TestOptionsReportSharedCooldownImmediately(t *testing.T) {
	calls := 0
	s, mux := optionService(t, func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("must not call") })
	if err := CooldownAlpaca(context.Background(), s.app, "120"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	reply := optionRequest(mux, "/api/options/chain?symbol=SPY", optionOwner)
	if reply.Code != 429 || reply.Header().Get("Retry-After") == "" || calls != 0 || time.Since(started) > time.Second {
		t.Fatal(reply.Code, reply.Header(), calls, time.Since(started))
	}
}

// flakyPace answers the pacing calls; Acquire reports a closed cache for its first `closed` calls.
type flakyPace struct {
	SnapshotStore
	closed, acquires int
}

func (f *flakyPace) Get(context.Context, string, any) (bool, error) { return false, nil }

func (f *flakyPace) Acquire(context.Context, string, time.Duration) (string, bool, error) {
	f.acquires++
	if f.acquires <= f.closed {
		return "", false, core.ErrCacheUnavailable
	}
	return "token", true, nil
}

func TestWaitAlpacaRidesOutAClosedCache(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	store := &flakyPace{closed: 2}
	if err := waitAlpaca(ctx, store, "pace"); err != nil || store.acquires != 3 {
		t.Fatal("closed cache aborted the pacing wait", err, store.acquires)
	}
	short, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelShort()
	if err := waitAlpaca(short, &flakyPace{closed: 1 << 30}, "pace"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("pacing wait outlived its context", err)
	}
}
