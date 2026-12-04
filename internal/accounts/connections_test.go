package accounts

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

const localOrigin = "http://127.0.0.1:5174"

func aggregateEnv() map[string]string {
	return map[string]string{"SNAPTRADE_OAUTH_CLIENT_ID": "test-client", "SNAPTRADE_OAUTH_CLIENT_SECRET": "test-secret", "PLAID_CLIENT_ID": "test-plaid", "PLAID_SECRET": "test-plaid-secret"}
}
func TestConnectionOriginsOwnerIsolationAndUnconfigured(t *testing.T) {
	calls := 0
	_, m := fixture(nil, func(*http.Request) (*http.Response, error) { calls++; return response(500, nil), nil })
	for _, o := range []string{"", "https://evil.example", localOrigin + ".evil.example"} {
		w := invoke(m, "POST", "/api/connections/mcp/webull/start", nil, "", "", o)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	w := invoke(m, "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, "", "", localOrigin)
	if w.Code != 503 || len(w.Result().Cookies()) != 1 {
		t.Fatal(w.Code)
	}
	if calls != 0 {
		t.Fatal("unexpected external call")
	}
	w = invoke(m, "GET", "/api/connections/providers", nil, "", "", "")
	if len(core.Array(decoded(t, w)["brokers"])) != 9 {
		t.Fatal("broker metadata")
	}
	_, p := fixture(map[string]string{"NODE_ENV": "production"}, nil)
	if w := invoke(p, "POST", "/api/connections/mcp/webull/start", nil, "", "alice", localOrigin); w.Code != 503 {
		t.Fatal(w.Code)
	}
}
func TestOpaqueSessionBoundary(t *testing.T) {
	s, _ := fixture(nil, nil)
	request := func(user, cookieValue, remote string, create bool) (string, string, string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = "127.0.0.1:3000"
		r.RemoteAddr = remote
		if cookieValue != "" {
			r.Header.Set("Cookie", cookieValue)
		}
		if user != "" {
			r = r.WithContext(core.WithUser(r.Context(), core.User{ID: user}))
		}
		w := httptest.NewRecorder()
		o, id := s.owner(w, r, create)
		return o, id, cookiesFrom(w)
	}
	a, id, c := request("", "", "127.0.0.1:12", true)
	b, _, _ := request("", "", "127.0.0.1:12", true)
	if a == b || a != "local:"+id || !strings.Contains(c, ownerCookie) {
		t.Fatal("session isolation")
	}
	if who, _, _ := request("", c, "127.0.0.1:12", false); who != a {
		t.Fatal("same browser lost owner")
	}
	if who, _, _ := request("", c, "192.0.2.1:12", false); who != "" {
		t.Fatal("nonloopback anonymous accepted")
	}
	if who, _, _ := request("alice", c, "192.0.2.1:12", false); who != "user:alice" {
		t.Fatal("authenticated owner")
	}
}
func TestSnapTradePKCEVerifiedConnectionAndReplay(t *testing.T) {
	calls := []string{}
	var challenge string
	_, m := fixture(aggregateEnv(), func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			return response(200, map[string]any{"issuer": "https://api.snaptrade.com", "authorization_endpoint": "https://dashboard.snaptrade.com/oauth/authorize", "token_endpoint": "https://api.snaptrade.com/oauth/token", "revocation_endpoint": "https://api.snaptrade.com/oauth/revoke", "scopes_supported": []string{"read"}, "code_challenge_methods_supported": []string{"S256"}}), nil
		case "/oauth/token":
			r.ParseForm()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.Form.Get("redirect_uri") != "http://127.0.0.1:3000/api/connections/snaptrade/callback" || r.Form.Get("code") != "approved" || !strings.HasPrefix(r.Header.Get("Authorization"), "Basic ") {
				t.Fatal("PKCE/token exchange mismatch")
			}
			return response(200, map[string]any{"access_token": "private-access", "refresh_token": "private-refresh", "expires_in": 3600, "token_type": "Bearer", "scope": "read"}), nil
		case "/authorizations":
			if r.Header.Get("Authorization") != "Bearer private-access" {
				t.Fatal("missing token")
			}
			return response(200, []any{map[string]any{"id": "private-connection", "brokerage": map[string]any{"slug": "FIDELITY"}, "disabled": false}}), nil
		default:
			t.Fatal("unexpected request", r.URL)
			return nil, nil
		}
	})
	started := invoke(m, "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, "", "", localOrigin)
	if started.Code != 200 {
		t.Fatal(started.Code, started.Body.String())
	}
	b := decoded(t, started)
	u, _ := url.Parse(core.String(b["authorizationUrl"]))
	if u.Host != "dashboard.snaptrade.com" || u.Query().Get("scope") != "read" || u.Query().Get("code_challenge_method") != "S256" {
		t.Fatal(u)
	}
	challenge = u.Query().Get("code_challenge")
	c := cookiesFrom(started)
	path := "/api/connections/snaptrade/callback?state=" + u.Query().Get("state") + "&code=approved"
	if w := invoke(m, "GET", path, nil, "", "", ""); w.Code != 400 {
		t.Fatal("binding theft")
	}
	w := invoke(m, "GET", path, nil, c, "", "")
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "connection=verified") {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	status := invoke(m, "GET", "/api/connections/snaptrade/status", nil, c, "", "")
	if decoded(t, status)["status"] != "connected" || strings.Contains(status.Body.String(), "private-") {
		t.Fatal(status.Body.String())
	}
	other := invoke(m, "GET", "/api/connections/snaptrade/status", nil, "", "", "")
	if decoded(t, other)["status"] != "disconnected" {
		t.Fatal("cross browser leak")
	}
	if w := invoke(m, "GET", path, nil, c, "", ""); w.Code != 400 {
		t.Fatal("callback replay")
	}
	if len(calls) != 3 {
		t.Fatal(calls)
	}
}
func TestPlaidRedirectResumeOwnerAndExpiry(t *testing.T) {
	env := aggregateEnv()
	env["PLAID_REDIRECT_URI"] = localOrigin + "/connections"
	s, m := fixture(env, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/institutions/search":
			return response(200, map[string]any{"institutions": []any{map[string]any{"institution_id": "fidelity-id", "name": "Fidelity Investments", "products": []string{"investments"}}}}), nil
		case "/link/token/create":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			if b["redirect_uri"] != localOrigin+"/connections" {
				t.Fatal("unexpected Plaid redirect", b)
			}
			return response(200, map[string]any{"link_token": "fixture-link-token"}), nil
		}
		t.Fatal("unexpected provider request", r.URL.Path)
		return nil, nil
	})
	started := invoke(m, "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, "", "alice", localOrigin)
	if started.Code != 200 || decoded(t, started)["redirectSupported"] != true {
		t.Fatal(started.Code, started.Body.String())
	}
	id := core.String(decoded(t, started)["attemptId"])
	body := map[string]any{"broker": "fidelity", "attemptId": id}
	resume := func(user, origin string) *httptest.ResponseRecorder {
		return invoke(m, "POST", "/api/connections/plaid/resume", body, "", user, origin)
	}
	if w := resume("bob", localOrigin); w.Code != 400 {
		t.Fatal("cross-account resume", w.Code)
	}
	if w := resume("alice", "https://other.example"); w.Code != 403 {
		t.Fatal("cross-origin resume", w.Code)
	}
	if w := resume("alice", localOrigin); w.Code != 200 || decoded(t, w)["linkToken"] != "fixture-link-token" {
		t.Fatal("valid resume", w.Code, w.Body.String())
	}
	if w := invoke(m, "POST", "/api/connections/plaid/cancel", body, "", "alice", localOrigin); w.Code != 200 {
		t.Fatal("cancel", w.Code)
	}
	if w := resume("alice", localOrigin); w.Code != 400 {
		t.Fatal("replay", w.Code)
	}
	started = invoke(m, "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, "", "alice", localOrigin)
	id = core.String(decoded(t, started)["attemptId"])
	body["attemptId"] = id
	s.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	if w := resume("alice", localOrigin); w.Code != 400 {
		t.Fatal("expired resume", w.Code)
	}
	for _, invalid := range []string{localOrigin + "/elsewhere", "https://other.example/connections", localOrigin + "/connections?extra=1"} {
		env["PLAID_REDIRECT_URI"] = invalid
		service, _ := fixture(env, nil)
		if service.aggregateReady("plaid") {
			t.Fatal("accepted unlisted redirect", invalid)
		}
	}
}
func TestPlaidItemVerificationCancellationAndExpiry(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "mismatched-institution"}[wrong], func(t *testing.T) {
			removals := 0
			exchanges := 0
			s, m := fixture(aggregateEnv(), func(r *http.Request) (*http.Response, error) {
				var b map[string]any
				json.NewDecoder(r.Body).Decode(&b)
				switch r.URL.Path {
				case "/institutions/search":
					if !has(b["products"], "investments") {
						t.Fatal("missing investment filter")
					}
					return response(200, map[string]any{"institutions": []any{map[string]any{"institution_id": "verified-institution", "name": "Fidelity Investments", "products": []string{"investments"}}}}), nil
				case "/link/token/create":
					if !has(b["products"], "investments") {
						t.Fatal("product broadened")
					}
					return response(200, map[string]any{"link_token": "public-link"}), nil
				case "/item/public_token/exchange":
					exchanges++
					return response(200, map[string]any{"access_token": "private-item", "item_id": "private-id"}), nil
				case "/item/get":
					institution := "verified-institution"
					if wrong {
						institution = "other-institution"
					}
					return response(200, map[string]any{"item": map[string]any{"item_id": "private-id", "institution_id": institution, "billed_products": []string{"investments"}}}), nil
				case "/item/remove":
					removals++
					return response(200, map[string]any{}), nil
				}
				t.Fatal("unexpected path", r.URL.Path)
				return nil, nil
			})
			clock := time.Unix(2_000_000_000, 0)
			s.now = func() time.Time { return clock }
			start := invoke(m, "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, "", "", localOrigin)
			c := cookiesFrom(start)
			id := decoded(t, start)["attemptId"]
			body := map[string]any{"broker": "fidelity", "publicToken": "public-result", "attemptId": id}
			if w := invoke(m, "POST", "/api/connections/plaid/complete", body, "", "", localOrigin); w.Code != 400 {
				t.Fatal("owner stolen")
			}
			w := invoke(m, "POST", "/api/connections/plaid/complete", body, c, "", localOrigin)
			if wrong {
				if w.Code != 502 || removals != 1 {
					t.Fatal(w.Code, removals)
				}
			} else {
				if w.Code != 200 || removals != 1 || decoded(t, w)["status"] != "connected" || strings.Contains(w.Body.String(), "private-") {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			if w := invoke(m, "POST", "/api/connections/plaid/complete", body, c, "", localOrigin); w.Code != 400 {
				t.Fatal("result replay")
			}
			next := invoke(m, "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, c, "", localOrigin)
			body["attemptId"] = decoded(t, next)["attemptId"]
			clock = clock.Add(11 * time.Minute)
			if w := invoke(m, "POST", "/api/connections/plaid/complete", body, c, "", localOrigin); w.Code != 400 || exchanges != 1 {
				t.Fatal("expired attempt exchanged")
			}
		})
	}
}
func TestMCPNativeOAuthReadListOnly(t *testing.T) {
	for _, broker := range []string{"webull", "snaptrade"} {
		t.Run(broker, func(t *testing.T) {
			p := mcpProviders[broker]
			resource, _ := url.Parse(p.endpoint)
			authOrigin := origin(resource)
			authorizeOrigin := authOrigin
			issuer := authOrigin + "/oauth"
			resourceID := p.endpoint
			tokenEndpoint := authOrigin + "/oauth/token"
			registrationEndpoint := authOrigin + "/oauth/register"
			scopes := []string{"read"}
			authorizePath := "/oauth/authorize"
			if broker == "webull" {
				// Webull publishes an origin resource and a separate authentication service.
				issuer = "https://api.webull.com"
				resourceID = "https://api.webull.com"
				authorizeOrigin = "https://passport.webull.com"
				authorizePath = "/oauth2/ai-mcp-new/login"
				tokenEndpoint = "https://u1suserauth.webullfintech.com/api/userauth/oauth/token/token"
				registrationEndpoint = "https://u1suserauth.webullfintech.com/api/userauth/oauth/client/register"
				scopes = strings.Fields("account:read order:read order:write market:read instrument:read instruction:all")
			}
			readTool := "get_stock_bars_single"
			if broker == "snaptrade" {
				authOrigin = "https://api.snaptrade.com"
				authorizeOrigin = "https://dashboard.snaptrade.com"
				readTool = "Connections_listBrokerageAuthorizations"
				issuer = authOrigin + "/oauth"
				tokenEndpoint = authOrigin + "/oauth/token"
				registrationEndpoint = authOrigin + "/oauth/register"
			}
			methods := []string{}
			tokenCalls := 0
			var challenge string
			_, m := fixture(nil, func(r *http.Request) (*http.Response, error) {
				path := r.URL.Path
				if strings.Contains(path, "oauth-protected-resource") {
					if broker == "webull" && r.URL.String() != "https://api.webull.com/.well-known/oauth-protected-resource/mcp" {
						t.Fatal("unexpected Webull resource discovery URL", r.URL)
					}
					return response(200, map[string]any{"resource": resourceID, "authorization_servers": []string{issuer}, "scopes_supported": scopes}), nil
				}
				if strings.Contains(path, "oauth-authorization-server") {
					if broker == "webull" && r.URL.String() != "https://api.webull.com/.well-known/oauth-authorization-server" {
						t.Fatal("unexpected Webull authorization discovery URL", r.URL)
					}
					return response(200, map[string]any{"issuer": issuer, "authorization_endpoint": authorizeOrigin + authorizePath, "token_endpoint": tokenEndpoint, "registration_endpoint": registrationEndpoint, "code_challenge_methods_supported": []string{"S256"}}), nil
				}
				if r.URL.String() == registrationEndpoint {
					var body map[string]any
					json.NewDecoder(r.Body).Decode(&body)
					if body["token_endpoint_auth_method"] != "none" {
						t.Fatal("registration auth")
					}
					return response(201, map[string]any{"client_id": "registered-private-client"}), nil
				}
				if r.URL.String() == tokenEndpoint {
					tokenCalls++
					r.ParseForm()
					sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
					if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.Form.Get("resource") != resourceID {
						t.Fatal("PKCE/resource")
					}
					return response(200, map[string]any{"access_token": "private-mcp-token", "token_type": "Bearer", "expires_in": 3600}), nil
				}
				if r.URL.String() != p.endpoint {
					t.Fatal("unexpected MCP URL", r.URL)
				}
				if r.Header.Get("Authorization") == "" {
					res := response(401, map[string]any{})
					if broker != "webull" {
						res.Header.Set("WWW-Authenticate", `Bearer resource_metadata="`+origin(resource)+`/.well-known/oauth-protected-resource`+resource.Path+`"`)
					}
					return res, nil
				}
				if r.Header.Get("Authorization") != "Bearer private-mcp-token" {
					t.Fatal("missing MCP token")
				}
				var body map[string]any
				json.NewDecoder(r.Body).Decode(&body)
				method := core.String(body["method"])
				methods = append(methods, method)
				switch method {
				case "initialize":
					return response(200, map[string]any{"jsonrpc": "2.0", "id": body["id"], "result": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"tools": map[string]any{}}}}), nil
				case "notifications/initialized":
					return response(202, nil), nil
				case "tools/list":
					return response(200, map[string]any{"jsonrpc": "2.0", "id": body["id"], "result": map[string]any{"tools": []any{map[string]any{"name": readTool}, map[string]any{"name": "place_stock_instruction", "annotations": map[string]any{"readOnlyHint": true}}}}}), nil
				}
				t.Fatal("non-list MCP operation", method)
				return nil, nil
			})
			start := invoke(m, "POST", "/api/connections/mcp/"+broker+"/start", nil, "", "", localOrigin)
			b := decoded(t, start)
			if start.Code != 200 || b["status"] != "authorization_required" {
				t.Fatal(start.Code, start.Body.String())
			}
			auth, _ := url.Parse(core.String(b["authorizationUrl"]))
			if auth.Host != strings.TrimPrefix(authorizeOrigin, "https://") || auth.Path != authorizePath {
				t.Fatal("unexpected provider authorization URL", auth)
			}
			if auth.Query().Get("resource") != resourceID {
				t.Fatal("authorization resource mismatch", auth)
			}
			if broker == "webull" {
				if got := auth.Query().Get("scope"); got != "account:read order:read market:read instrument:read" {
					t.Fatal("unexpected Webull permission scope", got)
				}
			}
			challenge = auth.Query().Get("code_challenge")
			state := auth.Query().Get("state")
			if auth.Query().Get("code_challenge_method") != "S256" || challenge == "" {
				t.Fatal("missing PKCE")
			}
			c := cookiesFrom(start)
			path := "/api/connections/mcp/callback?state=" + state + "&code=approved&iss=" + url.QueryEscape(issuer)
			w := invoke(m, "GET", path, nil, "", "", "")
			if !strings.Contains(w.Header().Get("Location"), "mcp=invalid_state") || tokenCalls != 0 {
				t.Fatal("cross-browser callback")
			}
			w = invoke(m, "GET", path, nil, c, "", "")
			if !strings.Contains(w.Header().Get("Location"), "mcp=connected") {
				t.Fatal(w.Header(), w.Body.String())
			}
			status := invoke(m, "GET", "/api/connections/mcp/"+broker+"/status", nil, c, "", "")
			out := decoded(t, status)
			if out["status"] != "connected" || out["toolCount"] != float64(1) || strings.Contains(status.Body.String(), "private-") {
				t.Fatal(status.Body.String())
			}
			if strings.Join(methods, ",") != "initialize,notifications/initialized,tools/list" {
				t.Fatal(methods)
			}
			w = invoke(m, "GET", path, nil, c, "", "")
			if !strings.Contains(w.Header().Get("Location"), "mcp=invalid_state") || tokenCalls != 1 {
				t.Fatal("state replay")
			}
			w = invoke(m, "POST", "/api/connections/mcp/"+broker+"/disconnect", nil, c, "", localOrigin)
			if decoded(t, w)["status"] != "disconnected" {
				t.Fatal(w.Body.String())
			}
		})
	}
}
func TestMCPOfficialURLBoundary(t *testing.T) {
	for _, raw := range []string{"http://api.webull.com/oauth", "https://api.webull.com.evil.example/oauth", "https://user:secret@api.webull.com/oauth", "https://api.webull.com:443/oauth", "https://127.0.0.1/oauth", "https://api.webull.com/oauth#fragment", "https://evil.webullfintech.com/api/userauth/oauth/token/token", "https://u1suserauth.webullfintech.com/other", "https://u1suserauth.webullfintech.com/api/userauth/oauth/token/token?redirect=https://evil.example", "https://u1suserauth.webullfintech.com.evil.example/api/userauth/oauth/client/register"} {
		if _, e := officialURL(raw, "webull"); e == nil {
			t.Fatal("untrusted URL accepted", raw)
		}
	}
	if _, e := officialURL("https://dashboard.snaptrade.com/oauth/authorize", "snaptrade"); e != nil {
		t.Fatal(e)
	}
	for _, target := range mcpProviders["webull"].extraURLs {
		if _, e := officialURL(target, "webull"); e != nil {
			t.Fatal(e)
		}
		if _, e := officialURL(target, "robinhood"); e == nil {
			t.Fatal("Webull authentication endpoint accepted for another provider")
		}
	}
}

func TestMCPRejectsUnrelatedResourceBeforeClientRegistration(t *testing.T) {
	for _, resource := range []string{"https://evil.example", "https://api.webull.com.evil.example", "https://api.webull.com/unrelated", "http://api.webull.com", "https://mcp.snaptrade.com/mcp"} {
		t.Run(resource, func(t *testing.T) {
			registrations := 0
			_, mux := fixture(nil, func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "oauth-protected-resource") {
					return response(200, map[string]any{"resource": resource, "authorization_servers": []string{"https://api.webull.com"}}), nil
				}
				if r.Method == "POST" && strings.Contains(r.URL.Path, "register") {
					registrations++
				}
				return response(401, nil), nil
			})
			w := invoke(mux, "POST", "/api/connections/mcp/webull/start", nil, "", "", localOrigin)
			if w.Code != 502 || registrations != 0 {
				t.Fatal("unrelated resource reached registration", w.Code, registrations)
			}
		})
	}
}

// plaidOrphanRun is one Plaid connection whose /item/remove answers status,
// on a clock the test advances.
type plaidOrphanRun struct {
	t                *testing.T
	s                *Service
	m                *http.ServeMux
	removals, status int
	clock            time.Time
	logs             bytes.Buffer
}

func newPlaidOrphanRun(t *testing.T, institution string, status int) *plaidOrphanRun {
	p := &plaidOrphanRun{t: t, status: status, clock: time.Now()}
	p.s, p.m = fixture(aggregateEnv(), func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/institutions/search":
			return response(200, map[string]any{"institutions": []any{map[string]any{"institution_id": "verified-institution", "name": "Fidelity Investments", "products": []string{"investments"}}}}), nil
		case "/link/token/create":
			return response(200, map[string]any{"link_token": "public-link"}), nil
		case "/item/public_token/exchange":
			return response(200, map[string]any{"access_token": "private-item", "item_id": "private-id"}), nil
		case "/item/get":
			return response(200, map[string]any{"item": map[string]any{"item_id": "private-id", "institution_id": institution, "billed_products": []string{"investments"}}}), nil
		case "/item/remove":
			p.removals++
			return response(p.status, map[string]any{}), nil
		}
		t.Error("unexpected path", r.URL.Path)
		return response(404, map[string]any{}), nil
	})
	p.s.now = func() time.Time { return p.clock }
	p.s.app.Logger = slog.New(slog.NewJSONHandler(&p.logs, nil))
	start := invoke(p.m, "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, "", "alice", localOrigin)
	body := map[string]any{"broker": "fidelity", "publicToken": "public-result", "attemptId": decoded(t, start)["attemptId"]}
	w := invoke(p.m, "POST", "/api/connections/plaid/complete", body, "", "alice", localOrigin)
	if w.Code != 502 || decoded(t, w)["code"] != "CONNECTION_UNVERIFIED" || p.removals != 1 || strings.Contains(w.Body.String(), "private-") {
		t.Fatal(w.Code, w.Body.String(), p.removals)
	}
	return p
}

// orphans waits for an in-flight prune retry, then returns the orphans left.
func (p *plaidOrphanRun) orphans() []plaidOrphan {
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		p.s.mu.Lock()
		cleaning, left := p.s.orphanCleaning, slices.Clone(p.s.plaidOrphans)
		p.s.mu.Unlock()
		if !cleaning {
			return left
		}
		if time.Now().After(deadline) {
			p.t.Fatal("orphan retry did not finish")
		}
	}
}

func (p *plaidOrphanRun) prune(advance time.Duration) []plaidOrphan {
	p.clock = p.clock.Add(advance)
	p.s.mu.Lock()
	p.s.pruneLocked()
	p.s.mu.Unlock()
	return p.orphans()
}

// disconnect must finish locally whatever the orphans' state.
func (p *plaidOrphanRun) disconnect() {
	w := invoke(p.m, "POST", "/api/connections/plaid/disconnect", nil, "", "alice", localOrigin)
	p.s.mu.Lock()
	kept := p.s.aggregates["user:alice:plaid"] != nil
	p.s.mu.Unlock()
	if w.Code != 200 || kept || core.Object(core.Array(decoded(p.t, w)["brokers"])[2])["status"] != "disconnected" {
		p.t.Fatal(w.Code, w.Body.String(), kept)
	}
}

func (p *plaidOrphanRun) logged(code string) int {
	p.s.mu.Lock()
	defer p.s.mu.Unlock()
	if strings.Contains(p.logs.String(), "private-item") || !strings.Contains(p.logs.String(), `"item_id":"private-id"`) {
		p.t.Fatal(p.logs.String())
	}
	return strings.Count(p.logs.String(), code)
}

// Each case runs for the verified Item's removal and for an unverified Item's cleanup.
func plaidInstitutions(t *testing.T, f func(*testing.T, string)) {
	for _, institution := range []string{"verified-institution", "other-institution"} {
		t.Run(institution, func(t *testing.T) { f(t, institution) })
	}
}

func TestPlaidRemovePermanentFailureIsAbandoned(t *testing.T) {
	plaidInstitutions(t, func(t *testing.T, institution string) {
		p := newPlaidOrphanRun(t, institution, 400)
		if left := p.orphans(); len(left) != 0 || p.logged("PLAID_REMOVE_ABANDONED") != 1 || p.logged("PLAID_REMOVE_FAILED") != 0 {
			t.Fatal(left, p.logs.String())
		}
		p.disconnect()
		if p.prune(time.Hour); p.removals != 1 {
			t.Fatal(p.removals)
		}
	})
}

func TestPlaidRemoveTransientFailureStopsAfterThreeAttempts(t *testing.T) {
	plaidInstitutions(t, func(t *testing.T, institution string) {
		p := newPlaidOrphanRun(t, institution, 500)
		if left := p.orphans(); len(left) != 1 || left[0].attempts != 1 || left[0].key != "user:alice:plaid" || p.logged("PLAID_REMOVE_FAILED") != 1 {
			t.Fatal(left, p.logs.String())
		}
		p.disconnect() // the orphan is not due yet, so nothing is attempted
		if left := p.orphans(); p.removals != 1 || len(left) != 1 {
			t.Fatal(p.removals, left)
		}
		if left := p.prune(time.Minute); p.removals != 2 || len(left) != 1 || left[0].attempts != 2 {
			t.Fatal(p.removals, left)
		}
		if left := p.prune(time.Minute); p.removals != 3 || len(left) != 0 || p.logged("PLAID_REMOVE_ABANDONED") != 1 {
			t.Fatal(p.removals, left, p.logs.String())
		}
		if p.prune(time.Minute); p.removals != 3 {
			t.Fatal(p.removals)
		}
	})
}

func TestPlaidOrphanRemovedOnRetry(t *testing.T) {
	plaidInstitutions(t, func(t *testing.T, institution string) {
		p := newPlaidOrphanRun(t, institution, 500)
		p.status = 200
		p.clock = p.clock.Add(time.Minute)
		p.disconnect() // its prune picks up the now-due orphan
		if left := p.orphans(); p.removals != 2 || len(left) != 0 {
			t.Fatal(p.removals, left)
		}
		if p.prune(time.Hour); p.removals != 2 || p.logged("PLAID_REMOVE_ABANDONED") != 0 {
			t.Fatal(p.removals, p.logs.String())
		}
	})
}
