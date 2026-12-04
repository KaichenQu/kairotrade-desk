package accounts

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSupabaseStallHasTenSecondDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	env := sbEnv()
	env["SUPABASE_URL"] = server.URL
	s, _ := fixture(env, nil)
	s.app.Client = server.Client()
	start := time.Now()
	_, err := s.sb(context.Background(), "GET", "journal_entries", nil, "")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 11*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func TestR2DeadlineCoversBodyAndIsCancelledOnClose(t *testing.T) {
	var requestContext context.Context
	s, _ := fixture(map[string]string{}, func(r *http.Request) (*http.Response, error) {
		requestContext = r.Context()
		deadline, ok := requestContext.Deadline()
		if !ok || time.Until(deadline) > 30*time.Second || time.Until(deadline) < 29*time.Second {
			t.Error("missing bounded R2 deadline")
		}
		return response(200, map[string]any{}), nil
	})
	r, err := s.r2Fetch(context.Background(), "GET", "fixture", "", "")
	if err != nil || requestContext.Err() != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if requestContext.Err() != context.Canceled {
		t.Fatal("R2 context outlived body")
	}
}
