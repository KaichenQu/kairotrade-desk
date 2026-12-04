package accounts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestOwnerOHLCVWatchlistServiceRoleAndCap(t *testing.T) {
	for _, email := range []bool{false, true} {
		t.Run(fmt.Sprint(email), func(t *testing.T) {
			env := sbEnv()
			env["OWNER_USER_ID"] = "owner"
			if email {
				delete(env, "OWNER_USER_ID")
				env["OWNER_EMAIL"] = "owner@example.com"
			}
			calls := 0
			s, _ := fixture(env, func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("apikey") != env["SUPABASE_SERVICE_ROLE_KEY"] || r.Header.Get("Authorization") != "Bearer "+env["SUPABASE_SERVICE_ROLE_KEY"] {
					t.Fatal("missing service role")
				}
				if r.URL.Path == "/auth/v1/admin/users" {
					return response(200, map[string]any{"users": []any{map[string]any{"id": "owner", "email": "owner@example.com"}}}), nil
				}
				calls++
				q := r.URL.Query()
				if r.Method != "GET" || r.URL.Path != "/rest/v1/watchlist" || q.Get("select") != "symbol,exchange" || q.Get("limit") != "50" || q.Get("user_id") != "eq.owner" || q.Get("order") != "sort.asc,created_at.asc" {
					t.Fatal(r.URL)
				}
				rows := []any{}
				for i := range 60 {
					rows = append(rows, map[string]any{"symbol": fmt.Sprint("T", i), "exchange": "US"})
				}
				return response(200, rows), nil
			})
			rows, err := s.OwnerWatchlist(context.Background())
			if err != nil || len(rows) != 50 || rows[0] != [2]string{"T0", "US"} || calls != 1 {
				t.Fatal(rows, err, calls)
			}
		})
	}
}

func TestOwnerOHLCVWatchlistFailsClosed(t *testing.T) {
	calls := 0
	s, _ := fixture(nil, func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("secret URL") })
	if _, err := s.OwnerWatchlist(context.Background()); err == nil || calls != 0 {
		t.Fatal(err, calls)
	}
	s.app.Env["SUPABASE_URL"] = "https://supabase.example"
	s.app.Env["SUPABASE_SERVICE_ROLE_KEY"] = "test-key"
	if _, err := s.OwnerWatchlist(context.Background()); err == nil || calls != 0 {
		t.Fatal(err, calls)
	}
	s.app.Env["OWNER_USER_ID"] = "owner"
	if _, err := s.OwnerWatchlist(context.Background()); err == nil || strings.Contains(err.Error(), "secret") || calls != 1 {
		t.Fatal(err, calls)
	}
}
