package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
	"kairotrade/internal/scan"
	"kairotrade/internal/strategy"
)

type offlineTransport struct{}

func (offlineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("upstream disabled in integration tests")
}

func testApplication(t *testing.T, auth bool) http.Handler {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "web", "dist")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><main>Kairotrade</main>"), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	if auth {
		env["SUPABASE_JWT_SECRET"] = "test-secret"
	} else {
		env["NODE_ENV"] = "development"
		env["ALLOW_LOCAL_PREVIEW"] = "true"
	}
	a := &core.App{Root: root, Env: env, Cache: core.NewCache(""), Client: &http.Client{Transport: offlineTransport{}}}
	t.Cleanup(func() { _ = a.Cache.Close() })
	publicMarket := market.New(a)
	return applicationHandler(a, publicMarket, scan.New(a, scan.NewData(a, publicMarket.FinnhubJSON), nil), strategy.New(a, scan.NewData(a, publicMarket.FinnhubJSON)))
}

func TestCompleteRouterPreservesPrivateBoundary(t *testing.T) {
	h := testApplication(t, true)
	for _, route := range []string{
		"GET /api/credits", "GET /api/packs", "POST /api/checkout", "GET /api/journal", "POST /api/journal", "DELETE /api/journal/id", "GET /api/notes", "POST /api/notes/import", "DELETE /api/notes/id",
		"POST /api/chat", "POST /api/translate", "POST /api/llm-test", "GET /api/research/capabilities", "POST /api/research/run", "GET /api/ai-signals", "POST /api/ai-signals/record", "GET /api/intraday-signals",
		"GET /api/token", "GET /api/live", "GET /api/scan", "GET /api/strategies", "GET /api/strategies/c41-core-v2", "PATCH /api/strategies/c41-core-v2", "POST /api/strategies/import",
		"GET /api/local-model/claude/status", "POST /api/local-model/claude/connect", "POST /api/local-model/claude/disconnect",
		"GET /api/connections/providers", "GET /api/connections/snaptrade/status", "POST /api/connections/snaptrade/start", "POST /api/connections/snaptrade/disconnect", "POST /api/connections/plaid/cancel", "POST /api/connections/plaid/complete", "GET /api/connections/mcp/webull/status", "POST /api/connections/mcp/webull/start", "POST /api/connections/mcp/webull/disconnect",
	} {
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader("{}")))
			if w.Code != 401 {
				t.Fatalf("private route %s returned %d", route, w.Code)
			}
		})
	}
}

func TestCompleteRouterPublicAndStaticContracts(t *testing.T) {
	h := testApplication(t, true)
	for _, tc := range []struct {
		method, path string
		status       int
		content      string
	}{
		{"GET", "/api/config", 200, "application/json"},
		{"GET", "/api/quotes", 200, "application/json"},
		{"GET", "/api/spark", 200, "application/json"},
		{"GET", "/api/market-heatmap?market=cn", 501, "application/json"},
		{"GET", "/api/bars", 400, "application/json"},
		{"GET", "/api/news", 503, "application/json"},
		{"GET", "/api/disclosures", 200, "application/json"},
		{"GET", "/api/macro", 503, "application/json"},
		{"GET", "/api/filings?symbol=NVDA", 503, "application/json"},
		{"POST", "/api/price-action/evaluate", 400, "application/json"},
		{"GET", "/api/price-action/structures", 400, "application/json"},
		{"POST", "/api/stripe/webhook", 503, "application/json"},
		{"GET", "/desk", 200, "text/html"},
		{"GET", "/connections", 200, "text/html"},
		{"GET", "/methods/price-action", 200, "text/html"},
		{"GET", "/.git/config", 404, "text/plain"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}")))
			if w.Code != tc.status || !strings.Contains(w.Header().Get("Content-Type"), tc.content) {
				t.Fatalf("got %d %s %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
		})
	}
}

func TestCompleteRouterLocalValidationAndDisabledServices(t *testing.T) {
	h := testApplication(t, false)
	for _, tc := range []struct {
		method, path, body string
		status             int
		field              string
	}{
		{"POST", "/api/chat", `{"messages":"invalid"}`, 400, "Enter a message."},
		{"POST", "/api/research/run", `{"question":""}`, 400, "error"},
		{"POST", "/api/translate", `{}`, 400, "error"},
		{"POST", "/api/llm-test", `{}`, 400, "error"},
		{"GET", "/api/credits", "", 401, "Not authenticated"},
		{"GET", "/api/packs", "", 200, "wallet_cny_1000"},
		{"GET", "/api/notes", "", 401, "error"},
		{"GET", "/api/research/capabilities", "", 200, "unconfigured"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.Host = "127.0.0.1:3000"
			r.RemoteAddr = "127.0.0.1:50000"
			r.Header.Set("Origin", "http://127.0.0.1:5174")
			h.ServeHTTP(w, r.WithContext(context.Background()))
			b, _ := io.ReadAll(w.Result().Body)
			if w.Code != tc.status || !strings.Contains(string(b), tc.field) {
				t.Fatalf("got %d %s", w.Code, b)
			}
		})
	}
}
