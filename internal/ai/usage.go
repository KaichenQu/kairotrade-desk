package ai

import (
	"context"
	"errors"
	"kairotrade/internal/core"
	"kairotrade/internal/llm"
	"math"
	"net/http"
	"strconv"
	"time"
)

type quotaError struct {
	decision    core.CreditDecision
	unavailable bool
}

func (e *quotaError) Error() string { return "credits unavailable or insufficient balance" }

func (s *Service) beginFixed(ctx context.Context) (*core.CreditLease, error) {
	return s.beginUsage(ctx, "fixed")
}

func (s *Service) beginQuestion(ctx context.Context, maximum int64) (*core.CreditLease, error) {
	if maximum < 1 || maximum > 1_000_000_000_000 {
		return nil, &quotaError{unavailable: true}
	}
	lease, decision, err := core.BeginUsage(ctx, s.app, "metered_question", int(maximum))
	if err != nil || !decision.Allowed {
		return nil, &quotaError{decision: decision, unavailable: err != nil}
	}
	return lease, nil
}

func (s *Service) beginUsage(ctx context.Context, kind string) (*core.CreditLease, error) {
	lease, decision, err := core.BeginUsage(ctx, s.app, kind, 0)
	if err != nil || !decision.Allowed {
		return nil, &quotaError{decision: decision, unavailable: err != nil}
	}
	return lease, nil
}

func writeQuotaError(w http.ResponseWriter, lang core.Language, err error) bool {
	var quota *quotaError
	if !errors.As(err, &quota) {
		return false
	}
	if quota.unavailable {
		core.JSON(w, 503, M{"error": lang.Text("额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."), "code": "CREDITS_UNAVAILABLE"})
	} else if quota.decision.Code == "FREE_DAILY_EXHAUSTED" {
		if reset, err := time.Parse(time.RFC3339, quota.decision.ResetAt); err == nil {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(time.Until(reset).Seconds())))))
		}
		core.JSON(w, 429, M{"error": lang.Text("今日免费额度已用完，请在重置后再试。", "You’ve used today’s free allowance. Try again after it resets."), "code": "FREE_DAILY_EXHAUSTED", "resetAt": quota.decision.ResetAt})
	} else {
		core.JSON(w, 402, M{"needCredits": true, "balance": quota.decision.Balance, "need": quota.decision.Need,
			"balanceUnits": quota.decision.BalanceUnits, "needUnits": quota.decision.NeedUnits})
	}
	return true
}

// settleDisconnected charges a reservation whose content already reached the client, as Grok
// keeps a plan slot once content was sent. A stream cut before its usage event is charged at
// the reserved maximum, the only bound known without provider usage.
func settleDisconnected(lease *core.CreditLease, usage llm.Usage) {
	actual, err := llm.FlashChargeUnits(usage)
	if err != nil || actual < 1 || actual > int64(lease.Maximum()) {
		actual = int64(lease.Maximum())
	}
	_, _ = lease.Complete(int(actual))
}

func (s *Service) logModelUsage(ctx context.Context, route string, usage llm.Usage) {
	var cost any
	if units, err := llm.FlashChargeUnits(usage); err == nil {
		cost = float64(units) / float64(llm.UnitsPerYuan)
	}
	core.Logger(s.app).Info("model_usage", "request_id", core.RequestID(ctx), "route", route,
		"prompt_tokens", usage.PromptTokens, "completion_tokens", usage.CompletionTokens,
		"cache_hit_tokens", usage.CacheHitTokens, "cache_miss_tokens", usage.CacheMissTokens,
		"usage_reported", usage.Valid, "cost_cny", cost)
}
