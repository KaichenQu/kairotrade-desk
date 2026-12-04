package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func redisFixture(t *testing.T) (*miniredis.Miniredis, *Cache, *Cache) {
	t.Helper()
	server := miniredis.RunT(t)
	a, b := NewCache("redis://"+server.Addr()), NewCache("redis://"+server.Addr())
	t.Cleanup(func() { a.Close(); b.Close() })
	return server, a, b
}
func TestRedisEnvelopeOriginalDeadlineAndInvalidation(t *testing.T) {
	server, a, b := redisFixture(t)
	ctx := context.Background()
	if e := a.Set(ctx, "article", map[string]any{"headline": "中文"}, time.Minute); e != nil {
		t.Fatal(e)
	}
	var out map[string]any
	if ok, e := b.Get(ctx, "article", &out); !ok || e != nil || out["headline"] != "中文" {
		t.Fatal(ok, e, out)
	}
	wire, e := server.Get(cacheKey("article"))
	if e != nil {
		t.Fatal(e)
	}
	var envelope struct {
		ExpiresAt int64 `json:"expiresAt"`
	}
	json.Unmarshal([]byte(wire), &envelope)
	b.mu.Lock()
	deadline := b.memory["article"].until
	b.mu.Unlock()
	if deadline.UnixMilli() != envelope.ExpiresAt {
		t.Fatal("warm process extended source expiration")
	}
	if e := a.Delete(ctx, "article"); e != nil {
		t.Fatal(e)
	}
	if ok, _ := b.Get(ctx, "article", &out); ok {
		t.Fatal("warm memory survived shared invalidation")
	}
	b.mu.Lock()
	_, present := b.memory["article"]
	b.mu.Unlock()
	if present {
		t.Fatal("deleted row retained locally")
	}
}
func TestExpiredRedisEnvelopeNeverRevivesWarmData(t *testing.T) {
	server, a, b := redisFixture(t)
	ctx := context.Background()
	a.Set(ctx, "k", "fresh", time.Minute)
	var out string
	b.Get(ctx, "k", &out)
	expired := fmt.Sprintf(`{"cacheVersion":1,"expiresAt":%d,"value":"old"}`, time.Now().Add(-time.Second).UnixMilli())
	server.Set(cacheKey("k"), expired)
	if ok, e := b.Get(ctx, "k", &out); e != nil || ok {
		t.Fatal("expired envelope accepted", ok, e)
	}
	if b.local("k") != nil {
		t.Fatal("warm cache survived expiry")
	}
}
func TestRedisLeaseWrongOwnerAndExpiredOwnerCannotReleaseSuccessor(t *testing.T) {
	server, a, b := redisFixture(t)
	ctx := context.Background()
	token, ok, e := a.Acquire(ctx, "paid-batch", time.Second)
	if e != nil || !ok {
		t.Fatal(e)
	}
	if _, ok, e := b.Acquire(ctx, "paid-batch", time.Second); e != nil || ok {
		t.Fatal("double lease")
	}
	if e := b.Release(ctx, "paid-batch", "forged"); e != nil {
		t.Fatal(e)
	}
	if !server.Exists(cacheKey("lock:paid-batch")) {
		t.Fatal("wrong owner released lease")
	}
	server.FastForward(2 * time.Second)
	successor, ok, e := b.Acquire(ctx, "paid-batch", time.Minute)
	if e != nil || !ok {
		t.Fatal(e)
	}
	a.Release(ctx, "paid-batch", token)
	if got, _ := server.Get(cacheKey("lock:paid-batch")); got != successor {
		t.Fatal("expired owner deleted successor")
	}
	b.Release(ctx, "paid-batch", successor)
	if server.Exists(cacheKey("lock:paid-batch")) {
		t.Fatal("owner release failed")
	}
}
func TestConfiguredRedisOutagePaidLeaseFailsClosed(t *testing.T) {
	server, a, _ := redisFixture(t)
	ctx := context.Background()
	a.Set(ctx, "readable", "cached", time.Minute)
	server.Close()
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if token, ok, e := a.Acquire(bounded, "paid", time.Second); !errors.Is(e, ErrCacheUnavailable) || ok || token != "" {
		t.Fatal("outage granted local paid lock", ok, e)
	}
	var value string
	if ok, e := a.Get(ctx, "readable", &value); e != nil || !ok || value != "cached" {
		t.Fatal("public fallback lost", ok, e)
	}
	if _, ok, e := a.Acquire(ctx, "another", time.Second); !errors.Is(e, ErrCacheUnavailable) || ok {
		t.Fatal("cooldown fell back to local lock")
	}
	invalid := NewCache("bad-redis-url")
	defer invalid.Close()
	if _, ok, e := invalid.Acquire(ctx, "paid", time.Second); !errors.Is(e, ErrCacheUnavailable) || ok {
		t.Fatal("invalid Redis config allowed local paid lock")
	}
}
func TestMemoryBoundsExpiryAndLeaseTTL(t *testing.T) {
	ctx := context.Background()
	c := NewCache("")
	defer c.Close()
	for i := 0; i < maxEntries+1; i++ {
		if e := c.Set(ctx, fmt.Sprint(i), i, time.Minute); e != nil {
			t.Fatal(e)
		}
	}
	if c.Status()["memoryEntries"].(int) != maxEntries {
		t.Fatal(c.Status())
	}
	var n int
	if hit, _ := c.Get(ctx, "0", &n); hit {
		t.Fatal("oldest item not evicted")
	}
	c.mu.Lock()
	entry := c.memory["1"]
	entry.until = time.Now().Add(-time.Second)
	c.memory["1"] = entry
	c.mu.Unlock()
	if hit, _ := c.Get(ctx, "1", &n); hit {
		t.Fatal("expired memory hit")
	}
	first, ok, e := c.Acquire(ctx, "lock", time.Second)
	if e != nil || !ok {
		t.Fatal(e)
	}
	c.Release(ctx, "lock", "wrong-owner")
	if _, ok, _ := c.Acquire(ctx, "lock", time.Second); ok {
		t.Fatal("wrong owner unlocked")
	}
	c.mu.Lock()
	lock := c.locks["lock"]
	lock.until = time.Now().Add(-time.Second)
	c.locks["lock"] = lock
	c.mu.Unlock()
	next, ok, e := c.Acquire(ctx, "lock", time.Second)
	if e != nil || !ok || first == next {
		t.Fatal("expired lock cannot renew")
	}
	c.Release(ctx, "lock", first)
	if _, ok, _ := c.Acquire(ctx, "lock", time.Second); ok {
		t.Fatal("old token removed renewed lock")
	}
	c.Release(ctx, "lock", next)
	if _, ok, e := c.Acquire(ctx, "lock", 0); e == nil || ok {
		t.Fatal("invalid TTL accepted")
	}
}
func TestMemoryByteLimitAndValueLimit(t *testing.T) {
	c := NewCache("")
	defer c.Close()
	ctx := context.Background()
	value := strings.Repeat("x", 7<<20)
	for i := 0; i < 5; i++ {
		if e := c.Set(ctx, fmt.Sprint(i), value, time.Minute); e != nil {
			t.Fatal(e)
		}
	}
	if bytes := c.Status()["memoryBytes"].(int); bytes > maxMemoryBytes {
		t.Fatal("memory bound", bytes)
	}
	if e := c.Set(ctx, "oversized", strings.Repeat("x", 8<<20), time.Minute); e == nil {
		t.Fatal("oversized value accepted")
	}
}
func TestRememberDistributedDedupAndLoaderFailureCooldown(t *testing.T) {
	_, a, b := redisFixture(t)
	ctx := context.Background()
	opts := CacheOptions{TTL: time.Minute, LockTTL: time.Second}
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	loader := func(context.Context) (string, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return "shared", nil
	}
	var wg sync.WaitGroup
	wg.Add(2)
	errs := make(chan error, 2)
	go func() {
		defer wg.Done()
		out, e := Remember(ctx, a, "shared", opts, loader)
		if e == nil && out.Value != "shared" {
			e = errors.New("bad value")
		}
		errs <- e
	}()
	<-entered
	go func() {
		defer wg.Done()
		out, e := Remember(ctx, b, "shared", opts, loader)
		if e == nil && out.Value != "shared" {
			e = errors.New("bad value")
		}
		errs <- e
	}()
	close(release)
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate upstream load", calls.Load())
	}
	failures := 0
	failing := func(context.Context) (string, error) { failures++; return "", errors.New("provider offline") }
	if _, e := Remember(ctx, a, "failed", opts, failing); e == nil {
		t.Fatal("lost provider failure")
	}
	if _, e := Remember(ctx, b, "failed", opts, failing); !errors.Is(e, ErrSourceCooldown) {
		t.Fatal("shared cooldown ignored", e)
	}
	if failures != 1 {
		t.Fatal("failure retried without cooldown")
	}
}
func TestRememberJoinCancellationDoesNotAbortLeader(t *testing.T) {
	c := NewCache("")
	defer c.Close()
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, e := Remember(context.Background(), c, "work", CacheOptions{TTL: time.Minute}, func(context.Context) (int, error) { close(entered); <-release; return 7, nil })
		done <- e
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := Remember(ctx, c, "work", CacheOptions{TTL: time.Minute}, func(context.Context) (int, error) { t.Error("duplicate loader"); return 0, nil }); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	close(release)
	if e := <-done; e != nil {
		t.Fatal("join cancellation aborted leader", e)
	}
	var saved remembered[int]
	if ok, e := c.Get(context.Background(), "data:work", &saved); !ok || e != nil || saved.Value != 7 {
		t.Fatal(ok, e)
	}
}

func TestRememberLeaderCancellationDoesNotFailJoiners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { rememberLeaderCancellation(t) })
}

func rememberLeaderCancellation(t *testing.T) {
	c := NewCache("")
	defer c.Close()
	entered := make(chan struct{})
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()
	leaderErr := make(chan error, 1)
	go func() {
		_, e := Remember(leaderCtx, c, "work", CacheOptions{TTL: time.Minute}, func(ctx context.Context) (int, error) { close(entered); <-ctx.Done(); return 0, ctx.Err() })
		leaderErr <- e
	}()
	<-entered
	type outcome struct {
		value int
		err   error
	}
	joiner := make(chan outcome, 1)
	go func() {
		r, e := Remember(context.Background(), c, "work", CacheOptions{TTL: time.Minute}, func(context.Context) (int, error) { return 7, nil })
		joiner <- outcome{r.Value, e}
	}()
	synctest.Wait() // leader and joiner are both durably blocked once the joiner is in the flight
	cancelLeader()
	if e := <-leaderErr; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if got := <-joiner; got.err != nil || got.value != 7 {
		t.Fatal("leader cancellation failed the joiner", got)
	}
	c.mu.Lock()
	joins := c.joins
	c.mu.Unlock()
	if joins < 1 {
		t.Fatal("joiner never joined the flight", joins)
	}
}

func TestRememberReturnsBoundedStaleOnErrorThenSharesCooldown(t *testing.T) {
	_, a, b := redisFixture(t)
	ctx := context.Background()
	a.Set(ctx, "data:stale", remembered[string]{Value: "previous", At: time.Now().Add(-time.Minute).UnixMilli()}, time.Hour)
	opts := CacheOptions{TTL: time.Second, StaleTTL: time.Hour}
	calls := 0
	loader := func(context.Context) (string, error) { calls++; return "", errors.New("upstream offline") }
	out, e := Remember(ctx, a, "stale", opts, loader)
	if e != nil || !out.Stale || out.Value != "previous" {
		t.Fatal(out, e)
	}
	out, e = Remember(ctx, b, "stale", opts, loader)
	if e != nil || !out.Stale || out.Value != "previous" || calls != 1 {
		t.Fatal("stale/cooldown contract", out, e, calls)
	}
}

func TestScheduledSharedWritesRequireAcknowledgement(t *testing.T) {
	server, writer, reader := redisFixture(t)
	ctx := context.Background()
	if err := writer.SetShared(ctx, "snapshot-attempt", "done", time.Hour); err != nil {
		t.Fatal(err)
	}
	var value string
	if ok, err := reader.Get(ctx, "snapshot-attempt", &value); !ok || err != nil || value != "done" {
		t.Fatal(ok, err, value)
	}
	server.SetError("ERR fixture write failure")
	if err := writer.SetShared(ctx, "failed-attempt", "done", time.Hour); !errors.Is(err, ErrCacheUnavailable) {
		t.Fatal("unacknowledged write reported success", err)
	}
	if writer.local("failed-attempt") != nil {
		t.Fatal("failed attempt was marked complete in memory")
	}
	if err := writer.SetShared(ctx, "unavailable-attempt", "done", time.Hour); !errors.Is(err, ErrCacheUnavailable) {
		t.Fatal(err)
	}
	if err := writer.Set(ctx, "read-fallback", "last-good", time.Hour); err != nil || writer.local("read-fallback") == nil {
		t.Fatal("best-effort snapshot fallback changed", err)
	}
	memory := NewCache("")
	if err := memory.SetShared(ctx, "local-fixture", "done", time.Hour); err != nil {
		t.Fatal(err)
	}
	memory.Close()
	if err := memory.SetShared(ctx, "closed", "done", time.Hour); !errors.Is(err, ErrCacheUnavailable) {
		t.Fatal(err)
	}
}

func TestRememberSkippedLoadSetsNoCooldown(t *testing.T) {
	c := NewCache("")
	ctx := context.Background()
	opts := CacheOptions{TTL: time.Minute, ErrorCooldown: time.Minute}
	skipped := func(context.Context) (string, error) { return "", fmt.Errorf("gate closed: %w", ErrLoadSkipped) }
	if _, e := Remember(ctx, c, "gated", opts, skipped); !errors.Is(e, ErrLoadSkipped) {
		t.Fatal("lost the skipped load's error", e)
	}
	out, e := Remember(ctx, c, "gated", opts, func(context.Context) (string, error) { return "loaded", nil })
	if e != nil || out.Value != "loaded" {
		t.Fatal("a skipped load held the key back", out, e)
	}
}
