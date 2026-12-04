package accounts

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

// The golden transcript was recorded against the handlers before the connection
// layer was restructured. It pins every status code, error code, JSON body,
// redirect, cookie, upstream request (URL, headers, body, deadline) and the
// pinned MCP registry, so a refactor that changes any observable byte fails.
var updateConnectionGolden = flag.Bool("update-connection-golden", false, "rewrite testdata/connection_golden.json")

const connectionGoldenPath = "testdata/connection_golden.json"

type goldenUpstream struct {
	Request  string            `json:"request"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     string            `json:"body,omitempty"`
	Deadline int               `json:"deadlineSeconds"`
	PKCE     *bool             `json:"pkceMatchesAuthorizationUrl,omitempty"`
}

type goldenCall struct {
	Step     string            `json:"step"`
	Request  string            `json:"request"`
	Status   int               `json:"status"`
	Headers  map[string]string `json:"headers,omitempty"`
	Cookies  []string          `json:"cookies,omitempty"`
	Body     any               `json:"body"`
	Upstream []goldenUpstream  `json:"upstream,omitempty"`
}

type goldenRun struct {
	t         *testing.T
	s         *Service
	mux       *http.ServeMux
	clock     time.Time
	jar       map[string]string
	routes    map[string]func(*http.Request, []byte) *http.Response
	calls     []goldenCall
	upstream  []goldenUpstream
	challenge string
}

func newGoldenRun(t *testing.T, env map[string]string) *goldenRun {
	g := &goldenRun{t: t, jar: map[string]string{}, routes: map[string]func(*http.Request, []byte) *http.Response{}}
	g.s, g.mux = fixture(env, g.roundTrip)
	g.clock = time.Date(2026, 10, 23, 8, 0, 0, 0, time.UTC)
	g.s.now = func() time.Time { return g.clock }
	return g
}

func (g *goldenRun) route(method, target string, h func(*http.Request, []byte) *http.Response) {
	g.routes[method+" "+target] = h
}

func (g *goldenRun) reply(method, target string, status int, v any) {
	g.route(method, target, func(*http.Request, []byte) *http.Response { return response(status, v) })
}

func rawResponse(status int, contentType, body string, headers map[string]string) *http.Response {
	h := http.Header{"Content-Type": []string{contentType}}
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

// oversized pads a valid JSON document past the 4 MiB decode limit.
func oversized(v any) string {
	b, _ := json.Marshal(v)
	return strings.Repeat(" ", 4<<20) + string(b)
}

func pkceOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (g *goldenRun) roundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	up := goldenUpstream{Request: r.Method + " " + r.URL.String(), Headers: map[string]string{}, Body: string(body), Deadline: -1}
	for k, v := range r.Header {
		up.Headers[k] = strings.Join(v, ",")
	}
	if d, ok := r.Context().Deadline(); ok {
		up.Deadline = int(math.Round(time.Until(d).Seconds()))
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if form, err := url.ParseQuery(string(body)); err == nil && form.Get("code_verifier") != "" {
			match := pkceOf(form.Get("code_verifier")) == g.challenge
			up.PKCE = &match
		}
	}
	g.upstream = append(g.upstream, up)
	h := g.routes[r.Method+" "+r.URL.String()]
	if h == nil {
		return response(404, map[string]any{"error": "no fixture"}), nil
	}
	return h(r, body), nil
}

type goldenReq struct {
	user, origin string
	cookies      bool
	raw          *string
}

func (g *goldenRun) do(step, method, path string, body any, o goldenReq) *httptest.ResponseRecorder {
	var reader io.Reader
	if o.raw != nil {
		reader = strings.NewReader(*o.raw)
	} else if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, path, reader)
	r.Host = "127.0.0.1:3000"
	r.RemoteAddr = "127.0.0.1:50000"
	if o.cookies && len(g.jar) > 0 {
		names := []string{}
		for k := range g.jar {
			names = append(names, k)
		}
		sort.Strings(names)
		parts := []string{}
		for _, k := range names {
			parts = append(parts, k+"="+g.jar[k])
		}
		r.Header.Set("Cookie", strings.Join(parts, "; "))
	}
	if o.origin != "" {
		r.Header.Set("Origin", o.origin)
	}
	if o.user != "" {
		r = r.WithContext(core.WithUser(r.Context(), core.User{ID: o.user}))
	}
	w := httptest.NewRecorder()
	g.upstream = nil
	g.mux.ServeHTTP(w, r)
	call := goldenCall{Step: step, Request: method + " " + path, Status: w.Code, Headers: map[string]string{}, Upstream: g.upstream}
	for _, k := range []string{"Location", "Cache-Control", "Referrer-Policy", "Content-Type"} {
		if v := w.Header().Get(k); v != "" {
			call.Headers[k] = v
		}
	}
	for _, c := range w.Result().Cookies() {
		call.Cookies = append(call.Cookies, c.String())
		if !o.cookies {
			continue // a request from another browser must not replace this browser's jar
		}
		if c.MaxAge < 0 {
			delete(g.jar, c.Name)
		} else {
			g.jar[c.Name] = c.Value
		}
	}
	if strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		var v any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			g.t.Fatalf("%s: invalid JSON %q", step, w.Body.String())
		}
		call.Body = v
		if auth := core.String(core.Object(v)["authorizationUrl"]); auth != "" {
			if u, err := url.Parse(auth); err == nil {
				g.challenge = u.Query().Get("code_challenge")
			}
		}
	} else {
		call.Body = w.Body.String()
	}
	if leak := w.Body.String() + w.Header().Get("Location") + strings.Join(call.Cookies, ";"); strings.Contains(leak, "private-") {
		g.t.Errorf("%s: credential leaked to the browser: %s", step, leak)
	}
	g.calls = append(g.calls, call)
	return w
}

func (g *goldenRun) authURL(w *httptest.ResponseRecorder) url.Values {
	var b map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	u, err := url.Parse(core.String(b["authorizationUrl"]))
	if err != nil || u.Query().Get("state") == "" {
		g.t.Fatalf("missing authorization URL: %s", w.Body.String())
	}
	return u.Query()
}

func (g *goldenRun) field(w *httptest.ResponseRecorder, key string) string {
	var b map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	return core.String(b[key])
}

type mcpFixture struct {
	endpoint, challenge, protected, resource, issuer, authMeta string
	authorize, token, register                                 string
	scopes                                                     []string
	pages                                                      [][]string
	sse, open                                                  bool
	registration                                               map[string]any
}

func (g *goldenRun) mcp(f mcpFixture) {
	g.reply("GET", f.protected, 200, map[string]any{"resource": f.resource, "authorization_servers": []string{f.issuer}, "scopes_supported": f.scopes})
	g.reply("GET", f.authMeta, 200, map[string]any{"issuer": f.issuer, "authorization_endpoint": f.authorize, "token_endpoint": f.token, "registration_endpoint": f.register, "code_challenge_methods_supported": []string{"S256"}})
	registration := f.registration
	if registration == nil {
		registration = map[string]any{"client_id": "registered-client"}
	}
	g.reply("POST", f.register, 201, registration)
	g.reply("POST", f.token, 200, map[string]any{"access_token": "private-mcp-token", "token_type": "Bearer", "expires_in": 3600})
	g.route("POST", f.endpoint, func(r *http.Request, body []byte) *http.Response {
		if r.Header.Get("Authorization") == "" && !f.open {
			res := response(401, map[string]any{})
			if f.challenge != "" {
				res.Header.Set("WWW-Authenticate", `Bearer resource_metadata="`+f.challenge+`"`)
			}
			return res
		}
		var msg map[string]any
		_ = json.Unmarshal(body, &msg)
		var result map[string]any
		switch msg["method"] {
		case "initialize":
			res := response(200, map[string]any{"jsonrpc": "2.0", "id": msg["id"], "result": map[string]any{"protocolVersion": "2025-11-25"}})
			res.Header.Set("Mcp-Session-Id", "transport-session-1")
			return res
		case "notifications/initialized":
			return response(202, nil)
		case "tools/list":
			page := 0
			if c := core.String(core.Object(msg["params"])["cursor"]); c != "" {
				page = int(c[len(c)-1] - '0')
			}
			tools := []any{}
			if page < len(f.pages) {
				for _, name := range f.pages[page] {
					tools = append(tools, map[string]any{"name": name, "annotations": map[string]any{"readOnlyHint": true}})
				}
			}
			result = map[string]any{"tools": tools}
			if page+1 < len(f.pages) {
				result["nextCursor"] = "page-" + string(rune('0'+page+1))
			}
		default:
			return response(400, map[string]any{"error": "unexpected method"})
		}
		payload := map[string]any{"jsonrpc": "2.0", "id": msg["id"], "result": result}
		if f.sse {
			b, _ := json.Marshal(payload)
			noise, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/message"})
			return rawResponse(200, "text/event-stream", "event: message\ndata: "+string(noise)+"\n\nevent: message\ndata: "+string(b)+"\n\n", nil)
		}
		return response(200, payload)
	})
}

var goldenWebull = mcpFixture{
	endpoint:  "https://api.webull.com/mcp",
	protected: "https://api.webull.com/.well-known/oauth-protected-resource/mcp",
	resource:  "https://api.webull.com",
	issuer:    "https://api.webull.com",
	authMeta:  "https://api.webull.com/.well-known/oauth-authorization-server",
	authorize: "https://passport.webull.com/oauth2/ai-mcp-new/login",
	token:     "https://u1suserauth.webullfintech.com/api/userauth/oauth/token/token",
	register:  "https://u1suserauth.webullfintech.com/api/userauth/oauth/client/register",
	scopes:    []string{"account:read", "order:read", "order:write"},
	pages:     [][]string{{"get_account_balance", "place_order", "get_account_positions", "get_account_positions"}},
}

var goldenSnapMCP = mcpFixture{
	endpoint:     "https://mcp.snaptrade.com/mcp",
	challenge:    "https://mcp.snaptrade.com/.well-known/oauth-protected-resource/mcp",
	protected:    "https://mcp.snaptrade.com/.well-known/oauth-protected-resource/mcp",
	resource:     "https://mcp.snaptrade.com/mcp",
	issuer:       "https://api.snaptrade.com/oauth",
	authMeta:     "https://api.snaptrade.com/.well-known/oauth-authorization-server/oauth",
	authorize:    "https://dashboard.snaptrade.com/oauth/authorize",
	token:        "https://api.snaptrade.com/oauth/token",
	register:     "https://api.snaptrade.com/oauth/register",
	scopes:       []string{"read"},
	sse:          true,
	pages:        [][]string{{"Connections_listBrokerageAuthorizations"}, {"AccountInformation_getAllAccountPositions", "Trading_placeOrder"}},
	registration: map[string]any{"client_id": "registered-client", "client_secret": "private-client-secret", "token_endpoint_auth_method": "client_secret_basic"},
}

var goldenFutu = mcpFixture{
	endpoint:     "https://mcp.futunn.com/mcp",
	challenge:    "https://mcp.futunn.com/.well-known/oauth-protected-resource",
	protected:    "https://mcp.futunn.com/.well-known/oauth-protected-resource",
	resource:     "https://mcp.futunn.com",
	issuer:       "https://mcp.futunn.com",
	authMeta:     "https://mcp.futunn.com/.well-known/oauth-authorization-server",
	authorize:    "https://webapi.futunn.com/oauth2/authorize/confirm",
	token:        "https://webapi.futunn.com/oauth2/token",
	register:     "https://webapi.futunn.com/oauth2/register",
	scopes:       []string{"quote:read", "trade:write"},
	pages:        [][]string{{"unknown_account_query", "trading_order_place"}},
	registration: map[string]any{"client_id": "registered-client", "client_secret": "private-client-secret"},
}

const (
	snapMeta   = "https://api.snaptrade.com/.well-known/oauth-authorization-server"
	snapToken  = "https://api.snaptrade.com/oauth/token"
	snapRevoke = "https://api.snaptrade.com/oauth/revoke"
	snapAuths  = "https://api.snaptrade.com/authorizations"
	plaidBase  = "https://sandbox.plaid.com"
)

func (g *goldenRun) snaptrade(grant map[string]any, rows []any) {
	g.reply("GET", snapMeta, 200, map[string]any{"issuer": "https://api.snaptrade.com", "authorization_endpoint": "https://dashboard.snaptrade.com/oauth/authorize", "token_endpoint": snapToken, "revocation_endpoint": snapRevoke, "scopes_supported": []string{"read"}, "code_challenge_methods_supported": []string{"S256"}})
	if grant == nil {
		grant = map[string]any{"access_token": "private-access", "refresh_token": "private-refresh", "expires_in": 3600, "token_type": "Bearer", "scope": "read"}
	}
	g.reply("POST", snapToken, 200, grant)
	g.reply("GET", snapAuths, 200, rows)
	g.reply("POST", snapRevoke, 200, map[string]any{})
}

func (g *goldenRun) plaid() {
	g.reply("POST", plaidBase+"/institutions/search", 200, map[string]any{"institutions": []any{
		map[string]any{"institution_id": "other", "name": "Fidelity Investments", "products": []string{"transactions"}},
		map[string]any{"institution_id": "fidelity-id", "name": "Fidelity Investments", "products": []string{"investments"}, "connection_availability": "SUPPORTED"},
	}})
	g.reply("POST", plaidBase+"/link/token/create", 200, map[string]any{"link_token": "link-sandbox-1"})
	exchanges := 0
	g.route("POST", plaidBase+"/item/public_token/exchange", func(*http.Request, []byte) *http.Response {
		exchanges++
		n := string(rune('0' + exchanges))
		return response(200, map[string]any{"access_token": "private-item-" + n, "item_id": "item-" + n})
	})
	g.route("POST", plaidBase+"/item/get", func(_ *http.Request, body []byte) *http.Response {
		var b map[string]any
		_ = json.Unmarshal(body, &b)
		n := strings.TrimPrefix(core.String(b["access_token"]), "private-item-")
		return response(200, map[string]any{"item": map[string]any{"item_id": "item-" + n, "institution_id": "fidelity-id", "products": []string{"investments"}, "consented_products": []string{"investments", "transactions"}}})
	})
	g.reply("POST", plaidBase+"/item/remove", 200, map[string]any{})
}

var goldenNormalizers = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`[0-9a-f]{64,}`), "<random>"},
	{regexp.MustCompile(`code_challenge=[A-Za-z0-9_-]{43}`), "code_challenge=<pkce>"},
}

func connectionGoldenTranscript(t *testing.T) []byte {
	registry := map[string]any{}
	for name, p := range mcpProviders {
		tools := []string{}
		for tool, ok := range p.reads {
			if ok {
				tools = append(tools, tool)
			}
		}
		sort.Strings(tools)
		registry[name] = map[string]any{"endpoint": p.endpoint, "domains": p.domains, "scope": p.scope, "resource": p.resource, "extraURLs": p.extraURLs, "publicData": p.publicData, "pinnedReadTools": tools}
	}
	scenarios := map[string][]goldenCall{}
	for _, sc := range goldenScenarios() {
		g := newGoldenRun(t, sc.env)
		sc.run(g)
		scenarios[sc.name] = g.calls
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"mcpRegistry": registry, "scenarios": scenarios}); err != nil {
		t.Fatal(err)
	}
	out := buf.Bytes()
	for _, n := range goldenNormalizers {
		out = n.re.ReplaceAll(out, []byte(n.with))
	}
	return out
}

func TestConnectionHandlersMatchGoldenTranscript(t *testing.T) {
	got := connectionGoldenTranscript(t)
	if *updateConnectionGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(connectionGoldenPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(connectionGoldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		gotLines, wantLines := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		for i := 0; i < len(gotLines) && i < len(wantLines); i++ {
			if gotLines[i] != wantLines[i] {
				from := max(0, i-12)
				t.Fatalf("connection transcript differs at line %d\nwant: %s\ngot:  %s\ncontext:\n%s", i+1, wantLines[i], gotLines[i], strings.Join(gotLines[from:i+1], "\n"))
			}
		}
		t.Fatalf("connection transcript length differs: got %d lines, want %d", len(gotLines), len(wantLines))
	}
}
