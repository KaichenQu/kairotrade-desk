package accounts

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestMCPAuthorizedUnknownToolsRemainDisabled(t *testing.T) {
	calls := 0
	s, mux := fixture(nil, func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.Header.Get("Authorization") != "Bearer private-test-token" {
			t.Fatal("missing authorization")
		}
		switch body["method"] {
		case "initialize":
			return response(200, map[string]any{"jsonrpc": "2.0", "id": body["id"], "result": map[string]any{"protocolVersion": "2025-11-25"}}), nil
		case "notifications/initialized":
			return response(202, nil), nil
		case "tools/list":
			return response(200, map[string]any{"jsonrpc": "2.0", "id": body["id"], "result": map[string]any{"tools": []any{
				map[string]any{"name": "unknown_account_query", "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "submit_order", "annotations": map[string]any{"readOnlyHint": true}},
			}}}), nil
		}
		t.Fatal("unexpected account operation", body["method"])
		return nil, nil
	})
	e := &mcpEntry{key: "user:alice:ibkr", owner: "user:alice", broker: "ibkr", active: true, tokens: map[string]any{"access_token": "private-test-token"}}
	s.mcp[e.key] = e
	if err := s.verifyMCP(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if e.status != "tools_unverified" || len(e.tools) != 0 || len(e.discoveredTools) != 2 {
		t.Fatal("unknown tools enabled or authorization discarded", e.status, e.tools)
	}
	w := invoke(mux, "GET", "/api/connections/mcp/ibkr/status", nil, "", "alice", "")
	out := decoded(t, w)
	if out["status"] != "tools_unverified" || out["toolCount"] != float64(0) || len(core.Array(out["discoveredTools"])) != 2 || strings.Contains(w.Body.String(), "private-test-token") {
		t.Fatal("review status or credential boundary", w.Body.String())
	}
	start := invoke(mux, "POST", "/api/connections/mcp/ibkr/start", nil, "", "alice", localOrigin)
	if start.Code != 200 || decoded(t, start)["status"] != "tools_unverified" || calls != 3 {
		t.Fatal("review state recreated OAuth registration", calls, start.Body.String())
	}
	disconnect := invoke(mux, "POST", "/api/connections/mcp/ibkr/disconnect", nil, "", "alice", localOrigin)
	if decoded(t, disconnect)["status"] != "disconnected" || len(s.mcp) != 0 {
		t.Fatal("review authorization not cleared")
	}
}
