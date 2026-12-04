package core

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestFlightSharesWorkAndAllowsCancelledWaiters(t *testing.T) {
	var f Flight[int]
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	load := func() (int, error) { close(entered); <-release; return 7, nil }
	go func() {
		defer close(done)
		value, err, _ := f.Do(context.Background(), "key", load)
		if value != 7 || err != nil {
			t.Error(value, err)
		}
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err, shared := f.Do(ctx, "key", load); !shared || !errors.Is(err, context.Canceled) {
		t.Fatal(err, shared)
	}
	close(release)
	<-done
	if value, _, shared := f.Do(context.Background(), "key", func() (int, error) { return 8, nil }); shared || value != 8 {
		t.Fatal("finished call retained")
	}
}

func TestDetachedFlightKeepsWorkAfterCallerCancellationAndEnforcesCapacity(t *testing.T) {
	var f Flight[int]
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(done)
		_, err := f.Detached(ctx, "one", 1, func() (int, error) { close(entered); <-release; return 9, nil })
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	<-entered
	cancel()
	<-done
	if _, err := f.Detached(context.Background(), "two", 1, func() (int, error) { t.Fatal("capacity bypassed"); return 0, nil }); !errors.Is(err, ErrFlightBusy) {
		t.Fatal(err)
	}
	f.mu.Lock()
	call := f.calls["one"]
	f.mu.Unlock()
	close(release)
	<-call.done
	if value, err := waitFlight(context.Background(), call); value != 9 || err != nil {
		t.Fatal(value, err)
	}
}

// A leader that panics hands its waiters an error, never a zero value with no error.
func TestFlightPanicReachesWaitersAsAnError(t *testing.T) {
	var f Flight[*int]
	release, waiting := make(chan struct{}), make(chan struct{})
	go func() {
		defer func() { _ = recover() }()
		_, _, _ = f.Do(context.Background(), "k", func() (*int, error) { close(waiting); <-release; panic("detector") })
	}()
	<-waiting
	got := make(chan error, 1)
	go func() {
		value, err, shared := f.Do(context.Background(), "k", func() (*int, error) { t.Error("waiter ran its own load"); return nil, nil })
		if !shared || value != nil {
			t.Error("waiter did not share the leader's call", shared, value)
		}
		got <- err
	}()
	for {
		f.mu.Lock()
		joined := len(f.calls) == 1
		f.mu.Unlock()
		if joined {
			break
		}
	}
	time.Sleep(20 * time.Millisecond) // the waiter is parked on the leader's call
	close(release)
	if err := <-got; !errors.Is(err, ErrFlightPanicked) {
		t.Fatal(err)
	}
}

// A detached load runs on its own goroutine, so a panic there would end the process unless the flight recovers it.
func TestDetachedFlightRecoversAPanicAndLogsIt(t *testing.T) {
	logs := lineWriter(make(chan string, 1))
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	var f Flight[*int]
	value, err := f.Detached(context.Background(), "chain", 1, func() (*int, error) { panic("provider body") })
	if value != nil || !errors.Is(err, ErrFlightPanicked) {
		t.Fatal(value, err)
	}
	// The waiter is released before the goroutine logs, so the line is awaited.
	line := <-logs
	if !strings.Contains(line, `"msg":"flight_panic"`) || !strings.Contains(line, `"cause":"string"`) || !strings.Contains(line, `"stack":`) || strings.Contains(line, "provider body") {
		t.Fatal(line)
	}
}

type lineWriter chan string

// Write keeps the first line and drops the rest: restoring slog's default leaves the log package writing here.
func (w lineWriter) Write(p []byte) (int, error) {
	select {
	case w <- string(p):
	default:
	}
	return len(p), nil
}
