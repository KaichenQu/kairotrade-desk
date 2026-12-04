package accounts

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/ai"
)

func TestGrokPlanKeyQuotaMatrix(t *testing.T) {
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		for _, lang := range []string{"zh", "en"} {
			for _, plan := range []string{"free", "pro", "max"} {
				for _, key := range []bool{false, true} {
					for _, full := range []bool{false, true} {
						t.Run(fmt.Sprintf("%s/%s/%s/key%t/full%t", path, lang, plan, key, full), func(t *testing.T) {
							env := sbEnv()
							env["KNOWLEDGE_DIR"], _ = filepath.Abs("../../knowledge/patrol-l1")
							env["NODE_ENV"] = "production"
							if key {
								env["XAI_API_KEY"] = "fixture-xai"
							}
							reserves, upstreams, refunds := 0, 0, 0
							service, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
								switch r.URL.Path {
								case "/rest/v1/rpc/get_credit_state":
									return response(200, planCreditFixture(plan)), nil
								case "/rest/v1/rpc/reserve_plan_strong":
									reserves++
									if full {
										return response(200, -1), nil
									}
									return response(200, 19), nil
								case "/rest/v1/rpc/release_plan_strong":
									refunds++
									return response(200, nil), nil
								case "/v1/chat/completions":
									upstreams++
									var body map[string]any
									_ = json.NewDecoder(r.Body).Decode(&body)
									if r.URL.Host != "api.x.ai" || r.Header.Get("Authorization") != "Bearer fixture-xai" || body["model"] != "grok-4.7" || body["stream"] != true || body["max_tokens"] != float64(4096) || body["reasoning_effort"] != "low" {
										t.Fatal(r.URL, body)
									}
									return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: [DONE]\n\n"))}, nil
								default:
									t.Fatal("Grok touched unrelated upstream or wallet", r.URL)
									return nil, nil
								}
							})
							agent := ai.New(service.app)
							agent.Register(mux)
							t.Cleanup(func() { _ = service.app.Cache.Close() })
							body := map[string]any{"provider": "grok", "lang": lang, "question": "test", "agent": "market", "messages": []any{map[string]any{"role": "user", "content": "test"}}}
							w := invoke(mux, "POST", path, body, "", "alice", "")
							status, code := 200, ""
							if plan != "max" {
								status, code = 403, "PLAN_REQUIRED"
							} else if !key {
								status, code = 503, "UPSTREAM_UNAVAILABLE"
							} else if full {
								status, code = 429, "PLAN_QUOTA_EXHAUSTED"
							}
							if w.Code != status || (code != "" && decoded(t, w)["code"] != code) {
								t.Fatal(w.Code, w.Body.String())
							}
							if code != "" && decoded(t, w)["error"] != expectedGrokCopy(code, lang, path) {
								t.Fatal("localized copy", w.Body.String())
							}
							if code == "PLAN_QUOTA_EXHAUSTED" {
								reset, err := time.Parse(time.RFC3339, decoded(t, w)["resetAt"].(string))
								if err != nil || reset.Hour() != 0 || time.Until(reset) <= 0 || time.Until(reset) > 24*time.Hour {
									t.Fatal(reset, err)
								}
							}
							wantReserve := 0
							if plan == "max" && key {
								wantReserve = 1
							}
							if reserves != wantReserve || refunds != 0 || (status == 200) != (upstreams == 1) {
								t.Fatal(reserves, refunds, upstreams)
							}
						})
					}
				}
			}
		}
	}
}
func TestGrokRefundBoundaryAndOperationIdentity(t *testing.T) {
	for _, scenario := range []string{"http failure", "empty", "partial", "reasoning", "reasoning then content"} {
		for _, path := range []string{"/api/chat", "/api/research/run"} {
			t.Run(scenario+path, func(t *testing.T) {
				env := sbEnv()
				env["KNOWLEDGE_DIR"], _ = filepath.Abs("../../knowledge/patrol-l1")
				env["XAI_API_KEY"] = "fixture"
				id := ""
				refunds := 0
				service, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
					switch r.URL.Path {
					case "/rest/v1/rpc/get_credit_state":
						return response(200, planCreditFixture("max")), nil
					case "/rest/v1/rpc/reserve_plan_strong":
						var args map[string]any
						_ = json.NewDecoder(r.Body).Decode(&args)
						id = args["operation"].(string)
						return response(200, 0), nil
					case "/rest/v1/rpc/release_plan_strong":
						refunds++
						var args map[string]any
						_ = json.NewDecoder(r.Body).Decode(&args)
						if args["operation"] != id || args["uid"] != "alice" || r.Context().Err() != nil {
							t.Fatal(args)
						}
						return response(200, nil), nil
					case "/v1/chat/completions":
						if scenario == "http failure" {
							return response(503, nil), nil
						}
						data := "data: [DONE]\n\n"
						if scenario == "partial" {
							data = "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"
						}
						if scenario == "reasoning" {
							data = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n"
						}
						if scenario == "reasoning then content" {
							data = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"
						}
						return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(data))}, nil
					default:
						t.Fatal(r.URL)
						return nil, nil
					}
				})
				ai.New(service.app).Register(mux)
				t.Cleanup(func() { _ = service.app.Cache.Close() })
				w := invoke(mux, "POST", path, map[string]any{"provider": "grok", "question": "test", "agent": "market", "messages": []any{map[string]any{"role": "user", "content": "test"}}}, "", "alice", "")
				expected := 0
				if scenario == "http failure" || scenario == "empty" || scenario == "reasoning" {
					expected = 1
				}
				if refunds != expected || !strings.Contains(w.Body.String(), "UPSTREAM_UNAVAILABLE") {
					t.Fatal(refunds, w.Body.String())
				}
			})
		}
	}
}

func expectedGrokCopy(code, lang, path string) string {
	zh := map[string]string{
		"AUTH_REQUIRED":        "请先登录工作台。",
		"PLAN_REQUIRED":        "此模型需要 Max 套餐。",
		"PLAN_QUOTA_EXHAUSTED": "今日模型额度已用完，请在重置后重试。",
		"PROMPT_TOO_LARGE":     "请求内容过长，请缩短后重试。",
	}
	en := map[string]string{
		"AUTH_REQUIRED":        "Please sign in.",
		"PLAN_REQUIRED":        "This model requires the Max plan.",
		"PLAN_QUOTA_EXHAUSTED": "Today's model allowance has been used. Please try again after the reset.",
		"PROMPT_TOO_LARGE":     "The request is too long. Please shorten it and try again.",
	}
	if lang == "en" {
		if en[code] != "" {
			return en[code]
		}
		if path == "/api/chat" {
			return "Chat is temporarily unavailable. Please try again later."
		}
		return "Research is temporarily unavailable. Please try again later."
	}
	if zh[code] != "" {
		return zh[code]
	}
	if path == "/api/chat" {
		return "对话服务暂时不可用，请稍后重试。"
	}
	return "研究服务暂时不可用，请稍后重试。"
}
