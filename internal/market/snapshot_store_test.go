package market

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func TestSnapshotStoreContract(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			var redis *miniredis.Miniredis
			open := func() *core.Cache {
				if backend == "memory" {
					return core.NewCache("")
				}
				return core.NewCache("redis://" + redis.Addr())
			}
			if backend == "redis" {
				redis = miniredis.RunT(t)
			}
			cache := open()
			t.Cleanup(func() { cache.Close() })
			var store SnapshotStore = cache
			ctx := context.Background()

			if err := store.Set(ctx, "contract:private", M{"value": 1}, time.Minute); err != nil {
				t.Fatal(err)
			}
			if err := store.SetShared(ctx, "contract:shared", M{"value": 2}, time.Minute); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]float64{"contract:private": 1, "contract:shared": 2} {
				var got M
				if ok, err := store.Get(ctx, key, &got); !ok || err != nil || got["value"] != want {
					t.Fatal(key, ok, err, got)
				}
			}
			var missing M
			if ok, err := store.Get(ctx, "contract:missing", &missing); ok || err != nil {
				t.Fatal("missing key reported present", ok, err)
			}

			token, acquired, err := store.Acquire(ctx, "contract:lease", time.Minute)
			if err != nil || !acquired || token == "" {
				t.Fatal("first holder", token, acquired, err)
			}
			if _, again, err := store.Acquire(ctx, "contract:lease", time.Minute); again || err != nil {
				t.Fatal("concurrent holder admitted", again, err)
			}
			if err := store.Release(ctx, "contract:lease", "someone-else"); err != nil {
				t.Fatal(err)
			}
			if _, again, _ := store.Acquire(ctx, "contract:lease", time.Minute); again {
				t.Fatal("a foreign token released the lease")
			}
			if err := store.Release(ctx, "contract:lease", token); err != nil {
				t.Fatal(err)
			}
			if _, again, err := store.Acquire(ctx, "contract:lease", time.Minute); !again || err != nil {
				t.Fatal("released lease not reusable", again, err)
			}

			if backend == "memory" {
				return
			}
			other := open()
			t.Cleanup(func() { other.Close() })
			var shared M
			if ok, err := other.Get(ctx, "contract:shared", &shared); !ok || err != nil || shared["value"] != float64(2) {
				t.Fatal("shared write not visible to a second instance", ok, err, shared)
			}
			if _, held, _ := other.Acquire(ctx, "contract:lease", time.Minute); held {
				t.Fatal("second instance acquired a held lease")
			}
			redis.Close()
			if err := store.SetShared(ctx, "contract:after-close", M{"value": 3}, time.Minute); !errors.Is(err, core.ErrCacheUnavailable) {
				t.Fatal("shared write must fail closed when Redis is down", err)
			}
		})
	}
}

func TestSnapshotAttemptMarkerBlocksSameSlot(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	transport := roundTripper(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(quoteValue()), nil
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	slot := publicSlot(a.now())
	for _, s := range []*Service{a, b, a} {
		s.syncPublicItem(context.Background(), slot, providerFor(t, s, kindQuote), "SPY")
	}
	if calls.Load() != 1 {
		t.Fatal("attempt marker did not block the same slot", calls.Load())
	}
	b.syncPublicItem(context.Background(), slot+1, providerFor(t, b, kindQuote), "SPY")
	if calls.Load() != 2 {
		t.Fatal("next slot was not collected", calls.Load())
	}
}
