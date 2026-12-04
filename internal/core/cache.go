package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"
)

var ErrCacheUnavailable = errors.New("CACHE_UNAVAILABLE")

var ErrInvalidCacheKey = errors.New("INVALID_CACHE_KEY")

var ErrCacheBusy = errors.New("CACHE_BUSY")

var ErrSourceCooldown = errors.New("SOURCE_COOLDOWN")

// ErrLoadSkipped, wrapped in a loader's error, says the loader declined to call its source (its own gate was
// closed), so Remember records no error cooldown for the key.
var ErrLoadSkipped = errors.New("load skipped")

const cachePrefix = "kairotrade:cache:v1:"

const maxEntries = 512

const maxMemoryBytes = 32 << 20

const releaseScript = "if redis.call('get',KEYS[1]) == ARGV[1] then return redis.call('del',KEYS[1]) else return 0 end"

type cacheEntry struct {
	data     []byte
	until    time.Time
	sequence uint64
}

type localLock struct {
	token string
	until time.Time
}

type Cache struct {
	mu                         sync.Mutex
	client                     *redis.Client
	configured                 bool
	connected                  bool
	closed                     bool
	retryAt                    time.Time
	penalised                  bool // a Redis error closed the cache and no call has succeeded since
	logger                     func() *slog.Logger
	memory                     map[string]cacheEntry
	memoryBytes                int
	writtenBytes               map[string]uint64
	sequence                   uint64
	flights                    Flight[any]
	locks                      map[string]localLock
	hits, misses, loads, joins uint64
}

func NewCache(redisURL string) *Cache {
	c := &Cache{configured: redisURL != "", memory: map[string]cacheEntry{}, locks: map[string]localLock{}, logger: slog.Default}
	if redisURL != "" {
		if opts, err := redis.ParseURL(redisURL); err == nil {
			opts.DialTimeout = 500 * time.Millisecond
			opts.ReadTimeout = 500 * time.Millisecond
			opts.WriteTimeout = 500 * time.Millisecond
			opts.ContextTimeoutEnabled = true
			opts.MaxRetries = -1
			c.client = redis.NewClient(opts)
		}
	}
	return c
}

// Redis returns the shared client, or nil in memory mode. Callers must not close it.
func (c *Cache) Redis() *redis.Client { return c.client }

func cacheKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return cachePrefix + hex.EncodeToString(h[:])
}

func (c *Cache) ready() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.client != nil && !c.closed && !time.Now().Before(c.retryAt)
}

// failed closes the cache for 30 s after a Redis error. An error under a caller context that is
// already cancelled or past its own deadline says nothing about Redis, so it leaves the state alone;
// the client's 500 ms timeout firing under a live context still counts.
func (c *Cache) failed(ctx context.Context, op string, err error) {
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	c.connected = false
	c.retryAt = time.Now().Add(30 * time.Second)
	opened := !c.penalised
	c.penalised = true
	c.mu.Unlock()
	if opened {
		c.logger().Warn("cache_failed", "op", op, "error_class", cacheErrorClass(err))
	}
}

func (c *Cache) succeeded() {
	c.mu.Lock()
	c.connected = true
	c.retryAt = time.Time{}
	recovered := c.penalised
	c.penalised = false
	c.mu.Unlock()
	if recovered {
		c.logger().Info("cache_recovered")
	}
}

// cacheErrorClass reduces a Redis error to a fixed vocabulary; the raw text may carry a key or address.
func cacheErrorClass(err error) string {
	var netErr net.Error
	var redisErr redis.Error
	switch {
	case errors.Is(err, redis.ErrPoolTimeout), errors.Is(err, redis.ErrPoolExhausted):
		return "pool"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case errors.As(err, &redisErr):
		return "server"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, redis.ErrClosed), errors.As(err, &netErr):
		return "connection"
	}
	return "other"
}

func (c *Cache) forgetLocked(key string) {
	if e, ok := c.memory[key]; ok {
		c.memoryBytes -= len(e.data)
		delete(c.memory, key)
	}
}

func (c *Cache) save(key string, data []byte, until time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forgetLocked(key)
	if len(data) > maxMemoryBytes || !until.After(time.Now()) {
		return
	}
	for k, e := range c.memory {
		if !e.until.After(time.Now()) {
			c.forgetLocked(k)
		}
	}
	for len(c.memory) >= maxEntries || c.memoryBytes+len(data) > maxMemoryBytes {
		var oldest string
		sequence := ^uint64(0)
		for k, e := range c.memory {
			if e.sequence < sequence {
				oldest = k
				sequence = e.sequence
			}
		}
		c.forgetLocked(oldest)
	}
	c.sequence++
	c.memory[key] = cacheEntry{append([]byte(nil), data...), until, c.sequence}
	c.memoryBytes += len(data)
}

func (c *Cache) local(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.memory[key]
	if !ok {
		return nil
	}
	if !e.until.After(time.Now()) {
		c.forgetLocked(key)
		return nil
	}
	return append([]byte(nil), e.data...)
}

func (c *Cache) Get(ctx context.Context, key string, out any) (bool, error) {
	if strings.TrimSpace(key) == "" {
		return false, ErrInvalidCacheKey
	}
	data := c.local(key)
	if c.ready() {
		wire, err := c.client.Get(ctx, cacheKey(key)).Bytes()
		switch {
		case errors.Is(err, redis.Nil):
			c.succeeded()
			c.mu.Lock()
			c.forgetLocked(key)
			c.mu.Unlock()
			data = nil
		case err != nil:
			c.failed(ctx, "get", err)
		default:
			c.succeeded()
			var env struct {
				CacheVersion int             `json:"cacheVersion"`
				ExpiresAt    int64           `json:"expiresAt"`
				Value        json.RawMessage `json:"value"`
			}
			if err = json.Unmarshal(wire, &env); err != nil {
				return false, err
			}
			if env.CacheVersion == 1 && env.ExpiresAt > 0 && env.Value != nil {
				if time.Now().UnixMilli() < env.ExpiresAt {
					data = env.Value
					c.save(key, data, time.UnixMilli(env.ExpiresAt))
				} else {
					data = nil
					c.mu.Lock()
					c.forgetLocked(key)
					c.mu.Unlock()
				}
			} else {
				data = wire
			}
		}
	}
	c.mu.Lock()
	if data == nil {
		c.misses++
	} else {
		c.hits++
	}
	c.mu.Unlock()
	if data == nil || string(data) == "null" {
		return false, nil
	}
	if out == nil {
		return true, nil
	}
	return true, json.Unmarshal(data, out)
}

func (c *Cache) Set(ctx context.Context, key string, val any, ttl time.Duration) error {
	return c.set(ctx, key, val, ttl, false)
}

// SetShared requires a confirmed shared write when Redis is configured.
// A local fallback may serve old data, but cannot prove a scheduled attempt was recorded.
func (c *Cache) SetShared(ctx context.Context, key string, val any, ttl time.Duration) error {
	return c.set(ctx, key, val, ttl, true)
}

func (c *Cache) set(ctx context.Context, key string, val any, ttl time.Duration, shared bool) error {
	if strings.TrimSpace(key) == "" {
		return ErrInvalidCacheKey
	}
	if ttl <= 0 {
		return errors.New("INVALID_CACHE_TTL")
	}
	data, err := json.Marshal(val)
	if err != nil {
		return err
	}
	if len(data) > 8<<20 {
		return errors.New("CACHE_VALUE_TOO_LARGE")
	}
	ready := c.ready()
	if shared {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed || (c.configured && !ready) {
			return ErrCacheUnavailable
		}
	}
	until := time.Now().Add(ttl)
	if !shared {
		c.save(key, data, until)
	}
	if ready {
		wire, _ := json.Marshal(map[string]any{"cacheVersion": 1, "expiresAt": until.UnixMilli(), "value": json.RawMessage(data)})
		if err = c.client.Set(ctx, cacheKey(key), wire, ttl).Err(); err != nil {
			c.failed(ctx, "set", err)
			if shared {
				return ErrCacheUnavailable
			}
		} else {
			c.succeeded()
		}
	}
	if shared {
		c.save(key, data, until)
	}
	namespace, _, _ := strings.Cut(key, ":")
	c.mu.Lock()
	if c.writtenBytes == nil {
		c.writtenBytes = map[string]uint64{}
	}
	c.writtenBytes[namespace] += uint64(len(data))
	c.mu.Unlock()
	return nil
}

func (c *Cache) Delete(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" {
		return ErrInvalidCacheKey
	}
	c.mu.Lock()
	c.forgetLocked(key)
	c.mu.Unlock()
	if c.ready() {
		if err := c.client.Del(ctx, cacheKey(key)).Err(); err != nil {
			c.failed(ctx, "delete", err)
		} else {
			c.succeeded()
		}
	}
	return nil
}

func (c *Cache) Acquire(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	if strings.TrimSpace(key) == "" {
		return "", false, ErrInvalidCacheKey
	}
	if ttl <= 0 {
		return "", false, errors.New("INVALID_CACHE_TTL")
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", false, err
	}
	token := hex.EncodeToString(b)
	if !c.configured {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			return "", false, ErrCacheUnavailable
		}
		for k, v := range c.locks {
			if !v.until.After(time.Now()) {
				delete(c.locks, k)
			}
		}
		if _, ok := c.locks[key]; ok || len(c.locks) >= maxEntries {
			return "", false, nil
		}
		c.locks[key] = localLock{token, time.Now().Add(ttl)}
		return token, true, nil
	}
	if !c.ready() {
		return "", false, ErrCacheUnavailable
	}
	ok, err := c.client.SetNX(ctx, cacheKey("lock:"+key), token, ttl).Result()
	if err != nil {
		c.failed(ctx, "acquire", err)
		return "", false, ErrCacheUnavailable
	}
	c.succeeded()
	return token, ok, nil
}

func (c *Cache) Release(ctx context.Context, key, token string) error {
	if strings.TrimSpace(key) == "" {
		return ErrInvalidCacheKey
	}
	if token == "" {
		return nil
	}
	if !c.configured {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.locks[key].token == token {
			delete(c.locks, key)
		}
		return nil
	}
	// A penalised cache still tries the compare-and-delete: leaving the lease to its TTL blocks
	// every other holder, and a success reopens the cache.
	c.mu.Lock()
	usable := c.client != nil && !c.closed
	c.mu.Unlock()
	if !usable {
		return ErrCacheUnavailable
	}
	if err := c.client.Eval(ctx, releaseScript, []string{cacheKey("lock:" + key)}, token).Err(); err != nil {
		c.failed(ctx, "release", err)
		return ErrCacheUnavailable
	}
	c.succeeded()
	return nil
}

func (c *Cache) Status() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	backend := "memory"
	if c.configured {
		backend = "redis"
	}
	written := map[string]uint64{}
	for namespace, n := range c.writtenBytes {
		written[namespace] = n
	}
	return map[string]any{"bytesWritten": written, "backend": backend, "configured": c.configured, "connected": c.connected, "memoryEntries": len(c.memory), "memoryBytes": c.memoryBytes, "hits": c.hits, "misses": c.misses, "loads": c.loads, "joins": c.joins}
}

func (c *Cache) Close() error {
	c.mu.Lock()
	c.closed = true
	c.connected = false
	c.mu.Unlock()
	if c.client != nil {
		return c.client.Close()
	}
	return nil
}
