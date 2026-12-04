package accounts

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"kairotrade/internal/core"
)

const (
	mcpHandshakeTimeout = 20 * time.Second
	mcpPendingLifetime  = 15 * time.Minute
)

// mcpEntry is one owner's connection to one remote MCP provider. Its tokens
// and OAuth registration live only here, in server memory, and
// removeMCPLocked wipes them.
type mcpEntry struct {
	mu                                  sync.Mutex
	key, owner, broker                  string
	state, sessionID                    string
	status                              authState
	verifier, authorizationURL          string
	checked, protocol, transportSession string
	resource                            string
	expires, tokenSaved                 time.Time
	tokens, metadata, registration      map[string]any
	discoveredTools                     []string
	tools                               []string
	active                              bool
	cancel                              context.CancelFunc
}

func (s *Service) removeMCPLocked(key string) {
	entry := s.mcp[key]
	if entry == nil {
		return
	}
	entry.mu.Lock()
	entry.active = false
	if entry.cancel != nil {
		entry.cancel()
	}
	entry.tokens = nil
	entry.registration = nil
	entry.metadata = nil
	entry.verifier = ""
	entry.authorizationURL = ""
	entry.mu.Unlock()
	delete(s.mcp, key)
	for state, e := range s.pending {
		if e == entry {
			delete(s.pending, state)
		}
	}
}

// mcpPublicLocked is the status JSON for one owner and broker; it never
// carries tokens. Its "status" value is always an authState.
func (s *Service) mcpPublicLocked(lang core.Language, owner, broker string) map[string]any {
	p, ok := mcpProviders[broker]
	out := map[string]any{"broker": broker, "mode": "read-only", "tools": []string{}, "toolCount": 0, "configured": ok && p.endpoint != ""}
	if p.publicData {
		out["mode"] = "public-data"
		if len(p.reads) == 0 {
			out["configured"] = false
			out["status"] = stateUnconfigured
			out["detail"] = lang.Text("官方 MCP 网关需要登录。", "Sign in to use the official MCP connection.")
			return out
		}
	}
	if !ok || p.endpoint == "" {
		out["status"] = stateUnsupported
		return out
	}
	out["status"] = stateDisconnected
	out["endpoint"] = p.endpoint
	out["checkedAt"] = nil
	e := s.mcp[owner+":"+broker]
	if e == nil {
		return out
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	status := e.status
	if exp := core.Number(e.tokens["expires_in"]); exp > 0 && !e.tokenSaved.IsZero() && !e.tokenSaved.Add(time.Duration(exp*float64(time.Second))).After(s.now()) {
		status = stateAfter(status, eventNeedsAuthorization)
	}
	out["status"] = status
	if status == stateConnected {
		out["tools"] = append([]string{}, e.tools...)
		out["toolCount"] = len(e.tools)
	}
	if status == stateToolsUnverified {
		out["discoveredTools"] = append([]string{}, e.discoveredTools...)
	}
	if e.checked != "" {
		out["checkedAt"] = e.checked
	}
	if status == stateAuthorizationRequired && !e.expires.IsZero() {
		out["expiresAt"] = iso(e.expires)
	}
	return out
}

func mcpStatusOf(out map[string]any) authState {
	status, _ := out["status"].(authState)
	return status
}

func (s *Service) mcpStatus(w http.ResponseWriter, r *http.Request) {
	owner, _ := s.owner(w, r, false)
	if owner == "" && !(s.settings().local && remoteLocal(r)) {
		coded(w, 401, core.RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "AUTH_REQUIRED")
		return
	}
	s.mu.Lock()
	out := authorizationOnly(s.mcpPublicLocked(core.RequestLanguage(r), owner, r.PathValue("broker")))
	s.mu.Unlock()
	core.JSON(w, 200, out)
}

func (s *Service) mcpDisconnect(w http.ResponseWriter, r *http.Request) {
	if !s.mutation(w, r) {
		return
	}
	owner, _ := s.owner(w, r, false)
	if owner == "" {
		coded(w, 401, core.RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "AUTH_REQUIRED")
		return
	}
	s.mu.Lock()
	s.removeMCPLocked(owner + ":" + r.PathValue("broker"))
	out := authorizationOnly(s.mcpPublicLocked(core.RequestLanguage(r), owner, r.PathValue("broker")))
	s.mu.Unlock()
	core.JSON(w, 200, out)
}

func (s *Service) mcpStart(w http.ResponseWriter, r *http.Request) {
	if !s.mutation(w, r) {
		return
	}
	broker := r.PathValue("broker")
	p, ok := mcpProviders[broker]
	if !ok || p.endpoint == "" {
		s.mu.Lock()
		out := s.mcpPublicLocked(core.RequestLanguage(r), "", broker)
		s.mu.Unlock()
		out["error"] = core.RequestLanguage(r).Text("此券商尚无可用的官方远程 MCP 接入。", "This broker has no official remote MCP connection.")
		out["code"] = "UNSUPPORTED_PROVIDER"
		core.JSON(w, 400, out)
		return
	}
	if p.publicData && len(p.reads) == 0 {
		coded(w, 503, core.RequestLanguage(r).Text("官方 MCP 网关需要登录。", "Sign in to use the official MCP connection."), "MCP_PUBLIC_AUTH_REQUIRED")
		return
	}
	owner, id := s.owner(w, r, true)
	if owner == "" {
		coded(w, 401, core.RequestLanguage(r).Text("请先登录工作台后再连接。", "Sign in to your workspace before connecting."), "AUTH_REQUIRED")
		return
	}
	key := owner + ":" + broker
	s.mu.Lock()
	current := s.mcpPublicLocked(core.RequestLanguage(r), owner, broker)
	status, fresh := advance(mcpStatusOf(current), eventBegin)
	if !fresh {
		s.mu.Unlock()
		core.JSON(w, 200, current)
		return
	}
	s.removeMCPLocked(key)
	e := &mcpEntry{key: key, owner: owner, broker: broker, state: randomHex(32), sessionID: id, status: status, tools: []string{}, active: true, expires: s.now().Add(mcpPendingLifetime)}
	s.mcp[key] = e
	s.pending[e.state] = e
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), mcpHandshakeTimeout)
	e.mu.Lock()
	e.cancel = cancel
	e.mu.Unlock()
	err := s.verifyMCP(ctx, e)
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mcp[key] != e {
		coded(w, 409, core.RequestLanguage(r).Text("连接请求已取消，请重新发起。", "The connection was canceled. Please start again."), "CONNECTION_CANCELLED")
		return
	}
	if err == nil {
		delete(s.pending, e.state)
		core.JSON(w, 200, s.mcpPublicLocked(core.RequestLanguage(r), owner, broker))
		return
	}
	if errors.Is(err, errMCPUnauthorized) {
		e.mu.Lock()
		auth := e.authorizationURL
		e.status = stateAfter(e.status, eventNeedsAuthorization)
		e.mu.Unlock()
		if auth != "" {
			out := s.mcpPublicLocked(core.RequestLanguage(r), owner, broker)
			out["authorizationUrl"] = auth
			core.JSON(w, 200, out)
			return
		}
	}
	s.removeMCPLocked(key)
	core.JSON(w, 502, map[string]any{"error": core.RequestLanguage(r).Text("官方 MCP 暂时无法建立连接，请稍后重试。", "The official MCP connection is unavailable. Please try again later."), "code": "MCP_CONNECTION_FAILED", "broker": broker})
}
