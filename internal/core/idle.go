package core

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

var ErrIdleTimeout = errors.New("upstream stream idle timeout")

type idleBody struct {
	io.ReadCloser
	mu              sync.Mutex
	timer           *time.Timer
	idle            time.Duration
	expired, closed bool
}

// IdleBody closes a stalled stream and cancels its request; Close stops the timer.
func IdleBody(body io.ReadCloser, cancel context.CancelFunc, idle time.Duration) io.ReadCloser {
	b := &idleBody{ReadCloser: body, idle: idle}
	b.timer = time.AfterFunc(idle, func() {
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return
		}
		b.expired = true
		b.mu.Unlock()
		cancel()
		_ = body.Close()
	})
	return b
}
func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.expired {
		return n, ErrIdleTimeout
	}
	if n > 0 && !b.closed {
		b.timer.Reset(b.idle)
	}
	return n, err
}
func (b *idleBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.timer.Stop()
	b.mu.Unlock()
	return b.ReadCloser.Close()
}
