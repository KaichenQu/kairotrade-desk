package core

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// streamSet tracks responses that never finish on their own (SSE), so shutdown can close
// them while ordinary requests drain.
type streamSet struct {
	mu     sync.Mutex
	closed bool
	open   map[*responseLog]context.CancelFunc
}

func (s *streamSet) add(w *responseLog, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		cancel()
		return
	}
	if s.open == nil {
		s.open = map[*responseLog]context.CancelFunc{}
	}
	s.open[w] = cancel
}

func (s *streamSet) remove(w *responseLog) {
	s.mu.Lock()
	delete(s.open, w)
	s.mu.Unlock()
}

// closeAll cancels every open stream and every stream that starts afterwards.
func (s *streamSet) closeAll() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	n := len(s.open)
	for w, cancel := range s.open {
		cancel()
		delete(s.open, w)
	}
	return n
}

// settleTimeout sits just above the 5 s settlement budget in CreditLease.finish.
const settleTimeout = 6 * time.Second

// Shutdown stops server in three steps. SSE streams are cancelled at once because they never
// end by themselves; their handlers then run their normal disconnect path, which releases
// reserved credits. Ordinary requests get drain to complete. Whatever still runs after that
// has its context cancelled through cancelRequests (the server's BaseContext) and its
// connection closed; the forced path then waits up to settleTimeout for those handlers to
// settle their credit holds.
func Shutdown(app *App, server *http.Server, cancelRequests context.CancelFunc, drain time.Duration) error {
	streams := app.streams.closeAll()
	Logger(app).Info("shutdown", "streams_closed", streams, "drain_ms", drain.Milliseconds())
	ctx, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	err := server.Shutdown(ctx)
	if err != nil {
		cancelRequests()
		_ = server.Close()
		done := make(chan struct{})
		go func() { app.inflight.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(settleTimeout):
			Logger(app).Warn("shutdown_settle_timeout", "code", "SETTLE_TIMEOUT")
		}
		Logger(app).Warn("shutdown_forced", "code", "DRAIN_TIMEOUT")
		return err
	}
	cancelRequests()
	return nil
}
