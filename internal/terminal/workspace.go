package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"kairotrade/internal/ai"
	"kairotrade/internal/core"
)

func printModels(out io.Writer, lang core.Language) {
	fmt.Fprintln(out, lang.Text("chatgpt     浏览器订阅\nclaude      通过本机客户端连接订阅", "chatgpt     Subscription with browser sign-in\nclaude      Subscription through the local client"))
	for _, preset := range presets {
		fmt.Fprintf(out, lang.Text("%-11s 标准 API · %s 或 KAIRO_API_KEY\n", "%-11s Personal API · %s or KAIRO_API_KEY\n"), preset.id, preset.keyEnv)
	}
	fmt.Fprintln(out, lang.Text("byok        自定义兼容 API · KAIRO_API_KEY + --base-url + --model", "byok        Custom API · KAIRO_API_KEY + --base-url + --model"))
}

func (w *workspace) newSession() error {
	id, err := opaqueID()
	w.session = Session{ID: id, Messages: []Message{}}
	return err
}

func (w *workspace) resume(id string) error {
	sessions, err := w.store.Sessions()
	if err != nil {
		return err
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Updated.After(sessions[j].Updated) })
	for _, session := range sessions {
		if id == "last" || session.ID == id {
			w.session = session
			return nil
		}
	}
	return errors.New(w.lang.Text("没有找到可恢复的本机会话", "No saved session to resume."))
}

func (w *workspace) listSessions() error {
	sessions, err := w.store.Sessions()
	if err != nil {
		return err
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Updated.After(sessions[j].Updated) })
	if w.json {
		return json.NewEncoder(w.out).Encode(sessions)
	}
	for _, session := range sessions {
		question := ""
		if len(session.Messages) > 0 {
			question = strings.Split(session.Messages[0].Content, "\n")[0]
		}
		if len([]rune(question)) > 45 {
			question = string([]rune(question)[:45]) + "…"
		}
		fmt.Fprintf(w.out, "%s  %s  %s\n", session.ID, session.Updated.Local().Format("01-02 15:04"), safeText(question))
	}
	if len(sessions) == 0 {
		fmt.Fprintln(w.out, w.lang.Text("尚无本机会话。", "No saved sessions."))
	}
	return nil
}

func (w *workspace) ask(parent context.Context, prompt, symbol string, research bool) error {
	if strings.TrimSpace(prompt) == "" || len(prompt) > 16384 {
		return errors.New(w.lang.Text("问题不能为空，且不超过 16384 字节", "Enter a question of up to 16 KiB."))
	}
	ctx, stop := signal.NotifyContext(parent, os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 130*time.Second)
	defer cancel()
	if len(w.session.Messages) >= 64 {
		return errors.New(w.lang.Text("会话已达 32 轮，请用 /new 开启新会话", "This session has reached 32 turns. Use /new to start again."))
	}
	pending := append(append([]Message{}, w.session.Messages...), Message{"user", prompt})
	data, err := json.Marshal(pending)
	if err != nil || len(data) > 512000 {
		return errors.New(w.lang.Text("会话上下文过长，请用 /new 开启新会话", "The conversation is too long. Use /new to start again."))
	}
	path := "/api/chat"
	body := map[string]any{"provider": w.config.Provider, "mode": "chat", "messages": pending, "lang": string(w.lang)}
	if research {
		path = "/api/research/run"
		body = map[string]any{"provider": w.config.Provider, "question": prompt, "lang": string(w.lang)}
		if symbol != "" {
			body["symbol"] = symbol
		}
		if _, err := ai.ValidateResearch(body); err != nil {
			return err
		}
	}
	if w.config.Provider == "byok" {
		settings, err := w.apiSettings()
		if err != nil {
			return err
		}
		body["llm"] = settings
	}
	started := time.Now()
	if w.interactive {
		fmt.Fprintln(w.out, "\n  "+w.paint("1;"+accent, "● Kairo")+w.paint(muted, "  ·  "+connectionName(w.config, w.lang)))
		fmt.Fprintln(w.out)
	}
	stopSpinner := w.thinking(ctx)
	defer stopSpinner()
	var renderer *markdownStream
	if w.color && w.interactive && !w.json {
		renderer = &markdownStream{w: w}
	}
	var warnings []string
	answer, err := w.runtime.Stream(ctx, path, body, func(event Event) {
		stopSpinner()
		if event.Warning != "" {
			warnings = append(warnings, event.Warning)
		}
		if !w.json && event.Text != "" {
			if renderer != nil {
				renderer.write(event.Text)
			} else {
				fmt.Fprint(w.out, safeText(event.Text))
			}
		}
		if w.interactive && event.Message != "" {
			fmt.Fprintln(w.errOut, w.paint(muted, "  · "+event.Message))
		}
		if !w.json && event.Warning != "" {
			fmt.Fprintln(w.errOut, w.paint("33", "  ! "+event.Warning))
		}
	})
	if renderer != nil {
		renderer.close()
	}
	if !w.json {
		fmt.Fprintln(w.out)
	}
	if err != nil {
		if ctx.Err() != nil {
			return errors.New(w.lang.Text("本轮已停止，未保存不完整回答", "Request stopped. The incomplete answer was discarded."))
		}
		return err
	}
	w.session.Messages = append(pending, Message{"assistant", answer})
	if err := w.store.SaveSession(w.session); err != nil {
		return fmt.Errorf(w.lang.Text("回答完成，但本机会话保存失败：%w", "Could not save the completed answer: %w"), err)
	}
	if w.json {
		return json.NewEncoder(w.out).Encode(map[string]any{"sessionId": w.session.ID, "provider": w.config.Provider, "answer": answer, "warnings": warnings, "complete": true})
	}
	if w.interactive {
		fmt.Fprintln(w.out, "\n  "+w.paint(muted, fmt.Sprintf(w.lang.Text("完成 · %.1fs · 已保存至本机会话", "Done · %.1fs · Saved locally"), time.Since(started).Seconds())))
	}
	return nil
}

func (w *workspace) command(ctx context.Context, line string) error {
	parts := strings.Fields(line)
	argument := strings.TrimSpace(strings.TrimPrefix(line, parts[0]))
	switch parts[0] {
	case "/help":
		w.help()
	case "/login", "/logout":
		if argument == "" {
			argument = w.config.Provider
		}
		if parts[0] == "/login" {
			return w.login(ctx, argument)
		}
		return w.logout(ctx, argument)
	case "/status":
		return w.status(ctx)
	case "/model":
		if argument == "" {
			w.modelMenu()
			return nil
		}
		next := w.config
		if err := selectProvider(&next, parts[1]); err != nil {
			return err
		}
		if len(parts) > 2 {
			next.Model = strings.Join(parts[2:], " ")
		}
		if err := validConfig(next); err != nil {
			return err
		}
		if err := w.store.SaveConfig(next); err != nil {
			return err
		}
		w.config = next
		if err := w.newSession(); err != nil {
			return err
		}
		fmt.Fprintln(w.out, w.lang.Text("已切换模型并开启新会话，避免自动向另一服务商发送旧对话。", "Connection switched. New session started."))
	case "/research":
		if len(parts) < 3 {
			return errors.New(w.lang.Text("用法：/research AAPL 研究问题", "Usage: /research AAPL research question"))
		}
		return w.ask(ctx, strings.Join(parts[2:], " "), parts[1], true)
	case "/new":
		if err := w.newSession(); err != nil {
			return err
		}
		fmt.Fprintln(w.out, w.lang.Text("已开启新会话。", "New session started."))
	case "/sessions":
		return w.listSessions()
	case "/resume":
		if argument == "" {
			argument = "last"
		}
		return w.resume(argument)
	default:
		return errors.New(w.lang.Text("未知命令，输入 /help 查看可用命令", "Unknown command. Use /help to see available commands."))
	}
	return nil
}
