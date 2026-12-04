package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func envelope(value string) string {
	return fmt.Sprintf(`{"cacheVersion":1,"expiresAt":%d,"value":%q}`, time.Now().Add(time.Minute).UnixMilli(), value)
}

func TestHealthyPingReopensPenalisedCache(t *testing.T) {
	server, c, _ := redisFixture(t)
	ctx := context.Background()
	server.SetError("ERR fixture outage")
	c.Get(ctx, "k", nil)
	if c.ready() {
		t.Fatal("Redis error did not start the penalty")
	}
	if c.Ping(ctx) == nil {
		t.Fatal("ping during outage succeeded")
	}
	server.SetError("")
	if err := c.Ping(ctx); err != nil {
		t.Fatal("penalty short-circuited a healthy ping", err)
	}
	server.Set(cacheKey("k"), envelope("from-redis"))
	var out string
	if ok, err := c.Get(ctx, "k", &out); !ok || err != nil || out != "from-redis" {
		t.Fatal("Get after a healthy ping did not reach Redis", ok, err, out)
	}
}

func TestReadinessReportsRedisOkOnNextProbeAfterPenalty(t *testing.T) {
	server, c, _ := redisFixture(t)
	app := &App{Cache: c, Client: &http.Client{Transport: healthTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})}}
	server.SetError("ERR fixture outage")
	c.Get(context.Background(), "k", nil)
	w := httptest.NewRecorder()
	readiness(app, w, httptest.NewRequest("GET", "/readyz", nil))
	if !strings.Contains(w.Body.String(), `"redis":"failed"`) {
		t.Fatal(w.Body.String())
	}
	if ttl := time.Until(app.readiness.expires); w.Code != 503 || ttl > 2*time.Second {
		t.Fatal("failure cache changed", w.Code, ttl)
	}
	server.SetError("")
	app.readiness.mu.Lock()
	app.readiness.expires = time.Time{} // the 2 s failure cache has run out
	app.readiness.mu.Unlock()
	w = httptest.NewRecorder()
	readiness(app, w, httptest.NewRequest("GET", "/readyz", nil))
	if !strings.Contains(w.Body.String(), `"redis":"ok"`) {
		t.Fatal("readiness kept reporting the penalty", w.Body.String())
	}
}

func TestCallerContextDoneDoesNotPenaliseCache(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	live := context.Background()
	cases := map[string]func(t *testing.T, dead context.Context, server *miniredis.Miniredis, c *Cache){
		"get": func(t *testing.T, dead context.Context, server *miniredis.Miniredis, c *Cache) {
			c.Get(dead, "k", nil)
			server.Set(cacheKey("k"), envelope("from-redis"))
			var out string
			if ok, _ := c.Get(live, "k", &out); !ok || out != "from-redis" {
				t.Fatal("live Get did not reach Redis", ok, out)
			}
		},
		"set": func(t *testing.T, dead context.Context, server *miniredis.Miniredis, c *Cache) {
			c.Set(dead, "k", "v", time.Minute)
			if err := c.Set(live, "k2", "v", time.Minute); err != nil || !server.Exists(cacheKey("k2")) {
				t.Fatal("live Set did not reach Redis", err)
			}
		},
		"delete": func(t *testing.T, dead context.Context, server *miniredis.Miniredis, c *Cache) {
			server.Set(cacheKey("k"), envelope("v"))
			c.Delete(dead, "k")
			if err := c.Delete(live, "k"); err != nil || server.Exists(cacheKey("k")) {
				t.Fatal("live Delete did not reach Redis", err)
			}
		},
		"acquire": func(t *testing.T, dead context.Context, server *miniredis.Miniredis, c *Cache) {
			if _, _, err := c.Acquire(dead, "lease", time.Minute); !errors.Is(err, ErrCacheUnavailable) {
				t.Fatal("dead-context Acquire did not fail", err)
			}
			if _, ok, err := c.Acquire(live, "lease", time.Minute); err != nil || !ok || !server.Exists(cacheKey("lock:lease")) {
				t.Fatal("live Acquire did not reach Redis", ok, err)
			}
		},
		"release": func(t *testing.T, dead context.Context, server *miniredis.Miniredis, c *Cache) {
			token, ok, err := c.Acquire(live, "lease", time.Minute)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			if err := c.Release(dead, "lease", token); !errors.Is(err, ErrCacheUnavailable) {
				t.Fatal("dead-context Release did not fail", err)
			}
			if err := c.Release(live, "lease", token); err != nil || server.Exists(cacheKey("lock:lease")) {
				t.Fatal("live Release did not reach Redis", err)
			}
		},
	}
	for name, dead := range map[string]context.Context{"cancelled": cancelled, "expired": expired} {
		for op, run := range cases {
			t.Run(name+"/"+op, func(t *testing.T) {
				server, c, _ := redisFixture(t)
				run(t, dead, server, c)
				if !c.ready() || c.Status()["connected"] != true {
					t.Fatal("a done caller context penalised the cache")
				}
			})
		}
	}
}

// A Redis server that accepts but never answers trips the 500 ms client timeout while the caller's context is live.
func TestRedisTimeoutUnderLiveContextPenalisesCache(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		var conns []net.Conn
		defer func() {
			for _, conn := range conns {
				conn.Close()
			}
		}()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conns = append(conns, conn)
		}
	}()
	c := NewCache("redis://" + listener.Addr().String())
	t.Cleanup(func() { c.Close() })
	c.Get(context.Background(), "k", nil)
	if c.ready() {
		t.Fatal("client timeout under a live context did not start the penalty")
	}
}

func TestReleaseReachesRedisWhilePenalised(t *testing.T) {
	server, c, _ := redisFixture(t)
	ctx := context.Background()
	token, ok, err := c.Acquire(ctx, "lease", time.Minute)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	server.SetError("ERR fixture outage")
	c.Get(ctx, "k", nil)
	if c.ready() {
		t.Fatal("Redis error did not start the penalty")
	}
	server.SetError("")
	if err := c.Release(ctx, "lease", token); err != nil || server.Exists(cacheKey("lock:lease")) {
		t.Fatal("penalised Release did not reach Redis", err)
	}
	if !c.ready() {
		t.Fatal("successful Release did not reopen the cache")
	}
}

func TestCacheLogsOneLinePerTransitionWithoutKeyOrError(t *testing.T) {
	server, c, _ := redisFixture(t)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	c.logger = func() *slog.Logger { return logger }
	ctx := context.Background()
	server.SetError("ERR private-error-text")
	c.Get(ctx, "private-key", nil)
	c.Ping(ctx) // a second failure in a row extends the penalty without another line
	server.SetError("")
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	c.Ping(ctx)
	t.Log(strings.TrimSpace(logs.String()))
	out := logs.String()
	if strings.Count(out, `"msg":"cache_failed"`) != 1 || strings.Count(out, `"msg":"cache_recovered"`) != 1 {
		t.Fatal(out)
	}
	if !strings.Contains(out, `"level":"WARN","msg":"cache_failed","op":"get","error_class":"server"`) || !strings.Contains(out, `"level":"INFO","msg":"cache_recovered"`) {
		t.Fatal(out)
	}
	for _, secret := range []string{"private-key", cacheKey("private-key"), "private-error-text", "ERR"} {
		if strings.Contains(out, secret) {
			t.Fatal("log leaked", secret, out)
		}
	}
}

func TestCacheErrorClass(t *testing.T) {
	for err, want := range map[error]string{
		redis.ErrPoolTimeout: "pool",
		fmt.Errorf("wrapped: %w", context.DeadlineExceeded): "timeout",
		&net.DNSError{IsTimeout: true}:                      "timeout",
		&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}: "connection",
		io.EOF:                      "connection",
		redis.ErrClosed:             "connection",
		errors.New("anything else"): "other",
	} {
		if got := cacheErrorClass(err); got != want {
			t.Error(err, got, want)
		}
	}
}
