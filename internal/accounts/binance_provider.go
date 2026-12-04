package accounts

// binanceMCPProvider is public-market-only. Anonymous metadata probes on
// 2026-10-17 returned 401 and exposed no public-only scope or tool catalog.
// Keep all tools denied until their exact public schemas can be verified:
// https://developers.binance.com/en/docs/agent-native/mcp-server/agentic
func binanceMCPProvider() mcpProvider {
	return mcpProvider{
		endpoint:   "https://agent.binance.com/mcp/agentic",
		domains:    []string{"binance.com"},
		resource:   "https://agent.binance.com/mcp/agentic",
		publicData: true,
		reads:      map[string]bool{},
	}
}
