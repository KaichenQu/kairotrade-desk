package localmodel

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type commandFactory func(context.Context, ...string) *exec.Cmd

// RestoreClaudeBinding is only for a private CLI profile. The web adapter never
// restores bindings from caller input; each stream still rechecks the CLI identity.
func (s *Service) RestoreClaudeBinding(owner, identity string) error {
	decoded, err := hex.DecodeString(identity)
	if err != nil || len(decoded) != sha256.Size || !strings.HasPrefix(owner, "cli-") ||
		s.App.Get("NODE_ENV", "") != "development" || s.App.Get("KAIRO_LOCAL_SUBSCRIPTIONS", "") != "true" {
		return core.Copy("本机订阅绑定无效。", "The local subscription connection is invalid.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claudeOwner != "" {
		return core.Copy("本机订阅已绑定。", "The local subscription is already connected.")
	}
	s.claudeOwner, s.claudeIdentity = owner, identity
	return nil
}

func (s *Service) ClaudeBinding(owner string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claudeOwner == owner && strings.HasPrefix(owner, "cli-") {
		return s.claudeIdentity
	}
	return ""
}

func claudeEnvironment() []string {
	env := []string{}
	for _, key := range []string{"HOME", "PATH", "TMPDIR", "LANG", "LC_ALL", "SystemRoot"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return append(env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CODE_SKIP_PROMPT_HISTORY=1", "CLAUDE_CODE_MAX_OUTPUT_TOKENS=8192")
}

func (s *Service) claudeProcess(ctx context.Context, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if s.claudeCommand != nil {
		cmd = s.claudeCommand(ctx, args...)
	} else {
		cmd = exec.CommandContext(ctx, "claude", args...)
	}
	cmd.Env = claudeEnvironment()
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// Keep authentication in the official client while disabling local customizations,
// tools, MCP, hooks and transcript persistence for each inference process.
func claudeIsolation() []string {
	return []string{"--safe-mode", "--restricted", "--setting-sources", "", "--settings", `{"disableAllHooks":true}`, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--tools", "", "--disallowedTools", "mcp__*", "--no-chrome", "--disable-slash-commands"}
}

func (s *Service) claudeAuthenticated(parent context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	cmd := s.claudeProcess(ctx, append(claudeIsolation(), "auth", "status")...)
	dir, err := os.MkdirTemp("", "kairo-claude-auth-")
	if err != nil {
		return "", core.Copy("无法准备本机认证检查。", "Could not start the local sign-in check.")
	}
	defer os.RemoveAll(dir)
	cmd.Dir = dir
	var output strings.Builder
	cmd.Stdout = &boundedOutput{target: &output, remaining: 32768}
	if cmd.Run() != nil {
		return "", core.Copy("先在本机客户端登录订阅账号，并更新到最新版本。", "Update the local client and sign in with your subscription account.")
	}
	var status struct {
		LoggedIn    bool   `json:"loggedIn"`
		AuthMethod  string `json:"authMethod"`
		APIProvider string `json:"apiProvider"`
		Email       string `json:"email"`
		OrgID       string `json:"orgId"`
	}
	if json.Unmarshal([]byte(output.String()), &status) != nil || !status.LoggedIn || status.AuthMethod != "claude.ai" || status.APIProvider != "firstParty" {
		return "", core.Copy("请用订阅账号登录本机客户端。", "Sign in to the local client with your subscription account.")
	}
	if strings.TrimSpace(status.Email) == "" {
		return "", core.Copy("无法确认本机订阅身份，请更新本机客户端并重新登录。", "Could not verify the local subscription. Update the client and sign in again.")
	}
	identity := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(status.Email)) + "\x00" + status.OrgID))
	return hex.EncodeToString(identity[:]), nil
}

type boundedOutput struct {
	target    io.Writer
	remaining int
}

func (w *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, errors.New("client output exceeded limit")
	}
	w.remaining -= len(p)
	return w.target.Write(p)
}

func (s *Service) ClaudeStatus(r *http.Request) map[string]any {
	if !s.Allowed(r, false) || s.owner(r) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := exec.LookPath("claude")
	installed := err == nil || s.claudeCommand != nil
	return map[string]any{"id": "local-client", "name": "local-client", "available": true, "installed": installed, "connected": s.claudeOwner == s.owner(r)}
}

func (s *Service) claudeStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	status := s.ClaudeStatus(r)
	if status == nil {
		core.JSON(w, 403, map[string]any{"available": false, "connected": false, "reason": core.RequestLanguage(r).Text("本机订阅暂不可用。", "The local subscription is temporarily unavailable."), "code": "LOCAL_PROVIDER_DISABLED"})
		return
	}
	core.JSON(w, 200, status)
}

func (s *Service) connectClaude(w http.ResponseWriter, r *http.Request) {
	if !s.Allowed(r, true) || s.owner(r) == "" {
		core.JSON(w, 403, map[string]any{"error": core.RequestLanguage(r).Text("请先登录本机工作台。", "Sign in to your local workspace first."), "code": "LOCAL_PROVIDER_DISABLED"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claudeOwner != "" && s.claudeOwner != s.owner(r) {
		core.JSON(w, 409, map[string]any{"error": core.RequestLanguage(r).Text("此订阅已连接其他账号。", "This subscription is linked to another account."), "code": "LOCAL_OWNER_CONFLICT"})
		return
	}
	identity, err := s.claudeAuthenticated(r.Context())
	if err != nil {
		core.JSON(w, 503, map[string]any{"error": core.RequestLanguage(r).Text("本机订阅暂不可用，请稍后重试。", "The local subscription is temporarily unavailable. Please try again later."), "code": "LOCAL_PROVIDER_UNAVAILABLE"})
		return
	}
	if r.Context().Err() != nil {
		return
	}
	s.claudeOwner = s.owner(r)
	s.claudeIdentity = identity
	core.JSON(w, 200, map[string]any{"connected": true})
}

func (s *Service) disconnectClaude(w http.ResponseWriter, r *http.Request) {
	if !s.Allowed(r, true) || s.owner(r) == "" {
		core.JSON(w, 403, map[string]any{"error": core.RequestLanguage(r).Text("请先登录本机工作台。", "Sign in to your local workspace first."), "code": "LOCAL_PROVIDER_DISABLED"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claudeOwner == s.owner(r) {
		if s.claudeCancel != nil {
			s.claudeCancel()
		}
		s.claudeOwner = ""
		s.claudeIdentity = ""
	}
	core.JSON(w, 200, map[string]any{"connected": false})
}

func (s *Service) StreamClaude(parent context.Context, owner, instructions string, messages []any, onText func(string) error) error {
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	s.mu.Lock()
	if s.claudeOwner != owner || owner == "" || s.claudeCancel != nil {
		s.mu.Unlock()
		return core.Copy("订阅未连接或已有请求正在运行。", "Connect your subscription or wait for the current request to finish.")
	}
	s.claudeCancel = cancel
	expectedIdentity := s.claudeIdentity
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.claudeCancel = nil; s.mu.Unlock() }()
	identity, err := s.claudeAuthenticated(ctx)
	if err != nil {
		return err
	}
	if expectedIdentity == "" || identity != expectedIdentity {
		return core.Copy("本机客户端登录账号已改变，请用原绑定账号断开后重新连接。", "The local client account changed. Disconnect with the linked account and reconnect.")
	}
	var input strings.Builder
	for _, raw := range messages {
		message := core.Object(raw)
		content, ok := message["content"].(string)
		role := core.String(message["role"])
		if !ok || (role != "user" && role != "assistant") || input.Len()+len(content) > 512000 {
			return core.Copy("订阅连接仅支持有界文字消息。", "Use a shorter text message with this subscription.")
		}
		input.WriteString(role + ":\n" + content + "\n\n")
	}
	dir, err := os.MkdirTemp("", "kairo-claude-")
	if err != nil {
		return core.Copy("无法创建临时会话。", "Could not create the local session.")
	}
	defer os.RemoveAll(dir)
	if len(instructions) > 1<<20 {
		return core.Copy("订阅上下文超过支持范围。", "Start a new conversation to shorten the subscription request.")
	}
	systemPath := filepath.Join(dir, "system.txt")
	if err := os.WriteFile(systemPath, []byte(instructions), 0600); err != nil {
		return core.Copy("无法准备临时会话。", "Could not prepare the local session.")
	}
	args := append(claudeIsolation(), "--print", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--no-session-persistence", "--max-turns", "1", "--model", "sonnet", "--system-prompt-file", systemPath)
	cmd := s.claudeProcess(ctx, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return core.Copy("无法启动本机订阅。", "Could not start the local subscription.")
	}
	if err = cmd.Start(); err != nil {
		return core.Copy("无法启动本机客户端，请检查安装和版本。", "Could not start the local client. Check the installation and version.")
	}
	succeeded, length := false, 0
	scanner := bufio.NewScanner(io.LimitReader(stdout, 8<<20))
	scanner.Buffer(make([]byte, 4096), 2<<20)
	var streamErr error
	for scanner.Scan() {
		if ctx.Err() != nil {
			streamErr = ctx.Err()
			break
		}
		var event map[string]any
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			streamErr = core.Copy("订阅返回格式无效。", "The subscription returned an invalid response.")
			break
		}
		if event["type"] == "stream_event" {
			delta := core.Object(core.Object(event["event"])["delta"])
			if delta["type"] == "text_delta" {
				text := core.String(delta["text"])
				length += len(text)
				if streamErr = onText(text); streamErr != nil {
					break
				}
			}
		}
		if event["type"] == "result" {
			succeeded = event["subtype"] == "success" && event["is_error"] == false
			if succeeded && length == 0 {
				text := core.String(event["result"])
				length += len(text)
				streamErr = onText(text)
			}
			break
		}
	}
	if !succeeded || streamErr != nil || scanner.Err() != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if waitErr != nil || streamErr != nil || scanner.Err() != nil || !succeeded || length == 0 || ctx.Err() != nil {
		return core.Copy("本机订阅请求未完成，请检查登录和套餐额度。", "The request did not complete. Check your sign-in and plan limits.")
	}
	return nil
}
