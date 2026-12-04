package llm

import (
	"context"
	"errors"

	"kairotrade/internal/core"
)

// AnthropicCommenter adapts native structured output to the scan service; scan owns validation and retries.
type AnthropicCommenter struct{ client *Anthropic }

func NewAnthropicCommenter(app *core.App) *AnthropicCommenter {
	return &AnthropicCommenter{client: NewAnthropic(app)}
}

var scanCommentSchema = map[string]any{
	"type": "object", "additionalProperties": false,
	"required": []string{"ticker", "catalyst", "risk_flags", "setup_quality", "comment_zh", "comment_en", "catalyst_en"},
	"properties": map[string]any{
		"ticker":        map[string]any{"type": "string"},
		"catalyst":      map[string]any{"type": "string"},
		"risk_flags":    map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"volatility", "earnings", "gap_risk", "thin_liquidity", "high_short_interest", "sector_weakness", "extended_from_base", "insider_selling", "institutional_selling", "profit_taking", "wide_stop", "event_risk", "dilution", "debt", "regulatory", "uncertain_catalyst"}}},
		"setup_quality": map[string]any{"type": "string", "enum": []string{"A", "B", "C"}},
		"comment_zh":    map[string]any{"type": "string"},
		"comment_en":    map[string]any{"type": "string"},
		"catalyst_en":   map[string]any{"type": "string"},
	},
}

// Configured fails closed for unpriced overrides so the scan budget always uses the called model's tariff.
func (c *AnthropicCommenter) Configured() bool {
	return c.client.Configured() && c.client.Model() == anthropicDefaultModel
}

func (c *AnthropicCommenter) CompleteJSONBounded(ctx context.Context, system string, messages []any, limit int) (map[string]any, Usage, error) {
	if !c.Configured() {
		return nil, Usage{}, &RequestError{"MODEL_UNCONFIGURED", core.Copy("研究服务暂时不可用，请稍后重试。", "Research is temporarily unavailable. Please try again later.")}
	}
	result, native, err := c.client.CompleteJSONBounded(ctx, system, messages, 32<<10, limit, scanCommentSchema)
	usage := Usage{Valid: native.Valid, PromptTokens: native.InputTokens + native.CacheReadTokens + native.CacheWriteTokens,
		CompletionTokens: native.OutputTokens, CostUSD: AnthropicCost(c.client.Model(), native)}
	if err != nil {
		var retry *CommentError
		if !errors.As(err, &retry) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("scan comment unavailable")
		}
		return nil, usage, err
	}
	return result, usage, nil
}
