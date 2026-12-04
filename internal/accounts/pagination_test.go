package accounts

import (
	"net/http"
	"testing"
)

func TestPrivateListHasMore(t *testing.T) {
	for _, path := range []string{"/api/journal", "/api/notes"} {
		for _, count := range []int{1, 2, 3} {
			_, mux := fixture(map[string]string{"SUPABASE_URL": "https://example.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "test"}, func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("limit") != "3" || r.URL.Query().Get("offset") != "2" {
					t.Fatal(r.URL)
				}
				rows := []any{}
				for i := 0; i < count; i++ {
					rows = append(rows, map[string]any{"id": i})
				}
				return response(200, rows), nil
			})
			w := invoke(mux, "GET", path+"?limit=2&offset=2", nil, "", "alice", "")
			data := decoded(t, w)
			key := "entries"
			if path == "/api/notes" {
				key = "notes"
			}
			if w.Code != 200 || data["has_more"] != (count > 2) || len(data[key].([]any)) != min(count, 2) {
				t.Fatal(w.Code, data)
			}
		}
	}
}

func TestBrokerStatusDisclosesAuthorizationOnly(t *testing.T) {
	_, mux := fixture(nil, func(*http.Request) (*http.Response, error) { t.Fatal("status must stay local"); return nil, nil })
	for _, path := range []string{"/api/connections/plaid/status", "/api/connections/mcp/ibkr/status"} {
		w := invoke(mux, "GET", path, nil, "", "alice", "")
		data := decoded(t, w)
		if w.Code != 200 || data["dataConsumed"] != false || data["dataUsage"] != "authorization_only" {
			t.Fatal(w.Code, data)
		}
	}
}
