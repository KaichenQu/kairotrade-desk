package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"kairotrade/internal/core"
)

func selectProvider(config *Config, value string) error {
	switch value {
	case "chatgpt", "codex":
		config.Provider, config.BaseURL, config.Model = "codex", "", ""
		return nil
	case "claude":
		config.Provider, config.BaseURL, config.Model = "claude", "", ""
		return nil
	case "byok":
		config.Provider = "byok"
		return nil
	}
	for _, preset := range presets {
		if preset.id == value {
			config.Provider, config.BaseURL, config.Model = "byok", preset.base, preset.model
			return nil
		}
	}
	return core.Copy("未知模型连接，运行 kairo models 查看列表", "Unknown model connection. Run kairo models to see the list.")
}

func validConfig(config Config) error {
	if config.Provider != "codex" && config.Provider != "claude" && config.Provider != "byok" {
		return core.Copy("模型连接配置无效", "Invalid model connection settings.")
	}
	if config.Provider != "byok" && (config.Model != "" || config.BaseURL != "") {
		return core.Copy("--model 和 --base-url 用于自带 API；订阅连接使用当前授权支持的模型", "Use --model and --base-url with a personal API connection.")
	}
	if config.BaseURL != "" {
		u, err := url.Parse(config.BaseURL)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(config.BaseURL, "#") ||
			(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))) {
			return core.Copy("API 地址须为 HTTPS；仅本机地址支持 HTTP，不能带账号密码、查询参数或 # 片段", "Use an HTTPS API address without credentials, a query, or a fragment. Local addresses may use HTTP.")
		}
	}
	if len(config.BaseURL) > 2048 || len(config.Model) > 128 {
		return core.Copy("模型配置过长", "Model settings are too long.")
	}
	return nil
}

func (w *workspace) apiSettings() (map[string]any, error) {
	key := os.Getenv("KAIRO_API_KEY")
	if key == "" {
		for _, preset := range presets {
			if w.config.BaseURL == preset.base {
				key = os.Getenv(preset.keyEnv)
			}
		}
	}
	if key == "" || w.config.Model == "" || w.config.BaseURL == "" {
		return nil, core.Copy("请设置本人 API 密钥环境变量，并提供 --model 和 --base-url；不会改用网站额度", "Set your API key in the environment and provide --model and --base-url.")
	}
	return map[string]any{"baseUrl": w.config.BaseURL, "model": w.config.Model, "apiKey": key}, nil
}

func subscriptionPath(provider string) (string, error) {
	switch provider {
	case "chatgpt", "codex":
		return "/api/local-model/", nil
	case "claude":
		return "/api/local-model/claude/", nil
	}
	return "", core.Copy("订阅连接请选择 chatgpt 或 claude；API 使用环境变量配置", "Choose chatgpt or claude for subscription sign-in. Set API keys in the environment.")
}

type retryableSignInError struct{ message string }

func (e *retryableSignInError) Error() string { return e.message }

func (w *workspace) login(parent context.Context, provider string) error {
	err := w.loginOnce(parent, provider)
	var retryable *retryableSignInError
	if errors.As(err, &retryable) && parent.Err() == nil {
		fmt.Fprintln(w.errOut, w.lang.Text("授权码交换失败，已保留应用注册；正在重新授权，请在新打开的页面完成。", "Could not complete authorization. Finish signing in on the new page."))
		return w.loginOnce(parent, provider)
	}
	return err
}

func (w *workspace) loginOnce(parent context.Context, provider string) error {
	path, err := subscriptionPath(provider)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(parent, os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	value, err := w.runtime.JSON(ctx, "POST", path+"connect")
	if err != nil {
		return err
	}
	if raw, ok := value["authorizationUrl"].(string); ok {
		connected := false
		defer func() {
			if !connected {
				cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
				defer done()
				_, _ = w.runtime.JSON(cleanup, "POST", path+"cancel")
			}
		}()
		fmt.Fprintln(w.errOut, w.lang.Text("请在浏览器登录并授权订阅访问：\n", "Sign in and grant subscription access in the browser:\n")+raw)
		if !w.noBrowser {
			if err := openBrowser(ctx, raw); err != nil {
				fmt.Fprintln(w.errOut, w.lang.Text("请手动打开上方链接。", "Open the link above in your browser."))
			}
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for !connected {
			select {
			case <-ctx.Done():
				return core.Copy("授权未完成，已取消本次连接", "Sign-in did not complete. The attempt was canceled.")
			case <-ticker.C:
				status, err := w.runtime.JSON(ctx, "GET", path+"status")
				if err != nil {
					return err
				}
				if message, ok := status["signInError"].(string); ok && message != "" {
					message = w.lang.Text("订阅登录失败：", "Subscription sign-in failed: ") + safeText(message)
					if status["signInRetryable"] == true {
						return &retryableSignInError{message: message}
					}
					return errors.New(message)
				}
				connected = status["connected"] == true && status["signInStatus"] != "pending"
			}
		}
	} else if value["connected"] != true {
		return core.Copy("订阅连接未确认", "Could not confirm the subscription connection.")
	}
	previous := w.config.Provider
	if err := selectProvider(&w.config, provider); err != nil {
		return err
	}
	if provider == "claude" {
		w.config.ClaudeIdentity = w.runtime.local.ClaudeBinding(w.config.Owner)
	}
	if err := w.store.SaveConfig(w.config); err != nil {
		return err
	}
	if previous != w.config.Provider {
		if err := w.newSession(); err != nil {
			return err
		}
	}
	fmt.Fprintln(w.out, w.lang.Text("订阅已连接。可继续聊天；额度以服务商实际返回为准。", "Subscription connected. You can start a conversation."))
	return nil
}

func (w *workspace) logout(ctx context.Context, provider string) error {
	path, err := subscriptionPath(provider)
	if err != nil {
		return err
	}
	value, err := w.runtime.JSON(ctx, "POST", path+"disconnect")
	if err != nil {
		return err
	}
	if provider == "claude" {
		w.config.ClaudeIdentity = ""
		if err := w.store.SaveConfig(w.config); err != nil {
			return err
		}
	}
	fmt.Fprintln(w.out, w.lang.Text("本机连接已断开，不会自动切换其他模型。", "Local subscription disconnected."))
	if provider != "claude" && value["revoked"] != true {
		fmt.Fprintln(w.errOut, w.lang.Text("远端授权尚未确认撤销。", "Could not confirm that remote access was revoked."))
	}
	return nil
}

func (w *workspace) status(ctx context.Context) error {
	chatgpt, err := w.runtime.JSON(ctx, "GET", "/api/local-model/status")
	if err != nil {
		return err
	}
	claude, err := w.runtime.JSON(ctx, "GET", "/api/local-model/claude/status")
	if err != nil {
		return err
	}
	_, apiErr := w.apiSettings()
	value := map[string]any{"provider": w.config.Provider, "chatgptConnected": chatgpt["connected"] == true, "claudeInstalled": claude["installed"] == true, "claudeConnected": claude["connected"] == true, "apiConfigured": apiErr == nil}
	if w.json {
		return json.NewEncoder(w.out).Encode(value)
	}
	state := func(enabled bool) string {
		if enabled {
			return w.lang.Text("已连接", "Connected")
		}
		return w.lang.Text("未连接", "Disconnected")
	}
	claudeState := state(value["claudeConnected"] == true)
	if value["claudeInstalled"] != true {
		claudeState = w.lang.Text("本机客户端不可用", "Local client unavailable")
	}
	apiState := w.lang.Text("未配置", "Not configured")
	if value["apiConfigured"] == true {
		apiState = w.lang.Text("已配置；请求时验证", "Configured")
	}
	if w.color && w.interactive {
		fmt.Fprintln(w.out, "\n  "+w.paint("1", w.lang.Text("连接状态", "Connection status")))
		for _, row := range []struct {
			name, detail string
			connected    bool
		}{
			{w.lang.Text("浏览器订阅", "Browser subscription"), state(value["chatgptConnected"] == true), value["chatgptConnected"] == true},
			{w.lang.Text("本机客户端", "Local client"), claudeState, value["claudeConnected"] == true},
			{w.lang.Text("个人 API", "Personal API"), apiState, value["apiConfigured"] == true},
		} {
			code := "90"
			if row.connected {
				code = "32"
			}
			fmt.Fprintln(w.out, "  "+w.paint(code, "● ")+row.name+strings.Repeat(" ", max(2, 16-cellWidth(row.name)))+w.paint(code, row.detail))
		}
		fmt.Fprintln(w.out, "\n  "+w.paint(muted, w.lang.Text("当前使用 ", "Using ")+connectionName(w.config, w.lang)))
		return nil
	}
	fmt.Fprintf(w.out, w.lang.Text("模型：%s\n浏览器订阅：%s\n本机客户端：%s\n自带 API：%s\n", "Model: %s\nBrowser subscription: %s\nLocal client: %s\nPersonal API: %s\n"), safeText(connectionName(w.config, w.lang)), state(value["chatgptConnected"] == true), claudeState, apiState)
	return nil
}

func connectionName(config Config, lang core.Language) string {
	switch config.Provider {
	case "codex":
		return lang.Text("浏览器订阅", "Browser subscription")
	case "claude":
		return lang.Text("本机客户端订阅", "Local client subscription")
	}
	for _, preset := range presets {
		if preset.base == config.BaseURL {
			return preset.id + " · " + config.Model
		}
	}
	return lang.Text("自带 API · ", "Personal API · ") + config.Model
}
