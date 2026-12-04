package llm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// PromptHash identifies the exact validated model input without exposing settings or prompt text.
func (p *PreparedMessages) PromptHash(system string) string {
	data, _ := json.Marshal([]any{p.model, system, p.messages})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
