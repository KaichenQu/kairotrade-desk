package scan

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"kairotrade/internal/core"
)

func FormatTelegram(run Run, lang core.Language, appOrigin ...string) string {
	phase := lang.Text("盘中", "Intraday")
	if run.Phase == "final" {
		phase = lang.Text("定稿", "Final")
	}
	var table strings.Builder
	fmt.Fprintln(&table, lang.Text("代码       入场      止损    目标1    R%", "Ticker     Entry     Stop  Target1    R%"))
	for _, r := range run.Rows {
		c := r.Candidate
		fmt.Fprintf(&table, "%-7s %8.*f %8.*f %8.*f %5.2f\n", c.Ticker, c.Decimals, c.Entry, c.Decimals, c.Stop, c.Decimals, c.Target1, c.RPct)
	}
	if len(run.Rows) == 0 {
		fmt.Fprintln(&table, lang.Text("无候选", "No candidates"))
	}
	text := html.EscapeString(run.TradeDate+" "+phase) + "\n<pre>" + html.EscapeString(table.String()) + "</pre>"
	if len(appOrigin) > 0 {
		origin := strings.TrimRight(appOrigin[0], "/")
		if url, err := url.Parse(origin); err == nil && url.Scheme == "https" && url.Hostname() != "" && url.User == nil && url.Path == "" && url.RawQuery == "" && !url.ForceQuery && url.Fragment == "" {
			text += "\n<a href=\"" + html.EscapeString(origin+"/strategies") + "\">" + lang.Text("策略", "Strategies") + "</a>"
		}
	}
	return text
}
func (s *Service) sendTelegram(ctx context.Context, run Run) error {
	token, chat := s.app.Get("TELEGRAM_BOT_TOKEN", ""), s.app.Get("TELEGRAM_CHAT_ID", "")
	if token == "" || chat == "" {
		s.telegramOnce.Do(func() { core.Logger(s.app).Info("scan_telegram_unconfigured") })
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	lang := core.LanguageForTag(s.app.Get("TELEGRAM_LANG", ""))
	text := FormatTelegram(run, lang, s.app.Get("PUBLIC_APP_URL", ""))
	var reply struct {
		OK bool `json:"ok"`
	}
	_, err := core.FetchJSON(ctx, &client, "POST", s.telegramURL+"/bot"+url.PathEscape(token)+"/sendMessage", nil, map[string]any{"chat_id": chat, "text": text, "parse_mode": "HTML", "disable_web_page_preview": true}, &reply)
	if err != nil || !reply.OK {
		return ErrUnavailable
	}
	return nil
}
