package accounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const mcpRequestTimeout = 8 * time.Second

var errMCPUnauthorized = errors.New("MCP authorization required")

// officialURL admits only https URLs on the provider's pinned domains, or one
// of its exact extra URLs; every MCP and OAuth call goes through it.
func officialURL(raw, broker string) (*url.URL, error) {
	p, ok := mcpProviders[broker]
	u, e := url.Parse(raw)
	if !ok || p.endpoint == "" || e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("untrusted provider URL")
	}
	for _, allowed := range p.extraURLs {
		if raw == allowed {
			return u, nil
		}
	}
	for _, domain := range p.domains {
		if u.Hostname() == domain || strings.HasSuffix(u.Hostname(), "."+domain) {
			return u, nil
		}
	}
	return nil, errors.New("untrusted provider URL")
}

func (s *Service) mcpHTTP(ctx context.Context, e *mcpEntry, method, target string, h map[string]string, body io.Reader) (*http.Response, error) {
	if _, err := officialURL(target, e.broker); err != nil {
		return nil, err
	}
	return s.upstreamDo(ctx, method, target, h, body)
}

func (s *Service) mcpJSON(ctx context.Context, e *mcpEntry, method, target string, h map[string]string, body io.Reader) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	res, err := s.mcpHTTP(ctx, e, method, target, h, body)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("provider HTTP %d", res.StatusCode)
	}
	var out map[string]any
	err = decodeLimited(res.Body, &out)
	return out, err
}

var metadataChallenge = regexp.MustCompile(`resource_metadata="([^"]+)"`)

// discoverMCP follows the provider's protected-resource and authorization
// server metadata, registers a public client and prepares a PKCE
// authorization URL. Every discovered URL must pass officialURL.
func (s *Service) discoverMCP(ctx context.Context, e *mcpEntry, challenge string) error {
	p := mcpProviders[e.broker]
	resource, _ := url.Parse(p.endpoint)
	metadataURL := origin(resource) + "/.well-known/oauth-protected-resource" + resource.Path
	if match := metadataChallenge.FindStringSubmatch(challenge); match != nil {
		metadataURL = match[1]
	}
	accept := map[string]string{"Accept": "application/json"}
	protected, err := s.mcpJSON(ctx, e, "GET", metadataURL, accept, nil)
	if err != nil {
		return err
	}
	resourceID := core.String(protected["resource"])
	if resourceID == "" {
		resourceID = p.endpoint
	}
	if resourceID != p.endpoint && (p.resource == "" || resourceID != p.resource) {
		return errors.New("resource mismatch")
	}
	servers := core.Array(protected["authorization_servers"])
	if len(servers) == 0 {
		return errors.New("authorization issuer missing")
	}
	issuer := core.String(servers[0])
	issuerURL, err := officialURL(issuer, e.broker)
	if err != nil {
		return err
	}
	authorizationMetadata := origin(issuerURL) + "/.well-known/oauth-authorization-server" + strings.TrimSuffix(issuerURL.Path, "/")
	meta, err := s.mcpJSON(ctx, e, "GET", authorizationMetadata, accept, nil)
	if err != nil {
		return err
	}
	if core.String(meta["issuer"]) != issuer {
		return errors.New("issuer mismatch")
	}
	for _, k := range []string{"authorization_endpoint", "token_endpoint", "registration_endpoint"} {
		if _, err = officialURL(core.String(meta[k]), e.broker); err != nil {
			return err
		}
	}
	if !has(meta["code_challenge_methods_supported"], "S256") {
		return errors.New("PKCE unsupported")
	}
	redirect := origin(s.settings().api) + mcpCallback
	applicationType := "web"
	if strings.HasPrefix(redirect, "http:") {
		applicationType = "native"
	}
	clientMeta := map[string]any{"client_name": "KairoTrade Research", "redirect_uris": []string{redirect}, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none", "application_type": applicationType}
	if p.scope != "" {
		clientMeta["scope"] = p.scope
	}
	b, _ := json.Marshal(clientMeta)
	registration, err := s.mcpJSON(ctx, e, "POST", core.String(meta["registration_endpoint"]), map[string]string{"Content-Type": "application/json", "Accept": "application/json"}, strings.NewReader(string(b)))
	if err != nil || core.String(registration["client_id"]) == "" {
		return errors.New("client registration failed")
	}
	verifier := randomHex(32)
	params := map[string]string{"response_type": "code", "client_id": core.String(registration["client_id"]), "redirect_uri": redirect, "state": e.state, "code_challenge": pkceS256(verifier), "code_challenge_method": "S256", "resource": resourceID}
	scope := p.scope
	if scope == "" {
		scope = strings.Join(stringArray(protected["scopes_supported"]), " ")
	}
	if scope != "" {
		params["scope"] = scope
	}
	authorize := authorizationURL(core.String(meta["authorization_endpoint"]), params)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.active {
		return errors.New("connection cancelled")
	}
	e.resource = resourceID
	e.metadata = meta
	e.registration = registration
	e.verifier = verifier
	e.authorizationURL = authorize.String()
	return nil
}

func (s *Service) mcpExchange(ctx context.Context, e *mcpEntry, code, issuer string) error {
	e.mu.Lock()
	meta, registration, verifier, resourceID := e.metadata, e.registration, e.verifier, e.resource
	e.mu.Unlock()
	if issuer != "" && issuer != core.String(meta["issuer"]) {
		return errors.New("issuer mismatch")
	}
	if verifier == "" || core.String(registration["client_id"]) == "" {
		return errors.New("missing OAuth session")
	}
	if resourceID == "" {
		resourceID = mcpProviders[e.broker].endpoint
	}
	body := url.Values{"grant_type": {"authorization_code"}, "client_id": {core.String(registration["client_id"])}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {origin(s.settings().api) + mcpCallback}, "resource": {resourceID}}
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json"}
	if secret := core.String(registration["client_secret"]); secret != "" {
		switch core.String(registration["token_endpoint_auth_method"]) {
		case "client_secret_basic":
			h["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(core.String(registration["client_id"])+":"+secret))
			body.Del("client_id")
		default:
			body.Set("client_secret", secret)
		}
	}
	grant, err := s.mcpJSON(ctx, e, "POST", core.String(meta["token_endpoint"]), h, strings.NewReader(body.Encode()))
	if err != nil {
		return err
	}
	if core.String(grant["access_token"]) == "" || strings.ToLower(core.String(grant["token_type"])) != "bearer" {
		return errors.New("invalid token response")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.active {
		return errors.New("connection cancelled")
	}
	e.tokens = grant
	return nil
}

func (s *Service) mcpCallbackRedirect(w http.ResponseWriter, r *http.Request, broker, result string) {
	q := url.Values{"mcp": {result}}
	if _, ok := mcpProviders[broker]; ok {
		q.Set("broker", broker)
	}
	s.connectionsRedirect(w, r, q.Encode())
}

// mcpCallback accepts a code only for a pending state issued to this same
// browser session and owner, once, before the pending entry expires.
func (s *Service) mcpCallback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	s.mu.Lock()
	s.pruneLocked()
	e := s.pending[state]
	id := cookie(r, ownerCookie)
	sess, found := s.sessions[id]
	if e == nil || id != e.sessionID || !found || sess.owner != e.owner || !sess.expires.After(s.now()) {
		s.mu.Unlock()
		s.mcpCallbackRedirect(w, r, "", "invalid_state")
		return
	}
	delete(s.pending, state)
	code := r.URL.Query().Get("code")
	if r.URL.Query().Get("error") != "" || code == "" || len(code) > 4096 {
		s.removeMCPLocked(e.key)
		s.mu.Unlock()
		s.mcpCallbackRedirect(w, r, e.broker, "authorization_denied")
		return
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), mcpHandshakeTimeout)
	defer cancel()
	e.mu.Lock()
	e.cancel = cancel
	e.status = stateAfter(e.status, eventCallback)
	e.mu.Unlock()
	err := s.mcpExchange(ctx, e, code, r.URL.Query().Get("iss"))
	if err == nil {
		err = s.verifyMCP(ctx, e)
	}
	s.mu.Lock()
	if err != nil || s.mcp[e.key] != e {
		if s.mcp[e.key] == e {
			s.removeMCPLocked(e.key)
		}
		s.mu.Unlock()
		s.mcpCallbackRedirect(w, r, e.broker, "connection_failed")
		return
	}
	e.mu.Lock()
	e.expires = time.Time{}
	e.verifier = ""
	e.authorizationURL = ""
	status := e.status
	e.mu.Unlock()
	s.mu.Unlock()
	s.mcpCallbackRedirect(w, r, e.broker, string(status))
}
