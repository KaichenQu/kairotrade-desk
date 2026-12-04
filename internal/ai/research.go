package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

// gatherResearch announces the context phase, then collects the quote context and the available public evidence.
// Both the metered server path and the external providers use it, so their evidence is identical. An empty
// symbol is first inferred from the question; the caller's input carries it on into the prompt.
func (s *Service) gatherResearch(ctx context.Context, input *ResearchInput, send func(M)) (M, error) {
	lang := core.Language(input.Lang)
	send(M{"phase": "context", "message": lang.Text("正在读取可用的行情数据。", "Loading market data.")})
	if input.Symbol == "" {
		if symbol, word := inferSymbol(input.Question); symbol != "" {
			input.Symbol = symbol
			send(M{"source": M{"id": "question-symbol", "label": lang.Text("按问题识别标的 · ", "Ticker inferred from your question · ") + symbol, "asOf": nil, "detail": fmt.Sprintf(lang.Text("按问题中的「%s」识别为 %s。", "Matched “%s” to %s."), word, symbol)}})
		}
	}
	data, err := s.collect(ctx, *input, send)
	if err == nil && ctx.Err() == nil {
		s.collectResearchEvidence(ctx, *input, data, send)
	}
	return data, err
}

func (s *Service) research(raw http.ResponseWriter, r *http.Request) {
	body, e := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(body["lang"]))
	lang := core.RequestLanguage(r)
	input, e2 := validateResearch(body, lang)
	if e != nil || e2 != nil {
		message := core.RequestLanguage(r).Text("请提供研究问题。", "Enter a research question.")
		if e2 != nil {
			message = core.ErrorText(lang, e2)
		}
		core.JSON(raw, 400, M{"error": message, "code": chartErrorCode(e2)})
		return
	}
	override := llm.SanitizeOverride(body["llm"])
	if input.Provider == "byok" {
		if override == nil {
			core.JSON(raw, 400, M{"error": core.RequestLanguage(r).Text("请先在设置中填写完整的自带 API 配置。", "Complete your personal API connection in settings."), "code": "INVALID_MODEL_SETTINGS"})
			return
		}
		s.externalResearch(raw, r, input, core.RequestLanguage(r).Text("自带 API", "Personal API"), func(ctx context.Context, w http.ResponseWriter, system string, messages []any, onText func(string)) error {
			prepared, err := s.model.PrepareMessages(messages, override)
			if err != nil {
				return err
			}
			return s.model.StreamPreparedExternal(ctx, w, system, prepared, onText)
		})
		return
	}
	if body["llm"] != nil {
		core.JSON(raw, 400, M{"error": core.RequestLanguage(r).Text("请选择自带 API 连接。", "Select your personal API connection."), "code": "INVALID_MODEL_SETTINGS"})
		return
	}
	if input.Provider == "grok" {
		release, firstContent, ok := s.beginGrok(raw, r, input.Lang, func() bool {
			return checkPlanInput(raw, body, input.Lang, false)
		})
		if !ok {
			return
		}
		defer release()
		s.externalResearch(raw, r, input, core.ModelKairoHigh, func(ctx context.Context, w http.ResponseWriter, system string, messages []any, onText func(string)) error {
			prepared, err := s.grok.PrepareMessages(messages, nil)
			if err != nil {
				return err
			}
			return s.grok.StreamPreparedPlan(ctx, w, system, prepared, onText, firstContent)
		})
		return
	}
	if input.Provider != "server" {
		if !s.local.Allowed(r, true) || core.UserFrom(r.Context()).ID == "" {
			core.JSON(raw, 403, M{"error": core.RequestLanguage(r).Text("订阅连接仅可在已登录的本机服务中使用。", "Sign in to your local workspace to use a subscription."), "code": "LOCAL_PROVIDER_FORBIDDEN"})
			return
		}
		if input.Provider != "codex" && input.Provider != "claude" {
			core.JSON(raw, 503, M{"error": core.RequestLanguage(r).Text("该订阅服务尚不支持安全接入。", "This subscription connection is unavailable."), "code": "LOCAL_PROVIDER_UNAVAILABLE"})
			return
		}
		s.localResearch(raw, r, input)
		return
	}
	provider := s.provider()
	if !boolean(provider["configured"]) {
		message := core.Language(input.Lang).Text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later.")
		core.JSON(raw, 503, M{"error": message, "code": "MODEL_UNCONFIGURED"})
		return
	}
	ctx, w, send, stopHeartbeat := researchSession(raw, r)
	defer stopHeartbeat()
	data, e := s.gatherResearch(ctx, &input, send)
	var lease *core.CreditLease
	defer func() {
		if lease != nil {
			_ = lease.Release()
		}
	}()
	var usage llm.Usage
	length, attempts := 0, 0
	statsCtx, stats := llm.WithStreamStats(ctx)
	if e == nil && ctx.Err() == nil {
		send(M{"phase": "analysis", "message": core.Language(input.Lang).Text("正在根据已取得的资料生成中文研究。", "Analyzing the available evidence."), "provider": provider["provider"], "model": provider["model"]})
		system, messages := researchPrompt(input, data)
		system = siteModelIdentity(system, core.ModelKairoLow)
		prepared, prepareErr := s.model.PrepareMessages(messages, nil)
		if prepareErr != nil {
			e = prepareErr
		} else {
			maximum, boundErr := llm.PromptUpperBound(system, prepared, time.Now())
			if boundErr != nil {
				e = boundErr
			} else {
				lease, e = s.beginQuestion(ctx, maximum)
				if e == nil {
					onText := func(text string) { length += len(text) }
					usage, e = s.model.StreamPreparedMetered(statsCtx, w, system, prepared, llm.MeteredOutputLimit, onText)
					s.logModelUsage(ctx, "research", usage)
					attempts = 1
					// Retrying is safe: no answer text reached the client, and the research UI ignores thinking frames.
					if e == nil && length == 0 && ctx.Err() == nil {
						core.Logger(s.app).Warn("research_empty_retry", append([]any{"request_id", core.RequestID(r.Context())}, streamAttrs("site", stats)...)...)
						usage, e = s.model.WithoutThinking().StreamPreparedMetered(statsCtx, w, system, prepared, llm.MeteredOutputLimit, onText)
						s.logModelUsage(ctx, "research", usage)
						attempts = 2
					}
					if e == nil && length == 0 {
						e = errors.New("empty response")
					}
				}
			}
		}
	}
	if e == nil {
		e = ctx.Err()
	}
	if e != nil && length > 0 && r.Context().Err() != nil {
		settleDisconnected(lease, usage)
	}
	accountingPending := false
	if e == nil {
		actual, priceErr := llm.FlashChargeUnits(usage)
		if priceErr != nil || actual < 1 || actual > int64(lease.Maximum()) {
			e = errors.New("invalid metered charge")
		} else {
			_, e = lease.Complete(int(actual))
			accountingPending = e != nil
		}
	}
	if e != nil {
		if r.Context().Err() == nil {
			message, code, needCredits := researchFailure(e, ctx.Err(), accountingPending, input.Lang)
			if needCredits != nil {
				send(needCredits)
			}
			s.logFailure(r, code, e, append(streamAttrs("site", stats), "attempts", attempts)...)
			if code != "INSUFFICIENT_CREDITS" {
				send(M{"error": message, "code": code})
			}
		}
	} else {
		send(M{"phase": "complete", "message": core.Language(input.Lang).Text("研究已完成。", "Research complete.")})
	}
	stopHeartbeat()
	if r.Context().Err() == nil {
		_ = core.Done(w)
	}
}

func (s *Service) localResearch(raw http.ResponseWriter, r *http.Request, input ResearchInput) {
	status := s.local.Status(r)
	name := publicConnection(input.Provider)
	if input.Provider == "claude" {
		status = s.local.ClaudeStatus(r)
	}
	if status == nil || !boolean(status["connected"]) {
		core.JSON(raw, 503, M{"error": core.RequestLanguage(r).Text("请先连接本机订阅。", "Connect your local subscription first."), "code": "LOCAL_PROVIDER_UNAVAILABLE"})
		return
	}
	s.externalResearch(raw, r, input, name, func(ctx context.Context, w http.ResponseWriter, system string, messages []any, onText func(string)) error {
		stream := s.local.Stream
		if input.Provider == "claude" {
			stream = s.local.StreamClaude
		}
		return stream(ctx, core.UserFrom(r.Context()).ID, system, messages, func(text string) error {
			onText(text)
			return core.SSE(w, M{"text": text})
		})
	})
}

func (s *Service) externalResearch(raw http.ResponseWriter, r *http.Request, input ResearchInput, name string, generate func(context.Context, http.ResponseWriter, string, []any, func(string)) error) {
	ctx, w, send, stopHeartbeat := researchSession(raw, r)
	defer stopHeartbeat()
	data, err := s.gatherResearch(ctx, &input, send)
	statsCtx, stats := llm.WithStreamStats(ctx)
	if err == nil && ctx.Err() == nil {
		send(M{"phase": "analysis", "message": core.Language(input.Lang).Text("正在根据已取得的资料生成中文研究。", "Analyzing the available evidence."), "provider": publicConnection(input.Provider), "model": name})
		system, messages := researchPrompt(input, data)
		if input.Provider == "grok" {
			system = siteModelIdentity(system, core.ModelKairoHigh)
		}
		length := 0
		err = generate(statsCtx, w, system, messages, func(text string) { length += len(text) })
		if err == nil && length == 0 {
			err = errors.New("empty response")
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if r.Context().Err() == nil {
			path := map[string]string{"byok": "personal", "grok": "plan"}[input.Provider]
			if path == "" {
				path = "local"
			}
			s.logFailure(r, "UPSTREAM_UNAVAILABLE", err, streamAttrs(path, stats)...)
			message := core.Language(input.Lang).Text("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later.")
			send(M{"error": message, "code": "UPSTREAM_UNAVAILABLE"})
		}
	} else {
		send(M{"phase": "complete", "message": core.Language(input.Lang).Text("研究已完成。", "Research complete.")})
	}
	stopHeartbeat()
	if r.Context().Err() == nil {
		_ = core.Done(w)
	}
}

// streamAttrs are the fixed-vocabulary failure log fields; stats appear only when a stream ran through llm.
func streamAttrs(path string, stats *llm.StreamStats) []any {
	attrs := []any{"path", path}
	if stats.Finish == "" {
		return attrs
	}
	attrs = append(attrs, "finish", stats.Finish, "events", stats.Events, "reasoning_deltas", stats.ReasoningDeltas)
	if stats.OutputTokens >= 0 {
		attrs = append(attrs, "output_tokens", stats.OutputTokens)
	}
	if stats.ReasoningTokens >= 0 {
		attrs = append(attrs, "reasoning_tokens", stats.ReasoningTokens)
	}
	return attrs
}
