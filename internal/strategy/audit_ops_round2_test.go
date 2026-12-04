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

func TestCancelledFailureDoesNotMaskTransport(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		server.Close()
		var logs bytes.Buffer
		app := &core.App{Client: server.Client(), Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "private-key"}, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
		store := NewStore(app)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if deadline {
			ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer cancel()
		}
		_, _ = store.List(ctx)
		_, _ = store.List(context.Background())
		want := 1
		if deadline {
			want = 2
		}
		if strings.Count(logs.String(), "strategy_store_failed") != want || !strings.Contains(logs.String(), "class=transport") || strings.Contains(logs.String(), "class=cancelled") || strings.Contains(logs.String(), "private-key") {
			t.Fatal(deadline, logs.String())
		}
	}
}
func TestPlainOpenCountsAndUnknownLimit(t *testing.T) {
	s, _, _ := serviceFixture(t)
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	limited := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == "/rest/v1/strategies" {
			fmt.Fprint(w, `[{"id":"one","slug":"one","status":"active","visibility":"public"},{"id":"two","slug":"two","status":"active","visibility":"public"}]`)
			return
		}
		if r.URL.Path != "/rest/v1/strategy_signals" || q.Get("select") != "strategy_id" || q.Get("status") != "eq.open" || q.Get("strategy_id") != `in.("one","two")` || q.Get("limit") != "500" || strings.Contains(r.URL.RawQuery, "count") {
			t.Error(r.URL)
		}
		if limited {
			rows := make([]map[string]string, 500)
			for i := range rows {
				rows[i] = map[string]string{"strategy_id": "one"}
			}
			json.NewEncoder(w).Encode(rows)
			return
		}
		fmt.Fprint(w, `[{"strategy_id":"one"},{"strategy_id":"one"},{"strategy_id":"two"}]`)
	}))
	defer server.Close()
	s.app.Client = server.Client()
	s.app.Env["SUPABASE_URL"] = server.URL
	s.store = NewStore(s.app)
	counts, err := s.store.OpenCounts(context.Background(), []string{"one", "two"})
	if err != nil || counts["one"] != 2 || counts["two"] != 1 {
		t.Fatal(counts, err)
	}
	limited = true
	for range 2 {
		status, out := callAPI(t, s, "GET", "/api/strategies", "", core.User{ID: "reader"})
		if status != 200 {
			t.Fatal(status, out)
		}
		for _, row := range out["strategies"].([]any) {
			if count, present := row.(map[string]any)["openCount"]; present && count != nil {
				t.Fatal("limit count was guessed", out)
			}
		}
	}
	if strings.Count(logs.String(), "strategy_open_counts_unknown") != 1 {
		t.Fatal(logs.String())
	}
}
func TestMetadataBadRowIsSkippedAndDetailFiltersVersion(t *testing.T) {
	s, _, _ := serviceFixture(t)
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("definition->>version") != "eq.1" {
			t.Error("version filter absent", r.URL)
		}
		if r.URL.Query().Get("slug") != "" {
			json.NewEncoder(w).Encode([]Strategy{{ID: "good", Slug: "good", Definition: CoreV2()}})
			return
		}
		fmt.Fprint(w, `[{"id":"good","slug":"good","source":{"author":"Owner"},"timeframe":"30m"},{"id":"bad","source":42},{"id":"bad-definition","definition":{"version":"bad"}},{"id":"also-good","slug":"also-good","source":{"author":"Other"},"timeframe":"30m"}]`)
	}))
	defer server.Close()
	s.app.Client = server.Client()
	s.app.Env["SUPABASE_URL"] = server.URL
	store := NewStore(s.app)
	for range 2 {
		rows, err := store.ListVisible(context.Background(), core.User{ID: "reader"}, false)
		if err != nil || len(rows) != 2 {
			t.Fatal(rows, err)
		}
	}
	if _, err := store.FindVisible(context.Background(), "good", core.User{ID: "reader"}, false); err != nil {
		t.Fatal(err)
	}
	if strings.Count(logs.String(), "class=decode") != 1 {
		t.Fatal(logs.String())
	}
}
func TestImportLogUsesRowID(t *testing.T) {
	s, _, _ := importFixture(t)
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
	if status != 200 || !strings.Contains(logs.String(), "id=draft-2") || strings.Contains(logs.String(), "slug=") || strings.Contains(logs.String(), "Owner title") || strings.Contains(logs.String(), "owner-title") {
		t.Fatal(status, out, logs.String())
	}
}
