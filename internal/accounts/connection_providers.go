package accounts

import (
	"context"
	"net/http"
	"strings"
)

// providerKind separates per-broker remote MCP servers from aggregators that
// front many brokers behind one authorization.
type providerKind string

const (
	kindRemoteMCP  providerKind = "mcp"
	kindAggregator providerKind = "aggregator"
)

// authFlow names how a provider proves read access. All flows report their
// progress through the shared authState machine.
type authFlow string

const (
	flowMCPOAuth  authFlow = "mcp-oauth"  // protected-resource discovery, dynamic client registration, PKCE, pinned tools
	flowMCPPublic authFlow = "mcp-public" // public market data only; never starts account authorization
	flowNone      authFlow = "none"       // listed, but no verified hosted endpoint exists
	flowOAuthPKCE authFlow = "oauth-pkce" // static client, PKCE, callback bound to a browser cookie
	flowLink      authFlow = "link"       // hosted Link widget; the browser hands back a public token
)

// mcpProvider pins a remote MCP endpoint: every URL the flow may contact must
// sit under domains (or match extraURLs exactly), and only reads are callable.
type mcpProvider struct {
	endpoint   string
	domains    []string
	scope      string
	reads      map[string]bool
	resource   string
	extraURLs  []string
	publicData bool
}

// aggregatorFlow holds an aggregator's flow-specific steps and how its stored
// grant shows in the status JSON.
type aggregatorFlow struct {
	mode             string
	ready            func(*Service) bool
	start            func(*Service, http.ResponseWriter, *http.Request, startAttempt)
	revoke           func(*Service, context.Context, *aggregateState, revocation) error
	manageURL        string // offered once a grant is stored
	grantExpires     bool   // an expired stored grant turns every broker row into reconnect_required
	settlesAbandoned bool   // an abandoned attempt settles its row; otherwise the row keeps awaiting the user
}

type connectionProvider struct {
	id, name string
	kind     providerKind
	flow     authFlow
	mcp      mcpProvider     // kindRemoteMCP
	agg      *aggregatorFlow // kindAggregator
}

func reads(s string) map[string]bool {
	m := map[string]bool{}
	for _, v := range strings.Fields(s) {
		m[v] = true
	}
	return m
}

// connectionProviders is the one registry of connection providers. A provider
// on an existing flow is one entry; aggregators list in the order the
// providers endpoint returns them.
var connectionProviders = []connectionProvider{
	{id: "snaptrade", name: "SnapTrade", kind: kindAggregator, flow: flowOAuthPKCE, agg: &aggregatorFlow{
		mode:  "oauth",
		ready: (*Service).snapReady, start: (*Service).startSnapTrade, revoke: (*Service).revokeSnapTrade,
		manageURL: "https://dashboard.snaptrade.com/home", grantExpires: true,
	}},
	{id: "plaid", name: "Plaid", kind: kindAggregator, flow: flowLink, agg: &aggregatorFlow{
		mode:  "link",
		ready: (*Service).plaidReady, start: (*Service).startPlaid, revoke: (*Service).revokePlaid,
		settlesAbandoned: true,
	}},
	{id: "robinhood", kind: kindRemoteMCP, flow: flowMCPOAuth, mcp: mcpProvider{endpoint: "https://agent.robinhood.com/mcp/trading", domains: []string{"robinhood.com"}, reads: reads(`get_accounts get_portfolio get_equity_quotes get_equity_historicals get_equity_fundamentals get_financials get_equity_news get_equity_analyst_ratings get_earnings_results get_earnings_calendar get_equity_technical_indicators get_equity_positions get_equity_orders get_watchlists get_watchlist_items get_option_chains get_option_historicals get_option_instruments get_option_quotes get_option_positions get_option_orders get_trade_approval_setting`)}},
	{id: "webull", kind: kindRemoteMCP, flow: flowMCPOAuth, mcp: mcpProvider{endpoint: "https://api.webull.com/mcp", domains: []string{"webull.com"}, scope: "account:read order:read market:read instrument:read", resource: "https://api.webull.com", extraURLs: []string{"https://u1suserauth.webullfintech.com/api/userauth/oauth/token/token", "https://u1suserauth.webullfintech.com/api/userauth/oauth/client/register"}, reads: reads(`get_account_list get_account_balance get_account_positions get_account_authorization get_order_history get_open_orders get_order_detail get_stock_bars get_stock_bars_single get_stock_snapshot get_stock_quotes get_stock_tick get_instruments get_company_profile get_analyst_rating get_analyst_target_price get_stock_filings get_stock_earnings_calendar get_income_statement get_balance_sheet get_cash_flow get_watchlists get_watchlist_instruments`)}},
	{id: "snaptrade", kind: kindRemoteMCP, flow: flowMCPOAuth, mcp: mcpProvider{endpoint: "https://mcp.snaptrade.com/mcp", domains: []string{"snaptrade.com"}, scope: "read", reads: reads(`Connections_listBrokerageAuthorizations Connections_listBrokerageAuthorizationAccounts AccountInformation_getUserAccountDetails AccountInformation_getUserAccountBalance AccountInformation_getAllAccountPositions AccountInformation_getAccountBalanceHistory AccountInformation_getUserAccountOrdersV2 AccountInformation_getUserAccountRecentOrdersV2 AccountInformation_getUserAccountOrderDetailV2 AccountInformation_getAccountActivities ReferenceData_listAllCurrencies ReferenceData_listAllCurrenciesRates ReferenceData_getCurrencyExchangeRatePair ReferenceData_getSecurityTypes ReferenceData_getStockExchanges ReferenceData_getPartnerInfo list_supported_brokerages`)}},
	{id: "alpaca", kind: kindRemoteMCP, flow: flowNone},
	{id: "ibkr", kind: kindRemoteMCP, flow: flowMCPOAuth, mcp: venueMCPProviders()["ibkr"]},
	{id: "futu", kind: kindRemoteMCP, flow: flowMCPOAuth, mcp: venueMCPProviders()["futu"]},
	{id: "binance", kind: kindRemoteMCP, flow: flowMCPPublic, mcp: binanceMCPProvider()},
}

var mcpProviders = func() map[string]mcpProvider {
	providers := map[string]mcpProvider{}
	for _, p := range connectionProviders {
		if p.kind == kindRemoteMCP {
			providers[p.id] = p.mcp
		}
	}
	return providers
}()

func aggregator(id string) *connectionProvider {
	for i := range connectionProviders {
		if p := &connectionProviders[i]; p.kind == kindAggregator && p.id == id {
			return p
		}
	}
	return nil
}

func aggregators() []*connectionProvider {
	out := []*connectionProvider{}
	for i := range connectionProviders {
		if connectionProviders[i].kind == kindAggregator {
			out = append(out, &connectionProviders[i])
		}
	}
	return out
}
