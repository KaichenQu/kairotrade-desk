package accounts

import (
	"kairotrade/internal/core"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const ownerCookie = "kairo-connection-session"
const mcpCallback = "/api/connections/mcp/callback"
const snapCallback = "/api/connections/snaptrade/callback"
const bindingCookie = "kairo-aggregator-oauth"

type ownerSession struct {
	owner   string
	expires time.Time
}
type connectionSettings struct {
	app, api                 *url.URL
	production, valid, local bool
}

func loopback(host string) bool {
	host = strings.Trim(host, "[]")
	return host == "localhost" || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}
func configuredURL(raw string, production bool) *url.URL {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && !production && loopback(u.Hostname())) {
		return nil
	}
	return u
}
func origin(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
func (s *Service) settings() connectionSettings {
	prod := s.app.Get("NODE_ENV", "") == "production"
	a, b := s.app.Get("PUBLIC_APP_URL", ""), s.app.Get("PUBLIC_API_URL", "")
	if !prod {
		if a == "" {
			a = "http://127.0.0.1:5174"
		}
		if b == "" {
			b = "http://127.0.0.1:3000"
		}
	}
	app, api := configuredURL(a, prod), configuredURL(b, prod)
	valid := app != nil && api != nil && (app.Path == "" || app.Path == "/") && (api.Path == "" || api.Path == "/")
	local := valid && !prod && s.app.Get("NODE_ENV", "") == "development" && s.app.Get("ALLOW_LOCAL_PREVIEW", "") == "true" && loopback(app.Hostname()) && loopback(api.Hostname())
	return connectionSettings{app, api, prod, valid, local}
}
func (s *Service) mutation(w http.ResponseWriter, r *http.Request) bool {
	st := s.settings()
	w.Header().Set("Cache-Control", "no-store")
	if !st.valid {
		core.Logger(s.app).Warn("broker_connection_unavailable", "cause", "public_origins_invalid")
		coded(w, 503, core.RequestLanguage(r).Text("券商连接暂不可用。", "Broker connections are temporarily unavailable."), "PUBLIC_ORIGINS_REQUIRED")
		return false
	}
	o := r.Header.Get("Origin")
	if o != origin(st.app) && o != origin(st.api) {
		coded(w, 403, core.RequestLanguage(r).Text("连接请求必须来自当前工作台。", "Start the connection from your current workspace."), "UNTRUSTED_ORIGIN")
		return false
	}
	return true
}
func cookie(r *http.Request, name string) string {
	c, e := r.Cookie(name)
	if e != nil {
		return ""
	}
	return c.Value
}
func remoteLocal(r *http.Request) bool {
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		host = r.RemoteAddr
	}
	return loopback(host)
}
func (s *Service) owner(w http.ResponseWriter, r *http.Request, create bool) (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	st := s.settings()
	if !st.valid {
		return "", ""
	}
	uid := core.UserFrom(r.Context()).ID
	authenticated := ""
	if uid != "" {
		authenticated = "user:" + uid
	}
	if authenticated == "" && !(st.local && core.LocalPreviewRequest(s.app, r)) {
		return "", ""
	}
	id := cookie(r, ownerCookie)
	session, found := s.sessions[id]
	expected := authenticated
	if expected == "" {
		expected = "local:" + id
	}
	if found && session.owner != expected {
		found = false
	}
	if create && !found {
		if len(s.sessions) >= 10000 {
			return "", ""
		}
		id = randomHex(32)
		who := authenticated
		if who == "" {
			who = "local:" + id
		}
		session = ownerSession{who, s.now().Add(24 * time.Hour)}
		s.sessions[id] = session
		found = true
		http.SetCookie(w, &http.Cookie{Name: ownerCookie, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 86400, Secure: st.api.Scheme == "https"})
	}
	if authenticated != "" {
		return authenticated, id
	}
	if found {
		return session.owner, id
	}
	return "", ""
}
func (s *Service) pruneLocked() {
	now := s.now()
	for id, sess := range s.sessions {
		if !sess.expires.After(now) {
			delete(s.sessions, id)
			for k, e := range s.mcp {
				if e.owner == "local:"+id {
					s.removeMCPLocked(k)
				}
			}
		}
	}
	for id, a := range s.attempts {
		if !a.expires.After(now) {
			delete(s.attempts, id)
			s.settleAbandoned(a)
		}
	}
	for k, st := range s.aggregates {
		if !st.expires.After(now) {
			delete(s.aggregates, k)
		}
	}
	if !s.orphanCleaning {
		var due []plaidOrphan
		for _, o := range s.plaidOrphans {
			if !o.next.After(now) {
				due = append(due, o)
			}
		}
		if len(due) > 0 { // network I/O runs outside s.mu
			s.orphanCleaning = true
			go s.retryOrphans(due)
		}
	}
	for state, e := range s.pending {
		if !e.expires.After(now) {
			delete(s.pending, state)
			s.removeMCPLocked(e.key)
		}
	}
}
func (s *Service) registerConnections(m *http.ServeMux) {
	m.HandleFunc("GET /api/connections/providers", s.providers)
	m.HandleFunc("GET /api/connections/{provider}/status", s.aggregateStatus)
	m.HandleFunc("POST /api/connections/{provider}/start", s.aggregateStart)
	m.HandleFunc("POST /api/connections/{provider}/disconnect", s.aggregateDisconnect)
	m.HandleFunc("POST /api/connections/plaid/complete", s.plaidComplete)
	m.HandleFunc("POST /api/connections/plaid/resume", s.plaidResume)
	m.HandleFunc("POST /api/connections/plaid/cancel", s.plaidCancel)
	m.HandleFunc("GET "+snapCallback, s.snapCallback)
	m.HandleFunc("GET "+mcpCallback, s.mcpCallback)
	m.HandleFunc("POST /api/connections/mcp/{broker}/start", s.mcpStart)
	m.HandleFunc("GET /api/connections/mcp/{broker}/status", s.mcpStatus)
	m.HandleFunc("POST /api/connections/mcp/{broker}/disconnect", s.mcpDisconnect)
}
