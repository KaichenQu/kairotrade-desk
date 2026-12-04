package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"kairotrade/internal/core"
)

const anthropicDefaultModel = "claude-haiku-5-5"

var errStructuredResponse = errors.New("invalid structured response")

// Anthropic uses the native Messages API, never the user's OpenAI-compatible overrides.
type Anthropic struct {
	app      *core.App
	endpoint string
	model    string
	route    string
}

type AnthropicUsage struct {
	InputTokens      int  `json:"input_tokens"`
	OutputTokens     int  `json:"output_tokens"`
	CacheReadTokens  int  `json:"cache_read_input_tokens"`
	CacheWriteTokens int  `json:"cache_creation_input_tokens"`
	Valid            bool `json:"-"`
}

func NewAnthropic(app *core.App) *Anthropic {
	return &Anthropic{app: app, endpoint: "https://api.anthropic.com/v1/messages"}
}
func (c *Anthropic) Model() string {
	if c.model != "" {
		return c.model
	}
	return c.app.Get("ANTHROPIC_MODEL", anthropicDefaultModel)
}
func (c *Anthropic) Configured() bool { return c.app.Get("ANTHROPIC_API_KEY", "") != "" }

func (c *Anthropic) body(system string, messages []any, limit int) (map[string]any, error) {
	if !c.Configured() {
		return nil, &RequestError{"MODEL_UNCONFIGURED", core.Copy("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later.")}
	}
	if limit < 1 || limit > 8192 || len(messages) == 0 {
		return nil, localError("invalid Messages request")
	}
	clean := make([]any, 0, len(messages))
	for _, raw := range messages {
		m := core.Object(raw)
		role := core.String(m["role"])
		if role != "user" && role != "assistant" {
			return nil, &RequestError{"INVALID_MESSAGES", core.Copy("消息角色无效。", "One of the message roles is invalid.")}
		}
		if _, ok := m["content"].(string); !ok {
			blocks, ok := m["content"].([]any)
			if !ok {
				return nil, &RequestError{"INVALID_MESSAGES", core.Copy("消息内容格式无效。", "One of the messages has an invalid format.")}
			}
			for _, raw := range blocks {
				b := core.Object(raw)
				if _, ok := b["text"].(string); !ok || b["type"] != "text" {
					return nil, &RequestError{"INVALID_MESSAGES", core.Copy("此连接仅支持文字。", "Use text with this connection.")}
				}
			}
		}
		clean = append(clean, map[string]any{"role": role, "content": flatten(m["content"])})
	}

	return map[string]any{"model": c.Model(), "max_tokens": limit, "system": system, "messages": clean, "thinking": map[string]any{"type": "disabled"}}, nil
}
func (c *Anthropic) exchange(ctx context.Context, body map[string]any) (context.Context, *http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return ctx, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, bytes.NewReader(data))
	if err != nil {
		cancel()
		return ctx, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", c.app.Get("ANTHROPIC_API_KEY", ""))
	req.Header.Set("anthropic-version", "2026-10-21")
	call := core.UpstreamCall{Timeout: completionTimeout, CallerBudget: true}
	client := c.app.Upstream().Client(c.app.Client, call)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return ctx, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		cancel()
		failure := &CommentError{NoRetry: resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 429,
			cause: &UpstreamError{StatusCode: resp.StatusCode}}
		if resp.StatusCode == 429 || resp.StatusCode == 529 {
			failure.RetryAfter = commentRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		}
		return ctx, nil, failure
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return ctx, resp, nil
}

func (u *AnthropicUsage) update(raw map[string]any) error {
	fields := []struct {
		name     string
		dest     *int
		required bool
	}{
		{"input_tokens", &u.InputTokens, true}, {"output_tokens", &u.OutputTokens, true},
		{"cache_read_input_tokens", &u.CacheReadTokens, false}, {"cache_creation_input_tokens", &u.CacheWriteTokens, false},
	}
	for _, f := range fields {
		value, exists := raw[f.name]
		if !exists && !f.required {
			continue
		}
		n, ok := usageTokens(value)
		if !ok {
			return errInvalidUsage
		}
		*f.dest = n
	}
	u.Valid = true
	return nil
}
func (c *Anthropic) logUsage(ctx context.Context, kind string, u AnthropicUsage, err error) {
	var cost any
	if estimate := AnthropicCost(c.Model(), u); estimate != nil {
		cost = *estimate
	}
	route := c.route
	if route == "" {
		route = "scan_paid"
	}
	core.Logger(c.app).Info("model_usage", "request_id", core.RequestID(ctx), "kind", kind, "model", core.ModelKairoHigh, "route", route,
		"input_tokens", u.InputTokens, "output_tokens", u.OutputTokens, "cache_read_tokens", u.CacheReadTokens, "cache_write_tokens", u.CacheWriteTokens,
		"usage_reported", u.Valid, "estimated_usd", cost, "complete", err == nil)
}

// CompleteJSONBounded sends a native structured-output schema with input, output and wall-clock bounds.
func (c *Anthropic) CompleteJSONBounded(ctx context.Context, system string, messages []any, inputLimit, outputLimit int, schema map[string]any) (result map[string]any, usage AnthropicUsage, err error) {
	defer func() { c.logUsage(ctx, "json", usage, err) }()
	encoded, err := json.Marshal([]any{system, messages})
	if err != nil || inputLimit < 1 || len(encoded)+1024 > inputLimit {
		return nil, usage, localError("JSON prompt exceeds bound")
	}
	body, err := c.body(system, messages, outputLimit)
	if err != nil {
		return nil, usage, err
	}
	body["output_config"] = map[string]any{"format": map[string]any{"type": "json_schema", "schema": schema}}
	ctx, resp, err := c.exchange(ctx, body)
	if err != nil {
		return nil, usage, err
	}
	defer resp.Body.Close()
	var data map[string]any
	if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data); err != nil {
		return nil, usage, err
	}
	if err = usage.update(core.Object(data["usage"])); err != nil {
		return nil, usage, err
	}
	if data["stop_reason"] == "refusal" || data["stop_reason"] == "max_tokens" {
		return nil, usage, &CommentError{NoRetry: true, cause: &structuredStopError{reason: core.String(data["stop_reason"])}}
	}
	if data["stop_reason"] != "end_turn" {
		return nil, usage, errStructuredResponse
	}
	err = json.Unmarshal([]byte(flatten(data["content"])), &result)
	if err != nil {
		err = errStructuredResponse
	}
	if err == nil && result == nil {
		err = errStructuredResponse
	}
	if err == nil {
		err = ctx.Err()
	}
	return result, usage, err
}

// CommentError keeps retry policy separate from private provider response text.
type CommentError struct {
	NoRetry    bool
	RetryAfter time.Duration
	cause      error
}

func (e *CommentError) Error() string { return "scan comment unavailable" }
func (e *CommentError) Unwrap() error { return e.cause }

func commentRetryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		return time.Duration(min(max(seconds, 0), 5)) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return min(max(date.Sub(now), 0), 5*time.Second)
	}
	return 2 * time.Second
}

// structuredStopError carries only a protocol reason, never response text.
type structuredStopError struct{ reason string }

func (e *structuredStopError) Error() string                { return "structured output stopped" }
func (e *structuredStopError) StructuredStopReason() string { return e.reason }
