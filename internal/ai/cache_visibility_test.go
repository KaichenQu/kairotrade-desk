package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestSiteUsageLogsProviderCacheAndRoute(t *testing.T) {
	for _, route := range []string{"chat", "analysis", "shot", "research"} {
		for _, missingCache := range []bool{false, true} {
			name := route + "/reported"
			if missingCache {
				name = route + "/missing"
			}
			t.Run(name, func(t *testing.T) {
				s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
					usage := M{"prompt_tokens": 100, "completion_tokens": 10}
					if !missingCache {
						usage["prompt_cache_hit_tokens"], usage["prompt_cache_miss_tokens"] = 40, 60
					}
					return mockResponse("data: " + encode(M{"choices": []any{M{"delta": M{"content": "answer"}}}}) +
						"\n\ndata: " + encode(M{"created": 1792458000, "choices": []any{}, "usage": usage}) + "\n\ndata: [DONE]\n\n"), nil
				})
				var output bytes.Buffer
				s.app.Logger = slog.New(slog.NewJSONHandler(&output, nil))
				path := "/api/chat"
				body := M{"messages": []any{M{"role": "user", "content": "private-cache-prompt"}}}
				if route == "chat" {
					body["mode"] = "chat"
				}
				if route == "shot" {
					body["messages"] = visionMessage(imagePNGFixture)
				}
				if route == "research" {
					path = "/api/research/run"
					body = M{"question": "private-cache-prompt", "agent": "custom", "customFocus": "test"}
				}
				w := invoke(mux, "POST", path, body, "private-cache-user")
				if w.Code != 200 {
					t.Fatal(w.Code, w.Body.String())
				}
				found := 0
				for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
					var event M
					if err := json.Unmarshal([]byte(line), &event); err != nil {
						t.Fatal(err, line)
					}
					if event["msg"] != "model_usage" {
						continue
					}
					found++
					hit, miss := float64(40), float64(60)
					if missingCache {
						hit, miss = 0, 0
					}
					if event["route"] != route || event["cache_hit_tokens"] != hit || event["cache_miss_tokens"] != miss || event["usage_reported"] == missingCache {
						t.Fatal(event)
					}
					for _, key := range []string{"request_id", "prompt_tokens", "completion_tokens", "cost_cny"} {
						if _, ok := event[key]; !ok {
							t.Fatal("missing usage field", key, event)
						}
					}
					if !missingCache && (event["prompt_tokens"] != float64(100) || event["completion_tokens"] != float64(10) || event["cost_cny"] == nil) {
						t.Fatal(event)
					}
					if missingCache && event["cost_cny"] != nil {
						t.Fatal("invented cost for missing usage", event)
					}
				}
				if found != 1 {
					t.Fatal("expected one provider usage line", found, output.String())
				}
				for _, secret := range []string{"private-cache-prompt", "private-cache-user", s.app.Env["DEEPSEEK_API_KEY"]} {
					if strings.Contains(output.String(), secret) {
						t.Fatal("private data in usage log")
					}
				}
			})
		}
	}
}

func TestSiteAnalysisKeepsStaticInstructionsBeforeDynamicTails(t *testing.T) {
	var systems []string
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		var body M
		_ = json.NewDecoder(r.Body).Decode(&body)
		systems = append(systems, core.String(core.Object(core.Array(body["messages"])[0])["content"]))
		return textStream("answer"), nil
	})
	s.app.HistoryBlock = func(context.Context, string, string) (string, error) { return "private-journal-tail", nil }
	for _, personal := range []bool{false, true} {
		for _, journal := range []bool{false, true} {
			body := M{"messages": []any{M{"role": "user", "content": "test"}}, "reviewMode": true, "priceAction": M{"symbol": "NVDA", "interval": "1d", "bars": candleRows(24)}, "symbol": "NVDA", "useJournal": journal}
			if personal {
				body["provider"] = "byok"
				body["llm"] = M{"baseUrl": "https://openrouter.ai/api/v1", "apiKey": "own-key", "model": "own-model"}
			}
			w := invoke(mux, "POST", "/api/chat", body, "alice")
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			system := systems[len(systems)-1]
			if personal {
				if !strings.HasPrefix(system, s.system+"\n\n"+s.review) || strings.Contains(system, "running on model kairo-") || !strings.HasSuffix(system, chatAnalysisFormat.Text(core.English)+"\n\n"+answerLanguage(core.English)) {
					t.Fatal("personal prompt order changed")
				}
				continue
			}
			prefix := siteModelIdentity(s.system+"\n\n"+chatAnalysisFormat.Text(core.English), core.ModelKairoLow)
			if !strings.HasPrefix(system, prefix+"\n\n"+s.review) || (journal && strings.Index(system, "private-journal-tail") < len(prefix)) {
				t.Fatal("dynamic tail split the static prefix")
			}
		}
	}
}
