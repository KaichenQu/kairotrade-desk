package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func callAPI(t *testing.T, s *Service, method, path, body string, user core.User) (int, map[string]any) {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req = req.WithContext(core.WithUser(req.Context(), user))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("private cache boundary")
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return w.Code, out
}
func TestStrategyVisibilityAndPatch(t *testing.T) {
	owner := core.User{ID: "owner"}
	other := core.User{ID: "other"}
	site := core.User{ID: "site"}
	for _, tc := range []struct {
		name, visibility, status string
		user                     core.User
		method, body             string
		code                     int
	}{
		{"private other", "private", "active", other, "GET", "", 404}, {"private owner", "private", "active", owner, "GET", "", 200},
		{"draft other", "public", "draft", other, "GET", "", 404}, {"draft owner", "private", "draft", owner, "GET", "", 200},
		{"owner patch", "private", "active", owner, "PATCH", `{"visibility":"public"}`, 200},
		{"other visible", "public", "active", other, "PATCH", `{"visibility":"private"}`, 403},
		{"other invisible", "private", "active", other, "PATCH", `{"visibility":"public"}`, 404},
		{"unknown field", "public", "active", owner, "PATCH", `{"visibility":"public","name":"x"}`, 400},
		{"wrong value", "public", "active", owner, "PATCH", `{"visibility":"all"}`, 400},
		{"duplicate", "public", "active", owner, "PATCH", `{"visibility":"public","visibility":"private"}`, 400},
		{"trailing", "public", "active", owner, "PATCH", `{"visibility":"public"}{}`, 400},
		{"large", "public", "active", owner, "PATCH", `{"visibility":"` + strings.Repeat("x", 1100) + `"}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, _ := serviceFixture(t)
			store.rows[0].OwnerUserID = &owner.ID
			store.rows[0].Visibility = tc.visibility
			store.rows[0].Status = tc.status
			status, _ := callAPI(t, s, tc.method, "/api/strategies/c41-core-v2", tc.body, tc.user)
			if status != tc.code {
				t.Fatal(status, tc.code)
			}
		})
	}
	s, store, _ := serviceFixture(t)
	s.app.Env["OWNER_USER_ID"] = "site"
	code, out := callAPI(t, s, "PATCH", "/api/strategies/c41-core-v2", `{"visibility":"private"}`, site)
	if code != 200 || out["canEdit"] != true || store.rows[0].Visibility != "private" {
		t.Fatal(code, out)
	}
	if code, _ = callAPI(t, s, "GET", "/api/strategies/c41-core-v2", "", other); code != 404 {
		t.Fatal(code)
	}
	s.app.Env["OWNER_USER_ID"] = ""
	s.app.Env["OWNER_EMAIL"] = " Site@Example.com "
	if !s.siteOwner(core.User{ID: "email", Email: "site@example.COM"}) {
		t.Fatal("email fallback")
	}
	s.app.Env["OWNER_USER_ID"] = "site"
	if s.siteOwner(core.User{ID: "email", Email: "site@example.com"}) {
		t.Fatal("ID did not take precedence")
	}
}
func TestStrategyResponseShapes(t *testing.T) {
	s, store, _ := serviceFixture(t)
	owner := core.User{ID: "owner"}
	other := core.User{ID: "other"}
	private := store.rows[0]
	private.ID = "private"
	private.Slug = "private"
	private.OwnerUserID = &owner.ID
	private.Visibility = "private"
	draft := private
	draft.ID = "draft"
	draft.Slug = "draft"
	draft.Status = "draft"
	draft.Visibility = "public"
	store.rows = append(store.rows, private, draft)
	at := ny(t, "2026-11-11", "15:30")
	store.signals = []Signal{{StrategyID: "builtin", Symbol: "SPY", Direction: "long", SignalAt: at, Status: "pending", ReferencePrice: 100, StopPrice: pointer(98), TargetPrice: pointer(104)}, {StrategyID: "builtin", Symbol: "OLD", Direction: "short", SignalAt: at.Add(-time.Hour), Status: "open", ReferencePrice: 100, EntryAt: &at, EntryPrice: pointer(101)}}
	code, out := callAPI(t, s, "GET", "/api/strategies", "", other)
	rows := out["strategies"].([]any)
	if code != 200 || len(rows) != 1 || out["canImport"] != false || rows[0].(map[string]any)["openCount"] != float64(1) {
		t.Fatal(code, out)
	}
	_, out = callAPI(t, s, "GET", "/api/strategies", "", owner)
	if len(out["strategies"].([]any)) != 3 {
		t.Fatal(out)
	}
	_, out = callAPI(t, s, "GET", "/api/strategies/c41-core-v2", "", other)
	sig := out["signals"].([]any)[0].(map[string]any)
	if sig["provisional"] != true || sig["entryAt"] != nil || sig["entryPrice"] != nil || sig["exitPrice"] != nil || sig["stopPrice"] != float64(98) || out["universeCount"] != float64(5) {
		t.Fatal(out)
	}
	if _, ok := out["rules"].([]any); !ok {
		t.Fatal("rules not structured")
	}
	store.rows = nil
	_, out = callAPI(t, s, "GET", "/api/strategies", "", other)
	if out["strategies"] == nil || len(out["strategies"].([]any)) != 0 {
		t.Fatal(out)
	}
	store.rows = []Strategy{private}
	store.signals = nil
	_, out = callAPI(t, s, "GET", "/api/strategies/private", "", owner)
	if out["signals"] == nil || len(out["signals"].([]any)) != 0 {
		t.Fatal(out)
	}
}
func TestStrategyUnavailableAndGuests(t *testing.T) {
	for _, missingKey := range []bool{false, true} {
		for _, route := range []struct{ method, path, body string }{{"GET", "/api/strategies", ""}, {"GET", "/api/strategies/c41-core-v2", ""}, {"PATCH", "/api/strategies/c41-core-v2", `{"visibility":"public"}`}} {
			s, store, _ := serviceFixture(t)
			if missingKey {
				s.app.Env["SUPABASE_SERVICE_ROLE_KEY"] = ""
			} else {
				store.fail = true
			}
			code, out := callAPI(t, s, route.method, route.path, route.body, core.User{ID: "user"})
			if code != 503 || out["status"] != "unavailable" || out["strategies"] == nil || out["signals"] == nil {
				t.Fatal(code, out)
			}
			code, out = callAPI(t, s, route.method, route.path, route.body, core.User{})
			if code != 401 || out["code"] != "AUTH_REQUIRED" {
				t.Fatal(code, out)
			}
		}
	}
	s, store, _ := serviceFixture(t)
	store.signals = []Signal{{StrategyID: "builtin", Symbol: "FOLLOW", Status: "open"}}
	s.candidates = func(context.Context) ([]string, error) { return nil, ErrUnavailable }
	if code, out := callAPI(t, s, "GET", "/api/strategies/c41-core-v2", "", core.User{ID: "user"}); code != 200 || out["universeCount"] != float64(5) {
		t.Fatal(code, out)
	}
}

func TestActivateDraft(t *testing.T) {
	for _, tc := range []struct {
		name, status, visibility, user, body string
		code                                 int
	}{
		{"owner", "draft", "private", "owner", `{"status":"active"}`, 200},
		{"other", "draft", "public", "other", `{"status":"active"}`, 404},
		{"wrong status", "draft", "private", "owner", `{"status":"draft"}`, 400},
		{"already active", "active", "public", "owner", `{"status":"active"}`, 400},
		{"mixed", "draft", "private", "owner", `{"status":"active","visibility":"public"}`, 400},
		{"mixed null", "draft", "private", "owner", `{"status":"active","visibility":null}`, 400},
		{"null", "draft", "private", "owner", `{"status":null}`, 400},
		{"wrong casing", "draft", "private", "owner", `{"Status":"active"}`, 400},
		{"visible other", "active", "public", "other", `{"status":"active"}`, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, _ := serviceFixture(t)
			owner := "owner"
			store.rows[0].OwnerUserID = &owner
			store.rows[0].Status = tc.status
			store.rows[0].Visibility = tc.visibility
			code, out := callAPI(t, s, "PATCH", "/api/strategies/c41-core-v2", tc.body, core.User{ID: tc.user})
			if code != tc.code {
				t.Fatal(code, out)
			}
			if code == 200 {
				if out["status"] != "active" || store.rows[0].Status != "active" || store.rows[0].Visibility != tc.visibility {
					t.Fatal(out, store.rows[0])
				}
			} else if store.rows[0].Status != tc.status {
				t.Fatal("rejected request mutated draft")
			}
		})
	}
	s, store, _ := serviceFixture(t)
	s.app.Env["OWNER_USER_ID"] = "site"
	store.rows[0].Status = "draft"
	store.rows[0].Visibility = "private"
	if code, out := callAPI(t, s, "PATCH", "/api/strategies/c41-core-v2", `{"status":"active"}`, core.User{ID: "site"}); code != 200 || out["status"] != "active" {
		t.Fatal(code, out)
	}
}
