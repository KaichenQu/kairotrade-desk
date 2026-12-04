package ai

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestModelConnectionBoundary(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider any
		want     string
		bad      bool
	}{
		{"site", "server", "server", false}, {"personal", "byok", "byok", false},
		{"advanced", "kairo-high", "grok", false}, {"browser", "local-browser", "codex", false}, {"client", "local-client", "claude", false},
		{"legacy-advanced", "grok", "grok", false}, {"legacy-browser", "codex", "codex", false}, {"legacy-client", "claude", "claude", false},
		{"unknown", "other", "", true}, {"wrong-type", 1, "", true}, {"null", nil, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			override := M{"model": "user-selected-model"}
			body := M{"provider": tc.provider, "model": "deepseek-flash", "llm": override}
			got, err := modelConnection(body)
			if got != tc.want || (err != nil) != tc.bad {
				t.Fatal(got, err)
			}
			if _, ok := body["model"]; ok {
				t.Fatal("ignored site-model hint was retained")
			}
			if override["model"] != "user-selected-model" {
				t.Fatal("personal API setting changed")
			}
			if err == nil && !tc.bad && tc.name != "personal" && tc.name != "site" && publicConnection(got) != map[string]string{"grok": "kairo-high", "codex": "local-browser", "claude": "local-client"}[tc.want] {
				t.Fatal("public id mapping")
			}
		})
	}
	if got, err := modelConnection(M{}); err != nil || got != "" {
		t.Fatal(got, err)
	}
}

func TestUnknownModelProviderRemainsBadRequest(t *testing.T) {
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("unknown provider reached upstream")
		return nil, nil
	})
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		w := invoke(mux, "POST", path, M{"provider": "not-a-connection", "question": "test", "messages": []any{M{"role": "user", "content": "test"}}}, "alice")
		if w.Code != 400 {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
}

func TestPersonalModelConnectionTestPreservesModelAndError(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "model"
		if fail {
			name = "error"
		}
		t.Run(name, func(t *testing.T) {
			const diagnostic = "personal endpoint: claude-private is an unknown model"
			_, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
				if fail {
					return nil, errors.New(diagnostic)
				}
				return mockResponse(`{"model":"gpt-personal-result","choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`), nil
			})
			w := invoke(mux, "POST", "/api/llm-test", M{"baseUrl": "https://openrouter.ai/api/v1", "apiKey": "fixture-key", "model": "claude-private"}, "alice")
			var result M
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["ok"] != !fail {
				t.Fatal(w.Code, w.Body.String())
			}
			if fail {
				if !strings.Contains(result["error"].(string), diagnostic) {
					t.Fatal("personal endpoint diagnostic lost", result)
				}
			} else if result["model"] != "gpt-personal-result" {
				t.Fatal("personal model result lost", result)
			}
		})
	}
}
