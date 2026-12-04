package ai

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
	"kairotrade/internal/localmodel"
	"kairotrade/internal/market"
	"kairotrade/internal/priceaction"
)

//go:embed prompts/*.txt
var promptFiles embed.FS

type M = map[string]any
type researchMarket interface {
	SignalBars(context.Context, string, string, string, int) (M, error)
	ResearchEvidence(context.Context, string, string) (M, error)
}

type Service struct {
	app                                         *core.App
	market                                      researchMarket
	model                                       *llm.Client
	grok                                        *llm.Client
	local                                       *localmodel.Service
	system, chatSystem, signalKnowledge, review string
	knowledgeErr                                error
	flights                                     core.Flight[any]
	diskMu                                      sync.Mutex
}

func New(app *core.App, feed ...*market.Service) *Service {
	s := NewWithLocalModels(app, localmodel.New(app))
	if len(feed) > 0 && feed[0] != nil {
		s.market = feed[0]
	}
	return s
}

func NewWithLocalModels(app *core.App, local *localmodel.Service) *Service {
	s := &Service{app: app, market: market.New(app), model: llm.New(app), grok: llm.NewXAI(app), local: local}
	if app.Cache == nil {
		app.Cache = core.NewCache("")
	}
	s.loadKnowledge()
	app.KnowledgeReady = func() bool { return s.knowledgeErr == nil }
	return s
}
func (s *Service) Register(mux *http.ServeMux) {
	s.local.Register(mux)
	mux.HandleFunc("POST /api/chat", s.chat)
	mux.HandleFunc("POST /api/translate", s.translate)
	mux.HandleFunc("POST /api/llm-test", s.testModel)
	mux.HandleFunc("GET /api/research/capabilities", s.capabilities)
	mux.HandleFunc("POST /api/research/run", s.research)
	mux.HandleFunc("GET /api/ai-signals", s.monthlySignals)
	mux.HandleFunc("POST /api/ai-signals/record", s.recordSignal)
	mux.HandleFunc("GET /api/intraday-signals", s.intradaySignals)
}
func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
func (s *Service) loadKnowledge() {
	dir := s.app.Get("KNOWLEDGE_DIR", filepath.Join(s.app.Root, "knowledge", "patrol-l1"))
	read := func(name string) ([]byte, error) {
		if s.app.KnowledgeFS != nil {
			return fs.ReadFile(s.app.KnowledgeFS, name)
		}
		return os.ReadFile(filepath.Join(dir, name))
	}
	load := func(files []string) string {
		parts := []string{}
		for _, name := range files {
			b, e := read(name)
			if e != nil {
				s.knowledgeErr = e
				return ""
			}
			parts = append(parts, "\n\n===== "+name+" =====\n\n"+strings.TrimSpace(string(b)))
		}
		return strings.Join(parts, "")
	}
	refs := []string{"references/S0-daily-bias.md", "references/S1-reading.md", "references/S2-direction.md", "references/S3-market-state.md", "references/S3b-key-levels.md", "references/S4-strategy-match.md", "references/S5-evaluation.md", "references/S6-common.md", "references/S6-bo.md", "references/S6-channel.md", "references/S6-tr.md", "references/S6-reversal.md", "references/S7-management.md"}
	canonical := load([]string{"canonical/C0-foundations.md", "canonical/C1-market-cycle-and-state.md", "canonical/C2-triggers-and-reversal-taxonomy.md", "canonical/C3-style-equation-and-order-planning.md", "canonical/C4-management-and-exit-operations.md", "canonical/C5-step5-dynamic-timing.md"})
	knowledge := load(refs)
	s.signalKnowledge = load(refs[:3])
	digest, e := read("digest/PA-probabilities.md")
	if e != nil {
		s.knowledgeErr = e
	}
	asset := func(name string) string { b, _ := promptFiles.ReadFile("prompts/" + name + ".txt"); return string(b) }
	base := strings.Join([]string{asset("role"), "# Canonical Rulebook (C0–C5) — HIGHEST AUTHORITY\n\nThese are the authoritative price-action principles. When the S0–S7 framework below conflicts with anything here, this canonical layer wins.", canonical, "# Probability Reference — use to anchor the Win Probability call", strings.TrimSpace(string(digest)), "# Price Action Framework (S0–S7)", knowledge}, "\n\n")
	s.system = base + "\n\n" + asset("output")
	s.chatSystem = base + "\n\n" + asset("chat")
	s.review = asset("review")
}

func headers(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
}
func boolean(v any) bool  { b, _ := v.(bool); return b }
func encode(v any) string { b, _ := json.Marshal(v); return string(b) }
func (s *Service) chat(w http.ResponseWriter, r *http.Request) {
	body, e := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(body["lang"]))
	if e != nil {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请提供消息列表。", "Enter a message.")})
		return
	}
	messages, ok := body["messages"].([]any)
	if !ok {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请提供消息列表。", "Enter a message.")})
		return
	}
	chart, chartErr := parseChartContext(body, core.RequestLanguage(r))
	if chartErr != nil {
		core.JSON(w, 400, M{"error": core.ErrorText(core.RequestLanguage(r), chartErr), "code": "CHART_CONTEXT_INVALID"})
		return
	}
	messages = appendChartMessage(messages, chart)
	var pa M
	if raw, present := body["priceAction"]; present {
		pa, e = priceaction.Evaluate(core.Object(raw), core.RequestLanguage(r))
		if e != nil || (core.String(body["symbol"]) != "" && core.String(pa["symbol"]) != "" && strings.ToUpper(strings.TrimSpace(core.String(body["symbol"]))) != pa["symbol"]) {
			message := core.RequestLanguage(r).Text("价格行为标的与当前分析标的不一致。", "The price-action symbol does not match the analysis symbol.")
			if e != nil {
				message = core.ErrorText(core.RequestLanguage(r), e)
			}
			core.JSON(w, 400, M{"error": message, "code": "INVALID_PRICE_ACTION"})
			return
		}
	}
	if s.knowledgeErr != nil {
		core.JSON(w, 503, M{"error": core.RequestLanguage(r).Text("研究知识库暂时不可用。", "The research reference library is temporarily unavailable.")})
		return
	}
	override := llm.SanitizeOverride(body["llm"])
	if body["llm"] != nil && override == nil {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("自定义模型设置无效。", "Check your custom model settings."), "code": "INVALID_MODEL_SETTINGS"})
		return
	}
	selected, providerErr := modelConnection(body)
	if providerErr != nil {
		core.JSON(w, 400, M{"error": core.ErrorText(core.RequestLanguage(r), providerErr)})
		return
	}
	if (selected == "server" || selected == "grok") && override != nil {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请选择自带 API 连接。", "Select your personal API connection."), "code": "INVALID_MODEL_SETTINGS"})
		return
	}
	if selected == "byok" && override == nil {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请先填写完整的自带 API 配置。", "Complete your personal API settings first."), "code": "INVALID_MODEL_SETTINGS"})
		return
	}
	local := selected == "codex" || selected == "claude"
	if local && (!s.local.Allowed(r, true) || core.UserFrom(r.Context()).ID == "") {
		core.JSON(w, 403, M{"error": core.RequestLanguage(r).Text("订阅连接仅可在已登录的本机服务中使用。", "Sign in to your local workspace to use a subscription."), "code": "LOCAL_PROVIDER_FORBIDDEN"})
		return
	}
	if local && override != nil {
		core.JSON(w, 503, M{"error": core.RequestLanguage(r).Text("该订阅连接尚未启用。", "This subscription connection is not enabled."), "code": "LOCAL_PROVIDER_UNAVAILABLE"})
		return
	}
	var firstContent func()
	client := s.model
	if selected == "grok" {
		release, content, ok := s.beginGrok(w, r, string(core.RequestLanguage(r)), func() bool {
			return checkPlanInput(w, body, string(core.RequestLanguage(r)), true)
		})
		if !ok {
			return
		}
		defer release()
		firstContent = content
		client = s.grok
	}
	var prepared *llm.PreparedMessages
	var err error
	if !local {
		prepared, err = client.PrepareMessages(messages, override)
	}
	if err != nil {
		status, code := 400, "INVALID_MESSAGES"
		var invalid *llm.RequestError
		if errors.As(err, &invalid) {
			code = invalid.Code
			if code == "MODEL_UNCONFIGURED" {
				status = 503
			}
		}
		message := core.ErrorText(core.RequestLanguage(r), err)
		if override == nil {
			message = core.RequestLanguage(r).Text("请求内容无效，请检查后重试。", "Check the request and try again.")
			if invalid != nil {
				message = invalid.Text(core.RequestLanguage(r))
			}
		}
		if privateModelIdentity.MatchString(message) {
			message = core.RequestLanguage(r).Text("请求内容无效，请检查后重试。", "Check the request and try again.")
		}
		if code == "MODEL_UNCONFIGURED" {
			message = core.RequestLanguage(r).Text("对话服务暂时不可用，请稍后重试。", "Chat is temporarily unavailable. Please try again later.")
		}
		core.JSON(w, status, M{"error": message, "code": code})
		return
	}
	image := llm.HasImage(messages)
	history := ""
	if boolean(body["useJournal"]) && core.String(body["symbol"]) != "" && core.UserFrom(r.Context()).ID != "" && s.app.HistoryBlock != nil {
		history, _ = s.app.HistoryBlock(r.Context(), core.UserFrom(r.Context()).ID, core.String(body["symbol"]))
	}
	isChat := body["mode"] == "chat"
	modelName := ""
	if !local && override == nil {
		modelName = core.ModelKairoLow
		if selected == "grok" {
			modelName = core.ModelKairoHigh
		}
	}
	system := s.chatSystemPrompt(body, isChat, history, pa, modelName, core.RequestLanguage(r))
	if prepared != nil && override == nil {
		kind := "analysis"
		if isChat {
			kind = "chat"
		}
		core.Logger(s.app).Info("model_prompt_hash", "kind", kind, "hash", prepared.PromptHash(system))
	}
	if selected == "grok" {
		lang := string(core.RequestLanguage(r))
		ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
		defer cancel()
		headers(w)
		length := 0
		err := s.grok.StreamPreparedPlan(ctx, w, system, prepared, func(text string) { length += len(text) }, firstContent)
		if err != nil || length == 0 {
			if r.Context().Err() == nil {
				s.logFailure(r, "UPSTREAM_UNAVAILABLE", err)
				message := grokError("UPSTREAM_UNAVAILABLE", lang, true)
				message["requestId"] = core.RequestID(r.Context())
				_ = core.SSE(w, message)
			}
		} else {
			_ = core.Done(w)
		}
		return
	}
	if local {
		status, stream := s.local.Status(r), s.local.Stream
		if selected == "claude" {
			status, stream = s.local.ClaudeStatus(r), s.local.StreamClaude
		}
		if status == nil || !boolean(status["connected"]) || llm.HasImage(messages) {
			core.JSON(w, 503, M{"error": core.RequestLanguage(r).Text("请先连接所选订阅；订阅连接暂只支持文字。", "Connect your subscription first. Use text for this connection."), "code": "LOCAL_PROVIDER_UNAVAILABLE"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
		defer cancel()
		headers(w)
		length := 0
		err := stream(ctx, core.UserFrom(r.Context()).ID, system, messages, func(text string) error {
			length += len(text)
			return core.SSE(w, M{"text": text})
		})
		if err != nil || length == 0 {
			if r.Context().Err() == nil {
				s.logFailure(r, "LOCAL_PROVIDER_UNAVAILABLE", err)
				_ = core.SSE(w, M{"requestId": core.RequestID(r.Context()), "error": core.RequestLanguage(r).Text("订阅请求未完成，请检查连接或套餐额度。", "The subscription request did not complete. Check the connection and your plan limits."), "code": "LOCAL_PROVIDER_UNAVAILABLE"})
			}
		} else {
			_ = core.Done(w)
		}
		return
	}
	if override != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
		defer cancel()
		headers(w)
		length := 0
		err = s.model.StreamPreparedExternal(ctx, w, system, prepared, func(text string) { length += len(text) })
		if err != nil || length == 0 {
			if r.Context().Err() == nil {
				s.logFailure(r, "EXTERNAL_MODEL_FAILED", err)
				_ = core.SSE(w, M{"requestId": core.RequestID(r.Context()), "error": core.RequestLanguage(r).Text("自带 API 请求失败，检查连接、模型和额度后重试", "The personal API request failed. Check your connection, model, and credits before retrying."), "code": "EXTERNAL_MODEL_FAILED"})
			}
		} else {
			_ = core.Done(w)
		}
		return
	}
	maximum, err := llm.PromptUpperBound(system, prepared, time.Now())
	if err != nil {
		if errors.Is(err, llm.ErrTariffCalendar) {
			core.JSON(w, 503, M{"error": core.RequestLanguage(r).Text("计费价目表尚未更新，请稍后再试。", "Pricing is being updated. Please try again shortly."), "code": "TARIFF_CALENDAR_MISSING"})
			return
		}
		message := core.RequestLanguage(r).Text("当前模型暂不支持此分析，请切换模型后重试。", "This model cannot run this analysis. Please choose another model and try again.")
		core.JSON(w, 400, M{"error": message, "code": "METERED_MODEL_REQUIRED"})
		return
	}
	key := dailyReadKey(body, chart, pa, isChat, image, core.UserFrom(r.Context()).ID, s.model.Model(), messages, core.RequestLanguage(r))
	generate := func() (any, error) {
		lease, err := s.beginQuestion(r.Context(), maximum)
		if err != nil {
			return nil, err
		}
		defer lease.Release()
		headers(w)
		if pa != nil {
			if boolean(pa["available"]) {
				_ = core.SSE(w, M{"source": M{"id": "price-action-handbook", "label": core.RequestLanguage(r).Text("本地价格行为规则", "Price-action rules"), "detail": core.RequestLanguage(r).Text("OHLC 由调用方提供。", "OHLC bars supplied with the request.")}})
			}
			if chart := BuildAnalysisChart(core.Object(body["priceAction"])["bars"], core.String(pa["symbol"]), core.String(pa["interval"]), M{"id": "client-ohlc"}, core.RequestLanguage(r)); chart != nil {
				_ = core.SSE(w, M{"chart": chart})
			}
		}
		captured := strings.Builder{}
		usage, e := s.model.StreamPreparedMetered(r.Context(), w, system, prepared, llm.MeteredOutputLimit, func(text string) { captured.WriteString(text) })
		route := "analysis"
		if isChat {
			route = "chat"
		}
		if image {
			route = "shot"
		}
		s.logModelUsage(r.Context(), route, usage)
		if r.Context().Err() != nil {
			if captured.Len() > 0 {
				settleDisconnected(lease, usage)
			}
			return nil, r.Context().Err()
		}
		if e != nil {
			return nil, e
		}
		md := captured.String()
		if strings.TrimSpace(md) == "" {
			return nil, errors.New("empty model response")
		}
		actual, err := llm.FlashChargeUnits(usage)
		if err != nil || actual < 1 || actual > int64(lease.Maximum()) {
			return nil, errors.New("invalid metered usage")
		}
		if _, err := lease.Complete(int(actual)); err != nil {
			return nil, errors.New("credit settlement is pending")
		}
		if key != "" && md != "" {
			_ = writeFile(s.cacheFile("daily-reads", key), M{"md": md, "ts": time.Now().UnixMilli()})
		}
		return md, nil
	}
	if key == "" {
		_, e = generate()
	} else {
		if hit := readFile(s.cacheFile("daily-reads", key)); core.String(hit["md"]) != "" {
			headers(w)
			_ = replay(w, core.String(hit["md"]))
			_ = core.Done(w)
			return
		}
		didGenerate := false
		var result any
		result, e, _ = s.flights.Do(r.Context(), "daily:"+key, func() (any, error) {
			// A previous flight can finish after the first disk read but before
			// this request takes ownership of the next flight.
			if hit := readFile(s.cacheFile("daily-reads", key)); core.String(hit["md"]) != "" {
				return core.String(hit["md"]), nil
			}
			didGenerate = true
			return generate()
		})
		if e == nil && !didGenerate {
			headers(w)
			e = replay(w, core.String(result))
		}
	}
	if e != nil {
		s.logFailure(r, "CHAT_FAILED", e)
		if writeQuotaError(w, core.RequestLanguage(r), e) {
			return
		}
		if r.Context().Err() == nil {
			_ = core.SSE(w, M{"error": core.RequestLanguage(r).Text("研究请求未完成，请稍后重试。", "The research request did not complete. Please try again later."), "code": "CHAT_FAILED", "requestId": core.RequestID(r.Context())})
		}
		return
	}
	_ = core.Done(w)
}
func (s *Service) testModel(w http.ResponseWriter, r *http.Request) {
	body, e := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(body["lang"]))
	override := llm.SanitizeOverride(body)
	if e != nil || override == nil {
		core.JSON(w, 400, M{"ok": false, "error": core.RequestLanguage(r).Text("请填写 API 地址、密钥和模型。", "Base URL, API key, and model are required.")})
		return
	}
	core.JSON(w, 200, s.model.Test(r.Context(), override))
}
func (s *Service) translate(w http.ResponseWriter, r *http.Request) {
	body, e := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(body["lang"]))
	text, target := core.String(body["text"]), core.String(body["target"])
	if e != nil || strings.TrimSpace(text) == "" || target == "" {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请提供翻译内容和目标语言。", "Enter text and choose a target language."), "code": "INVALID_TRANSLATION_INPUT"})
		return
	}
	if utf8.RuneCountInString(text) > 4000 {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("内容过长，无法整段翻译。", "The text is too long to translate in one request."), "code": "TEXT_TOO_LONG"})
		return
	}
	language := map[string]string{"en": "English", "zh": "Simplified Chinese"}[target]
	if language == "" {
		core.JSON(w, 400, M{"error": core.RequestLanguage(r).Text("请选择有效的目标语言。", "Choose a supported target language."), "code": "INVALID_TRANSLATION_TARGET"})
		return
	}
	if s.app.Get("DEEPSEEK_API_KEY", "") == "" {
		message := core.RequestLanguage(r).Text("翻译服务暂时不可用，请稍后重试。", "Translation is temporarily unavailable. Please try again later.")
		core.JSON(w, 400, M{"error": message, "code": "MODEL_UNCONFIGURED"})
		return
	}
	lease, err := s.beginFixed(r.Context())
	if err != nil {
		writeQuotaError(w, core.RequestLanguage(r), err)
		return
	}
	defer lease.Release()
	system := "You translate price-action trading analysis into " + language + ". Omit provider and author names, attributed quotations, citation sections and URLs. Preserve the remaining markdown structure: headings, bold labels, code spans, blockquotes, tables, emoji, and all numbers/price levels. Keep trading abbreviations as-is (H2, L2, EMA, BO, TR, MTR, MM, R/R, scalp, swing, BLSHS). Output ONLY the translated markdown — no preamble."
	data, _, e := s.model.Translate(r.Context(), system, text)
	translated := llm.Text(data)
	if e != nil || r.Context().Err() != nil || strings.TrimSpace(translated) == "" {
		core.JSON(w, 502, M{"error": core.RequestLanguage(r).Text("翻译暂时不可用，请稍后重试。", "Translation is temporarily unavailable. Please try again later."), "code": "TRANSLATION_UNAVAILABLE"})
		return
	}
	if _, err := lease.Complete(lease.Maximum()); err != nil {
		core.JSON(w, 503, M{"error": core.RequestLanguage(r).Text("额度正在核对，请勿重复请求。", "We’re checking the credits for this request. Please wait before trying again."), "code": "ACCOUNTING_PENDING"})
		return
	}
	core.JSON(w, 200, M{"text": translated})
}

func (s *Service) logFailure(r *http.Request, code string, err error, attrs ...any) {
	var upstream *llm.UpstreamError
	if errors.As(err, &upstream) {
		fields := []any{"request_id", core.RequestID(r.Context()), "route", r.Pattern, "code", code, "cause", "upstream_http", "upstream_status", upstream.StatusCode}
		core.Logger(s.app).Error("request_failed", append(fields, attrs...)...)
		return
	}
	core.LogFailure(s.app, r, code, err, attrs...)
}
