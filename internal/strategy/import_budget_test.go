package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestImportBudgetFitsEdgeTimeout(t *testing.T) {
	// The edge proxy stops waiting after 100 s, so the server must answer first.
	if importDeadline >= 100*time.Second {
		t.Fatal("import deadline reaches the edge timeout", importDeadline)
	}
	if importDeadline != 95*time.Second || importStoreMargin != 15*time.Second || importDeadline-importStoreMargin != 80*time.Second {
		t.Fatal("unexpected request, store, or importer budget", importDeadline, importStoreMargin)
	}
}

func TestImportBudgetReservesStoreMargin(t *testing.T) {
	s, store, _ := importFixture(t)
	ctx, cancel := context.WithTimeout(core.WithUser(context.Background(), core.User{ID: "owner"}), importStoreMargin+50*time.Millisecond)
	defer cancel()
	deadline, _ := ctx.Deadline()
	s.SetImporter(func(modelCtx context.Context, _ string) (ImportResult, error) {
		modelDeadline, _ := modelCtx.Deadline()
		if !modelDeadline.Equal(deadline.Add(-importStoreMargin)) {
			t.Error("missing store margin", modelDeadline, deadline)
		}
		<-modelCtx.Done()
		return ImportResult{}, modelCtx.Err()
	})
	req := httptest.NewRequest("POST", "/api/strategies/import", strings.NewReader(validImportBody())).WithContext(ctx)
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 503 || out["code"] != "STRATEGIES_UNAVAILABLE" || ctx.Err() != nil || time.Until(deadline) < importStoreMargin-time.Second || len(store.rows) != 1 {
		t.Fatal(w.Code, out, ctx.Err(), time.Until(deadline))
	}
	s.SetImporter(func(context.Context, string) (ImportResult, error) { return ImportResult{Definition: simple()}, nil })
	if status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"}); status != 200 {
		t.Fatal("slot not released", status, out)
	}
}

func TestImportAdmissionOutcomes(t *testing.T) {
	for _, tc := range []struct {
		busy bool
		body string
		want string
	}{{false, "{}", "rejected"}, {true, validImportBody(), "busy"}} {
		s, _, _ := importFixture(t)
		var logs bytes.Buffer
		s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		token := ""
		if tc.busy {
			token, _, _ = s.app.Cache.Acquire(context.Background(), importLeaseKey, importLeaseTTL)
		}
		_, _ = callAPI(t, s, "POST", "/api/strategies/import", tc.body, core.User{ID: "owner"})
		_ = s.app.Cache.Release(context.Background(), importLeaseKey, token)
		if !strings.Contains(logs.String(), "outcome="+tc.want) || strings.Contains(logs.String(), "outcome=invalid") {
			t.Fatal(logs.String())
		}
	}
}

func TestImportPanicOutcomeAndSlotRelease(t *testing.T) {
	s, _, _ := importFixture(t)
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	s.SetImporter(func(context.Context, string) (ImportResult, error) { panic("private importer text") })
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic probe did not panic")
			}
		}()
		_, _ = callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
	}()
	if !strings.Contains(logs.String(), "outcome=unavailable") || strings.Contains(logs.String(), "outcome=rejected") || strings.Contains(logs.String(), "private importer text") {
		t.Fatal(logs.String())
	}
	s.SetImporter(func(context.Context, string) (ImportResult, error) { return ImportResult{Definition: simple()}, nil })
	if status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"}); status != 200 {
		t.Fatal(status, out)
	}
}
