package core

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"
)

var ErrFlightBusy = errors.New("shared load capacity reached")

// ErrFlightPanicked is what waiters get when the leader's load panicked; a Do leader's own panic goes on up its stack,
// and a Detached load's panic is recovered and logged.
var ErrFlightPanicked = errors.New("shared load panicked")

type flightCall[T any] struct {
	done  chan struct{}
	value T
	err   error
}
type Flight[T any] struct {
	mu    sync.Mutex
	calls map[string]*flightCall[T]
}

func (f *Flight[T]) acquire(key string, limit int) (*flightCall[T], bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if call := f.calls[key]; call != nil {
		return call, true, nil
	}
	if limit > 0 && len(f.calls) >= limit {
		return nil, false, ErrFlightBusy
	}
	if f.calls == nil {
		f.calls = map[string]*flightCall[T]{}
	}
	call := &flightCall[T]{done: make(chan struct{})}
	f.calls[key] = call
	return call, false, nil
}
func (f *Flight[T]) run(key string, call *flightCall[T], load func() (T, error)) {
	defer func() { f.mu.Lock(); delete(f.calls, key); close(call.done); f.mu.Unlock() }()
	// Stays set when load panics, so waiters never read a zero value as success.
	call.err = ErrFlightPanicked
	call.value, call.err = load()
}
func waitFlight[T any](ctx context.Context, call *flightCall[T]) (T, error) {
	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case <-call.done:
		return call.value, call.err
	}
}

// Do keeps the leader on the caller's stack; only waiters may cancel independently.
func (f *Flight[T]) Do(ctx context.Context, key string, load func() (T, error)) (T, error, bool) {
	call, shared, _ := f.acquire(key, 0)
	if shared {
		value, err := waitFlight(ctx, call)
		return value, err, true
	}
	f.run(key, call, load)
	return call.value, call.err, false
}

// Detached keeps an authorized background load alive when its browser disconnects.
func (f *Flight[T]) Detached(ctx context.Context, key string, limit int, load func() (T, error)) (T, error) {
	call, shared, err := f.acquire(key, limit)
	if err != nil {
		var zero T
		return zero, err
	}
	if !shared {
		go func() {
			// No caller stack above this goroutine: an unrecovered panic would end the process. run has already handed
			// waiters ErrFlightPanicked by the time this runs.
			defer func() {
				if value := recover(); value != nil {
					slog.Error("flight_panic", "cause", panicCause(value), "stack", string(debug.Stack()))
				}
			}()
			f.run(key, call, load)
		}()
	}
	return waitFlight(ctx, call)
}
