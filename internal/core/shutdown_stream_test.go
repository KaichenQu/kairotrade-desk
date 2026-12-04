package core

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A chat handler sets its SSE headers and then waits for the model's first byte; shutdown must
// close it at once rather than leave it holding credits for the whole drain.
func TestShutdownClosesStreamsBeforeTheirFirstByte(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, accept string
		mark                       bool
	}{
		{"chat route before the model answers", "POST", "/api/chat", "", false},
		{"research route", "POST", "/api/research/run", "", false},
		{"EventSource Accept header", "GET", "/api/other", "text/event-stream", false},
		{"explicit MarkStream", "GET", "/api/custom", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &App{Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))}
			entered, closed := make(chan struct{}), make(chan struct{})
			server, base, cancelRequests := serve(t, app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.mark {
					MarkStream(r.Context())
				}
				close(entered)
				<-r.Context().Done()
				close(closed)
			}))
			go func() {
				req, _ := http.NewRequest(tc.method, base+tc.path, strings.NewReader("{}"))
				if tc.accept != "" {
					req.Header.Set("Accept", tc.accept)
				}
				if resp, err := http.DefaultClient.Do(req); err == nil {
					_ = resp.Body.Close()
				}
			}()
			<-entered
			start := time.Now()
			go func() { _ = Shutdown(app, server, cancelRequests, 5*time.Second) }()
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("stream without a first byte was left to drain")
			}
			if time.Since(start) > time.Second {
				t.Fatal("slow close", time.Since(start))
			}
		})
	}
}

func TestOrdinaryRequestsAreNotTreatedAsStreams(t *testing.T) {
	app := &App{Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	entered, release := make(chan struct{}), make(chan struct{})
	cancelled := make(chan struct{}, 1)
	server, base, cancelRequests := serve(t, app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
			_, _ = io.WriteString(w, "done")
		case <-r.Context().Done():
			cancelled <- struct{}{}
		}
	}))
	result := make(chan string, 1)
	go func() {
		resp, err := http.Get(base + "/api/news")
		if err != nil {
			result <- "error"
			return
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		result <- string(b)
	}()
	<-entered
	done := make(chan error, 1)
	go func() { done <- Shutdown(app, server, cancelRequests, 5*time.Second) }()
	time.Sleep(100 * time.Millisecond)
	if len(cancelled) != 0 {
		t.Fatal("ordinary request was cancelled instead of drained")
	}
	close(release)
	if got := <-result; got != "done" {
		t.Fatal(got)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
