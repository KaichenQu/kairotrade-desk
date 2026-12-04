package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestCallMCPToolEnforcesPinnedReadsBeforeAnyRequest(t *testing.T) {
	calls := []map[string]any{}
	s, _ := fixture(nil, func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.String() != "https://api.webull.com/mcp" || r.Header.Get("Authorization") != "Bearer private-tool-token" || r.Header.Get("Mcp-Session-Id") != "session-1" {
			t.Fatal("tool call left the pinned, authorised session", r.URL, r.Header)
		}
		calls = append(calls, body)
		return response(200, map[string]any{"jsonrpc": "2.0", "id": body["id"], "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "positions"}}}}), nil
	})
	clock := time.Unix(2_000_000_000, 0)
	s.now = func() time.Time { return clock }
	connect := func(owner, broker string, status authState, tools ...string) {
		s.mcp[owner+":"+broker] = &mcpEntry{key: owner + ":" + broker, owner: owner, broker: broker, status: status, active: true, tools: tools, transportSession: "session-1", tokenSaved: clock, tokens: map[string]any{"access_token": "private-tool-token", "expires_in": json.Number("3600")}}
	}
	connect("user:alice", "webull", stateConnected, "get_account_positions")
	connect("user:alice", "ibkr", stateConnected)
	connect("user:carol", "webull", stateToolsUnverified)
	// Even a session whose stored tool list was somehow widened cannot call outside the pins.
	connect("user:dave", "webull", stateConnected, "place_order", "get_account_positions")
	for _, tc := range []struct {
		name, owner, broker, tool string
		want                      error
	}{
		{"write tool offered by the server is refused", "user:alice", "webull", "place_order", errMCPToolNotPinned},
		{"write tool in a widened session list is refused", "user:dave", "webull", "place_order", errMCPToolNotPinned},
		{"unknown tool is refused", "user:alice", "webull", "get_everything", errMCPToolNotPinned},
		{"pinned read the server did not offer is refused", "user:alice", "webull", "get_account_balance", errMCPToolNotPinned},
		{"IBKR has no verified tool", "user:alice", "ibkr", "get_positions", errMCPToolNotPinned},
		{"another owner's connection is not used", "user:bob", "webull", "get_account_positions", errMCPNotConnected},
		{"connection under tool review is not used", "user:carol", "webull", "get_account_positions", errMCPNotConnected},
		{"unknown broker", "user:alice", "nope", "get_account_positions", errMCPToolNotPinned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.callMCPTool(context.Background(), tc.owner, tc.broker, tc.tool, nil); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	if len(calls) != 0 {
		t.Fatal("a refused tool reached the provider", calls)
	}
	result, err := s.callMCPTool(context.Background(), "user:alice", "webull", "get_account_positions", map[string]any{"account_id": "a1"})
	if err != nil || len(result["content"].([]any)) != 1 {
		t.Fatal(result, err)
	}
	params, _ := calls[0]["params"].(map[string]any)
	if len(calls) != 1 || calls[0]["method"] != "tools/call" || params["name"] != "get_account_positions" || params["arguments"].(map[string]any)["account_id"] != "a1" {
		t.Fatal("unexpected tool call", calls)
	}
	clock = clock.Add(2 * time.Hour)
	if _, err := s.callMCPTool(context.Background(), "user:alice", "webull", "get_account_positions", nil); !errors.Is(err, errMCPNotConnected) || len(calls) != 1 {
		t.Fatal("expired token was used", err)
	}
}

// Disconnecting must drop stored credentials from memory, not only hide them.
func TestDisconnectWipesStoredCredentials(t *testing.T) {
	s, mux := fixture(aggregateEnv(), func(r *http.Request) (*http.Response, error) {
		return response(200, map[string]any{}), nil
	})
	e := &mcpEntry{key: "user:alice:webull", owner: "user:alice", broker: "webull", status: stateConnected, active: true, verifier: "private-verifier", authorizationURL: "https://passport.webull.com/x", tokens: map[string]any{"access_token": "private-token"}, registration: map[string]any{"client_id": "c"}, metadata: map[string]any{"issuer": "i"}}
	s.mcp[e.key] = e
	s.pending["state"] = e
	if w := invoke(mux, "POST", "/api/connections/mcp/webull/disconnect", nil, "", "alice", localOrigin); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if e.tokens != nil || e.registration != nil || e.metadata != nil || e.verifier != "" || e.authorizationURL != "" || e.active || len(s.mcp) != 0 || len(s.pending) != 0 {
		t.Fatal("MCP credentials survived disconnect")
	}
	s.aggregates["user:alice:plaid"] = &aggregateState{generation: "g", items: map[string]plaidItem{"fidelity": {"item"}}, statuses: map[string]brokerState{"fidelity": {stateConnected, 1}}, expires: s.now().Add(time.Hour)}
	s.aggregates["user:alice:snaptrade"] = &aggregateState{generation: "g", items: map[string]plaidItem{}, statuses: map[string]brokerState{}, expires: s.now().Add(time.Hour), tokens: &aggregateTokens{"private-access", "private-refresh", s.now().Add(time.Hour)}}
	s.discovery = map[string]any{"revocation_endpoint": "https://api.snaptrade.com/oauth/revoke"}
	for _, p := range []string{"plaid", "snaptrade"} {
		if w := invoke(mux, "POST", "/api/connections/"+p+"/disconnect", nil, "", "alice", localOrigin); w.Code != 200 {
			t.Fatal(p, w.Code, w.Body.String())
		}
	}
	if len(s.aggregates) != 0 {
		t.Fatal("aggregator credentials survived disconnect")
	}
}
