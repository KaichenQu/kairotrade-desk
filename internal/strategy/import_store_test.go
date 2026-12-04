package strategy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"kairotrade/internal/core"
)

func TestDraftInsertUniqueConflictAndFailure(t *testing.T) {
	for _, failure := range []int{0, 503, 404} {
		t.Run(http.StatusText(failure), func(t *testing.T) {
			var mu sync.Mutex
			rows := map[string]Strategy{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if failure != 0 {
					w.WriteHeader(failure)
					return
				}
				if r.Method != "POST" || r.URL.Path != "/rest/v1/strategies" || r.Header.Get("Prefer") != "return=representation" || r.Header.Get("apikey") != "fixture" {
					t.Error(r.Method, r.URL, r.Header)
				}
				var row Strategy
				if json.NewDecoder(r.Body).Decode(&row) != nil {
					t.Error("insert body")
				}
				if row.Status != "draft" || row.Visibility != "private" || row.OwnerUserID == nil || *row.OwnerUserID != "owner" {
					t.Error(row)
				}
				mu.Lock()
				defer mu.Unlock()
				if _, found := rows[row.Slug]; found {
					w.WriteHeader(409)
					return
				}
				row.ID = "created"
				rows[row.Slug] = row
				_ = json.NewEncoder(w).Encode([]Strategy{row})
			}))
			defer server.Close()
			store := NewStore(&core.App{Client: server.Client(), Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture"}})
			if failure != 0 {
				if _, err := store.CreateDraft(context.Background(), "test", simple(), "owner"); err != ErrUnavailable {
					t.Fatal(err)
				}
				return
			}
			errors := make(chan error, 2)
			for i := 0; i < 2; i++ {
				go func() { _, err := store.CreateDraft(context.Background(), "same", simple(), "owner"); errors <- err }()
			}
			successes, conflicts := 0, 0
			for i := 0; i < 2; i++ {
				switch err := <-errors; err {
				case nil:
					successes++
				case ErrSlugConflict:
					conflicts++
				default:
					t.Fatal(err)
				}
			}
			mu.Lock()
			count := len(rows)
			mu.Unlock()
			if successes != 1 || conflicts != 1 || count != 1 {
				t.Fatal(successes, conflicts, count)
			}
		})
	}
}

func TestDraftStoreRejectsReservedSlugs(t *testing.T) {
	store := NewStore(&core.App{})
	for _, slug := range []string{"scan", "c41-core-v2"} {
		if _, err := store.CreateDraft(context.Background(), slug, simple(), "owner"); err != ErrSlugConflict {
			t.Fatal(slug, err)
		}
	}
}
