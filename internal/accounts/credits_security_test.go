package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"kairotrade/internal/ai"
	"kairotrade/internal/core"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestQuotaMissingConfigurationFailsClosedOutsideAnonymousPreview(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		user    string
		allowed bool
	}{
		{"production", map[string]string{"NODE_ENV": "production"}, "alice", false},
		{"production anonymous", map[string]string{"NODE_ENV": "production", "ALLOW_LOCAL_PREVIEW": "true"}, "", false},
		{"development without optin", map[string]string{"NODE_ENV": "development"}, "", false},
		{"anonymous preview", map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true"}, "", true},
		{"identified preview", map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true"}, "alice", false},
		{"project authentication", map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true", "SUPABASE_URL": "https://project.example"}, "", false},
		{"legacy authentication", map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true", "SUPABASE_JWT_SECRET": "dummy"}, "", false},
		{"missing service role", map[string]string{"NODE_ENV": "production", "SUPABASE_URL": "https://project.example", "SUPABASE_PUBLISHABLE_KEY": "sb_publishable_dummy"}, "alice", false},
		{"anonymous configured quota", sbEnv(), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := New(&core.App{Env: tc.env, Client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("configuration check reached network")
				return nil, errors.New("unexpected")
			})}})
			decision, err := service.reserveCredits(context.Background(), tc.user, "fixed", 0)
			if decision.Allowed != tc.allowed || (err == nil) != tc.allowed || decision.WithinFree != tc.allowed {
				t.Fatal(decision, err)
			}
		})
	}
}

func TestQuotaRPCFailuresAndInvalidResponsesNeverCreateFreeAllowance(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		override map[string]any
	}{
		{"outage", 503, nil}, {"missing RPC", 404, nil}, {"transport failure", 0, nil},
		{"missing allowed", 200, map[string]any{"allowed": nil}},
		{"string allowed", 200, map[string]any{"allowed": "true"}},
		{"missing free", 200, map[string]any{"withinFree": nil}},
		{"wrong ID", 200, map[string]any{"id": "foreign-operation"}},
		{"wrong maximum", 200, map[string]any{"maximum": 4}},
		{"fractional maximum", 200, map[string]any{"maximum": 3.5}},
		{"string maximum", 200, map[string]any{"maximum": "3"}},
		{"started replay", 200, map[string]any{"state": "started"}},
		{"negative denial", 200, map[string]any{"allowed": false, "balance": -1, "need": 3}},
		{"incomplete denial", 200, map[string]any{"allowed": false}},
		{"exhausted without reset", 200, map[string]any{"allowed": false, "code": "FREE_DAILY_EXHAUSTED"}},
		{"exhausted with invalid reset", 200, map[string]any{"allowed": false, "code": "FREE_DAILY_EXHAUSTED", "resetAt": "tomorrow"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service, mux := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
				if tc.status == 0 {
					return nil, errors.New("dummy RPC unavailable")
				}
				if tc.status != 200 {
					return response(tc.status, map[string]any{"error": "dummy"}), nil
				}
				if r.URL.Path == "/rest/v1/rpc/get_credit_state" {
					return response(200, map[string]any{"balance": "invalid", "freeDeepseekRemaining": 200, "enabled": true}), nil
				}
				if r.URL.Path != "/rest/v1/rpc/reserve_usage" {
					t.Fatal("unexpected quota path", r.URL.Path)
				}
				var args map[string]any
				json.NewDecoder(r.Body).Decode(&args)
				result := map[string]any{"allowed": true, "withinFree": true, "id": args["operation"], "maximum": 3, "state": "reserved"}
				for key, value := range tc.override {
					result[key] = value
				}
				return response(200, result), nil
			})
			decision, err := service.reserveCredits(context.Background(), "alice", "fixed", 0)
			if err == nil || decision.Allowed || decision.WithinFree {
				t.Fatal(decision, err)
			}
			out := invoke(mux, "GET", "/api/credits", nil, "", "alice", "")
			if out.Code != 503 || decoded(t, out)["code"] != "CREDITS_UNAVAILABLE" {
				t.Fatal(out.Code, out.Body.String())
			}
		})
	}
}

func TestQuotaDecisionComesFromAtomicReservationOnly(t *testing.T) {
	service, _ := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Path != "/rest/v1/rpc/reserve_usage" {
			t.Fatal("split read-before-write quota check", r.Method, r.URL.Path)
		}
		var args map[string]any
		json.NewDecoder(r.Body).Decode(&args)
		return response(200, map[string]any{"allowed": true, "withinFree": true, "id": args["operation"], "maximum": 3, "state": "reserved"}), nil
	})
	decision, err := service.reserveCredits(context.Background(), "alice", "fixed", 0)
	if err != nil || !decision.Allowed || !decision.WithinFree {
		t.Fatal(decision, err)
	}
}

func TestFreeDailyExhaustedAnswers429WithReset(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   any
		want   int
	}{
		{"denial from migration 019", 200, map[string]any{"allowed": false, "code": "FREE_DAILY_EXHAUSTED", "resetAt": "2026-10-25T00:00:00-07:00"}, 429},
		{"raise from older schema", 400, map[string]any{"code": "P0001", "message": "Legacy fixed paid billing is disabled"}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := sbEnv()
			env["DEEPSEEK_API_KEY"] = "dummy-global-key"
			env["KNOWLEDGE_DIR"], _ = filepath.Abs("../../knowledge/patrol-l1")
			s, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/rest/v1/rpc/reserve_usage" {
					t.Fatalf("exhausted quota reached %s", r.URL.Path)
				}
				return response(tc.status, tc.body), nil
			})
			if tc.status == 200 {
				decision, err := s.reserveCredits(context.Background(), "alice", "fixed", 0)
				if err != nil || decision.Allowed || decision.Code != "FREE_DAILY_EXHAUSTED" || decision.ResetAt != "2026-10-25T07:00:00Z" {
					t.Fatal(decision, err)
				}
			}
			s.app.Root = t.TempDir()
			agent := ai.New(s.app)
			t.Cleanup(func() { _ = s.app.Cache.Close() })
			agent.Register(mux)
			out := invoke(mux, "POST", "/api/translate", map[string]any{"text": "test", "target": "zh"}, "", "alice", "")
			body := decoded(t, out)
			if out.Code != tc.want {
				t.Fatal(out.Code, out.Body.String())
			}
			if tc.want == 429 && (body["code"] != "FREE_DAILY_EXHAUSTED" || body["resetAt"] != "2026-10-25T07:00:00Z" || body["error"] == nil) {
				t.Fatal(out.Body.String())
			}
			if tc.want == 429 {
				if secs, err := strconv.Atoi(out.Header().Get("Retry-After")); err != nil || secs < 1 {
					t.Fatal("Retry-After", out.Header())
				}
			}
			if tc.want == 503 && body["code"] != "CREDITS_UNAVAILABLE" {
				t.Fatal(out.Body.String())
			}
		})
	}
}

func TestQuotaUnavailableStopsAllMeteredAIUpstreams(t *testing.T) {
	for _, backend := range []string{"missing service role", "RPC unavailable"} {
		t.Run(backend, func(t *testing.T) {
			env := sbEnv()
			env["NODE_ENV"], env["DEEPSEEK_API_KEY"] = "production", "dummy-global-key"
			env["KNOWLEDGE_DIR"], _ = filepath.Abs("../../knowledge/patrol-l1")
			if backend == "missing service role" {
				delete(env, "SUPABASE_SERVICE_ROLE_KEY")
			}
			upstreamCalls := 0
			s, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
				upstreamCalls++
				if r.URL.Host != "database.example" {
					t.Fatalf("quota failure reached AI/data upstream: %s", r.URL.Host)
				}
				return response(503, map[string]any{"error": "dummy quota outage"}), nil
			})
			s.app.Root = t.TempDir()
			agent := ai.New(s.app)
			t.Cleanup(func() { _ = s.app.Cache.Close() })
			agent.Register(mux)
			for _, request := range []struct {
				method, path string
				body         any
			}{
				{"POST", "/api/chat", map[string]any{"messages": []any{map[string]any{"role": "user", "content": "test"}}}},
				{"POST", "/api/chat", map[string]any{"messages": []any{map[string]any{"role": "user", "content": "test"}}, "llm": map[string]any{"baseUrl": "https://own-model.example/v1", "apiKey": "dummy-own-key", "model": "dummy-model"}}},
				{"POST", "/api/research/run", map[string]any{"question": "研究趋势", "agent": "market"}},
				{"POST", "/api/translate", map[string]any{"text": "test", "target": "zh"}},
				{"GET", "/api/ai-signals?symbol=NVDA&exchange=NASDAQ&month=2026-10", nil},
				{"GET", "/api/intraday-signals?symbol=MES1!&exchange=CME_MINI&day=2026-10-17", nil},
			} {
				before := upstreamCalls
				out := invoke(mux, request.method, request.path, request.body, "", "alice", "")
				if strings.HasPrefix(request.path, "/api/ai-signals?") {
					if out.Code != 200 || upstreamCalls != before {
						t.Fatalf("%s: status=%d upstream calls=%d body=%s", request.path, out.Code, upstreamCalls-before, out.Body.String())
					}
					continue
				}
				if request.path == "/api/research/run" {
					if out.Code != 200 || !strings.Contains(out.Body.String(), "CREDITS_UNAVAILABLE") {
						t.Fatalf("%s: status=%d body=%s", request.path, out.Code, out.Body.String())
					}
					continue
				}
				if request.path == "/api/chat" && request.body.(map[string]any)["llm"] != nil {
					if out.Code != 200 || !strings.Contains(out.Body.String(), "EXTERNAL_MODEL_FAILED") {
						t.Fatalf("%s: status=%d body=%s", request.path, out.Code, out.Body.String())
					}
					continue
				}
				if out.Code != 503 || strings.Contains(out.Header().Get("Content-Type"), "event-stream") {
					t.Fatalf("%s: status=%d body=%s", request.path, out.Code, out.Body.String())
				}
			}
		})
	}
}

func TestMeteredCreditsRequireVersionedUnitRPCs(t *testing.T) {
	settled := false
	service, _ := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		var args map[string]any
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			t.Fatal(err)
		}
		switch r.URL.Path {
		case "/rest/v1/rpc/reserve_metered_question":
			if args["maximum_units"] != float64(100000) {
				t.Fatal(args)
			}
			return response(200, map[string]any{"allowed": true, "withinFree": false, "id": args["operation"],
				"maximum": 100000, "state": "reserved", "unitVersion": 1}), nil
		case "/rest/v1/rpc/finish_metered_question":
			if args["charged_units"] != float64(4206) || args["outcome"] != "succeeded" {
				t.Fatal(args)
			}
			settled = true
			return response(200, map[string]any{"settled": true, "chargedUnits": 4206, "unitVersion": 1}), nil
		default:
			t.Fatal("unexpected credit RPC", r.URL.Path)
			return nil, nil
		}
	})
	reservation, err := service.reserveCredits(context.Background(), "alice", "metered_question", 100000)
	if err != nil || !reservation.Allowed || reservation.Maximum != 100000 {
		t.Fatal(reservation, err)
	}
	result, err := service.finishMeteredCredits(context.Background(), "alice", reservation.ID, "succeeded", 4206)
	if err != nil || !result.Settled || result.Charged != 4206 || !settled {
		t.Fatal(result, err)
	}
}

func TestMeteredCreditsFailClosedOnOldResponse(t *testing.T) {
	service, _ := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/rest/v1/rpc/reserve_metered_question" {
			t.Fatal(r.URL.Path)
		}
		var args map[string]any
		_ = json.NewDecoder(r.Body).Decode(&args)
		return response(200, map[string]any{"allowed": true, "withinFree": false, "id": args["operation"],
			"maximum": 3, "state": "reserved"}), nil
	})
	if reservation, err := service.reserveCredits(context.Background(), "alice", "metered_question", 100000); err == nil || reservation.Allowed {
		t.Fatal(reservation, err)
	}
}
