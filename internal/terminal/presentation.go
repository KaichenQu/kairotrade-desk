package terminal

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
)

const muted = "90"
const accent = "36"

func (w *workspace) paint(code, text string) string {
	text = safeText(text)
	if w.color {
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}
	return text
}

func (w *workspace) columns() int {
	if w.columnsHint > 0 {
		return w.columnsHint
	}
	if f, ok := w.out.(*os.File); ok {
		columns := terminalColumns(f.Fd())
		runtime.KeepAlive(f)
		if columns > 0 {
			return min(columns, 96)
		}
	}
	return 80
}

// Terminal cells differ from bytes and rune counts for Chinese and combining text.
func cellWidth(text string) int {
	width := 0
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
			continue
		}
		if r >= 0x1100 && (r <= 0x115f || r == 0x2329 || r == 0x232a ||
			(r >= 0x2e80 && r <= 0xa4cf) || (r >= 0xac00 && r <= 0xd7a3) ||
			(r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe10 && r <= 0xfe19) ||
			(r >= 0xfe30 && r <= 0xfe6f) || (r >= 0xff00 && r <= 0xff60) ||
			(r >= 0xffe0 && r <= 0xffe6) || (r >= 0x1f300 && r <= 0x1faff) || r >= 0x20000) {
			width += 2
		} else {
			width++
		}
	}
	return width
}

func fitCells(text string, width int) string {
	text = strings.NewReplacer("\n", " ", "\t", " ").Replace(safeText(text))
	if cellWidth(text) <= width {
		return text
	}
	if width < 1 {
		return ""
	}
	var result strings.Builder
	used := 0
	for _, r := range text {
		next := cellWidth(string(r))
		if used+next > width-1 {
			break
		}
		result.WriteRune(r)
		used += next
	}
	return result.String() + "…"
}

func (w *workspace) banner(version, profile string) {
	width := w.columns() - 4
	if width < 48 {
		fmt.Fprintln(w.out, "\n  "+w.paint("1;"+accent, w.lang.Text("Kairo · 研究工作台", "Kairo · Research workspace")))
		fmt.Fprintln(w.out, "  "+w.paint(muted, fitCells(version+" · "+profile, max(1, width))))
		fmt.Fprintln(w.out, "  "+fitCells(connectionName(w.config, w.lang), max(1, width)))
		return
	}
	if !w.color || width < 48 {
		fmt.Fprintln(w.out, "\n  "+fitCells(w.lang.Text("Kairo · 投资研究工作台 · ", "Kairo · Market research · ")+version, max(1, width)))
		fmt.Fprintln(w.out, "  "+fitCells(profile+" · "+connectionName(w.config, w.lang), max(1, width)))
		return
	}
	border := func(left, right string) {
		fmt.Fprintln(w.out, "  "+w.paint(muted, left+strings.Repeat("─", width-2)+right))
	}
	row := func(text, color string) {
		text = fitCells(text, width-6)
		fmt.Fprintln(w.out, "  "+w.paint(muted, "│")+"  "+w.paint(color, text)+strings.Repeat(" ", width-4-cellWidth(text))+w.paint(muted, "│"))
	}
	fmt.Fprintln(w.out)
	border("╭", "╮")
	row("", "")
	row("K A I R O", "1;"+accent)
	row(w.lang.Text("投资研究工作台  ·  ", "Market research  ·  ")+version, muted)
	row("", "")
	row(connectionName(w.config, w.lang), "1")
	row("profile "+profile+w.lang.Text("  ·  对话保存在本机", "  ·  Conversations saved locally"), muted)
	row("", "")
	border("╰", "╯")
}

func (w *workspace) prompt() {
	if w.color {
		label := connectionName(w.config, w.lang) + fmt.Sprintf(w.lang.Text(" · %d 轮", " · %d turns"), len(w.session.Messages)/2)
		fmt.Fprintln(w.out, "\n  "+w.paint(accent, "─ ")+w.paint(muted, fitCells(label, max(8, w.columns()-8))))
		fmt.Fprint(w.out, "  "+w.paint("1;"+accent, "› "))
		return
	}
	fmt.Fprint(w.out, "\n› ")
}

func (w *workspace) help() {
	for _, group := range []struct {
		title string
		rows  [][2]string
	}{
		{w.lang.Text("研究", "Research"), [][2]string{{w.lang.Text("直接输入问题", "Type a question"), w.lang.Text("开始对话", "Start a conversation")}, {w.lang.Text("/research AAPL 问题", "/research AAPL question"), w.lang.Text("研究指定股票", "Research a ticker")}}},
		{w.lang.Text("模型与账户", "Models and accounts"), [][2]string{{"/model", w.lang.Text("查看可用模型连接", "List model connections")}, {w.lang.Text("/model qwen 模型名", "/model qwen model-name"), w.lang.Text("切换个人 API", "Switch to a personal API")}, {"/login chatgpt", w.lang.Text("授权本人订阅", "Connect a subscription")}, {"/logout chatgpt", w.lang.Text("断开本机连接", "Disconnect the subscription")}, {"/status", w.lang.Text("检查连接状态", "Check connection status")}}},
		{w.lang.Text("会话", "Sessions"), [][2]string{{"/new", w.lang.Text("开始新会话", "Start a new session")}, {"/sessions", w.lang.Text("查看历史", "List saved sessions")}, {"/resume", w.lang.Text("恢复最近会话", "Resume the latest session")}, {"/quit", w.lang.Text("退出", "Quit")}}},
	} {
		fmt.Fprintln(w.out, "\n  "+w.paint("1", group.title))
		for _, row := range group.rows {
			if w.columns() < 58 {
				fmt.Fprintln(w.out, "  "+w.paint(accent, row[0]))
				fmt.Fprintln(w.out, "    "+w.paint(muted, row[1]))
				continue
			}
			fmt.Fprintln(w.out, "  "+w.paint(accent, row[0])+strings.Repeat(" ", max(2, 26-cellWidth(row[0])))+w.paint(muted, row[1]))
		}
	}
	fmt.Fprintln(w.out, "\n  "+w.paint(muted, w.lang.Text("Ctrl+C 停止本轮 · Ctrl+D 退出", "Ctrl+C stops the request · Ctrl+D quits")))
}

func (w *workspace) modelMenu() {
	if !w.color {
		printModels(w.out, w.lang)
		return
	}
	fmt.Fprintln(w.out, "\n  "+w.paint("1", w.lang.Text("个人模型", "Personal connections")))
	row := func(id, name, detail string, active bool) {
		mark := " "
		if active {
			mark = "›"
		}
		if w.columns() < 64 {
			fmt.Fprintln(w.out, "  "+w.paint(accent, mark+" "+id)+"  "+w.paint("1", name))
			fmt.Fprintln(w.out, "      "+w.paint(muted, detail))
			return
		}
		fmt.Fprintln(w.out, "  "+w.paint(accent, fmt.Sprintf("%s %-12s", mark, id))+w.paint("1", name)+w.paint(muted, "  "+detail))
	}
	row("chatgpt", w.lang.Text("浏览器订阅", "Browser subscription"), w.lang.Text("本人订阅 · 浏览器授权", "Sign in through your browser"), w.config.Provider == "codex")
	row("claude", w.lang.Text("本机客户端", "Local client"), w.lang.Text("本人订阅 · 本机 CLI", "Sign in through the local client"), w.config.Provider == "claude")
	fmt.Fprintln(w.out)
	for _, preset := range presets {
		row(preset.id, preset.id, w.lang.Text("个人 API", "Personal API"), w.config.Provider == "byok" && w.config.BaseURL == preset.base)
	}
	row("byok", w.lang.Text("自定义兼容 API", "Custom API"), "--base-url + --model", false)
	fmt.Fprintln(w.out, "\n  "+w.paint(muted, w.lang.Text("/model 连接名 [API 模型名] · /login chatgpt 连接订阅", "/model connection [api-model] · /login chatgpt to connect a subscription")))
}

func (w *workspace) thinking(ctx context.Context) func() {
	if w.json {
		return func() {}
	}
	label := w.lang.Text("正在处理", "Working")
	if w.interactive {
		label = w.lang.Text("正在思考", "Thinking")
	}
	if !w.color || !w.interactive || !w.motion || !isTerminal(w.errOut) {
		text := label + w.lang.Text("…  Ctrl+C 停止本轮", "…  Ctrl+C stops the request")
		if w.color && w.interactive && isTerminal(w.errOut) {
			text = w.paint(muted, text)
		}
		fmt.Fprintln(w.errOut, "  "+text)
		return func() {}
	}
	done, finished := make(chan struct{}), make(chan struct{})
	var once sync.Once
	go func() {
		defer close(finished)
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		start := time.Now()
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		for index := 0; ; index++ {
			select {
			case <-done:
				fmt.Fprint(w.errOut, "\r\x1b[2K")
				return
			case <-ctx.Done():
				fmt.Fprint(w.errOut, "\r\x1b[2K")
				return
			case <-ticker.C:
				text := fmt.Sprintf("%s  %ds", label, int(time.Since(start).Seconds()))
				fmt.Fprint(w.errOut, "\r\x1b[2K  "+w.paint(accent, frames[index%len(frames)])+" "+w.paint(muted, fitCells(text, max(8, w.columns()-8))))
			}
		}
	}()
	return func() { once.Do(func() { close(done); <-finished }) }
}
