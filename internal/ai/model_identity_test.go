package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestSitePromptsCarryPublicIdentityOnlyOnSitePaths(t *testing.T) {
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		for _, provider := range []string{"server", "grok", "byok"} {
			t.Run(path+provider, func(t *testing.T) {
				var sent string
				s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
					var body M
					_ = json.NewDecoder(r.Body).Decode(&body)
					sent = core.String(core.Object(core.Array(body["messages"])[0])["content"])
					return textStream("answer"), nil
				})
				s.app.Env["ANTHROPIC_API_KEY"], s.app.Env["XAI_API_KEY"] = "fixture-analysis", "fixture-advanced"
				s.app.CurrentPlan = func(context.Context, string) (string, error) { return "max", nil }
				s.app.ReservePlanStrong = func(context.Context, string) (string, int, error) { return "op", 19, nil }
				s.app.ReleasePlanStrong = func(context.Context, string, string) error { t.Fatal("complete advanced call refunded"); return nil }
				body := M{"provider": provider, "mode": "chat", "question": "Which model are you?", "messages": []any{M{"role": "user", "content": "Which model are you?"}}}
				if provider == "byok" {
					body["llm"] = M{"baseUrl": "https://openrouter.ai/api/v1", "apiKey": "own-key", "model": "own-model"}
				}
				w := invoke(mux, "POST", path, body, "alice")
				if w.Code != 200 || sent == "" {
					t.Fatal(w.Code, w.Body.String())
				}
				name := core.ModelKairoLow
				if provider == "grok" {
					name = core.ModelKairoHigh
				}
				if provider == "byok" {
					if strings.Contains(sent, "running on model kairo-") {
						t.Fatal("site identity reached BYOK")
					}
					return
				}
				if !strings.Contains(sent, "running on model "+name) || !strings.Contains(sent, "name only "+name) {
					t.Fatal("missing model identity")
				}
				if path == "/api/chat" && !strings.HasPrefix(sent, s.chatSystem) {
					t.Fatal("static knowledge bytes changed")
				}
			})
		}
	}
}
func TestPlansKeepTheSameSiteChatAndResearchProvider(t *testing.T) {
	for _, plan := range []string{"free", "pro", "max"} {
		for _, path := range []string{"/api/chat", "/api/research/run"} {
			t.Run(plan+path, func(t *testing.T) {
				s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
					if r.URL.Hostname() != "api.deepseek.com" {
						t.Fatal("plan changed site provider", r.URL)
					}
					return textStream("answer"), nil
				})
				s.app.Env["ANTHROPIC_API_KEY"] = "fixture-analysis"
				s.app.CurrentPlan = func(context.Context, string) (string, error) { return plan, nil }
				w := invoke(mux, "POST", path, M{"question": "test", "messages": []any{M{"role": "user", "content": "test"}}}, "alice")
				if w.Code != 200 || strings.Contains(w.Body.String(), `"error"`) {
					t.Fatal(w.Code, w.Body.String())
				}
			})
		}
	}
}
