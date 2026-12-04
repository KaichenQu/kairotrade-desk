package localmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type signInResult struct {
	Status    string
	Error     core.Bilingual
	ExpiresAt time.Time
	Retryable bool
}

type providerError struct {
	Status int
	Code   string
}

func (e *providerError) Error() string {
	return fmt.Sprintf("provider returned HTTP %d (%s)", e.Status, e.Code)
}

// Only recognized protocol codes leave the provider response. Descriptions and
// request URLs can contain credentials and must never reach the page or terminal.
func safeOAuthCode(code string) string {
	switch code {
	case "access_denied", "invalid_grant", "invalid_client", "invalid_scope", "server_error", "temporarily_unavailable", "unauthorized_client", "unsupported_grant_type":
		return code
	}
	return "provider_error"
}

func oauthFailure(code string) core.Bilingual {
	message := core.Copy("授权服务拒绝了本次连接，请重新发起登录。", "Authorization was denied. Please sign in again.")
	switch safeOAuthCode(code) {
	case "access_denied":
		message = core.Copy("授权未通过，请在登录页面允许所需权限。", "Grant the requested permissions on the sign-in page.")
	case "invalid_grant":
		message = core.Copy("授权码无效，可能已过期或与本次登录不匹配，请重新授权。", "The authorization code is invalid or expired. Please sign in again.")
	case "invalid_client", "unauthorized_client":
		message = core.Copy("本机订阅登录暂不可用。", "Local subscription sign-in is temporarily unavailable.")
	case "invalid_scope":
		message = core.Copy("本机订阅登录暂不可用。", "Local subscription sign-in is temporarily unavailable.")
	case "server_error", "temporarily_unavailable":
		message = core.Copy("授权服务暂时不可用，请稍后重试。", "Authorization is temporarily unavailable. Please try again later.")
	}
	return message
}

func signInRequestFailure(stage string, err error) (kind string, message core.Bilingual) {
	kind, message = "failed", core.Copy("无法完成授权，请重新登录。", "Could not authorize the connection. Please sign in again.")
	var provider *providerError
	var network net.Error
	var address *net.OpError
	var dns *net.DNSError
	switch {
	case errors.As(err, &provider):
		kind = safeOAuthCode(provider.Code)
		failure := oauthFailure(provider.Code)
		message = core.Copy(
			fmt.Sprintf("%s（HTTP %d）", failure.Text(core.Chinese), provider.Status),
			fmt.Sprintf("%s (HTTP %d)", failure.Text(core.English), provider.Status),
		)
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout()):
		kind, message = "timeout", core.Copy("连接授权服务超时，请检查网络后重新登录。", "Sign-in timed out. Check your connection and try again.")
	case errors.As(err, &address) || errors.As(err, &dns):
		kind, message = "network", core.Copy("无法连接授权服务，请检查网络或代理配置。", "Could not reach the sign-in service. Check your network or proxy settings.")
	case stage == "identity_verification":
		message = core.Copy("身份验证未通过，请检查系统时间并重新登录。", "Could not verify your identity. Check your system clock and sign in again.")
	}
	return stage + ":" + kind, message
}

func (s *Service) failSignIn(w http.ResponseWriter, p pending, kind string, message core.Bilingual) {
	s.recordSignInFailure(w, p, kind, message, false)
}

// The page shows only the sentence; kind stays in the server log for diagnosis.
func (s *Service) recordSignInFailure(w http.ResponseWriter, p pending, kind string, message core.Bilingual, retryable bool) {
	slog.Warn("local_signin_failed", "kind", kind)
	s.mu.Lock()
	if s.epoch[p.Owner] == p.Epoch {
		s.signIns[p.Owner] = signInResult{Status: "failed", Error: message, ExpiresAt: p.ExpiresAt, Retryable: retryable}
	}
	s.mu.Unlock()
	callbackPage(w, p.Language, false, message.Text(p.Language))
}

func validClientID(value string) bool {
	if !strings.HasPrefix(value, "oaiapp_") || len(value) <= len("oaiapp_") || len(value) > 256 {
		return false
	}
	for _, c := range value[len("oaiapp_"):] {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type registration struct {
	Owner    string `json:"owner"`
	ClientID string `json:"client_id"`
}

func (s *Service) registrationPath(owner string) string {
	return s.credentialPath(owner) + ".registration"
}

func (s *Service) readRegistration(owner string) (string, error) {
	path := s.registrationPath(owner)
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4096 {
		return "", errors.New("insecure local registration")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var value registration
	if json.Unmarshal(b, &value) != nil || value.Owner != owner || !validClientID(value.ClientID) {
		return "", errors.New("invalid local registration")
	}
	return value.ClientID, nil
}

func (s *Service) writeRegistration(owner, clientID string) error {
	return s.writePrivate(s.registrationPath(owner), registration{Owner: owner, ClientID: clientID})
}

// Cancelling a new attempt must not revoke a previously working connection.
func (s *Service) cancelSignIn(w http.ResponseWriter, r *http.Request) {
	if !s.Allowed(r, true) {
		http.Error(w, core.RequestLanguage(r).Text("本机登录未启用。", "Local sign-in is disabled."), http.StatusForbidden)
		return
	}
	owner := s.owner(r)
	if owner == "" {
		http.Error(w, core.RequestLanguage(r).Text("请先登录 KairoTrade。", "Sign in to KairoTrade first."), http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	s.epoch[owner]++
	for state, p := range s.pending {
		if p.Owner == owner {
			delete(s.pending, state)
		}
	}
	delete(s.signIns, owner)
	s.mu.Unlock()
	core.JSON(w, 200, map[string]any{"ok": true})
}

func callbackPage(w http.ResponseWriter, lang core.Language, success bool, failure string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	title := lang.Text("本机订阅连接", "Local subscription")
	message := lang.Text("已连接，可以关闭此页面并返回终端。", "Local subscription connected. Close this page and return to the terminal.")
	if !success {
		message = failure + " " + lang.Text("返回终端后可重新连接。", "Return to the terminal to try again.")
	}
	_, _ = fmt.Fprintf(w, "<!doctype html><html lang=%q><meta charset=utf-8><meta name=viewport content='width=device-width,initial-scale=1'><title>%s</title><main><h1>%s</h1><p>%s</p></main></html>",
		lang.Text("zh-CN", "en"), html.EscapeString(title), html.EscapeString(title), html.EscapeString(message))
}
