package ai

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func localResearchRequest(provider, owner string) *http.Request {
	r := httptest.NewRequest("POST", "http://127.0.0.1:3000/api/research/run", strings.NewReader(encode(M{"question": "研究市场", "provider": provider})))
	r.RemoteAddr = "127.0.0.1:54321"
	r.Header.Set("Origin", "http://127.0.0.1:5174")
	return r.WithContext(core.WithUser(r.Context(), core.User{ID: owner}))
}

func TestLocalResearchBypassesAppCreditsAndRejectsSharedRuntime(t *testing.T) {
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://api.openai.com/v1/models":
			return mockResponse(`{"models":[{"slug":"fixture-model","visibility":"list"}]}`), nil
		case "https://api.openai.com/v1/responses":
			var body M
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["store"] != false || body["stream"] != true || body["tools"] != nil {
				t.Fatal("unsafe local request")
			}
			return mockResponse("data: {\"type\":\"response.output_text.delta\",\"delta\":\"中文研究\"}\n\ndata: {\"type\":\"response.completed\"}\n\n"), nil
		}
		return nil, fmt.Errorf("unexpected upstream %s", r.URL)
	})
	s.app.Env["NODE_ENV"] = "development"
	s.app.Env["KAIRO_LOCAL_SUBSCRIPTIONS"] = "true"
	s.app.Env["HOST"] = "127.0.0.1"
	s.app.Env["PORT"] = "3000"
	s.app.ReserveCredits = func(context.Context, string, string, int) (core.CreditReservation, error) {
		t.Fatal("local research reserved app credits")
		return core.CreditReservation{}, nil
	}
	s.app.FinishCredits = func(context.Context, string, string, string, int) (core.CreditSettlement, error) {
		t.Fatal("local research charged app credits")
		return core.CreditSettlement{}, nil
	}
	h := sha256.Sum256([]byte("alice"))
	dir := filepath.Join(s.app.Root, "data", "local-model")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cred := map[string]any{"owner": "alice", "subject": "subject-a", "client_id": "oaiapp_test", "access_token": "fixture-access", "refresh_token": "fixture-refresh", "scope": "chatgpt.tokens.use.direct", "expires_at": time.Now().Add(time.Hour)}
	b, _ := json.Marshal(cred)
	if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%x.json", h[:])), b, 0600); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"codex", "local-browser"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, localResearchRequest(provider, "alice"))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "中文研究") || !strings.Contains(w.Body.String(), `"phase":"complete"`) || !strings.Contains(w.Body.String(), `"provider":"local-browser"`) {
			t.Fatal(w.Code, w.Body.String())
		}
		for _, token := range []string{"codex", "chatgpt", "openai"} {
			if strings.Contains(strings.ToLower(w.Body.String()), token) {
				t.Fatal("private identity in local research reply", token)
			}
		}
	}
	s.app.Env["DEEPSEEK_API_KEY"] = ""
	chat := localResearchRequest("codex", "alice")
	chat.URL.Path = "/api/chat"
	chat.Body = io.NopCloser(strings.NewReader(encode(M{"provider": "codex", "messages": []any{M{"role": "user", "content": "研究市场"}}})))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, chat)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "中文研究") || !strings.Contains(w.Body.String(), "[DONE]") {
		t.Fatal("local chat required a site API key", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, localResearchRequest("codex", "bob"))
	if w.Code != 503 {
		t.Fatal("different owner used subscription", w.Code)
	}
	s.app.Env["NODE_ENV"] = "production"
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, localResearchRequest("codex", "alice"))
	if w.Code != 403 || !strings.Contains(w.Body.String(), "LOCAL_PROVIDER_FORBIDDEN") {
		t.Fatal("production used local subscription", w.Code, w.Body.String())
	}
}
