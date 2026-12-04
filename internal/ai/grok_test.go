package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestGrokCapabilitiesGateAndConfiguration(t *testing.T) {
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) { return mockResponse(`{"status":"ok"}`), nil })
	for _, key := range []string{"", "fixture"} {
		s.app.Env["XAI_API_KEY"] = key
		w := invoke(mux, "GET", "/api/research/capabilities", nil, "alice")
		var data M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		providers, ok := data["serverProviders"].([]any)
		if !ok {
			t.Fatal("serverProviders must be a JSON array", data)
		}
		expected := []any{}
		if key != "" {
			expected = []any{M{"id": "kairo-high", "name": "kairo-high", "available": true, "requiresPlan": "max"}}
		}
		if !reflect.DeepEqual(providers, expected) {
			t.Fatal(providers, expected)
		}
	}
}

func TestGrokPromptCapBeforeReservation(t *testing.T) {
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		for _, lang := range []string{"zh", "en"} {
			t.Run(path+lang, func(t *testing.T) {
				reserves, upstreams := 0, 0
				s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
					if r.URL.Hostname() == "api.x.ai" {
						upstreams++
						t.Fatal("oversize prompt reached xAI")
					}
					return mockResponse(encode(M{"chart": M{"result": []any{M{"meta": M{"regularMarketPrice": 1, "currency": strings.Repeat("x", 64<<10)}}}}})), nil
				})
				s.app.Env["XAI_API_KEY"] = "fixture"
				s.app.CurrentPlan = func(context.Context, string) (string, error) { return "max", nil }
				s.app.ReservePlanStrong = func(context.Context, string) (string, int, error) { reserves++; return "op", 19, nil }
				s.app.ReleasePlanStrong = func(context.Context, string, string) error { t.Fatal("nothing was reserved"); return nil }
				body := M{"provider": "grok", "question": "test", "agent": "market", "symbol": "SPY", "lang": lang,
					"messages": []any{M{"role": "user", "content": strings.Repeat("x", 64<<10)}}, "context": strings.Repeat("x", 64<<10)}
				w := invoke(mux, "POST", path, body, "alice")
				var result M
				if w.Code != 400 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !reflect.DeepEqual(result, grokError("PROMPT_TOO_LARGE", lang, path == "/api/chat")) || reserves != 0 || upstreams != 0 {
					t.Fatal(w.Code, w.Body.String(), reserves, upstreams)
				}
			})
		}
	}
}

func TestGrokAnonymousAndExpiryCopy(t *testing.T) {
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		for _, lang := range []string{"zh", "en"} {
			for _, user := range []string{"", "alice"} {
				t.Run(path+lang+user, func(t *testing.T) {
					s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) { t.Fatal(r.URL); return nil, nil })
					s.app.Env["XAI_API_KEY"] = "fixture"
					checks, reserves := 0, 0
					s.app.CurrentPlan = func(context.Context, string) (string, error) {
						checks++
						if checks == 1 {
							return "max", nil
						}
						return "pro", nil
					}
					s.app.ReservePlanStrong = func(context.Context, string) (string, int, error) { reserves++; return "", -1, nil }
					s.app.ReleasePlanStrong = func(context.Context, string, string) error { t.Fatal("denied reservation refunded"); return nil }
					w := invoke(mux, "POST", path, M{"provider": "grok", "lang": lang, "question": "test", "agent": "market", "messages": []any{M{"role": "user", "content": "test"}}}, user)
					status, code, wantChecks, wantReserves := 401, "AUTH_REQUIRED", 0, 0
					if user != "" {
						status, code, wantChecks, wantReserves = 403, "PLAN_REQUIRED", 2, 1
					}
					var result M
					_ = json.Unmarshal(w.Body.Bytes(), &result)
					if w.Code != status || !reflect.DeepEqual(result, grokError(code, lang, path == "/api/chat")) || checks != wantChecks || reserves != wantReserves {
						t.Fatal(w.Code, w.Body.String(), checks, reserves)
					}
				})
			}
		}
	}
}

type cancelOnThinking struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w cancelOnThinking) Write(b []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(b)
	if strings.Contains(string(b), `"thinking"`) {
		w.cancel()
	}
	return n, err
}

func TestGrokDisconnectBeforeContentRefunds(t *testing.T) {
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		t.Run(path, func(t *testing.T) {
			s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
				return mockResponse("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n"), nil
			})
			s.app.Env["XAI_API_KEY"] = "fixture"
			s.app.CurrentPlan = func(context.Context, string) (string, error) { return "max", nil }
			s.app.ReservePlanStrong = func(context.Context, string) (string, int, error) { return "op", 19, nil }
			refunds := 0
			s.app.ReleasePlanStrong = func(ctx context.Context, uid, op string) error {
				refunds++
				if ctx.Err() != nil || uid != "alice" || op != "op" {
					t.Fatal(ctx.Err(), uid, op)
				}
				return nil
			}
			ctx, cancel := context.WithCancel(core.WithUser(context.Background(), core.User{ID: "alice"}))
			defer cancel()
			r := httptest.NewRequest("POST", path, strings.NewReader(encode(M{"provider": "grok", "question": "test", "agent": "market", "messages": []any{M{"role": "user", "content": "test"}}}))).WithContext(ctx)
			w := cancelOnThinking{httptest.NewRecorder(), cancel}
			mux.ServeHTTP(w, r)
			if refunds != 1 || ctx.Err() == nil || !strings.Contains(w.Body.String(), `"thinking"`) || strings.Contains(w.Body.String(), `"error"`) {
				t.Fatal(refunds, ctx.Err(), w.Body.String())
			}
		})
	}
}

func TestGrokConfiguredOutputAndErrorSSE(t *testing.T) {
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		for _, lang := range []string{"zh", "en"} {
			t.Run(path+lang, func(t *testing.T) {
				s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
					var body M
					_ = json.NewDecoder(r.Body).Decode(&body)
					if body["max_tokens"] != float64(8192) || body["reasoning_effort"] != "medium" {
						t.Fatal(body)
					}
					return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
				})
				s.app.Env["XAI_API_KEY"], s.app.Env["XAI_MAX_OUTPUT_TOKENS"], s.app.Env["XAI_REASONING_EFFORT"] = "fixture", "8192", "medium"
				s.app.CurrentPlan = func(context.Context, string) (string, error) { return "max", nil }
				s.app.ReservePlanStrong = func(context.Context, string) (string, int, error) { return "op", 19, nil }
				refunds := 0
				s.app.ReleasePlanStrong = func(context.Context, string, string) error { refunds++; return errors.New("fixture refund failure") }
				w := invoke(mux, "POST", path, M{"provider": "grok", "lang": lang, "question": "test", "agent": "market", "messages": []any{M{"role": "user", "content": "test"}}}, "alice")
				found := false
				for _, line := range strings.Split(w.Body.String(), "\n") {
					var event M
					if !strings.HasPrefix(line, "data: ") || json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event) != nil || event["code"] != "UPSTREAM_UNAVAILABLE" {
						continue
					}
					_, hasID := event["requestId"]
					if !hasID || event["error"] != grokError("UPSTREAM_UNAVAILABLE", lang, path == "/api/chat")["error"] {
						t.Fatal(event)
					}
					found = true
				}
				if !found || refunds != 1 {
					t.Fatal(refunds, w.Body.String())
				}
			})
		}
	}
}

func TestGrokFullSystemPromptsMatchDeepSeek(t *testing.T) {
	for _, scenario := range []struct {
		path, mode    string
		largeEvidence bool
	}{
		{"/api/chat", "chat", false},
		{"/api/chat", "analysis", false},
		{"/api/research/run", "", true},
	} {
		for _, lang := range []string{"zh", "en"} {
			t.Run(scenario.path+scenario.mode+lang, func(t *testing.T) {
				var prompts []string
				var messageBytes []int
				s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
					if r.URL.Hostname() == "query1.finance.yahoo.com" {
						return mockResponse(encode(M{"chart": M{"result": []any{M{"meta": M{"regularMarketPrice": 1, "currency": strings.Repeat("x", 64<<10)}}}}})), nil
					}
					if r.URL.Hostname() != "api.deepseek.com" && r.URL.Hostname() != "api.x.ai" {
						t.Fatal(r.URL)
					}
					var body M
					_ = json.NewDecoder(r.Body).Decode(&body)
					messages := core.Array(body["messages"])
					prompts = append(prompts, core.String(core.Object(messages[0])["content"]))
					b, _ := json.Marshal(messages)
					messageBytes = append(messageBytes, len(b))
					return textStream("answer"), nil
				})
				s.app.Env["XAI_API_KEY"] = "fixture"
				s.app.CurrentPlan = func(context.Context, string) (string, error) { return "max", nil }
				s.app.ReservePlanStrong = func(context.Context, string) (string, int, error) { return "op", 19, nil }
				s.app.ReleasePlanStrong = func(context.Context, string, string) error { t.Fatal("completed content was refunded"); return nil }
				for _, provider := range []string{"server", "grok"} {
					body := M{"provider": provider, "mode": scenario.mode, "lang": lang, "question": "test", "agent": "market", "messages": []any{M{"role": "user", "content": "test"}}}
					if scenario.largeEvidence {
						body["symbol"] = "SPY"
					}
					w := invoke(mux, "POST", scenario.path, body, "alice")
					if w.Code != 200 || !strings.Contains(w.Body.String(), `"text":"answer"`) {
						t.Fatal(provider, w.Code, w.Body.String())
					}
				}
				if len(prompts) != 2 || prompts[0] != strings.ReplaceAll(prompts[1], core.ModelKairoHigh, core.ModelKairoLow) || messageBytes[1] <= planInputLimit {
					t.Fatal("full server prompt/evidence must be retained", messageBytes)
				}
				if scenario.path == "/api/chat" && !strings.Contains(prompts[1], "S7-management.md") {
					t.Fatal("missing full S0-S7 references")
				}
			})
		}
	}
}
