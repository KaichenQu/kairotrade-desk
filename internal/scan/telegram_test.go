package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestTelegramFormatterAndDelivery(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	text := FormatTelegram(run, core.Chinese, "https://app.example.com")
	if !strings.Contains(text, "定稿") || !strings.Contains(text, "40.37") || !strings.Contains(text, "38.49") || !strings.Contains(text, "44.13") || !strings.Contains(text, "4.66") || !strings.Contains(text, "https://app.example.com/strategies") || privateModelName.MatchString(text) {
		t.Fatal(text)
	}
	run.Phase = "intraday"
	run.Rows = nil
	if text = FormatTelegram(run, core.Chinese); !strings.Contains(text, "盘中") || !strings.Contains(text, "无候选") {
		t.Fatal(text)
	}
	run = sampleRun(t)
	run.Rows[0].Ticker = "<X&>"
	if strings.Contains(FormatTelegram(run, core.English), "<X&>") {
		t.Fatal("HTML injection")
	}
	if err := s.sendTelegram(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	called := 0
	ok := true
	status := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if r.Method != "POST" || r.URL.Path != "/botfixture-token/sendMessage" {
			t.Error(r.Method, r.URL)
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["chat_id"] != "fixture-chat" || body["parse_mode"] != "HTML" || !strings.Contains(body["text"].(string), "https://app.example.com/strategies") {
			t.Error(body)
		}
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"ok":%t}`, ok)
	}))
	defer server.Close()
	s.telegramURL = server.URL
	f.app.Env["TELEGRAM_BOT_TOKEN"] = "fixture-token"
	f.app.Env["TELEGRAM_CHAT_ID"] = "fixture-chat"
	f.app.Env["PUBLIC_APP_URL"] = "https://app.example.com"
	if err := s.sendTelegram(context.Background(), run); err != nil || called != 1 {
		t.Fatal(err, called)
	}
	ok = false
	if err := s.sendTelegram(context.Background(), run); err == nil {
		t.Fatal("bot rejection")
	}
	status = 429
	if err := s.sendTelegram(context.Background(), run); err == nil {
		t.Fatal("http rejection")
	}
	run.Rows[0].Ticker = "XAIR"
	run.Rows[0].Name = "Sonnet BioTherapeutics"
	ok = true
	status = 200
	before := called
	if err := s.sendTelegram(context.Background(), run); err != nil || called != before+1 {
		t.Fatal("market-data name blocked", err, called)
	}
}
