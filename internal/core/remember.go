package core

import (
	"context"
	"errors"
	"strings"
	"time"
)

type CacheOptions struct{ TTL, StaleTTL, ErrorCooldown, LockTTL time.Duration }

type CacheResult[T any] struct {
	Value  T
	Stale  bool
	Cached bool
}

type remembered[T any] struct {
	Value T     `json:"value"`
	At    int64 `json:"at"`
}

func Remember[T any](ctx context.Context, c *Cache, key string, opts CacheOptions, loader func(context.Context) (T, error)) (CacheResult[T], error) {
	if strings.TrimSpace(key) == "" {
		return CacheResult[T]{}, ErrInvalidCacheKey
	}
	result, err, shared := rememberOnce(ctx, c, key, opts, loader)
	// A joiner must not inherit the leader's cancellation: retry once as a fresh flight.
	if shared && ctx.Err() == nil && errors.Is(err, context.Canceled) {
		result, err, _ = rememberOnce(ctx, c, key, opts, loader)
	}
	return result, err
}

func rememberOnce[T any](ctx context.Context, c *Cache, key string, opts CacheOptions, loader func(context.Context) (T, error)) (result CacheResult[T], err error, shared bool) {
	var value any
	value, err, shared = c.flights.Do(ctx, key, func() (any, error) {
		if opts.LockTTL <= 0 {
			opts.LockTTL = 30 * time.Second
		}
		if opts.ErrorCooldown <= 0 {
			opts.ErrorCooldown = 15 * time.Second
		}
		var saved remembered[T]
		ok, _ := c.Get(ctx, "data:"+key, &saved)
		fresh := func(v remembered[T]) bool { return time.Since(time.UnixMilli(v.At)) < opts.TTL }
		stale := func() bool {
			return ok && opts.StaleTTL > 0 && time.Since(time.UnixMilli(saved.At)) < opts.TTL+opts.StaleTTL
		}
		if ok && fresh(saved) {
			return CacheResult[T]{Value: saved.Value, Cached: true}, nil
		}
		cooling, _ := c.Get(ctx, "error:"+key, nil)
		if cooling {
			if stale() {
				return CacheResult[T]{Value: saved.Value, Cached: true, Stale: true}, nil
			}
			return result, ErrSourceCooldown
		}
		token, acquired, lockErr := c.Acquire(ctx, "load:"+key, opts.LockTTL)
		if lockErr == nil && !acquired {
			if stale() {
				return CacheResult[T]{Value: saved.Value, Cached: true, Stale: true}, nil
			}
			for i := 0; i < 30; i++ {
				select {
				case <-ctx.Done():
					return result, ctx.Err()
				case <-time.After(50 * time.Millisecond):
				}
				var joined remembered[T]
				hit, _ := c.Get(ctx, "data:"+key, &joined)
				if hit && fresh(joined) {
					return CacheResult[T]{Value: joined.Value, Cached: true}, nil
				}
				cooling, _ = c.Get(ctx, "error:"+key, nil)
				if cooling {
					return result, ErrSourceCooldown
				}
			}
			return result, ErrCacheBusy
		}
		if acquired {
			defer func() {
				releaseCtx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = c.Release(releaseCtx, "load:"+key, token)
			}()
		}
		var joined remembered[T]
		if hit, _ := c.Get(ctx, "data:"+key, &joined); hit && fresh(joined) {
			return CacheResult[T]{Value: joined.Value, Cached: true}, nil
		}
		c.mu.Lock()
		c.loads++
		c.mu.Unlock()
		value, loadErr := loader(ctx)
		if loadErr != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if !errors.Is(loadErr, ErrLoadSkipped) {
				_ = c.Set(ctx, "error:"+key, map[string]any{"at": time.Now().UnixMilli()}, opts.ErrorCooldown)
			}
			if stale() {
				return CacheResult[T]{Value: saved.Value, Cached: true, Stale: true}, nil
			}
			return result, loadErr
		}
		if err = c.Set(ctx, "data:"+key, remembered[T]{Value: value, At: time.Now().UnixMilli()}, opts.TTL+opts.StaleTTL); err != nil {
			return result, err
		}
		_ = c.Delete(ctx, "error:"+key)
		return CacheResult[T]{Value: value}, nil
	})
	if shared {
		c.mu.Lock()
		c.joins++
		c.mu.Unlock()
	}
	if err != nil {
		return result, err, shared
	}
	typed, ok := value.(CacheResult[T])
	if !ok {
		return result, errors.New("cache result type mismatch"), shared
	}
	return typed, nil, shared
}
