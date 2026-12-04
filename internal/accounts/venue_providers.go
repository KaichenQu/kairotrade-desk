package accounts

// venueMCPProviders pins official hosted endpoints and verified read tools.
// Discovery metadata was checked without credentials on 2026-10-17.
func venueMCPProviders() map[string]mcpProvider {
	return map[string]mcpProvider{
		"ibkr": {
			endpoint: "https://api.ibkr.com/v1/api/mcp-public",
			domains:  []string{"ibkr.com"},
			scope:    "mcp.read",
			// IBKR does not publish tool names before authorization. Keep unknown tools denied.
			// https://portal.interactivebrokers.com/en/trading/ai-integrations.php
			reads: reads(""),
		},
		"futu": {
			endpoint: "https://mcp.futunn.com/mcp",
			domains:  []string{"futunn.com"},
			resource: "https://mcp.futunn.com",
			scope:    "quote:read trade:read",
			// Exact apiIds from the official documentation's public tool catalog:
			// https://open.futunn.com/api/biz/mcp/tools?lang=en-us
			// https://open.futunn.com/mcp-docs/authentication
			reads: reads(`account_authorized_trd_accs account_funds account_positions
				account_orders_active account_orders_history account_orders_detail
				account_order_fills_today account_fills_history account_trading_info
				quote_market_state quote_order_book quote_market_snapshot quote_stock_basicinfo
				quote_stock_quote quote_trading_days quote_user_security quote_user_security_group
				quote_cur_kline quote_history_kline quote_option_chain quote_option_expiration_date
				quote_option_volatility quote_company_profile quote_financials_statements
				quote_capital_distribution quote_capital_flow quote_capital_flow_history
				quote_daily_short_volume quote_short_interest`),
		},
	}
}
