package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"kairotrade/internal/core"
	"kairotrade/internal/priceaction"
)

var chatAnalysisFormat = core.Copy(
	"分析回答先给一到两句结论，再按“关键价位”“确认条件”“详细依据”组织。价位仅用已提供数据，没有可验证价格则省略价位小节。确认条件包含失效条件，较长依据和事实/推断区分放入详细依据，避免重复免责声明。",
	"Open with one or two sentences stating your read. Use the headings Key Levels, Confirmation, and Rationale. Use supplied prices only and omit Key Levels when no price can be verified. Include invalidation under Confirmation. Distinguish observations from inferences in Rationale.",
)

func answerLanguage(lang core.Language) string {
	return lang.Text("始终用简体中文回答，包括章节标题。保留交易缩写和明确规定的字段名。", "Answer entirely in English, including all prose, values, section headings, and examples. Preserve trading abbreviations and exact schema field names.")
}

// chatSystemPrompt keeps site analysis rules and identity before request-specific tails.
// Personal connections retain their existing prompt order.
func (s *Service) chatSystemPrompt(body M, isChat bool, history string, pa M, modelName string, lang core.Language) string {
	base := s.system
	if isChat {
		base = s.chatSystem
	}
	formatInPrefix := modelName != "" && !isChat
	if formatInPrefix {
		base = siteModelIdentity(base+"\n\n"+chatAnalysisFormat.Text(lang), modelName)
	}
	tails := []string{}
	if !isChat && boolean(body["reviewMode"]) {
		tails = append(tails, s.review)
	}
	if history != "" {
		tails = append(tails, history)
	}
	if pa != nil {
		tails = append(tails, priceaction.Prompt(pa, lang))
	}
	if (!isChat || pa != nil) && !formatInPrefix {
		tails = append(tails, chatAnalysisFormat.Text(lang))
	}
	tails = append(tails, answerLanguage(lang))
	tail := strings.Join(tails, "\n\n")
	if tail != "" {
		base += "\n\n" + tail
	}
	if modelName != "" && isChat {
		base = siteModelIdentity(base, modelName)
	}
	return base
}

// dailyReadKey names the disk cache entry for a cacheable analysis request, or "" when the request must not be
// cached. Changing the encoded tuple or the "v3-" prefix orphans every cached daily read and charges users again.
func dailyReadKey(body M, chart string, pa M, isChat, image bool, user, model string, messages []any, lang core.Language) string {
	clientKey, _ := body["cacheKey"].(string)
	if chart != "" || pa != nil || boolean(body["useJournal"]) || body["llm"] != nil || isChat || image || len(clientKey) == 0 || len(clientKey) > 256 {
		return ""
	}
	parts := []any{user, clientKey, model, boolean(body["reviewMode"]), messages}
	// The old prompt always asked for Chinese. Keep its cache entries for Chinese reads.
	if lang != core.Chinese {
		parts = append(parts, lang)
	}
	sum := sha256.Sum256([]byte(encode(parts)))
	return "v3-" + hex.EncodeToString(sum[:])
}
