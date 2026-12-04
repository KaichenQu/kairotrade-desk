package core

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"
)

// FailureLog bounds safe operation/status/class events to once per hour.
type FailureLog struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func (l *FailureLog) Log(app *App, event string, now time.Time, op string, status int, class string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		class = "deadline"
	}
	if class == "" {
		class = "transport"
		switch {
		case status >= 200 && status < 300:
			class = "decode"
		case event == "scan_data_failed" && status == 429:
			class = "rate_limit"
		case event == "scan_data_failed" && status >= 500:
			class = "server"
		case status != 0:
			class = "http"
		}
	}
	key := event + ":" + op + ":" + strconv.Itoa(status) + ":" + class
	l.mu.Lock()
	if l.seen == nil {
		l.seen = map[string]time.Time{}
	}
	for k, at := range l.seen {
		if now.Sub(at) >= time.Hour {
			delete(l.seen, k)
		}
	}
	if _, exists := l.seen[key]; exists {
		l.mu.Unlock()
		return
	}
	l.seen[key] = now
	l.mu.Unlock()
	Logger(app).Warn(event, "op", op, "status", status, "class", class)
}
