package ai

import (
	"context"
	"errors"
	"net/http"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

// researchFailure maps a failed metered research run to its user-facing message and code. For a refused credit
// reservation it also returns the needCredits frame, which is sent instead of an error frame.
// llm.Classify is not used: its buckets merge the per-status codes below (400/401/402/403/404/422 are all
// "rejected", 5xx and transport failures are both "unavailable"), so adopting it would change the codes users see.
func researchFailure(e, ctxErr error, accountingPending bool, lang string) (message, code string, needCredits M) {
	text := core.Language(lang).Text
	message, code = text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later."), "UPSTREAM_UNAVAILABLE"
	var upstream *llm.UpstreamError
	var quota *quotaError
	if errors.As(e, &quota) {
		if quota.unavailable {
			message, code = text("额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."), "CREDITS_UNAVAILABLE"
		} else {
			code = "INSUFFICIENT_CREDITS"
			needCredits = M{"needCredits": true, "balance": quota.decision.Balance, "need": quota.decision.Need,
				"balanceUnits": quota.decision.BalanceUnits, "needUnits": quota.decision.NeedUnits, "code": "INSUFFICIENT_CREDITS"}
		}
	} else if accountingPending {
		message, code = text("额度正在核对，请勿重复请求。", "Credits are being reconciled. Please do not repeat the request."), "ACCOUNTING_PENDING"
	} else if errors.Is(e, context.DeadlineExceeded) || errors.Is(ctxErr, context.DeadlineExceeded) {
		message, code = text("研究请求超时，请稍后重试或缩小问题范围。", "Research timed out. Please try again later or narrow your question."), "RESEARCH_TIMEOUT"
	} else if errors.As(e, &upstream) {
		switch upstream.StatusCode {
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			message, code = text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later."), "MODEL_REQUEST_REJECTED"
		case http.StatusUnauthorized:
			message, code = text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later."), "MODEL_AUTH_FAILED"
		case http.StatusPaymentRequired:
			message, code = text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later."), "MODEL_PROVIDER_BALANCE"
		case http.StatusForbidden:
			message, code = text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later."), "MODEL_ACCESS_DENIED"
		case http.StatusNotFound:
			message, code = text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later."), "MODEL_NOT_FOUND"
		case http.StatusTooManyRequests:
			message, code = text("模型服务请求过于频繁，请稍后重试。", "Too many research requests. Please try again later."), "MODEL_RATE_LIMITED"
		default:
			if upstream.StatusCode >= 500 {
				message, code = text("模型服务暂时故障，请稍后重试。", "Research is temporarily unavailable. Please try again later."), "MODEL_UPSTREAM_ERROR"
			}
		}
	}
	return message, code, needCredits
}
