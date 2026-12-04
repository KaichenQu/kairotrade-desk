package llm

// USD per million tokens, 2026-11-11:
// https://platform.claude.com/docs/en/about-claude/pricing
// Five-minute cache writes; prompts over 100k tokens use Haiku's long-context rate.
const (
	AnthropicInputUSDPerMillion  = 0.10
	AnthropicOutputUSDPerMillion = 0.50
	anthropicCacheRead           = 0.01
	anthropicCacheWrite          = 0.125
)

// AnthropicCost returns nil for an unpriced model override, rather than inventing a tariff.
func AnthropicCost(model string, u AnthropicUsage) *float64 {
	if model != anthropicDefaultModel {
		return nil
	}
	multiplier := 1.0
	if u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens > 100_000 {
		multiplier = 5
	}
	cost := multiplier * (float64(u.InputTokens)*AnthropicInputUSDPerMillion + float64(u.OutputTokens)*AnthropicOutputUSDPerMillion +
		float64(u.CacheReadTokens)*anthropicCacheRead + float64(u.CacheWriteTokens)*anthropicCacheWrite) / 1_000_000
	return &cost
}
