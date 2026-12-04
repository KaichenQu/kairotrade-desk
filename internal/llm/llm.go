// Package llm implements the provider protocols without a JavaScript runtime.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type Usage struct {
	CostUSD          *float64 `json:"-"` // Native paid-comment cost, including cache reads and writes.
	Valid            bool     `json:"-"`
	PromptTokens     int      `json:"promptTokens"`
	CompletionTokens int      `json:"completionTokens"`
	CacheHitTokens   int      `json:"cacheHitTokens"`
	CacheMissTokens  int      `json:"cacheMissTokens"`
	Created          int64    `json:"-"`
}

// StreamStats is a bounded summary of the last stream on a context, for failure logs; it never holds text or provider bodies.
type StreamStats struct {
	Finish                        string // stop, length, content_filter, tool_calls, other, or none
	Events, ReasoningDeltas       int
	OutputTokens, ReasoningTokens int // -1 when the provider reported none
}

type statsKey struct{}

// WithStreamStats returns a context whose streams record their StreamStats into the returned value.
func WithStreamStats(ctx context.Context) (context.Context, *StreamStats) {
	stats := &StreamStats{}
	return context.WithValue(ctx, statsKey{}, stats), stats
}

// UpstreamError exposes only the HTTP status of a rejected model request.
// Provider response bodies may contain credentials or private account details.
type UpstreamError struct{ StatusCode int }

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("LLM upstream returned HTTP %d", e.StatusCode)
}

type Client struct {
	app         *core.App
	idleTimeout time.Duration
	timeout     time.Duration // overrides completionTimeout when set
	noThinking  bool          // request bodies, streaming included, carry thinking disabled
	provider
}

// provider is what differs between the site-operated model services.
type provider struct {
	base, keyEnv, modelEnv, defaultModel string
	// alias maps a configured model name to the one the provider serves.
	alias func(string) string
	// decorate adds provider-only fields to a streaming request body.
	decorate func(*core.App, map[string]any) error
}

var deepseek = provider{base: "https://api.deepseek.com", keyEnv: "DEEPSEEK_API_KEY", modelEnv: "DEEPSEEK_SIGNAL_MODEL", defaultModel: "deepseek-flash",
	alias: func(m string) string {
		if m == "deepseek-v4-flash" || m == "deepseek-v4-flash-vision-exp" {
			return "deepseek-flash"
		}
		return m
	}}

var xai = provider{base: "https://api.x.ai/v1", keyEnv: "XAI_API_KEY", modelEnv: "XAI_MODEL", defaultModel: "grok-4.7",
	decorate: func(app *core.App, body map[string]any) error {
		effort := app.Get("XAI_REASONING_EFFORT", "low")
		if effort != "low" && effort != "medium" && effort != "high" {
			return localError("invalid xAI reasoning effort")
		}
		body["reasoning_effort"] = effort
		return nil
	}}

// completionTimeout bounds a non-streaming call, body included. Streams have no total budget;
// the idle timer ends a stalled one.
const completionTimeout = 60 * time.Second

var qwenWorkspaceHost = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}\.(cn-beijing|cn-hongkong|us-east-1|ap-southeast-1|ap-northeast-1)\.maas\.aliyuncs\.com$`)

func New(app *core.App) *Client    { return newClient(app, deepseek) }
func NewXAI(app *core.App) *Client { return newClient(app, xai) }
func newClient(app *core.App, p provider) *Client {
	return &Client{app: app, idleTimeout: 120 * time.Second, provider: p}
}

// WithCompletionTimeout returns a copy whose non-streaming calls get d instead of completionTimeout.
func (c *Client) WithCompletionTimeout(d time.Duration) *Client {
	copied := *c
	copied.timeout = d
	return &copied
}

// WithoutThinking returns a copy whose calls, streams included, ask the model not to spend output tokens on reasoning.
func (c *Client) WithoutThinking() *Client {
	copied := *c
	copied.noThinking = true
	return &copied
}
func (c *Client) Model() string {
	m := c.app.Get(c.modelEnv, c.defaultModel)
	if c.alias != nil {
		return c.alias(m)
	}
	return m
}
func HasImage(messages []any) bool {
	for _, raw := range messages {
		for _, item := range core.Array(core.Object(raw)["content"]) {
			if kind := core.String(core.Object(item)["type"]); kind == "image" || kind == "image_url" {
				return true
			}
		}
	}
	return false
}
func SanitizeOverride(raw any) map[string]any {
	m := core.Object(raw)
	out := map[string]any{}
	for _, key := range []string{"baseUrl", "apiKey", "model"} {
		value, ok := m[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return nil
		}
		out[key] = strings.TrimSpace(value)
	}
	u, e := url.Parse(core.String(out["baseUrl"]))
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil
	}
	out["baseUrl"] = strings.TrimRight(core.String(out["baseUrl"]), "/")
	return out
}
func flatten(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	parts := []string{}
	for _, raw := range core.Array(value) {
		block := core.Object(raw)
		if core.String(block["type"]) == "text" {
			parts = append(parts, core.String(block["text"]))
		}
	}
	return strings.Join(parts, "\n\n")
}
func messagesForOpenAI(system any, messages []any) []any {
	out := []any{}
	if text := flatten(system); text != "" {
		out = append(out, map[string]any{"role": "system", "content": text})
	}
	for _, raw := range messages {
		m := core.Object(raw)
		out = append(out, map[string]any{"role": m["role"], "content": m["content"]})
	}
	return out
}
func (c *Client) request(ctx context.Context, endpoint, key string, body any) (*http.Response, error) {
	return c.requestCall(ctx, endpoint, key, body, core.UpstreamCall{})
}
func (c *Client) requestCall(ctx context.Context, endpoint, key string, body any, call core.UpstreamCall) (*http.Response, error) {
	shared := c.app.Get("NODE_ENV", "") != "development"
	if shared {
		u, err := url.Parse(endpoint)
		trusted := false
		if err == nil && u.Scheme == "https" && u.User == nil && u.Opaque == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && !strings.Contains(endpoint, "#") {
			host := strings.ToLower(u.Hostname())
			switch host {
			case "api.x.ai", "api.deepseek.com", "api.openai.com", "openrouter.ai", "api.moonshot.cn", "api.moonshot.ai", "dashscope.aliyuncs.com", "dashscope-intl.aliyuncs.com":
				trusted = strings.ToLower(u.Host) == host || strings.ToLower(u.Host) == host+":443"
			}
			if qwenWorkspaceHost.MatchString(host) {
				trusted = strings.ToLower(u.Host) == host || strings.ToLower(u.Host) == host+":443"
			}
		}
		if !trusted {
			return nil, errUntrustedEndpoint
		}
	}
	b, e := json.Marshal(body)
	if e != nil {
		return nil, e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	// The policy copy keeps the caller's transport and timeouts; in shared mode it also stops
	// an official endpoint from redirecting credentials or requests to another destination.
	client := c.app.Upstream().Client(c.app.Client, call)
	if shared {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, &UpstreamError{StatusCode: resp.StatusCode}
	}
	return resp, nil
}
func (c *Client) settings(override map[string]any) (string, string, string) {
	if len(override) > 0 {
		return core.String(override["baseUrl"]), core.String(override["apiKey"]), core.String(override["model"])
	}
	return c.base, c.app.Get(c.keyEnv, ""), c.Model()
}

// SiteModel is an override that keeps the site's own endpoint and key and names the model; an override skips alias, so the id reaches the API unchanged.
func (c *Client) SiteModel(model string) map[string]any {
	return map[string]any{"baseUrl": c.base, "apiKey": c.app.Get(c.keyEnv, ""), "model": model}
}
func (c *Client) Complete(ctx context.Context, system string, messages []any, override map[string]any, maxTokens int, jsonMode bool) (map[string]any, Usage, error) {
	return c.complete(ctx, system, messages, override, maxTokens, jsonMode, 0.1)
}
func (c *Client) Translate(ctx context.Context, system, text string) (map[string]any, Usage, error) {
	return c.complete(ctx, system, []any{map[string]any{"role": "user", "content": text}}, nil, 0, false, 0)
}
func (c *Client) complete(ctx context.Context, system string, messages []any, override map[string]any, maxTokens int, jsonMode bool, temperature float64) (map[string]any, Usage, error) {
	prepared, err := c.PrepareMessages(messages, override)
	if err != nil {
		return nil, Usage{}, err
	}
	body := map[string]any{"model": prepared.model, "stream": false, "temperature": temperature, "messages": messagesForOpenAI(system, prepared.messages)}
	if c.noThinking {
		body["thinking"] = map[string]any{"type": "disabled"}
	}
	if maxTokens > 0 {
		body["max_tokens"] = maxTokens
	}
	if jsonMode {
		body["response_format"] = map[string]any{"type": "json_object"}
	}
	_, resp, e := c.exchange(ctx, prepared, body, false)
	if e != nil {
		return nil, Usage{}, e
	}
	defer resp.Body.Close()
	var data map[string]any
	e = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&data)
	u := core.Object(data["usage"])
	prompt, p := usageTokens(u["prompt_tokens"])
	completion, q := usageTokens(u["completion_tokens"])
	return data, Usage{Valid: p && q, PromptTokens: prompt, CompletionTokens: completion}, e
}
func usageTokens(raw any) (int, bool) {
	n, ok := raw.(float64)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > math.MaxInt32 || math.Trunc(n) != n {
		return 0, false
	}
	return int(n), true
}
func (c *Client) CompleteJSONBounded(ctx context.Context, system string, messages []any, outputLimit int) (map[string]any, Usage, error) {
	if outputLimit < 1 || outputLimit > 8192 {
		return nil, Usage{}, localError("invalid import output limit")
	}
	data, usage, err := c.Complete(ctx, system, messages, nil, outputLimit, true)
	if err != nil {
		return nil, usage, err
	}
	var parsed map[string]any
	err = json.Unmarshal([]byte(Text(data)), &parsed)
	return parsed, usage, err
}
func Text(data map[string]any) string {
	choices := core.Array(data["choices"])
	if len(choices) == 0 {
		return ""
	}
	return core.String(core.Object(core.Object(choices[0])["message"])["content"])
}
func (c *Client) CompleteJSON(ctx context.Context, system string, messages []any) (map[string]any, Usage, error) {
	data, usage, e := c.Complete(ctx, system, messages, nil, 0, true)
	if e != nil {
		return nil, usage, e
	}
	var parsed map[string]any
	e = json.Unmarshal([]byte(Text(data)), &parsed)
	return parsed, usage, e
}
func (c *Client) Test(ctx context.Context, override map[string]any) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, _, e := c.Complete(ctx, "", []any{map[string]any{"role": "user", "content": "ping"}}, override, 8, false)
	if e != nil {
		lang := core.ContextLanguage(ctx)
		message := core.ErrorText(lang, e)
		if errors.Is(e, errUntrustedEndpoint) {
			message = lang.Text("请选择支持的 HTTPS 模型地址。本机或自定义地址仅在开发模式下可用。", untrustedEndpointMessage)
		}
		return map[string]any{"ok": false, "error": message}
	}
	model := core.String(data["model"])
	if model == "" {
		model = core.String(override["model"])
	}
	return map[string]any{"ok": true, "model": model}
}

// exchange is the one path both protocols take to the provider. A completion gets a whole-call
// budget; a stream gets none and is ended by the idle timer when it stalls. Either way,
// cancelling ctx or closing the body ends the upstream request. The returned context is the
// one bound to the response, so stream readers observe idle expiry through it.
func (c *Client) exchange(ctx context.Context, prepared *PreparedMessages, body map[string]any, stream bool) (context.Context, *http.Response, error) {
	call := core.UpstreamCall{Timeout: completionTimeout, CallerBudget: true}
	if c.timeout > 0 {
		call.Timeout = c.timeout
	}
	if stream {
		call = core.UpstreamCall{}
	}
	ctx, cancel := context.WithCancel(ctx)
	resp, err := c.requestCall(ctx, prepared.base+"/chat/completions", prepared.key, body, call)
	if err != nil {
		cancel()
		return ctx, nil, err
	}
	if stream {
		resp.Body = core.IdleBody(resp.Body, cancel, c.idleTimeout)
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return ctx, resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

func (c *Client) Stream(ctx context.Context, w http.ResponseWriter, system any, messages []any, override map[string]any, onText func(string)) error {
	prepared, err := c.PrepareMessages(messages, override)
	if err != nil {
		return err
	}
	return c.StreamPrepared(ctx, w, system, prepared, onText)
}
func (c *Client) StreamPrepared(ctx context.Context, w http.ResponseWriter, system any, prepared *PreparedMessages, onText func(string)) error {
	wrote := false
	for attempt := 0; attempt < 2; attempt++ {
		err := c.stream(ctx, w, system, prepared, onText, &wrote)
		if err == nil {
			return nil
		}
		if attempt == 1 || wrote || ctx.Err() != nil || !Retryable(err) {
			return err
		}
	}
	return nil
}

// External requests use the caller's own key and require a complete stream,
// without applying the site's DeepSeek-specific tariff or usage format.
func (c *Client) StreamPreparedExternal(ctx context.Context, w http.ResponseWriter, system any, prepared *PreparedMessages, onText func(string)) error {
	wrote := false
	_, err := c.streamResponse(ctx, w, system, prepared, onText, &wrote, false, MeteredOutputLimit, nil)
	return err
}

// Plan streams reuse the bounded OpenAI-compatible path without the DeepSeek tariff.
func (c *Client) StreamPreparedPlan(ctx context.Context, w http.ResponseWriter, system string, prepared *PreparedMessages, onText func(string), onFirstContent func()) error {
	limit, err := strconv.Atoi(c.app.Get("XAI_MAX_OUTPUT_TOKENS", "4096"))
	if err != nil || limit < 1 {
		return localError("invalid xAI output limit")
	}
	wrote := false
	_, err = c.streamResponse(ctx, w, system, prepared, onText, &wrote, false, limit, onFirstContent)
	return err
}
func (c *Client) stream(ctx context.Context, w http.ResponseWriter, system any, prepared *PreparedMessages, onText func(string), wrote *bool) error {
	_, err := c.streamResponse(ctx, w, system, prepared, onText, wrote, false, 0, nil)
	return err
}

// StreamPreparedMetered requires the provider's final usage event and DONE marker.
// Its output cap is controlled by the server, never by the caller's JSON body.
// A cut stream still returns any usage already parsed, for disconnect settlement.
func (c *Client) StreamPreparedMetered(ctx context.Context, w http.ResponseWriter, system any, prepared *PreparedMessages, maxTokens int, onText func(string)) (Usage, error) {
	if maxTokens < 1 || maxTokens > 8192 {
		return Usage{}, localError("invalid metered output limit")
	}
	wrote := false
	for attempt := 0; attempt < 2; attempt++ {
		usage, err := c.streamResponse(ctx, w, system, prepared, onText, &wrote, true, maxTokens, nil)
		if err == nil || attempt == 1 || wrote || ctx.Err() != nil || !Retryable(err) {
			return usage, err
		}
	}
	return Usage{}, errors.New("metered stream failed")
}

func (c *Client) streamResponse(ctx context.Context, w http.ResponseWriter, system any, prepared *PreparedMessages, onText func(string), wrote *bool, metered bool, maxTokens int, onFirstContent func()) (Usage, error) {
	if prepared == nil {
		return Usage{}, localError("missing prepared request")
	}
	stats, _ := ctx.Value(statsKey{}).(*StreamStats)
	if stats != nil {
		*stats = StreamStats{Finish: "none", OutputTokens: -1, ReasoningTokens: -1}
	}
	body := map[string]any{"model": prepared.model, "stream": true, "temperature": 0.2, "messages": messagesForOpenAI(system, prepared.messages)}
	if c.noThinking {
		body["thinking"] = map[string]any{"type": "disabled"}
	}
	if maxTokens > 0 {
		body["max_tokens"] = maxTokens
	}
	if metered {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	if c.decorate != nil {
		if err := c.decorate(c.app, body); err != nil {
			return Usage{}, err
		}
	}
	ctx, resp, e := c.exchange(ctx, prepared, body, true)
	if e != nil {
		return Usage{}, e
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	var usage Usage
	contentSeen := false
	for scanner.Scan() {
		if ctx.Err() != nil {
			return usage, ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			if metered && !usage.Valid {
				return Usage{}, errMissingUsage
			}
			return usage, nil
		}
		var event map[string]any
		if json.Unmarshal([]byte(payload), &event) != nil {
			continue
		}
		if stats != nil {
			stats.record(event)
		}
		if core.String(event["type"]) == "error" || event["error"] != nil {
			return Usage{}, errStreamFailed
		}
		if metered && event["usage"] != nil {
			parsed, err := parseMeteredUsage(event)
			if err != nil {
				return Usage{}, err
			}
			usage = parsed
		}
		choices := core.Array(event["choices"])
		if len(choices) == 0 {
			continue
		}
		delta := core.Object(core.Object(choices[0])["delta"])
		thinking := core.String(delta["reasoning_content"])
		text := core.String(delta["content"])
		if text != "" && !contentSeen {
			contentSeen = true
			if onFirstContent != nil {
				onFirstContent()
			}
		}
		if thinking != "" {
			if e := core.SSE(w, map[string]any{"thinking": thinking}); e != nil {
				return usage, e
			}
			*wrote = true
		}
		if text != "" {
			if e := core.SSE(w, map[string]any{"text": text}); e != nil {
				return usage, e
			}
			*wrote = true
			if onText != nil {
				onText(text)
			}
		}
	}
	if errors.Is(scanner.Err(), core.ErrIdleTimeout) {
		return usage, core.ErrIdleTimeout
	}
	if ctx.Err() != nil {
		return usage, ctx.Err()
	}
	if scanner.Err() != nil {
		return usage, scanner.Err()
	}
	if metered || maxTokens > 0 {
		return usage, io.ErrUnexpectedEOF
	}
	return usage, nil
}

func (s *StreamStats) record(event map[string]any) {
	s.Events++
	if u, ok := event["usage"].(map[string]any); ok {
		if n, ok := usageTokens(u["completion_tokens"]); ok {
			s.OutputTokens = n
		}
		if n, ok := usageTokens(core.Object(u["completion_tokens_details"])["reasoning_tokens"]); ok {
			s.ReasoningTokens = n
		}
	}
	choices := core.Array(event["choices"])
	if len(choices) == 0 {
		return
	}
	choice := core.Object(choices[0])
	switch finish := core.String(choice["finish_reason"]); finish {
	case "":
	case "stop", "length", "content_filter", "tool_calls":
		s.Finish = finish
	default:
		s.Finish = "other"
	}
	if core.String(core.Object(choice["delta"])["reasoning_content"]) != "" {
		s.ReasoningDeltas++
	}
}

func parseMeteredUsage(event map[string]any) (Usage, error) {
	u := core.Object(event["usage"])
	p, pOK := usageTokens(u["prompt_tokens"])
	h, hOK := usageTokens(u["prompt_cache_hit_tokens"])
	m, mOK := usageTokens(u["prompt_cache_miss_tokens"])
	c, cOK := usageTokens(u["completion_tokens"])
	created, createdOK := usageTokens(event["created"])
	if !pOK || !hOK || !mOK || !cOK || !createdOK || p < 1 || c < 1 || h+m != p || created < 1_700_000_000 || created > 2_000_000_000 {
		return Usage{}, errInvalidUsage
	}
	return Usage{Valid: true, PromptTokens: p, CacheHitTokens: h, CacheMissTokens: m, CompletionTokens: c, Created: int64(created)}, nil
}
