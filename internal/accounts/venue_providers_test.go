package accounts

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestVenueMCPReadScopesAndUnknownToolsDenied(t *testing.T) {
	providers := venueMCPProviders()
	if providers["ibkr"].scope != "mcp.read" || len(providers["ibkr"].reads) != 0 {
		t.Fatal("unverified IBKR tools must remain denied")
	}
	p := providers["futu"]
	if p.resource != "https://mcp.futunn.com" || p.scope != "quote:read trade:read" {
		t.Fatal("Futu resource or scopes differ from official metadata")
	}
	for _, name := range []string{"account_funds", "account_positions", "account_authorized_trd_accs", "quote_stock_quote", "quote_history_kline"} {
		if !p.reads[name] {
			t.Fatal("verified query missing", name)
		}
	}
	for _, name := range []string{"trading_order_place", "trading_order_replace", "trading_order_cancel", "trading_order_confirm", "quote_modify_user_security", "sim_trade_input_order", "crypto_account_create_order", "unknown_read_tool"} {
		if p.reads[name] {
			t.Fatal("write or unknown tool allowed", name)
		}
	}
}

func TestFutuMCPNativeOAuthOfficialDiscovery(t *testing.T) {
	const issuer = "https://mcp.futunn.com"
	const protected = issuer + "/.well-known/oauth-protected-resource"
	const auth = "https://webapi.futunn.com/oauth2/authorize/confirm"
	const register = "https://webapi.futunn.com/oauth2/register"
	const token = "https://webapi.futunn.com/oauth2/token"
	var challenge string
	methods := []string{}
	_, mux := fixture(nil, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case protected:
			return response(200, map[string]any{"resource": issuer, "authorization_servers": []string{issuer}, "scopes_supported": strings.Fields("quote:read quote:write trade:read trade:write accid:*")}), nil
		case issuer + "/.well-known/oauth-authorization-server":
			return response(200, map[string]any{"issuer": issuer, "authorization_endpoint": auth, "token_endpoint": token, "registration_endpoint": register, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}}), nil
		case register:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["scope"] != "quote:read trade:read" || body["token_endpoint_auth_method"] != "none" {
				t.Fatal("registration requested more than read access", body)
			}
			return response(201, map[string]any{"client_id": "test-futu-client"}), nil
		case token:
			r.ParseForm()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("resource") != issuer || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				t.Fatal("token resource/PKCE mismatch")
			}
			return response(200, map[string]any{"access_token": "test-futu-token", "token_type": "Bearer", "expires_in": 7200}), nil
		case issuer + "/mcp":
			if r.Header.Get("Authorization") == "" {
				out := response(401, nil)
				out.Header.Set("WWW-Authenticate", `Bearer resource_metadata="`+protected+`"`)
				return out, nil
			}
			if r.Header.Get("Authorization") != "Bearer test-futu-token" {
				t.Fatal("invalid test authorization")
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			method := core.String(body["method"])
			methods = append(methods, method)
			switch method {
			case "initialize":
				return response(200, map[string]any{"jsonrpc": "2.0", "id": body["id"], "result": map[string]any{"protocolVersion": "2025-11-25"}}), nil
			case "notifications/initialized":
				return response(202, nil), nil
			case "tools/list":
				return response(200, map[string]any{"jsonrpc": "2.0", "id": body["id"], "result": map[string]any{"tools": []any{map[string]any{"name": "account_positions"}, map[string]any{"name": "trading_order_place", "annotations": map[string]any{"readOnlyHint": true}}, map[string]any{"name": "unknown_read_tool"}}}}), nil
			}
		}
		t.Fatal("unexpected provider request", r.Method, r.URL)
		return nil, nil
	})
	start := invoke(mux, "POST", "/api/connections/mcp/futu/start", nil, "", "", localOrigin)
	b := decoded(t, start)
	if start.Code != 200 || b["status"] != "authorization_required" {
		t.Fatal(start.Code, b)
	}
	authorize, err := url.Parse(core.String(b["authorizationUrl"]))
	if err != nil || authorize.Scheme+"://"+authorize.Host+authorize.Path != auth || authorize.Query().Get("scope") != "quote:read trade:read" || authorize.Query().Get("resource") != issuer {
		t.Fatal("authorization mismatch", authorize, err)
	}
	challenge = authorize.Query().Get("code_challenge")
	callback := "/api/connections/mcp/callback?state=" + url.QueryEscape(authorize.Query().Get("state")) + "&code=test-approved&iss=" + url.QueryEscape(issuer)
	completed := invoke(mux, "GET", callback, nil, cookiesFrom(start), "", "")
	if !strings.Contains(completed.Header().Get("Location"), "mcp=connected") {
		t.Fatal(completed.Header(), completed.Body.String())
	}
	status := decoded(t, invoke(mux, "GET", "/api/connections/mcp/futu/status", nil, cookiesFrom(start), "", ""))
	if status["status"] != "connected" || status["toolCount"] != float64(1) || strings.Join(methods, ",") != "initialize,notifications/initialized,tools/list" {
		t.Fatal(status, methods)
	}
}

func TestIBKRMCPOfficialChallengeAndReadScope(t *testing.T) {
	const issuer = "https://api.ibkr.com"
	const endpoint = issuer + "/v1/api/mcp-public"
	const protected = endpoint + "/.well-known/oauth-protected-resource"
	_, mux := fixture(nil, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case endpoint:
			out := response(401, nil)
			out.Header.Set("WWW-Authenticate", `Bearer resource_metadata="`+protected+`"`)
			return out, nil
		case protected:
			return response(200, map[string]any{"resource": endpoint, "authorization_servers": []string{issuer}, "scopes_supported": strings.Fields("mcp.read mcp.write mcp.orders.submit")}), nil
		case issuer + "/.well-known/oauth-authorization-server":
			return response(200, map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/oauth2/authorize", "token_endpoint": issuer + "/oauth2/api/v1/token", "registration_endpoint": issuer + "/oauth2/register", "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post", "private_key_jwt"}}), nil
		case issuer + "/oauth2/register":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["scope"] != "mcp.read" || body["token_endpoint_auth_method"] != "none" {
				t.Fatal("IBKR registration requested non-read access", body)
			}
			return response(201, map[string]any{"client_id": "test-ibkr-client"}), nil
		}
		t.Fatal("unexpected IBKR discovery request", r.Method, r.URL)
		return nil, nil
	})
	start := invoke(mux, "POST", "/api/connections/mcp/ibkr/start", nil, "", "", localOrigin)
	body := decoded(t, start)
	if start.Code != 200 || body["status"] != "authorization_required" {
		t.Fatal(start.Code, body)
	}
	auth, err := url.Parse(core.String(body["authorizationUrl"]))
	if err != nil || auth.Scheme+"://"+auth.Host+auth.Path != issuer+"/oauth2/authorize" || auth.Query().Get("scope") != "mcp.read" || auth.Query().Get("resource") != endpoint || auth.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("IBKR authorization differs from verified metadata", auth, err)
	}
}
