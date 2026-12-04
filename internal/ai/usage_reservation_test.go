package ai

import (
	"context"
	"kairotrade/internal/core"
	"net/http"
	"strings"
	"testing"
)

func TestResearchOperationalErrorsRespectLanguageAndSettlement(t *testing.T) {
	for _, tc := range []struct{ code, zh, en string }{
		{"RESEARCH_TIMEOUT", "研究请求超时，请稍后重试或缩小问题范围。", "Research timed out. Please try again later or narrow your question."},
		{"CREDITS_UNAVAILABLE", "额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."},
		{"ACCOUNTING_PENDING", "额度正在核对，请勿重复请求。", "Credits are being reconciled. Please do not repeat the request."},
	} {
		for _, lang := range []string{"", "zh", "en"} {
			t.Run(tc.code+"/"+lang, func(t *testing.T) {
				calls := 0
				s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
					calls++
					if tc.code == "RESEARCH_TIMEOUT" {
						return nil, context.DeadlineExceeded
					}
					return textStream("answer"), nil
				})
				outcomes := []string{}
				s.app.FinishMeteredCredits = func(_ context.Context, _, _, outcome string, _ int) (core.CreditSettlement, error) {
					outcomes = append(outcomes, outcome)
					return core.CreditSettlement{Settled: tc.code != "ACCOUNTING_PENDING"}, nil
				}
				if tc.code == "CREDITS_UNAVAILABLE" {
					s.app.ReserveCredits = nil
				}
				body := M{"question": "test"}
				if lang != "" {
					body["lang"] = lang
				}
				w := invoke(mux, "POST", "/api/research/run", body, "alice")
				message := tc.zh
				if lang != "zh" {
					message = tc.en
				}
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"error":`+encode(message)) || !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`) {
					t.Fatal(w.Code, w.Body.String())
				}
				switch tc.code {
				case "CREDITS_UNAVAILABLE":
					if calls != 0 || len(outcomes) != 0 {
						t.Fatal(calls, outcomes)
					}
				case "RESEARCH_TIMEOUT":
					if calls != 1 || len(outcomes) != 1 || outcomes[0] != "failed" {
						t.Fatal(calls, outcomes)
					}
				case "ACCOUNTING_PENDING":
					if calls != 1 || len(outcomes) != 1 || outcomes[0] != "succeeded" {
						t.Fatal(calls, outcomes)
					}
				}
			})
		}
	}
}

func TestMeteredModelRequiredCopyIsNeutralInBothLanguages(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("unsupported model reached upstream")
		return nil, nil
	})
	s.app.Env["DEEPSEEK_SIGNAL_MODEL"] = "fixture-non-metered"
	s.app.ReserveCredits = func(context.Context, string, string, int) (core.CreditReservation, error) {
		t.Fatal("unsupported model reserved credits")
		return core.CreditReservation{}, nil
	}
	for _, lang := range []string{"", "zh", "en"} {
		body := M{"messages": []any{M{"role": "user", "content": "test"}}}
		if lang != "" {
			body["lang"] = lang
		}
		w := invoke(mux, "POST", "/api/chat", body, "alice")
		message := "当前模型暂不支持此分析，请切换模型后重试。"
		if lang != "zh" {
			message = "This model cannot run this analysis. Please choose another model and try again."
		}
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"error":`+encode(message)) || !strings.Contains(w.Body.String(), `"code":"METERED_MODEL_REQUIRED"`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestFixedModelRequestNeedsReservationBeforeNetwork(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("unreserved model request"); return nil, nil })
	s.app.ReserveCredits = nil
	out := invoke(mux, "POST", "/api/chat", M{"mode": "chat", "messages": []any{M{"role": "user", "content": "dummy"}}}, "alice")
	if out.Code != 503 || !strings.Contains(out.Body.String(), "CREDITS_UNAVAILABLE") {
		t.Fatal(out.Code, out.Body.String())
	}
}

func TestCachedAnswerReplayDoesNotReserveAgain(t *testing.T) {
	models := 0
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { models++; return textStream("dummy answer"), nil })
	reservations, settlements := 0, 0
	s.app.ReserveCredits = func(_ context.Context, uid, kind string, maximum int) (core.CreditReservation, error) {
		if uid != "alice" || kind != "metered_question" || maximum < 42000 {
			t.Fatal(uid, kind)
		}
		reservations++
		return core.CreditReservation{CreditDecision: core.CreditDecision{Allowed: true, WithinFree: true}, ID: "dummy", Maximum: maximum}, nil
	}
	s.app.StartCredits = func(context.Context, string, string) (bool, error) { return true, nil }
	s.app.FinishMeteredCredits = func(_ context.Context, _, _, outcome string, actual int) (core.CreditSettlement, error) {
		if outcome != "succeeded" || actual != 42000 {
			t.Fatal(outcome, actual)
		}
		settlements++
		return core.CreditSettlement{Settled: true}, nil
	}
	body := M{"cacheKey": "dummy", "messages": []any{M{"role": "user", "content": "dummy"}}}
	for i := 0; i < 2; i++ {
		out := invoke(mux, "POST", "/api/chat", body, "alice")
		if out.Code != 200 || !strings.Contains(out.Body.String(), "dummy answer") {
			t.Fatal(out.Code, out.Body.String())
		}
	}
	if models != 1 || reservations != 1 || settlements != 1 {
		t.Fatal(models, reservations, settlements)
	}
}
