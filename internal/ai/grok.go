package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"kairotrade/internal/core"
)

func grokError(code, lang string, chat bool) M {
	text := core.Language(lang).Text
	message := text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later.")
	if chat {
		message = text("对话服务暂时不可用，请稍后重试。", "Chat is temporarily unavailable. Please try again later.")
	}
	switch code {
	case "AUTH_REQUIRED":
		message = text("请先登录工作台。", "Please sign in.")
	case "PROMPT_TOO_LARGE":
		message = text("请求内容过长，请缩短后重试。", "The request is too long. Please shorten it and try again.")
	case "PLAN_REQUIRED":
		message = text("此模型需要 Max 套餐。", "This model requires the Max plan.")
	case "PLAN_QUOTA_EXHAUSTED":
		message = text("今日模型额度已用完，请在重置后重试。", "Today's model allowance has been used. Please try again after the reset.")
	}
	return M{"error": message, "code": code}
}
func (s *Service) beginGrok(w http.ResponseWriter, r *http.Request, lang string, prepare func() bool) (func(), func(), bool) {
	deny := func(status int, code string) (func(), func(), bool) {
		body := grokError(code, lang, r.URL.Path == "/api/chat")
		if code == "PLAN_QUOTA_EXHAUSTED" {
			now := time.Now().UTC()
			body["resetAt"] = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		}
		core.JSON(w, status, body)
		return nil, nil, false
	}
	if core.UserFrom(r.Context()).ID == "" {
		return deny(401, "AUTH_REQUIRED")
	}
	if s.app.CurrentPlan == nil || s.app.ReservePlanStrong == nil || s.app.ReleasePlanStrong == nil {
		return deny(503, "CREDITS_UNAVAILABLE")
	}
	uid := core.UserFrom(r.Context()).ID
	plan, err := s.app.CurrentPlan(r.Context(), uid)
	if err != nil {
		return deny(503, "CREDITS_UNAVAILABLE")
	}
	if plan != "max" {
		return deny(403, "PLAN_REQUIRED")
	}
	if s.app.Get("XAI_API_KEY", "") == "" {
		return deny(503, "UPSTREAM_UNAVAILABLE")
	}
	if !prepare() {
		return nil, nil, false
	}
	id, remaining, err := s.app.ReservePlanStrong(r.Context(), uid)
	if err != nil {
		return deny(503, "CREDITS_UNAVAILABLE")
	}
	if remaining < 0 {
		if plan, err = s.app.CurrentPlan(r.Context(), uid); err != nil {
			return deny(503, "CREDITS_UNAVAILABLE")
		}
		if plan != "max" {
			return deny(403, "PLAN_REQUIRED")
		}
		return deny(429, "PLAN_QUOTA_EXHAUSTED")
	}
	consumed := false
	return func() {
		if consumed {
			return
		}
		consumed = true
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.app.ReleasePlanStrong(ctx, uid, id); err != nil {
			s.logFailure(r, "PLAN_REFUND_PENDING", err)
		}
	}, func() { consumed = true }, true
}

const planInputLimit = 64 << 10

// Count only the client request, before adding server rules or collected evidence.
func checkPlanInput(w http.ResponseWriter, input M, lang string, chat bool) bool {
	b, err := json.Marshal(input)
	if err != nil || len(b) > planInputLimit {
		core.JSON(w, 400, grokError("PROMPT_TOO_LARGE", lang, chat))
		return false
	}
	return true
}
