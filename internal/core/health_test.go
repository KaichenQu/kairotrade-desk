package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type healthTransport func(*http.Request) (*http.Response, error)

func (f healthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHealthAndReadinessRejectSchemaDriftWithoutLeakingDependencies(t *testing.T) {
	for _, version := range []string{"17", "16", "15", "14", "13", "bad"} {
		app := &App{Env: map[string]string{"SUPABASE_URL": "https://fixture.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "private-key", "DEEPSEEK_API_KEY": "private-model", "TV_SERVICE_URL": "http://192.0.2.3:8000"}, KnowledgeReady: func() bool { return true }, Cache: NewCache("")}
		app.Client = &http.Client{Transport: healthTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/health" {
				return nil, errors.New("private upstream 192.0.2.3")
			}
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("readiness probe has no deadline")
			}
			if r.Header.Get("apikey") != "private-key" {
				t.Error("missing readiness identity")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(version))}, nil
		})}
		h := Handler(app, http.NotFoundHandler())
		live := httptest.NewRecorder()
		h.ServeHTTP(live, httptest.NewRequest("GET", "/healthz", nil))
		if live.Code != 200 || strings.TrimSpace(live.Body.String()) != "{\"status\":\"ok\"}" {
			t.Fatal(live.Code, live.Body.String())
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
		expected := 503
		if version == "17" {
			expected = 200
		}
		if w.Code != expected || !strings.Contains(w.Body.String(), `"tradingview":"degraded"`) || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "10.0.") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestBodyLimitsHandleKnownAndChunkedBodiesAndPreserveSSE(t *testing.T) {
	for _, path := range []string{"/api/price-action/evaluate", "/api/notes/import", "/api/chat", "/api/research/run"} {
		for _, known := range []bool{true, false} {
			called := false
			app := &App{Env: map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true"}}
			h := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				_, _ = io.Copy(io.Discard, r.Body)
				JSON(w, 400, map[string]any{"error": "invalid"})
			}))
			r := httptest.NewRequest("POST", path, &repeatedBody{remaining: bodyLimit(path) + 1})
			r.Host = "127.0.0.1:3000"
			r.RemoteAddr = "127.0.0.1:4444"
			r.Header.Set("Origin", "http://127.0.0.1:5174")
			if known {
				r.ContentLength = bodyLimit(path) + 1
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 413 || !strings.Contains(w.Body.String(), "BODY_TOO_LARGE") || known && called {
				t.Fatal(path, known, w.Code, called, w.Body.String())
			}
		}
	}
	var logs bytes.Buffer
	app := &App{Env: map[string]string{}, Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	h := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = SSE(w, map[string]any{"text": "ok"}); _ = Done(w) }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/config?token=never-log", nil))
	var entry map[string]any
	if json.Unmarshal(logs.Bytes(), &entry) != nil || entry["request_id"] != w.Header().Get("X-Request-Id") || strings.Contains(logs.String(), "never-log") || !w.Flushed {
		t.Fatal(logs.String(), w.Header())
	}
}

func TestWorkerPanicIsLoggedWithoutPanicPayload(t *testing.T) {
	var logs bytes.Buffer
	app := &App{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	RunWorker(ctx, app, "fixture", func(context.Context) { cancel(); panic("private-panic-value") })
	if !strings.Contains(logs.String(), "worker_panic") || strings.Contains(logs.String(), "private-panic-value") {
		t.Fatal(logs.String())
	}
}

func TestMissingSchemaRPCDegradesOnceAndReadinessCachesTenSeconds(t *testing.T) {
	var logs bytes.Buffer
	app := &App{Env: map[string]string{"SUPABASE_URL": "https://fixture.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "private", "DEEPSEEK_API_KEY": "private"}, KnowledgeReady: func() bool { return true }, Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	calls := 0
	app.Client = &http.Client{Transport: healthTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/health" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
		}
		calls++
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{"code":"PGRST202"}`))}, nil
	})}
	h := Handler(app, http.NotFoundHandler())
	for i := 0; i < 3; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"schema":"degraded"`) || !strings.Contains(w.Body.String(), `"requiredSchemaVersion":17`) || !strings.Contains(w.Body.String(), "schema_version RPC not installed") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if calls != 1 {
		t.Fatal("uncached probe", calls)
	}
	app.readiness.mu.Lock()
	app.readiness.expires = time.Time{}
	app.readiness.mu.Unlock()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if calls != 2 || strings.Count(logs.String(), `"code":"SCHEMA_RPC_MISSING"`) != 1 {
		t.Fatal(calls, logs.String())
	}
}

func TestReadinessIgnoresCallerCancellationAndUsesShortFailureCache(t *testing.T) {
	for _, healthy := range []bool{true, false} {
		app := &App{Env: map[string]string{"SUPABASE_URL": "https://fixture.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "private", "DEEPSEEK_API_KEY": "private"}, KnowledgeReady: func() bool { return true }}
		app.Client = &http.Client{Transport: healthTransport(func(r *http.Request) (*http.Response, error) {
			if r.Context().Err() != nil {
				t.Fatal("caller cancellation reached shared probe")
			}
			status, body := 200, `17`
			if r.URL.Path == "/health" {
				body = `{"status":"ok"}`
			} else if !healthy {
				status, body = 503, `{}`
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		request := httptest.NewRequest("GET", "/readyz", nil).WithContext(ctx)
		w := httptest.NewRecorder()
		readiness(app, w, request)
		ttl := time.Until(app.readiness.expires)
		if healthy {
			if w.Code != 200 || ttl < 9*time.Second || ttl > 10*time.Second {
				t.Fatal(w.Code, ttl)
			}
		} else if w.Code != 503 || ttl > 2*time.Second || ttl < time.Second {
			t.Fatal(w.Code, ttl)
		}
	}
}

func TestOnlyPostgRESTMissingFunctionAllowsSchemaDegradation(t *testing.T) {
	for _, body := range []string{`{"code":"PGRST202"}`, `{"code":"OTHER"}`, `not a PostgREST response`} {
		app := &App{Env: map[string]string{"SUPABASE_URL": "https://fixture.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "private", "DEEPSEEK_API_KEY": "private"}, KnowledgeReady: func() bool { return true }}
		app.Client = &http.Client{Transport: healthTransport(func(r *http.Request) (*http.Response, error) {
			status, payload := 404, body
			if r.URL.Path == "/health" {
				status, payload = 200, `{"status":"ok"}`
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(payload))}, nil
		})}
		w := httptest.NewRecorder()
		readiness(app, w, httptest.NewRequest("GET", "/readyz", nil))
		expected := 503
		if strings.Contains(body, "PGRST202") {
			expected = 200
		}
		if w.Code != expected {
			t.Fatal(body, w.Code, w.Body.String())
		}
	}
}

func TestReadinessNamesNoModelVendor(t *testing.T) {
	app := &App{Env: map[string]string{"DEEPSEEK_API_KEY": "fixture"}, Client: &http.Client{Transport: healthTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("down") })}}
	w := httptest.NewRecorder()
	Handler(app, http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	var body struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Dependencies["model"] != "configured" || strings.Contains(strings.ToLower(w.Body.String()), "deepseek") {
		t.Fatal(err, w.Body.String())
	}
}
