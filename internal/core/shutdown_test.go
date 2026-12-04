package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// serve starts handler behind observe the way cmd/kairotrade does: requests run under their
// own base context, not the signal context.
func serve(t *testing.T, app *App, handler http.Handler) (*http.Server, string, context.CancelFunc) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	requests, cancel := context.WithCancel(context.Background())
	server := &http.Server{Handler: observe(app, handler), BaseContext: func(net.Listener) context.Context { return requests }}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { cancel(); _ = server.Close() })
	return server, "http://" + listener.Addr().String(), cancel
}

func TestShutdownDrainsRequestsClosesStreamsAndForcesAfterDrain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drain   time.Duration
		finish  bool // the ordinary request finishes on its own during the drain
		wantErr bool
	}{
		{"in-flight request completes", 2 * time.Second, true, false},
		{"stuck request is cancelled after the drain", 100 * time.Millisecond, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &App{Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))}
			entered := make(chan string, 2)
			release := make(chan struct{})
			streamClosed, slowCancelled := make(chan struct{}), make(chan struct{})
			mux := http.NewServeMux()
			mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
				entered <- "slow"
				select {
				case <-release:
					_, _ = io.WriteString(w, "done")
				case <-r.Context().Done():
					close(slowCancelled)
				}
			})
			mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				entered <- "stream"
				<-r.Context().Done()
				close(streamClosed)
			})
			server, base, cancelRequests := serve(t, app, mux)
			slow := make(chan string, 1)
			go func() {
				resp, err := http.Get(base + "/slow")
				if err != nil {
					slow <- "error"
					return
				}
				b, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				slow <- string(b)
			}()
			stream, err := http.Get(base + "/stream")
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Body.Close()
			<-entered
			<-entered
			result := make(chan error, 1)
			go func() { result <- Shutdown(app, server, cancelRequests, tc.drain) }()
			select {
			case <-streamClosed:
			case <-time.After(time.Second):
				t.Fatal("SSE stream did not get a close signal")
			}
			if tc.finish {
				close(release)
				if got := <-slow; got != "done" {
					t.Fatal("in-flight request did not complete", got)
				}
			} else {
				select {
				case <-slowCancelled:
				case <-time.After(2 * time.Second):
					t.Fatal("stuck request was not cancelled after the drain")
				}
			}
			if err := <-result; (err != nil) != tc.wantErr {
				t.Fatal(err)
			}
		})
	}
}

func TestForcedShutdownWaitsForCancelledHandlersToSettle(t *testing.T) {
	for _, tc := range []struct {
		name    string
		settle  time.Duration // work a handler does after its context is cancelled; 0 means it never finishes
		wantMin time.Duration
		wantMax time.Duration
	}{
		{"cancelled handler finishes settlement first", time.Second, 0, 4 * time.Second},
		{"stuck handler is abandoned after settleTimeout", 0, 100*time.Millisecond + settleTimeout - 500*time.Millisecond, 100*time.Millisecond + settleTimeout + 2*time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs lockedBuffer
			app := &App{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			entered, settled, stuck := make(chan struct{}), make(chan struct{}), make(chan struct{})
			t.Cleanup(func() { close(stuck) })
			server, base, cancelRequests := serve(t, app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(entered)
				<-r.Context().Done()
				if tc.settle == 0 {
					<-stuck
					return
				}
				time.Sleep(tc.settle)
				close(settled)
			}))
			go func() {
				if resp, err := http.Get(base); err == nil {
					_ = resp.Body.Close()
				}
			}()
			<-entered
			start := time.Now()
			if err := Shutdown(app, server, cancelRequests, 100*time.Millisecond); err == nil {
				t.Fatal("forced shutdown returned nil")
			}
			if elapsed := time.Since(start); elapsed < tc.wantMin || elapsed > tc.wantMax {
				t.Fatal("shutdown duration out of range", elapsed)
			}
			if got := strings.Contains(logs.String(), "SETTLE_TIMEOUT"); got != (tc.settle == 0) {
				t.Fatal("settle timeout warning mismatch", got, logs.String())
			}
			if tc.settle != 0 {
				select {
				case <-settled:
				default:
					t.Fatal("shutdown returned before settlement finished")
				}
			}
		})
	}
}

func TestStreamSetCancelsStreamsThatStartAfterClose(t *testing.T) {
	var s streamSet
	cancelled := 0
	s.add(&responseLog{}, func() { cancelled++ })
	if s.closeAll() != 1 || cancelled != 1 {
		t.Fatal(cancelled)
	}
	s.add(&responseLog{}, func() { cancelled++ })
	if cancelled != 2 || len(s.open) != 0 {
		t.Fatal("late stream was left open", cancelled)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestPanicRecoveryReturnsJSONErrorAndLogsStackOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		panic  func()
		cause  string
		hidden string
	}{
		{"runtime error keeps its message", func() { var m map[string]int; m["x"] = 1 }, "assignment to entry in nil map", ""},
		{"other values log only their type", func() { panic("private-panic-value") }, "string", "private-panic-value"},
		{"errors log only their type", func() { panic(errors.New("private-error")) }, "*errors.errorString", "private-error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs lockedBuffer
			app := &App{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			h := observe(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "99")
				tc.panic()
			}))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
			var body map[string]any
			if w.Code != 500 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body["code"] != "INTERNAL_ERROR" || body["requestId"] != w.Header().Get("X-Request-Id") || body["requestId"] == "" {
				t.Fatal(w.Code, w.Header(), w.Body.String())
			}
			out := logs.String()
			if strings.Count(out, `"request_panic"`) != 1 || !strings.Contains(out, `"cause":"`+tc.cause+`"`) || !strings.Contains(out, "goroutine") || !strings.Contains(out, `"status":500`) || (tc.hidden != "" && strings.Contains(out, tc.hidden)) {
				t.Fatal(out)
			}
		})
	}
}

func TestPanicAfterResponseStartedAbortsConnection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  any
		logged int
	}{{"handler bug mid-stream", "boom", 1}, {"deliberate abort is not a bug", http.ErrAbortHandler, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			var logs lockedBuffer
			app := &App{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			_, base, _ := serve(t, app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = SSE(w, map[string]any{"text": "partial"})
				panic(tc.value)
			}))
			resp, err := http.Get(base + "/api/chat")
			if err == nil {
				_, err = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
			}
			if err == nil {
				t.Fatal("truncated response looked complete")
			}
			deadline := time.Now().Add(time.Second)
			for !strings.Contains(logs.String(), `"msg":"request"`) && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if strings.Count(logs.String(), `"request_panic"`) != tc.logged {
				t.Fatal(logs.String())
			}
		})
	}
}

func TestLogFailureCarriesRouteAndUpstreamHostOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		host string
	}{
		{"url error", &url.Error{Op: "Get", URL: "https://api.example.test/v1/data?key=private-key", Err: errors.New("dial")}, "api.example.test"},
		{"open circuit", &url.Error{Op: "Post", URL: "https://api.deepseek.com/chat", Err: &CircuitOpenError{Host: "api.deepseek.com"}}, "api.deepseek.com"},
		{"local error", errors.New("invalid"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			app := &App{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			r := httptest.NewRequest("GET", "/api/news", nil)
			r.Pattern = "GET /api/news"
			LogFailure(app, r, "SOURCE_UNAVAILABLE", tc.err)
			var entry map[string]any
			if json.Unmarshal(logs.Bytes(), &entry) != nil || entry["route"] != "GET /api/news" || strings.Contains(logs.String(), "private-key") {
				t.Fatal(logs.String())
			}
			if got, _ := entry["upstream_host"].(string); got != tc.host {
				t.Fatal(logs.String())
			}
		})
	}
}
