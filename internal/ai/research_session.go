package ai

import (
	"context"
	"net/http"
	"sync"
	"time"

	"kairotrade/internal/core"
)

type serializedWriter struct {
	http.ResponseWriter
	mu sync.Mutex
}

func (w *serializedWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseWriter.Write(b)
}
func (w *serializedWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}
func researchSession(raw http.ResponseWriter, r *http.Request) (context.Context, *serializedWriter, func(M), func()) {
	headers(raw)
	w := &serializedWriter{ResponseWriter: raw}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	stop := make(chan struct{})
	heartbeatDone := make(chan struct{})
	var stopOnce sync.Once
	stopHeartbeat := func() { stopOnce.Do(func() { close(stop); <-heartbeatDone }) }
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = w.Write([]byte(": keep-alive\n\n"))
				w.Flush()
			}
		}
	}()
	send := func(m M) {
		if r.Context().Err() == nil {
			if m["error"] != nil || m["needCredits"] != nil {
				m["requestId"] = core.RequestID(r.Context())
			}
			_ = core.SSE(w, m)
		}
	}
	return ctx, w, send, func() { cancel(); stopHeartbeat() }
}
