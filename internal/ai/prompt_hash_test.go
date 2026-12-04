package ai

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestChatAndChartLogOnlyPromptHash(t *testing.T) {
	for _, mode := range []string{"chat", "analysis"} {
		t.Run(mode, func(t *testing.T) {
			var output bytes.Buffer
			var want string
			s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
				var body M
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				messages := core.Array(body["messages"])
				system := core.String(core.Object(messages[0])["content"])
				encoded, _ := json.Marshal([]any{body["model"], system, messages[1:]})
				sum := sha256.Sum256(encoded)
				want = hex.EncodeToString(sum[:])
				return textStream("response"), nil
			})
			s.app.Logger = slog.New(slog.NewJSONHandler(&output, nil))
			body := M{"mode": mode, "messages": []any{M{"role": "user", "content": "private-prompt-never-log"}}}
			w := invoke(mux, "POST", "/api/chat", body, "private-user-never-log")
			if w.Code != 200 || want == "" {
				t.Fatal(w.Code, w.Body.String())
			}
			var event M
			hashes := 0
			for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
				var logged M
				if err := json.Unmarshal([]byte(line), &logged); err != nil {
					t.Fatal(err, output.String())
				}
				if logged["msg"] == "model_prompt_hash" {
					event = logged
					hashes++
				}
			}
			if hashes != 1 {
				t.Fatal("expected one prompt hash", output.String())
			}
			if event["msg"] != "model_prompt_hash" || event["hash"] != want || event["kind"] != mode || len(event) != 5 {
				t.Fatal(event, want)
			}
			for _, secret := range []string{"private-prompt-never-log", "private-user-never-log", s.app.Env["DEEPSEEK_API_KEY"]} {
				if strings.Contains(output.String(), secret) {
					t.Fatal("private input in log")
				}
			}
		})
	}
}
