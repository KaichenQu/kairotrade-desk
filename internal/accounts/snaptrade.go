package accounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const (
	snapMetadataURL       = "https://api.snaptrade.com/.well-known/oauth-authorization-server"
	snapAuthorizationsURL = "https://api.snaptrade.com/authorizations"
)

func (s *Service) snapReady() bool {
	cb := s.snapRedirect()
	return cb != nil && s.app.Get("SNAPTRADE_OAUTH_CLIENT_ID", "") != "" && s.app.Get("SNAPTRADE_OAUTH_CLIENT_SECRET", "") != ""
}

// snapRedirect must be this API's own callback path; any other configured
// redirect disables SnapTrade.
func (s *Service) snapRedirect() *url.URL {
	st := s.settings()
	if !st.valid {
		return nil
	}
	u := configuredURL(s.app.Get("SNAPTRADE_OAUTH_REDIRECT_URI", origin(st.api)+snapCallback), st.production)
	if u == nil || origin(u) != origin(st.api) || u.Path != snapCallback {
		return nil
	}
	return u
}

// metadata fetches and caches SnapTrade's authorization server metadata,
// accepting it only when every endpoint sits on SnapTrade's own origins.
func (s *Service) metadata(ctx context.Context) (map[string]any, error) {
	s.mu.Lock()
	meta := s.discovery
	s.mu.Unlock()
	if meta != nil {
		return meta, nil
	}
	var out map[string]any
	_, e := s.providerRequest(ctx, "GET", snapMetadataURL, map[string]string{"Accept": "application/json"}, nil, &out)
	if e != nil {
		return nil, e
	}
	for key, expected := range map[string]string{"authorization_endpoint": "https://dashboard.snaptrade.com", "token_endpoint": "https://api.snaptrade.com", "revocation_endpoint": "https://api.snaptrade.com"} {
		u := configuredURL(core.String(out[key]), true)
		if u == nil || origin(u) != expected {
			return nil, errors.New("invalid metadata")
		}
	}
	if out["issuer"] != "https://api.snaptrade.com" || !has(out["scopes_supported"], "read") || !has(out["code_challenge_methods_supported"], "S256") {
		return nil, errors.New("unsupported metadata")
	}
	s.mu.Lock()
	s.discovery = out
	s.mu.Unlock()
	return out, nil
}

func (s *Service) snapToken(ctx context.Context, endpoint string, body url.Values, empty bool) (map[string]any, error) {
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json", "Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(s.app.Get("SNAPTRADE_OAUTH_CLIENT_ID", "")+":"+s.app.Get("SNAPTRADE_OAUTH_CLIENT_SECRET", "")))}
	var out map[string]any
	var target any = &out
	if empty {
		target = nil
	}
	_, e := s.providerRequest(ctx, "POST", endpoint, h, strings.NewReader(body.Encode()), target)
	return out, e
}

func (s *Service) snapRevokeRefresh(ctx context.Context, meta map[string]any, refresh string) error {
	_, e := s.snapToken(ctx, core.String(meta["revocation_endpoint"]), url.Values{"token": {refresh}, "token_type_hint": {"refresh_token"}}, true)
	return e
}

// parseTokens accepts only a bearer grant whose scope is exactly "read".
func (s *Service) parseTokens(v map[string]any) (*aggregateTokens, error) {
	scope := "read"
	if x, ok := v["scope"]; ok {
		scope = core.String(x)
	}
	scopes := strings.Fields(scope)
	expires := core.Number(v["expires_in"])
	switch v["expires_in"].(type) {
	case json.Number, float64, int, int64:
	default:
		return nil, errors.New("invalid token expiry")
	}
	if core.String(v["access_token"]) == "" || core.String(v["refresh_token"]) == "" || strings.ToLower(core.String(v["token_type"])) != "bearer" || len(scopes) != 1 || scopes[0] != "read" || expires <= 0 {
		return nil, errors.New("invalid read grant")
	}
	return &aggregateTokens{core.String(v["access_token"]), core.String(v["refresh_token"]), s.now().Add(time.Duration(expires * float64(time.Second)))}, nil
}

// verifySnap maps SnapTrade's brokerage authorizations onto broker rows: an
// enabled link is connected, a disabled one needs reconnecting, none yet means
// the user still has to link the broker inside SnapTrade.
func (s *Service) verifySnap(ctx context.Context, t *aggregateTokens) (map[string]brokerState, error) {
	var rows []any
	_, e := s.providerRequest(ctx, "GET", snapAuthorizationsURL, map[string]string{"Accept": "application/json", "Authorization": "Bearer " + t.access}, nil, &rows)
	if e != nil || rows == nil {
		return nil, errors.New("invalid connections")
	}
	out := map[string]brokerState{}
	for _, b := range brokers {
		matched, active := 0, 0
		for _, x := range rows {
			v := core.Object(x)
			if core.String(v["id"]) != "" && normalized(core.String(core.Object(v["brokerage"])["slug"])) == normalized(b.Slug) {
				matched++
				if disabled, ok := v["disabled"].(bool); ok && !disabled {
					active++
				}
			}
		}
		status := stateAwaitingConnection
		if active > 0 {
			status = stateConnected
		} else if matched > 0 {
			status = stateReconnectRequired
		}
		out[b.ID] = brokerState{status, active}
	}
	return out, nil
}

func (s *Service) startSnapTrade(w http.ResponseWriter, r *http.Request, sa startAttempt) {
	a, st := sa.attempt, sa.st
	meta, e := s.metadata(r.Context())
	if e != nil {
		s.startUnavailable(w, r, sa)
		return
	}
	a.verifier = randomHex(48)
	a.binding = randomHex(32)
	u := authorizationURL(core.String(meta["authorization_endpoint"]), map[string]string{"response_type": "code", "client_id": s.app.Get("SNAPTRADE_OAUTH_CLIENT_ID", ""), "redirect_uri": s.snapRedirect().String(), "scope": "read", "state": sa.id, "code_challenge": pkceS256(a.verifier), "code_challenge_method": "S256"})
	s.mu.Lock()
	if st.generation != a.generation {
		s.mu.Unlock()
		s.startUnavailable(w, r, sa)
		return
	}
	s.attempts[sa.id] = a
	s.mu.Unlock()
	http.SetCookie(w, s.snapBindingCookie(a.binding, int(aggregateAttemptLifetime/time.Second)))
	core.JSON(w, 200, map[string]any{"provider": a.provider, "broker": a.broker.ID, "attemptId": sa.id, "authorizationUrl": u.String(), "expiresAt": iso(a.expires)})
}

// snapBindingCookie ties the callback to the browser that started it, so a
// leaked state value alone cannot complete someone else's authorization.
func (s *Service) snapBindingCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: bindingCookie, Value: value, Path: snapCallback, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge, Secure: s.snapRedirect().Scheme == "https"}
}

func (s *Service) revokeSnapTrade(ctx context.Context, _ *aggregateState, rev revocation) error {
	if rev.tokens == nil {
		return nil
	}
	meta, e := s.metadata(ctx)
	if e != nil {
		return e
	}
	return s.snapRevokeRefresh(ctx, meta, rev.tokens.refresh)
}

func (s *Service) snapRedirectResult(w http.ResponseWriter, r *http.Request, result string) {
	// The parameter order is part of the redirect the web app parses; keep it literal.
	s.connectionsRedirect(w, r, "provider=snaptrade&connection="+url.QueryEscape(result))
}

// snapCallback accepts a code only for a live attempt whose binding cookie
// matches, from the owner who started it, within the attempt's generation.
func (s *Service) snapCallback(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("state")
	s.mu.Lock()
	s.pruneLocked()
	a := s.attempts[id]
	if a == nil || a.provider != "snaptrade" || cookie(r, bindingCookie) != a.binding {
		s.mu.Unlock()
		fail(w, 400, core.RequestLanguage(r).Text("授权会话无效或已过期，请回到工作台重新连接。", "Authorization has expired or is invalid. Return to your workspace to reconnect."))
		return
	}
	s.mu.Unlock()
	current, _ := s.owner(w, r, false)
	if (strings.HasPrefix(a.owner, "local:") || core.UserFrom(r.Context()).ID != "") && current != a.owner {
		fail(w, 403, core.RequestLanguage(r).Text("授权会话不属于当前工作台。", "This authorization belongs to a different workspace."))
		return
	}
	s.mu.Lock()
	st := s.aggregates[a.owner+":snaptrade"]
	if st == nil || st.generation != a.generation || s.attempts[id] != a {
		s.mu.Unlock()
		fail(w, 400, core.RequestLanguage(r).Text("授权会话已失效。", "Your authorization session has expired."))
		return
	}
	delete(s.attempts, id)
	s.mu.Unlock()
	http.SetCookie(w, s.snapBindingCookie("", -1))
	if r.URL.Query().Get("error") != "" {
		s.applyCurrent(st, a.generation, a.broker.ID, eventDisconnect)
		s.snapRedirectResult(w, r, "cancelled")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" || len(code) > 4096 {
		s.snapRedirectResult(w, r, "error")
		return
	}
	meta, e := s.metadata(r.Context())
	var tokens *aggregateTokens
	var statuses map[string]brokerState
	if e == nil {
		var grant map[string]any
		grant, e = s.snapToken(r.Context(), core.String(meta["token_endpoint"]), url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {a.verifier}, "redirect_uri": {s.snapRedirect().String()}}, false)
		if e == nil {
			tokens, e = s.parseTokens(grant)
		}
		if e == nil {
			statuses, e = s.verifySnap(r.Context(), tokens)
		}
	}
	s.mu.Lock()
	currentGeneration := st.generation == a.generation
	if e == nil && currentGeneration {
		st.tokens = tokens
		st.statuses = statuses
		st.checked = iso(s.now())
		connected := statuses[a.broker.ID].Status == stateConnected
		s.mu.Unlock()
		result := "pending"
		if connected {
			result = "verified"
		}
		s.snapRedirectResult(w, r, result)
		return
	}
	if currentGeneration {
		st.statuses = map[string]brokerState{a.broker.ID: {stateAfter(st.statuses[a.broker.ID].Status, eventFailed), 0}}
		st.checked = ""
	}
	s.mu.Unlock()
	if tokens != nil {
		_ = s.snapRevokeRefresh(r.Context(), meta, tokens.refresh)
	}
	s.snapRedirectResult(w, r, "error")
}
