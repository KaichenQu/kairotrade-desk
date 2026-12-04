package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestStoreHTTPContract(t *testing.T) {
	calls := map[string]int{}
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls[r.URL.Path]++
		if r.Header.Get("apikey") != "fixture" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing service auth")
		}
		if fail {
			w.WriteHeader(404)
			return
		}
		switch r.URL.Path {
		case "/rest/v1/strategies":
			if r.Method == "PATCH" {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["status"] != nil {
					if body["status"] != "active" || r.URL.Query().Get("status") != "eq.draft" || r.Header.Get("Prefer") != "return=representation" {
						t.Error(body, r.URL, r.Header)
					}
					_ = json.NewEncoder(w).Encode([]map[string]string{{"id": "id"}})
					return
				}
				if r.URL.Query().Get("id") != "eq.id" || body["visibility"] != "private" || body["updated_at"] == nil {
					t.Error(body)
				}
				w.WriteHeader(204)
				return
			}
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			if r.URL.Query().Get("limit") != "100" {
				t.Error("definition page must fit the response budget", r.URL)
			}
			out := []Strategy{}
			for i := offset; i < 501 && i < offset+100; i++ {
				out = append(out, Strategy{ID: strconv.Itoa(i), Slug: strconv.Itoa(i)})
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/rest/v1/strategy_signals":
			q := r.URL.Query()
			if q.Get("limit") == "100" && q.Get("status") != "not.in.(pending,open,unresolved)" {
				t.Error("ended filter absent", q)
			}
			if q.Get("strategy_id") != "eq.id" {
				t.Error(q)
			}
			out := []Signal{}
			if q.Get("limit") == "500" && q.Get("status") == "in.(pending,open,unresolved)" {
				if q.Has("offset") {
					t.Error("active group must be bounded to one page", q)
				}
				out = make([]Signal, 500)
			}
			if q.Get("status") == "in.(pending,open)" && q.Get("offset") == "0" {
				out = make([]Signal, 500)
			}
			if q.Get("or") != "" && q.Get("offset") == "0" {
				out = make([]Signal, 500)
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/rest/v1/rpc/seed_builtin_strategy":
			var body struct {
				Definition Definition `json:"p_definition"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Definition.Name != CoreV2().Name {
				t.Error("seed")
			}
			_ = json.NewEncoder(w).Encode(false)
		case "/rest/v1/rpc/apply_strategy_run":
			var body struct {
				Payload []RunUpdate `json:"payload"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Payload) != 1 {
				t.Error("run payload")
			}
			w.WriteHeader(204)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	app := &core.App{Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture"}, Client: server.Client()}
	store := NewStore(app)
	ctx := context.Background()
	if err := store.Seed(ctx, CoreV2()); err != nil {
		t.Fatal(err)
	}
	rows, err := store.List(ctx)
	if err != nil || len(rows) != 501 {
		t.Fatal(len(rows), err)
	}
	for _, active := range []bool{false, true} {
		rows, err := store.Signals(ctx, "id", active)
		want := 0
		if active {
			want = 500
		}
		if err != nil || len(rows) != want {
			t.Fatal(len(rows), err)
		}
	}
	if rows, err := store.DisplayActive(ctx, "id"); err != nil || len(rows) != 500 {
		t.Fatal(len(rows), err)
	}
	if rows, err := store.History(ctx, "id", time.Now()); err != nil || len(rows) != 500 {
		t.Fatal(len(rows), err)
	}
	if err := store.Save(ctx, []RunUpdate{{StrategyID: "id"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Visibility(ctx, "id", "private"); err != nil {
		t.Fatal(err)
	}
	if err := store.Activate(ctx, "id"); err != nil {
		t.Fatal(err)
	}
	fail = true
	if _, err := store.List(ctx); err != ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := store.Signals(ctx, "id", true); err != ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := store.DisplayActive(ctx, "id"); err != ErrUnavailable {
		t.Fatal(err)
	}
	if _, err := store.History(ctx, "id", time.Now()); err != ErrUnavailable {
		t.Fatal(err)
	}
	app.Env["SUPABASE_SERVICE_ROLE_KEY"] = ""
	if err := store.Seed(ctx, CoreV2()); err != ErrUnavailable {
		t.Fatal(err)
	}
	if calls["/rest/v1/strategies"] != 9 {
		t.Fatal(calls)
	}
}

func TestServiceUsesRankedScanStore(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("select") == "trade_date" {
			_ = json.NewEncoder(w).Encode([]map[string]string{{"trade_date": "2026-11-11"}})
			return
		}
		if r.URL.Query().Get("scan_candidates.order") != "rank.asc" {
			t.Error("scan rank lost", r.URL)
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"trade_date": "2026-11-11", "paid_comment_status": "unconfigured", "scan_candidates": []map[string]any{{"ticker": "NVDA"}, {"ticker": "AMD"}}}})
	}))
	defer server.Close()
	app := &core.App{Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture"}, Client: server.Client()}
	s := New(app, nil)
	candidates, err := s.candidates(context.Background())
	if err != nil || len(candidates) != 2 || candidates[0] != "NVDA" || candidates[1] != "AMD" {
		t.Fatal(candidates, err)
	}
}

func TestUndecodableRowDoesNotBreakHealthyStrategies(t *testing.T) {
	s, _, source := serviceFixture(t)
	source.batch.Bars = loadServiceBars(t)
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	row := Strategy{ID: "healthy", Slug: "healthy", Name: CoreV2().Name, Definition: CoreV2(), Status: "active", Visibility: "public"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/v1/strategies":
			if r.Method == "PATCH" {
				w.WriteHeader(204)
				return
			}
			raw, _ := json.Marshal(row)
			fmt.Fprintf(w, `[%s,{"id":"bad","slug":"bad","status":"active","definition":{"version":"future"}}]`, raw)
		case "/rest/v1/strategy_signals":
			fmt.Fprint(w, `[]`)
		case "/rest/v1/rpc/apply_strategy_run":
			w.WriteHeader(204)
		case "/rest/v1/rpc/seed_builtin_strategy":
			fmt.Fprint(w, `true`)
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	s.app.Client = server.Client()
	s.app.Env["SUPABASE_URL"] = server.URL
	s.app.Env["OWNER_USER_ID"] = "owner"
	s.store = NewStore(s.app)
	rows, err := s.store.List(context.Background())
	if err != nil || len(rows) != 1 || rows[0].Slug != "healthy" || !strings.Contains(logs.String(), "strategy_definition_decode_failed") {
		t.Fatal(rows, err, logs.String())
	}
	for _, route := range []struct{ method, path, body string }{{"GET", "/api/strategies", ""}, {"GET", "/api/strategies/healthy", ""}, {"PATCH", "/api/strategies/healthy", `{"visibility":"private"}`}} {
		if status, out := callAPI(t, s, route.method, route.path, route.body, core.User{ID: "owner"}); status != 200 {
			t.Fatal(status, out)
		}
	}
	s.refresh(context.Background(), false)
	if source.calls != 1 {
		t.Fatal("healthy strategy not run")
	}
	if err := s.store.Seed(context.Background(), CoreV2()); err != nil || !strings.Contains(logs.String(), "strategy_builtin_seed_skipped") {
		t.Fatal(err, logs.String())
	}
}

func TestActivationCompareAndSet(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(strconv.FormatBool(fail), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if fail {
					w.WriteHeader(503)
				} else {
					fmt.Fprint(w, `[]`)
				}
			}))
			defer server.Close()
			store := NewStore(&core.App{Client: server.Client(), Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture"}})
			want := ErrNotDraft
			if fail {
				want = ErrUnavailable
			}
			if err := store.Activate(context.Background(), "id"); err != want {
				t.Fatal(err)
			}
		})
	}
}
