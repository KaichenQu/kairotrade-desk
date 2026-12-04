package ai

import (
	"regexp"

	"kairotrade/internal/core"
)

var privateModelIdentity = regexp.MustCompile(`(?i)deepseek|grok|claude|anthropic|openai|chatgpt|gpt-|codex|gemini`)

// modelConnection is the shared boundary for browser model/provider hints.
func modelConnection(body M) (string, error) {
	// The top-level model hint is ignored; routing uses provider and BYOK's nested llm.model.
	delete(body, "model")
	raw, present := body["provider"]
	if !present {
		return "", nil
	}
	provider, ok := raw.(string)
	if !ok {
		return "", core.Copy("请选择有效的模型连接。", "Choose a supported model connection.")
	}
	switch provider {
	case "", "server", "byok":
		return provider, nil
	case "kairo-high":
		return "grok", nil
	case "local-browser":
		return "codex", nil
	case "local-client":
		return "claude", nil
	// shortcut: accepts pre-rename ids, remove one release after the web stops sending them
	case "grok", "codex", "claude":
		return provider, nil
	default:
		return "", core.Copy("请选择有效的模型连接。", "Choose a supported model connection.")
	}
}

func publicConnection(provider string) string {
	switch provider {
	case "grok":
		return "kairo-high"
	case "codex":
		return "local-browser"
	case "claude":
		return "local-client"
	default:
		return provider
	}
}
