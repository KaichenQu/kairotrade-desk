package market

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"kairotrade/internal/core"
)

// AlpacaRequestPace leaves room below the shared credential's 200 requests/minute allowance.
const AlpacaRequestPace = 310 * time.Millisecond

func alpacaPaceKey(app *core.App) string {
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(app.Get("APCA_API_KEY_ID", ""))))
	return "market:alpaca:pace:v1:" + fingerprint[:16]
}

func alpacaCooldownUntil(ctx context.Context, app *core.App) (int64, error) {
	if app.Cache == nil {
		return 0, core.ErrCacheUnavailable
	}
	var until int64
	_, err := app.Cache.Get(ctx, alpacaPaceKey(app)+":cooldown", &until)
	return until, err
}

// WaitAlpaca shares stock/option request pacing and honours provider cooldowns across instances.
func WaitAlpaca(ctx context.Context, app *core.App) error {
	if app.Cache == nil {
		return core.ErrCacheUnavailable
	}
	return waitAlpaca(ctx, app.Cache, alpacaPaceKey(app))
}

func waitAlpaca(ctx context.Context, store SnapshotStore, key string) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var until int64
		_, err := store.Get(ctx, key+":cooldown", &until)
		delay := 25 * time.Millisecond
		if remaining := time.Until(time.UnixMilli(until)); err == nil && remaining > 0 {
			delay = min(remaining, 250*time.Millisecond)
		} else if err == nil {
			var ok bool
			if _, ok, err = store.Acquire(ctx, key, AlpacaRequestPace); err == nil && ok {
				if _, err = store.Get(ctx, key+":cooldown", &until); err == nil && until <= time.Now().UnixMilli() {
					return nil
				}
			}
		}
		// A Redis blip closes the cache for its penalty; keep waiting rather than abort the scan or run.
		if errors.Is(err, core.ErrCacheUnavailable) {
			delay = 250 * time.Millisecond
		} else if err != nil {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
func CooldownAlpaca(ctx context.Context, app *core.App, retryAfter string) error {
	if app.Cache == nil {
		return core.ErrCacheUnavailable
	}
	delay := time.Minute
	if seconds, err := strconv.ParseInt(retryAfter, 10, 64); err == nil && seconds >= 0 {
		delay = max(time.Millisecond, time.Duration(min(seconds, 86400))*time.Second)
	} else if at, err := http.ParseTime(retryAfter); err == nil {
		delay = max(time.Millisecond, min(time.Until(at), 24*time.Hour))
	}
	until := time.Now().Add(delay).UnixMilli()
	key := alpacaPaceKey(app)
	// Requests can overlap across instances; serialize max-deadline updates separately from the request pace.
	var token string
	for {
		var acquired bool
		var err error
		token, acquired, err = app.Cache.Acquire(ctx, key+":cooldown-update", 5*time.Second)
		if err != nil {
			return err
		}
		if acquired {
			break
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = app.Cache.Release(release, key+":cooldown-update", token)
	}()
	var previous int64
	if _, err := app.Cache.Get(ctx, key+":cooldown", &previous); err != nil {
		return err
	}
	until = max(until, previous)
	return app.Cache.SetShared(ctx, key+":cooldown", until, max(time.Millisecond, time.Until(time.UnixMilli(until))))
}
