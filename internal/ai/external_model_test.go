package ai

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestOwnAPIResearchAndChatNeverUseSiteCreditsOrFallback(t *testing.T) {
	for _, endpoint := range []string{"/api/research/run", "/api/chat"} {
		for _, complete := range []bool{true, false} {
			t.Run(endpoint+map[bool]string{true: "/complete", false: "/interrupted"}[complete], func(t *testing.T) {
				calls := 0
				s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
					calls++
					if r.URL.String() != "https://openrouter.ai/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-user-key" {
						t.Fatal("own API silently fell back", r.URL)
					}
					data := "data: {\"choices\":[{\"delta\":{\"content\":\"自有模型回答\"}}]}\n\n"
					if complete {
						data += "data: [DONE]\n\n"
					}
					return mockResponse(data), nil
				})
				s.app.ReserveCredits = func(context.Context, string, string, int) (core.CreditReservation, error) {
					t.Fatal("own API consumed site quota")
					return core.CreditReservation{}, nil
				}
				s.app.FinishMeteredCredits = func(context.Context, string, string, string, int) (core.CreditSettlement, error) {
					t.Fatal("own API charged site balance")
					return core.CreditSettlement{}, nil
				}
				body := M{"provider": "byok", "question": "研究市场", "messages": []any{M{"role": "user", "content": "研究市场"}}, "llm": M{"baseUrl": "https://openrouter.ai/api/v1", "apiKey": "fixture-user-key", "model": "anthropic/claude-test"}}
				w := invoke(mux, "POST", endpoint, body, "alice")
				if w.Code != 200 || calls != 1 || !strings.Contains(w.Body.String(), "自有模型回答") {
					t.Fatal(w.Code, calls, w.Body.String())
				}
				if strings.Contains(w.Body.String(), `"error"`) == complete {
					t.Fatal("stream completion was misreported", w.Body.String())
				}
				if endpoint == "/api/research/run" && strings.Contains(w.Body.String(), `"phase":"complete"`) != complete {
					t.Fatal("unfinished research was saved", w.Body.String())
				}
				if strings.Contains(w.Body.String(), "fixture-user-key") {
					t.Fatal("credential leaked")
				}
			})
		}
	}
}

func TestOwnAPIResearchRequiresExplicitCompleteConfiguration(t *testing.T) {
	_, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid own API request contacted a provider")
		return nil, nil
	})
	for _, body := range []M{
		{"question": "研究市场", "provider": "byok"},
		{"question": "研究市场", "provider": "byok", "llm": M{"baseUrl": "https://openrouter.ai/api/v1", "model": "model"}},
		{"question": "研究市场", "llm": M{"baseUrl": "https://openrouter.ai/api/v1", "apiKey": "fixture", "model": "model"}},
	} {
		if w := invoke(mux, "POST", "/api/research/run", body, "alice"); w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestChatRejectsConflictingOrMalformedProviderBeforeAnyIO(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid provider reached upstream")
		return nil, nil
	})
	s.app.ReserveCredits = func(context.Context, string, string, int) (core.CreditReservation, error) {
		t.Fatal("invalid provider reserved site credits")
		return core.CreditReservation{}, nil
	}
	for _, provider := range []any{"server", 42, false, []any{"server"}} {
		body := M{"provider": provider, "messages": []any{M{"role": "user", "content": "private question"}}}
		if provider == "server" {
			body["llm"] = M{"baseUrl": "https://openrouter.ai/api/v1", "apiKey": "fixture-user-key", "model": "custom"}
		}
		w := invoke(mux, "POST", "/api/chat", body, "alice")
		if w.Code != 400 {
			t.Fatal(provider, w.Code, w.Body.String())
		}
	}
}
