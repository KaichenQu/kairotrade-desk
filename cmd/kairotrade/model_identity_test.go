package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"kairotrade/internal/accounts"
	"kairotrade/internal/ai"
	"kairotrade/internal/core"
)

type identityTransport func(*http.Request) (*http.Response, error)

func (f identityTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var privateModelNames = []string{
	"deepseek", "grok", "xai", "x.ai", "claude", "anthropic", "openai", "gpt",
	"haiku", "sonnet", "opus", "chatgpt", "codex", "gemini", "openrouter",
	"qwen", "moonshot", "kimi", "dashscope", "深度求索", "通义千问", "月之暗面",
	"private-key",
}

func TestRecordedSitePayloadsKeepPublicModelIdentity(t *testing.T) {
	var fixture struct {
		Stream        string
		Credits       map[string]any
		UpstreamError string
		Requests      []struct {
			Name, Method, Path string
			Status             int
			UpstreamFails      bool
			Body               map[string]any
		}
	}
	raw, err := os.ReadFile("testdata/model_identity.json")
	if err != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("invalid recorded fixture", err)
	}
	upstreamFails := false
	app := &core.App{Root: t.TempDir(), KnowledgeFS: os.DirFS("../../knowledge/patrol-l1"), Env: map[string]string{
		"DEEPSEEK_API_KEY": "fixture-key", "XAI_API_KEY": "fixture-advanced", "SUPABASE_URL": "https://database.fixture", "SUPABASE_SERVICE_ROLE_KEY": "fixture-role",
	}, Cache: core.NewCache("")}
	t.Cleanup(func() { app.Cache.Close() })
	app.Client = &http.Client{Transport: identityTransport(func(r *http.Request) (*http.Response, error) {
		status, body := 200, "{}"
		switch {
		case strings.HasSuffix(r.URL.Path, "/get_credit_state"):
			encoded, _ := json.Marshal(fixture.Credits)
			body = string(encoded)
		case strings.HasSuffix(r.URL.Path, "/reserve_plan_strong"):
			body = "19"
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				return nil, err
			}
			// Omit user identifiers so site users can share the provider's static-prefix cache.
			for _, key := range []string{"user", "user_id"} {
				if _, exists := request[key]; exists {
					t.Errorf("site request has %s", key)
				}
			}
			body = fixture.Stream
			if upstreamFails {
				status, body = 400, fixture.UpstreamError
			}
		case strings.HasSuffix(r.URL.Path, "/health"):
			body = `{"status":"ok"}`
		default:
			status = 503
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	mux := http.NewServeMux()
	accounts.New(app).Register(mux)
	ai.New(app).Register(mux)
	app.ReserveCredits = func(context.Context, string, string, int) (core.CreditReservation, error) {
		return core.CreditReservation{CreditDecision: core.CreditDecision{Allowed: true, WithinFree: true}, ID: "fixture", Maximum: 100000000}, nil
	}
	app.StartCredits = func(context.Context, string, string) (bool, error) { return true, nil }
	app.FinishCredits = func(context.Context, string, string, string, int) (core.CreditSettlement, error) {
		return core.CreditSettlement{Settled: true}, nil
	}
	app.FinishMeteredCredits = app.FinishCredits
	for _, record := range fixture.Requests {
		for _, lang := range []core.Language{core.English, core.Chinese} {
			t.Run(record.Name+"/"+string(lang), func(t *testing.T) {
				upstreamFails = record.UpstreamFails
				body, _ := json.Marshal(record.Body)
				r := httptest.NewRequest(record.Method, record.Path, bytes.NewReader(body))
				r.Header.Set("Accept-Language", string(lang))
				r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"}))
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				if w.Code != record.Status {
					t.Fatal(w.Code, w.Body.String())
				}
				// /api/llm-test echoes the user's own configuration, so it is outside this site-model deny-list.
				if record.Path != "/api/llm-test" {
					public := strings.ToLower(w.Body.String() + fmt.Sprint(w.Header()))
					for _, forbidden := range privateModelNames {
						if strings.Contains(public, forbidden) {
							t.Fatalf("public payload leaked %q: %s", forbidden, w.Body.String())
						}
					}
				}
				if record.UpstreamFails && !strings.Contains(w.Body.String(), `"error"`) {
					t.Fatal("error fixture did not exercise an error")
				}
			})
		}
	}
}

func TestLocalStatusAndCapabilitiesKeepPublicConnectionIDs(t *testing.T) {
	app := &core.App{Root: t.TempDir(), KnowledgeFS: os.DirFS("../../knowledge/patrol-l1"), Env: map[string]string{
		"KAIRO_LOCAL_SUBSCRIPTIONS": "true", "NODE_ENV": "development", "HOST": "127.0.0.1", "PORT": "3000", "DEEPSEEK_API_KEY": "fixture-key",
	}, Cache: core.NewCache("")}
	t.Cleanup(func() { app.Cache.Close() })
	app.Client = &http.Client{Transport: identityTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
	})}
	mux := http.NewServeMux()
	ai.New(app).Register(mux)
	for _, path := range []string{"/api/research/capabilities", "/api/local-model/status", "/api/local-model/local-client/status", "/api/local-model/claude/status"} {
		for _, lang := range []core.Language{core.English, core.Chinese} {
			t.Run(path+"/"+string(lang), func(t *testing.T) {
				r := httptest.NewRequest("GET", "http://127.0.0.1:3000"+path, nil)
				r.Header.Set("Accept-Language", string(lang))
				r.RemoteAddr = "127.0.0.1:54321"
				r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"}))
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				if w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
				for _, token := range privateModelNames {
					if strings.Contains(strings.ToLower(w.Body.String()), token) {
						t.Fatal("private local identity", token, w.Body.String())
					}
				}
				if path == "/api/research/capabilities" && (!strings.Contains(w.Body.String(), `"id":"local-browser"`) || !strings.Contains(w.Body.String(), `"id":"local-client"`)) {
					t.Fatal(w.Body.String())
				}
				if strings.HasSuffix(path, "client/status") && !strings.Contains(w.Body.String(), `"id":"local-client"`) {
					t.Fatal(w.Body.String())
				}
			})
		}
	}
}
