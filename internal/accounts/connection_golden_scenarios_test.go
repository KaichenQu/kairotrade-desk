package accounts

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// goldenScenarios drive every connection handler through its success, guard
// and upstream-failure paths. Changing a scenario requires regenerating the
// golden on the pre-change code first.
func goldenEnv(extra map[string]string) map[string]string {
	env := aggregateEnv()
	for k, v := range extra {
		env[k] = v
	}
	return env
}

var (
	local    = goldenReq{origin: localOrigin, cookies: true}
	browser  = goldenReq{cookies: true}
	stranger = goldenReq{}
)

func goldenScenarios() []struct {
	name string
	env  map[string]string
	run  func(*goldenRun)
} {
	invalidJSON := "{"
	return []struct {
		name string
		env  map[string]string
		run  func(*goldenRun)
	}{
		{"mcp/catalog-status", nil, func(g *goldenRun) {
			names := []string{"nope"}
			for k := range mcpProviders {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, n := range names {
				g.do("status "+n, "GET", "/api/connections/mcp/"+n+"/status", nil, stranger)
			}
		}},
		{"mcp/start-guards", nil, func(g *goldenRun) {
			g.do("unknown broker", "POST", "/api/connections/mcp/nope/start", nil, local)
			g.do("local-only broker", "POST", "/api/connections/mcp/alpaca/start", nil, local)
			g.do("public-only broker", "POST", "/api/connections/mcp/binance/start", nil, goldenReq{origin: localOrigin, user: "alice"})
			g.do("missing origin", "POST", "/api/connections/mcp/webull/start", nil, goldenReq{})
			g.do("foreign origin", "POST", "/api/connections/mcp/webull/start", nil, goldenReq{origin: "https://evil.example"})
			g.do("disconnect foreign origin", "POST", "/api/connections/mcp/webull/disconnect", nil, goldenReq{origin: "https://evil.example"})
		}},
		{"mcp/no-owner", map[string]string{"ALLOW_LOCAL_PREVIEW": "false"}, func(g *goldenRun) {
			g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.do("status", "GET", "/api/connections/mcp/webull/status", nil, stranger)
			g.do("disconnect", "POST", "/api/connections/mcp/webull/disconnect", nil, local)
		}},
		{"mcp/production-without-origins", map[string]string{"NODE_ENV": "production"}, func(g *goldenRun) {
			g.do("start", "POST", "/api/connections/mcp/webull/start", nil, goldenReq{origin: localOrigin, user: "alice"})
			g.do("callback", "GET", "/api/connections/mcp/callback?state=x&code=y", nil, stranger)
		}},
		{"mcp/webull-full", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			start := g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local)
			q := g.authURL(start)
			cb := "/api/connections/mcp/callback?state=" + url.QueryEscape(q.Get("state")) + "&code=approved&iss=" + url.QueryEscape(goldenWebull.issuer)
			g.do("status while authorizing", "GET", "/api/connections/mcp/webull/status", nil, browser)
			g.do("callback from another browser", "GET", cb, nil, stranger)
			g.do("callback", "GET", cb, nil, browser)
			g.do("callback replay", "GET", cb, nil, browser)
			g.do("status", "GET", "/api/connections/mcp/webull/status", nil, browser)
			g.do("start while connected", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.do("other browser status", "GET", "/api/connections/mcp/webull/status", nil, stranger)
			g.clock = g.clock.Add(2 * time.Hour)
			g.do("status after token expiry", "GET", "/api/connections/mcp/webull/status", nil, browser)
			g.do("disconnect", "POST", "/api/connections/mcp/webull/disconnect", nil, local)
			g.do("status after disconnect", "GET", "/api/connections/mcp/webull/status", nil, browser)
		}},
		{"mcp/snaptrade-sse-paginated-basic-auth", nil, func(g *goldenRun) {
			g.mcp(goldenSnapMCP)
			start := g.do("start", "POST", "/api/connections/mcp/snaptrade/start", nil, goldenReq{origin: localOrigin, user: "alice"})
			q := g.authURL(start)
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved", nil, browser)
			g.do("status", "GET", "/api/connections/mcp/snaptrade/status", nil, goldenReq{user: "alice", cookies: true})
			g.do("other user", "GET", "/api/connections/mcp/snaptrade/status", nil, goldenReq{user: "bob", cookies: true})
		}},
		{"mcp/futu-unknown-tools-post-secret", nil, func(g *goldenRun) {
			g.mcp(goldenFutu)
			start := g.do("start", "POST", "/api/connections/mcp/futu/start", nil, local)
			q := g.authURL(start)
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved&iss="+url.QueryEscape(goldenFutu.issuer), nil, browser)
			g.do("status", "GET", "/api/connections/mcp/futu/status", nil, browser)
			g.do("start while under review", "POST", "/api/connections/mcp/futu/start", nil, local)
		}},
		{"mcp/callback-denied", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			q := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("callback error", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&error=access_denied&code=x", nil, browser)
			g.do("status", "GET", "/api/connections/mcp/webull/status", nil, browser)
		}},
		{"mcp/callback-oversized-code", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			q := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&code="+strings.Repeat("c", 4097), nil, browser)
		}},
		{"mcp/callback-missing-code", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			q := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state")), nil, browser)
		}},
		{"mcp/callback-issuer-mismatch", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			q := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&code=ok&iss=https%3A%2F%2Fevil.example", nil, browser)
			g.do("status", "GET", "/api/connections/mcp/webull/status", nil, browser)
		}},
		{"mcp/token-exchange-fails", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			g.reply("POST", goldenWebull.token, 500, map[string]any{"error": "server"})
			q := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&code=ok", nil, browser)
		}},
		{"mcp/token-not-bearer", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			g.reply("POST", goldenWebull.token, 200, map[string]any{"access_token": "private-mcp-token", "token_type": "mac"})
			q := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&code=ok", nil, browser)
		}},
		{"mcp/pending-expired", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			q := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("status", "GET", "/api/connections/mcp/webull/status", nil, browser)
			g.clock = g.clock.Add(16 * time.Minute)
			g.do("callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(q.Get("state"))+"&code=ok", nil, browser)
		}},
		{"mcp/restart-replaces-pending", nil, func(g *goldenRun) {
			g.mcp(goldenWebull)
			first := g.authURL(g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local))
			g.do("start again", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.do("old callback", "GET", "/api/connections/mcp/callback?state="+url.QueryEscape(first.Get("state"))+"&code=ok", nil, browser)
		}},
		{"mcp/upstream-failures", nil, func(g *goldenRun) {
			g.reply("POST", "https://agent.robinhood.com/mcp/trading", 500, map[string]any{})
			g.do("robinhood 500", "POST", "/api/connections/mcp/robinhood/start", nil, local)
			g.route("POST", "https://api.webull.com/mcp", func(*http.Request, []byte) *http.Response {
				return rawResponse(307, "text/plain", "", map[string]string{"Location": "https://api.webull.com/mcp-moved"})
			})
			g.reply("POST", "https://api.webull.com/mcp-moved", 200, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"protocolVersion": "2025-11-25"}})
			g.do("webull redirect is not followed", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.route("POST", "https://mcp.futunn.com/mcp", func(*http.Request, []byte) *http.Response {
				res := response(401, map[string]any{})
				res.Header.Set("WWW-Authenticate", `Bearer resource_metadata="https://mcp.futunn.com/.well-known/oauth-protected-resource"`)
				return res
			})
			g.route("GET", "https://mcp.futunn.com/.well-known/oauth-protected-resource", func(*http.Request, []byte) *http.Response {
				return rawResponse(200, "application/json", oversized(map[string]any{"resource": "https://mcp.futunn.com", "authorization_servers": []string{"https://mcp.futunn.com"}}), nil)
			})
			g.do("futu oversized metadata", "POST", "/api/connections/mcp/futu/start", nil, local)
			g.route("POST", "https://api.ibkr.com/v1/api/mcp-public", func(*http.Request, []byte) *http.Response {
				res := response(401, map[string]any{})
				res.Header.Set("WWW-Authenticate", `Bearer resource_metadata="https://metadata.internal.example/x"`)
				return res
			})
			g.do("ibkr metadata outside provider domain", "POST", "/api/connections/mcp/ibkr/start", nil, local)
		}},
		{"mcp/discovery-rejections", nil, func(g *goldenRun) {
			f := goldenWebull
			g.mcp(f)
			g.reply("GET", f.authMeta, 200, map[string]any{"issuer": f.issuer, "authorization_endpoint": f.authorize, "token_endpoint": f.token, "registration_endpoint": f.register, "code_challenge_methods_supported": []string{"plain"}})
			g.do("pkce unsupported", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.reply("GET", f.authMeta, 200, map[string]any{"issuer": f.issuer, "authorization_endpoint": "https://evil.example/authorize", "token_endpoint": f.token, "registration_endpoint": f.register, "code_challenge_methods_supported": []string{"S256"}})
			g.do("authorization endpoint outside domain", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.reply("GET", f.authMeta, 200, map[string]any{"issuer": "https://other.webull.com", "authorization_endpoint": f.authorize, "token_endpoint": f.token, "registration_endpoint": f.register, "code_challenge_methods_supported": []string{"S256"}})
			g.do("issuer mismatch", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.mcp(f)
			g.reply("POST", f.register, 201, map[string]any{})
			g.do("registration without client id", "POST", "/api/connections/mcp/webull/start", nil, local)
			g.mcp(f)
			g.reply("GET", f.protected, 200, map[string]any{"resource": f.resource})
			g.do("issuer missing", "POST", "/api/connections/mcp/webull/start", nil, local)
		}},
		{"mcp/open-endpoint-without-oauth", nil, func(g *goldenRun) {
			f := goldenWebull
			f.open = true
			g.mcp(f)
			g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local)
		}},
		{"mcp/tool-pagination-limit", nil, func(g *goldenRun) {
			f := goldenWebull
			f.open = true
			f.pages = [][]string{{"a"}, {"b"}, {"c"}, {"d"}, {"e"}, {"f"}}
			g.mcp(f)
			g.do("start", "POST", "/api/connections/mcp/webull/start", nil, local)
		}},
		{"mcp/rpc-error-object", nil, func(g *goldenRun) {
			g.reply("POST", "https://agent.robinhood.com/mcp/trading", 200, map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32600}})
			g.do("start", "POST", "/api/connections/mcp/robinhood/start", nil, local)
		}},
		{"aggregators/unconfigured", map[string]string{}, func(g *goldenRun) {
			g.do("providers", "GET", "/api/connections/providers", nil, stranger)
			g.do("snaptrade status", "GET", "/api/connections/snaptrade/status", nil, stranger)
			g.do("plaid status", "GET", "/api/connections/plaid/status", nil, stranger)
			g.do("unknown provider status", "GET", "/api/connections/yodlee/status", nil, stranger)
			g.do("unknown provider start", "POST", "/api/connections/yodlee/start", map[string]any{"broker": "fidelity"}, local)
			g.do("unknown provider disconnect", "POST", "/api/connections/yodlee/disconnect", nil, local)
			g.do("plaid start unconfigured", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
			g.do("snaptrade start unconfigured", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local)
			g.do("plaid resume unconfigured", "POST", "/api/connections/plaid/resume", map[string]any{"broker": "fidelity"}, local)
			g.do("snaptrade disconnect empty", "POST", "/api/connections/snaptrade/disconnect", nil, local)
		}},
		{"aggregators/configured-catalog", goldenEnv(map[string]string{"PLAID_REDIRECT_URI": localOrigin + "/connections"}), func(g *goldenRun) {
			g.do("providers", "GET", "/api/connections/providers", nil, stranger)
			g.do("snaptrade status", "GET", "/api/connections/snaptrade/status", nil, stranger)
			g.do("plaid status", "GET", "/api/connections/plaid/status", nil, stranger)
		}},
		{"aggregators/misconfigured-redirects", goldenEnv(map[string]string{"PLAID_REDIRECT_URI": localOrigin + "/elsewhere", "SNAPTRADE_OAUTH_REDIRECT_URI": "http://127.0.0.1:3000/other", "PLAID_ENV": "development"}), func(g *goldenRun) {
			g.do("providers", "GET", "/api/connections/providers", nil, stranger)
			g.do("snaptrade start", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local)
		}},
		{"aggregators/request-guards", goldenEnv(nil), func(g *goldenRun) {
			g.do("foreign origin", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, goldenReq{origin: "https://evil.example"})
			g.do("invalid json", "POST", "/api/connections/plaid/start", nil, goldenReq{origin: localOrigin, raw: &invalidJSON})
			g.do("unknown broker", "POST", "/api/connections/plaid/start", map[string]any{"broker": "nope"}, local)
			g.do("complete invalid json", "POST", "/api/connections/plaid/complete", nil, goldenReq{origin: localOrigin, cookies: true, raw: &invalidJSON})
			g.do("complete empty token", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": "x"}, local)
			g.do("complete oversized token", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": "x", "publicToken": strings.Repeat("p", 4097)}, local)
			g.do("complete unknown attempt", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": "x", "publicToken": "public"}, local)
			g.do("cancel unknown attempt", "POST", "/api/connections/plaid/cancel", map[string]any{"broker": "fidelity", "attemptId": "x"}, local)
			g.do("cancel invalid json", "POST", "/api/connections/plaid/cancel", nil, goldenReq{origin: localOrigin, cookies: true, raw: &invalidJSON})
		}},
		{"aggregators/no-owner", goldenEnv(map[string]string{"ALLOW_LOCAL_PREVIEW": "false"}), func(g *goldenRun) {
			g.do("start", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
			g.do("status", "GET", "/api/connections/plaid/status", nil, stranger)
		}},
		{"plaid/full", goldenEnv(map[string]string{"PLAID_REDIRECT_URI": localOrigin + "/connections"}), func(g *goldenRun) {
			g.plaid()
			start := g.do("start", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
			id := g.field(start, "attemptId")
			g.do("status awaiting", "GET", "/api/connections/plaid/status", nil, browser)
			g.do("resume", "POST", "/api/connections/plaid/resume", map[string]any{"broker": "fidelity", "attemptId": id}, local)
			g.do("resume wrong broker", "POST", "/api/connections/plaid/resume", map[string]any{"broker": "schwab", "attemptId": id}, local)
			g.do("complete from another browser", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": id, "publicToken": "public"}, goldenReq{origin: localOrigin})
			g.do("complete", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": id, "publicToken": "public"}, local)
			g.do("complete replay", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": id, "publicToken": "public"}, local)
			g.do("status connected", "GET", "/api/connections/plaid/status", nil, browser)
			second := g.do("reconnect start", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
			g.do("reconnect complete replaces item", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": g.field(second, "attemptId"), "publicToken": "public"}, local)
			g.do("disconnect", "POST", "/api/connections/plaid/disconnect", nil, local)
			g.do("status after disconnect", "GET", "/api/connections/plaid/status", nil, browser)
		}},
		{"plaid/start-failures", goldenEnv(nil), func(g *goldenRun) {
			g.reply("POST", plaidBase+"/institutions/search", 200, map[string]any{"institutions": []any{map[string]any{"institution_id": "x", "name": "Fidelity", "products": []string{"investments"}, "connection_availability": "DEGRADED"}}})
			g.do("institution unavailable", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
			g.do("status unavailable", "GET", "/api/connections/plaid/status", nil, browser)
			g.reply("POST", plaidBase+"/institutions/search", 500, map[string]any{})
			g.do("search fails", "POST", "/api/connections/plaid/start", map[string]any{"broker": "schwab"}, local)
			g.do("status error", "GET", "/api/connections/plaid/status", nil, browser)
			g.plaid()
			g.route("POST", plaidBase+"/link/token/create", func(*http.Request, []byte) *http.Response {
				return rawResponse(200, "application/json", oversized(map[string]any{"link_token": "link-sandbox-1"}), nil)
			})
			g.do("oversized link token", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
			g.route("POST", plaidBase+"/link/token/create", func(*http.Request, []byte) *http.Response {
				return rawResponse(302, "text/plain", "", map[string]string{"Location": plaidBase + "/link/token/create-again"})
			})
			g.reply("POST", plaidBase+"/link/token/create-again", 200, map[string]any{"link_token": "link-sandbox-1"})
			g.do("redirect is not followed", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
		}},
		{"plaid/complete-unverified", goldenEnv(nil), func(g *goldenRun) {
			g.plaid()
			g.reply("POST", plaidBase+"/item/get", 200, map[string]any{"item": map[string]any{"item_id": "item-1", "institution_id": "other-institution", "products": []string{"investments"}}})
			id := g.field(g.do("start", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local), "attemptId")
			g.do("complete", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": id, "publicToken": "public"}, local)
			g.do("status", "GET", "/api/connections/plaid/status", nil, browser)
		}},
		{"plaid/cancel-and-expiry", goldenEnv(nil), func(g *goldenRun) {
			g.plaid()
			id := g.field(g.do("start", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local), "attemptId")
			g.do("resume without redirect", "POST", "/api/connections/plaid/resume", map[string]any{"broker": "fidelity", "attemptId": id}, local)
			g.do("cancel", "POST", "/api/connections/plaid/cancel", map[string]any{"broker": "fidelity", "attemptId": id}, local)
			g.do("cancel replay", "POST", "/api/connections/plaid/cancel", map[string]any{"broker": "fidelity", "attemptId": id}, local)
			g.do("start again", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local)
			g.clock = g.clock.Add(11 * time.Minute)
			g.do("status after attempt expiry", "GET", "/api/connections/plaid/status", nil, browser)
			g.clock = g.clock.Add(25 * time.Hour)
			g.do("status after state expiry", "GET", "/api/connections/plaid/status", nil, browser)
		}},
		{"plaid/complete-remove-fails", goldenEnv(nil), func(g *goldenRun) {
			g.plaid()
			g.reply("POST", plaidBase+"/item/remove", 500, map[string]any{})
			id := g.field(g.do("start", "POST", "/api/connections/plaid/start", map[string]any{"broker": "fidelity"}, local), "attemptId")
			g.do("complete", "POST", "/api/connections/plaid/complete", map[string]any{"broker": "fidelity", "attemptId": id, "publicToken": "public"}, local)
			g.do("status error", "GET", "/api/connections/plaid/status", nil, browser)
			// The orphan is not due for a minute, so disconnect stays local; prune retries it later.
			g.do("disconnect", "POST", "/api/connections/plaid/disconnect", nil, local)
			g.do("status", "GET", "/api/connections/plaid/status", nil, browser)
		}},
		{"snaptrade/full", goldenEnv(nil), func(g *goldenRun) {
			g.snaptrade(nil, []any{
				map[string]any{"id": "c1", "brokerage": map[string]any{"slug": "FIDELITY"}, "disabled": false},
				map[string]any{"id": "c2", "brokerage": map[string]any{"slug": "schwab"}, "disabled": true},
				map[string]any{"id": "", "brokerage": map[string]any{"slug": "ETRADE"}, "disabled": false},
			})
			start := g.do("start", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local)
			q := g.authURL(start)
			cb := "/api/connections/snaptrade/callback?state=" + url.QueryEscape(q.Get("state")) + "&code=approved"
			g.do("status awaiting", "GET", "/api/connections/snaptrade/status", nil, browser)
			g.do("callback without binding", "GET", cb, nil, stranger)
			g.do("callback", "GET", cb, nil, browser)
			g.do("callback replay", "GET", cb, nil, browser)
			g.do("status", "GET", "/api/connections/snaptrade/status", nil, browser)
			g.clock = g.clock.Add(2 * time.Hour)
			g.do("status after expiry", "GET", "/api/connections/snaptrade/status", nil, browser)
			g.do("disconnect", "POST", "/api/connections/snaptrade/disconnect", nil, local)
			g.do("status after disconnect", "GET", "/api/connections/snaptrade/status", nil, browser)
		}},
		{"snaptrade/pending-and-metadata-cache", goldenEnv(nil), func(g *goldenRun) {
			g.snaptrade(nil, []any{})
			q := g.authURL(g.do("start", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "webull"}, local))
			g.do("callback", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved", nil, browser)
			g.do("status", "GET", "/api/connections/snaptrade/status", nil, browser)
			q = g.authURL(g.do("start uses cached metadata", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "webull"}, local))
			g.do("callback missing code", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state")), nil, browser)
			q = g.authURL(g.do("start again", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "webull"}, local))
			g.do("callback denied", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state"))+"&error=access_denied", nil, browser)
			g.do("status after denial", "GET", "/api/connections/snaptrade/status", nil, browser)
		}},
		{"snaptrade/grant-failures", goldenEnv(nil), func(g *goldenRun) {
			g.snaptrade(map[string]any{"access_token": "private-access", "refresh_token": "private-refresh", "expires_in": 3600, "token_type": "Bearer", "scope": "read write"}, []any{})
			q := g.authURL(g.do("start", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local))
			g.do("callback broadened scope", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved", nil, browser)
			g.do("status", "GET", "/api/connections/snaptrade/status", nil, browser)
			g.snaptrade(nil, nil)
			g.reply("GET", snapAuths, 500, map[string]any{})
			q = g.authURL(g.do("start again", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local))
			g.do("callback unverified connections revokes", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved", nil, browser)
			g.snaptrade(map[string]any{"access_token": "private-access", "refresh_token": "private-refresh", "expires_in": "3600", "token_type": "Bearer"}, []any{})
			q = g.authURL(g.do("start string expiry", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local))
			g.do("callback string expiry", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved", nil, browser)
		}},
		{"snaptrade/metadata-untrusted", goldenEnv(nil), func(g *goldenRun) {
			g.reply("GET", snapMeta, 200, map[string]any{"issuer": "https://api.snaptrade.com", "authorization_endpoint": "https://dashboard.snaptrade.com/oauth/authorize", "token_endpoint": "https://evil.example/oauth/token", "revocation_endpoint": snapRevoke, "scopes_supported": []string{"read"}, "code_challenge_methods_supported": []string{"S256"}})
			g.do("token endpoint outside origin", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local)
			g.reply("GET", snapMeta, 200, map[string]any{"issuer": "https://api.snaptrade.com", "authorization_endpoint": "https://dashboard.snaptrade.com/oauth/authorize", "token_endpoint": snapToken, "revocation_endpoint": snapRevoke, "scopes_supported": []string{"trade"}, "code_challenge_methods_supported": []string{"S256"}})
			g.do("read scope missing", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local)
			g.route("GET", snapMeta, func(*http.Request, []byte) *http.Response {
				return rawResponse(302, "text/plain", "", map[string]string{"Location": "https://evil.example/meta"})
			})
			g.do("metadata redirect is not followed", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local)
			g.do("status", "GET", "/api/connections/snaptrade/status", nil, browser)
		}},
		{"snaptrade/owner-boundaries", goldenEnv(nil), func(g *goldenRun) {
			g.snaptrade(nil, []any{})
			q := g.authURL(g.do("start as alice", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, goldenReq{origin: localOrigin, user: "alice", cookies: true}))
			cb := "/api/connections/snaptrade/callback?state=" + url.QueryEscape(q.Get("state")) + "&code=approved"
			g.do("callback as bob", "GET", cb, nil, goldenReq{user: "bob", cookies: true})
			g.do("callback as alice", "GET", cb, nil, goldenReq{user: "alice", cookies: true})
			q = g.authURL(g.do("start again", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, goldenReq{origin: localOrigin, user: "alice", cookies: true}))
			g.clock = g.clock.Add(11 * time.Minute)
			g.do("callback after attempt expiry", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved", nil, goldenReq{user: "alice", cookies: true})
		}},
		{"snaptrade/disconnect-unconfirmed", goldenEnv(nil), func(g *goldenRun) {
			g.snaptrade(nil, []any{map[string]any{"id": "c1", "brokerage": map[string]any{"slug": "FIDELITY"}, "disabled": false}})
			q := g.authURL(g.do("start", "POST", "/api/connections/snaptrade/start", map[string]any{"broker": "fidelity"}, local))
			g.do("callback", "GET", "/api/connections/snaptrade/callback?state="+url.QueryEscape(q.Get("state"))+"&code=approved", nil, browser)
			g.reply("POST", snapRevoke, 500, map[string]any{})
			g.do("disconnect", "POST", "/api/connections/snaptrade/disconnect", nil, local)
			g.do("status", "GET", "/api/connections/snaptrade/status", nil, browser)
		}},
	}
}
