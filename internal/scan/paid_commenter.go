package scan

import (
	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

func PaidCommenter(app *core.App) Commenter {
	client := llm.NewAnthropicCommenter(app)
	if !client.Configured() {
		if app.Get("ANTHROPIC_API_KEY", "") != "" {
			core.Logger(app).Warn("paid_commenter_unpriced_model", "variable", "ANTHROPIC_MODEL")
		}
		return nil
	}
	return client
}
