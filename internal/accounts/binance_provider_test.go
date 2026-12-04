package accounts

import (
	"net/http"
	"testing"
)

func TestBinanceUnverifiedPublicCatalogDeniesAllTools(t *testing.T) {
	p := binanceMCPProvider()
	if !p.publicData || p.scope != "" || len(p.reads) != 0 {
		t.Fatal("public-only provider must not infer an OAuth scope or tool permission")
	}
	// None of these candidate names was returned by a verified public catalog.
	// This also denies account reads, even if a server labels them read-only.
	for _, name := range []string{
		"get_account", "get_account_balance", "get_positions", "get_orders",
		"create_order", "cancel_order", "withdraw", "transfer", "earn_subscribe",
		"get_ticker", "get_order_book", "get_klines", "unknown_read_tool",
	} {
		if p.reads[name] {
			t.Fatalf("unverified Binance tool allowed: %s", name)
		}
	}
	if p.endpoint != "https://agent.binance.com/mcp/agentic" || p.resource != p.endpoint || len(p.extraURLs) != 0 {
		t.Fatal("provider must pin the official public resource without auxiliary auth hosts")
	}
}

func TestBinancePublicOnlyStartNeverBeginsAccountAuthorization(t *testing.T) {
	calls := 0
	_, mux := fixture(nil, func(*http.Request) (*http.Response, error) {
		calls++
		return response(500, nil), nil
	})
	status := invoke(mux, "GET", "/api/connections/mcp/binance/status", nil, "", "", "")
	body := decoded(t, status)
	if status.Code != 200 || body["status"] != "unconfigured" || body["configured"] != false || body["mode"] != "public-data" || body["toolCount"] != float64(0) {
		t.Fatal("unverified gateway advertised as available", status.Code, body)
	}
	for _, user := range []string{"", "alice"} {
		start := invoke(mux, "POST", "/api/connections/mcp/binance/start", nil, "", user, localOrigin)
		body = decoded(t, start)
		if start.Code != 503 || body["code"] != "MCP_PUBLIC_AUTH_REQUIRED" || body["authorizationUrl"] != nil || len(start.Result().Cookies()) != 0 {
			t.Fatal("public-only request entered account authorization", start.Code, body)
		}
	}
	if calls != 0 {
		t.Fatal("public-only guard performed provider discovery or registration")
	}
}
