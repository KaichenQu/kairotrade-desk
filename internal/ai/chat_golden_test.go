package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
)

// TestChatPromptGolden pins the bytes the chat handler sends to the model for each prompt branch. The system
// prompt embeds the knowledge base, so the golden stores a digest and the length instead of the text.
func TestChatPromptGolden(t *testing.T) {
	pa := M{"symbol": "NVDA", "interval": "1d", "bars": candleRows(24)}
	cases := map[string]M{
		"analysis":         {"messages": []any{M{"role": "user", "content": "分析 NVDA"}}},
		"review":           {"messages": []any{M{"role": "user", "content": "复盘"}}, "reviewMode": true},
		"chat":             {"messages": []any{M{"role": "user", "content": "你好"}}, "mode": "chat"},
		"chat-review":      {"messages": []any{M{"role": "user", "content": "你好"}}, "mode": "chat", "reviewMode": true},
		"price-action":     {"messages": []any{M{"role": "user", "content": "看图"}}, "priceAction": pa, "symbol": "NVDA"},
		"chat-price":       {"messages": []any{M{"role": "user", "content": "看图"}}, "priceAction": pa, "mode": "chat"},
		"journal":          {"messages": []any{M{"role": "user", "content": "结合日志"}}, "useJournal": true, "symbol": "NVDA"},
		"chart-context":    {"messages": []any{M{"role": "user", "content": "这张图"}}, "chartContext": chartFixture()},
		"cached-daily-key": {"messages": []any{M{"role": "user", "content": "今日要点"}}, "cacheKey": "daily:2026-10-24:NVDA"},
	}
	got := map[string]any{}
	for name, body := range cases {
		var sent M
		s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
			_ = json.NewDecoder(r.Body).Decode(&sent)
			return textStream("回答"), nil
		})
		s.app.HistoryBlock = func(_ context.Context, user, symbol string) (string, error) {
			return "交易日志（" + user + "，" + symbol + "）：两笔做多。", nil
		}
		w := invoke(mux, "POST", "/api/chat", body, "alice")
		if w.Code != 200 || sent == nil {
			t.Fatal(name, w.Code, w.Body.String())
		}
		messages := sent["messages"].([]any)
		system := messages[0].(M)
		if system["role"] != "system" {
			t.Fatal(name, system["role"])
		}
		content, _ := system["content"].(string)
		digest := sha256.Sum256([]byte(content))
		got[name] = M{"systemSha256": hex.EncodeToString(digest[:]), "systemLength": len(content), "rest": messages[1:], "frames": normalizedFrames(t, w.Body.String())}
	}
	assertGolden(t, filepath.Join("testdata", "chat_prompt.json"), got)
}
