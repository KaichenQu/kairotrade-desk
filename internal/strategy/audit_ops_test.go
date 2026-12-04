package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVisibleReadQueriesAreBounded(t *testing.T) {
	s, _, _ := serviceFixture(t)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if r.URL.Path == "/rest/v1/strategy_signals" {
			if q.Get("select") != "strategy_id" || q.Get("limit") != "500" || q.Get("status") != "eq.open" || q.Get("strategy_id") != `in.("one","two","three")` {
				t.Error(q)
			}
			fmt.Fprint(w, `[{"strategy_id":"one"},{"strategy_id":"one"},{"strategy_id":"three"}]`)
			return
		}
		if !strings.Contains(q.Get("or"), `owner_user_id.eq."reader"`) || !strings.Contains(q.Get("or"), "and(status.eq.active,visibility.eq.public)") || strings.Contains(q.Get("or"), "owner_user_id.is.null") {
			t.Error(q)
		}
		if q.Get("slug") != "" {
			if q.Get("slug") != "eq.two" || q.Get("limit") != "1" {
				t.Error(q)
			}
			json.NewEncoder(w).Encode([]Strategy{{ID: "two", Slug: "two", Definition: CoreV2(), Status: "active", Visibility: "public"}})
			return
		}
		if q.Get("definition->>version") != "eq.1" {
			t.Error("unsupported versions would reach the metadata list", q)
		}
		if strings.Contains(q.Get("select"), "*") || !strings.Contains(q.Get("select"), "source:definition->source") {
			t.Error("full definition on list", q)
		}
		fmt.Fprint(w, `[{"id":"one","slug":"one","status":"active","visibility":"public","timeframe":"30m","source":{"author":"Owner"}},{"id":"two","slug":"two","status":"active","visibility":"public","timeframe":"30m"},{"id":"three","slug":"three","status":"active","visibility":"public","timeframe":"30m"}]`)
	}))
	defer server.Close()
	s.app.Client = server.Client()
	s.app.Env["SUPABASE_URL"] = server.URL
	s.store = NewStore(s.app)
	status, out := callAPI(t, s, "GET", "/api/strategies", "", core.User{ID: "reader"})
	if status != 200 || calls != 2 {
		t.Fatal(status, out, calls)
	}
	rows := out["strategies"].([]any)
	if len(rows) != 3 || rows[0].(map[string]any)["openCount"] != float64(2) || rows[2].(map[string]any)["openCount"] != float64(1) {
		t.Fatal(out)
	}
	req := httptest.NewRequest("GET", "/api/strategies/two", nil).WithContext(core.WithUser(context.Background(), core.User{ID: "reader"}))
	req.SetPathValue("slug", "two")
	row, ok := s.find(httptest.NewRecorder(), req)
	if !ok || row.Slug != "two" || calls != 3 {
		t.Fatal(row, ok, calls)
	}
}
func TestStrategyStoreFailuresAreHourlyAndBounded(t *testing.T) {
	var logs bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500); fmt.Fprint(w, "private body") }))
	defer server.Close()
	app := &core.App{Client: server.Client(), Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "private key"}, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	store := NewStore(app)
	now := time.Now()
	store.now = func() time.Time { return now }
	for range 2 {
		_, _ = store.List(context.Background())
	}
	now = now.Add(time.Hour)
	_, _ = store.List(context.Background())
	if strings.Count(logs.String(), "strategy_store_failed") != 2 || !strings.Contains(logs.String(), "status=500 class=http") || strings.Contains(logs.String(), "private") || strings.Contains(logs.String(), server.URL) {
		t.Fatal(logs.String())
	}
}
func TestImportStageLogs(t *testing.T) {
	for _, stage := range []string{"list", "model", "validate", "store", "accepted"} {
		t.Run(stage, func(t *testing.T) {
			s, store, _ := importFixture(t)
			var logs bytes.Buffer
			s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			switch stage {
			case "list":
				store.fail = true
			case "model":
				s.SetImporter(func(context.Context, string) (ImportResult, error) { return ImportResult{}, ErrUnavailable })
			case "validate":
				s.SetImporter(func(context.Context, string) (ImportResult, error) { return ImportResult{}, nil })
			case "store":
				s.SetImporter(func(context.Context, string) (ImportResult, error) {
					store.fail = true
					return ImportResult{Definition: simple()}, nil
				})
			}
			_, _ = callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
			expected := stage
			if stage == "accepted" {
				expected = "store"
			}
			for _, field := range []string{"strategy_import", "stage=" + expected, "duration_ms=", "request_id="} {
				if !strings.Contains(logs.String(), field) {
					t.Fatal(field, logs.String())
				}
			}
			if stage == "accepted" && (!strings.Contains(logs.String(), "outcome=accepted") || !strings.Contains(logs.String(), "id=draft-2")) {
				t.Fatal(logs.String())
			}
			if strings.Contains(logs.String(), "private") {
				t.Fatal(logs.String())
			}
		})
	}
}

func TestStrategySlotOutcomeFields(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s, _, source := serviceFixture(t)
		source.batch.Bars = loadServiceBars(t)
		if fail {
			source.err = ErrUnavailable
		}
		var logs bytes.Buffer
		s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		s.refresh(context.Background(), false)
		event := "strategy_run_complete"
		if fail {
			event = "strategy_run_failed"
		}
		for _, field := range []string{event, "slot=2026-11-11:16:17", "attempt=1", "duration_ms="} {
			if !strings.Contains(logs.String(), field) {
				t.Fatal(field, logs.String())
			}
		}
	}
}
func TestImportLogPropagatesRequestID(t *testing.T) {
	s, _, _ := importFixture(t)
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	s.app.Env["NODE_ENV"] = "development"
	s.app.Env["ALLOW_LOCAL_PREVIEW"] = "true"
	handler := core.Handler(s.app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.importDefinition(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: "owner"})))
	}))
	req := httptest.NewRequest("POST", "http://127.0.0.1:3000/api/strategies/import", strings.NewReader(validImportBody()))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Origin", "http://127.0.0.1:5174")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	id := w.Header().Get("X-Request-Id")
	if w.Code != 200 || id == "" || !strings.Contains(logs.String(), "request_id="+id) {
		t.Fatal(w.Code, id, logs.String())
	}
}
