package localmodel

import (
	"context"
	"errors"
	"kairotrade/internal/core"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"
)

const (
	authorizeURL = "https://auth.openai.com/api/accounts/authorize"
	tokenURL     = "https://auth.openai.com/api/accounts/oauth/token"
	discoveryURL = "https://auth.openai.com/.well-known/openid-configuration"
	jwksURL      = "https://auth.openai.com/.well-known/jwks.json"
	responseURL  = "https://api.openai.com/v1/responses"
	modelsURL    = "https://api.openai.com/v1/models"
	resource     = "https://api.openai.com/v1"
	issuer       = "https://auth.openai.com"
	scope        = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
)

type Credential struct {
	Owner        string    `json:"owner"`
	Subject      string    `json:"subject"`
	ClientID     string    `json:"client_id"`
	IDToken      string    `json:"id_token"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	Scope        string    `json:"scope"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type pending struct {
	Language    core.Language
	Owner       string
	Epoch       uint64
	State       string
	Nonce       string
	Verifier    string
	RedirectURI string
	ClientID    string
	Subject     string
	ExpiresAt   time.Time
}

type activeRun struct{ cancel context.CancelFunc }

type Service struct {
	App            *core.App
	Client         *http.Client
	mu             sync.Mutex
	refreshMu      sync.Mutex
	pending        map[string]pending
	signIns        map[string]signInResult
	epoch          map[string]uint64
	active         map[string]map[*activeRun]struct{}
	claudeOwner    string
	claudeIdentity string
	claudeCancel   context.CancelFunc
	claudeCommand  commandFactory
	// Test URLs are never derived from requests or persisted credentials.
	authorizeURL, tokenURL, discoveryURL, jwksURL, modelsURL, responseURL string
}

func New(app *core.App) *Service {
	client := app.Client
	if client == nil {
		client = http.DefaultClient
	}
	return &Service{App: app, Client: client, pending: map[string]pending{}, signIns: map[string]signInResult{}, epoch: map[string]uint64{}, active: map[string]map[*activeRun]struct{}{}, authorizeURL: authorizeURL, tokenURL: tokenURL, discoveryURL: discoveryURL, jwksURL: jwksURL, modelsURL: modelsURL, responseURL: responseURL}
}

func (s *Service) Register(mux *http.ServeMux) {
	if s.App.Get("KAIRO_LOCAL_SUBSCRIPTIONS", "") != "true" {
		return
	}
	mux.HandleFunc("GET /api/local-model/status", s.status)
	mux.HandleFunc("POST /api/local-model/connect", s.connect)
	mux.HandleFunc("POST /api/local-model/cancel", s.cancelSignIn)
	mux.HandleFunc("POST /api/local-model/disconnect", s.disconnect)
	mux.HandleFunc("GET /api/local-model/callback", s.callback)
	mux.HandleFunc("GET /api/local-model/local-client/status", s.claudeStatus)
	mux.HandleFunc("POST /api/local-model/local-client/connect", s.connectClaude)
	mux.HandleFunc("POST /api/local-model/local-client/disconnect", s.disconnectClaude)
	// shortcut: accepts pre-rename ids, remove one release after the web stops sending them
	mux.HandleFunc("GET /api/local-model/claude/status", s.claudeStatus)
	mux.HandleFunc("POST /api/local-model/claude/connect", s.connectClaude)
	mux.HandleFunc("POST /api/local-model/claude/disconnect", s.disconnectClaude)
}

func localHost(raw string) (string, bool) {
	host, port, err := net.SplitHostPort(raw)
	return port, err == nil && host == "127.0.0.1" && port != ""
}

func (s *Service) Allowed(r *http.Request, mutation bool) bool {
	if s.App.Get("KAIRO_LOCAL_SUBSCRIPTIONS", "") != "true" || s.App.Get("NODE_ENV", "") != "development" || s.App.Get("HOST", "127.0.0.1") != "127.0.0.1" {
		return false
	}
	port, ok := localHost(r.Host)
	if !ok || port != s.App.Get("PORT", "3000") {
		return false
	}
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || remote != "127.0.0.1" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		if r.Method == http.MethodGet && r.URL.Path == "/api/local-model/callback" {
			return true
		}
		return !mutation && r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	for _, allowed := range []string{s.App.Get("PUBLIC_APP_URL", "http://127.0.0.1:5174"), s.App.Get("PUBLIC_API_URL", "http://127.0.0.1:3000")} {
		u, err := url.Parse(allowed)
		if err == nil && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") && origin == u.Scheme+"://"+u.Host {
			return true
		}
	}
	return false
}

func (s *Service) owner(r *http.Request) string { return core.UserFrom(r.Context()).ID }

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	if !s.Allowed(r, false) {
		core.JSON(w, 403, map[string]any{"available": false, "connected": false, "reason": core.RequestLanguage(r).Text("本机订阅暂不可用。", "The local subscription is temporarily unavailable."), "code": "LOCAL_PROVIDER_DISABLED"})
		return
	}
	owner := s.owner(r)
	if owner == "" {
		core.JSON(w, 401, map[string]any{"available": false, "connected": false, "reason": core.RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "code": "AUTH_REQUIRED"})
		return
	}
	result := s.Status(r)
	delete(result, "id")
	delete(result, "name")
	s.mu.Lock()
	if attempt, ok := s.signIns[owner]; ok && time.Now().Before(attempt.ExpiresAt) {
		result["signInStatus"], result["signInError"] = attempt.Status, attempt.Error.Text(core.RequestLanguage(r))
		result["signInRetryable"] = attempt.Retryable
		if attempt.Status == "failed" {
			result["signInCode"] = "SIGN_IN_FAILED"
		}
	}
	s.mu.Unlock()
	core.JSON(w, 200, result)
}

func (s *Service) Status(r *http.Request) map[string]any {
	if !s.Allowed(r, false) || s.owner(r) == "" {
		return nil
	}
	cred, err := s.read(s.owner(r))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return map[string]any{"id": "local-browser", "name": "local-browser", "available": true, "connected": false, "reason": core.RequestLanguage(r).Text("本机连接暂不可用，请稍后重试。", "The local connection is temporarily unavailable. Please try again later."), "code": "LOCAL_STORAGE_UNAVAILABLE"}
	}
	connected := cred != nil && hasScope(cred.Scope, "chatgpt.tokens.use.direct") && cred.RefreshToken != ""
	reason := core.RequestLanguage(r).Text("先登录本机订阅账号再连接。", "Sign in to your subscription account before connecting.")
	if connected {
		reason = ""
	}
	result := map[string]any{"id": "local-browser", "name": "local-browser", "available": true, "connected": connected, "reason": reason}
	if !connected {
		result["code"] = "LOCAL_SIGN_IN_REQUIRED"
	}
	return result
}
