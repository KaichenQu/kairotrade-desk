import { ui } from "../i18n";

export interface Broker {
  id: string;
  name: string;
  logo: string;
  category: string;
  note?: string;
  monogram?: string;
  mcp?: string;
  localMcp?: string;
  localPlan?: {
    command: string;
    capabilities: string;
    setup: string;
  };
  mcpMode?: "read-only" | "public-data";
  mcpPlan?: {
    auth: string;
    capabilities: string;
    requirement: string;
  };
}

export const BROKERS: Broker[] = [
  {
    id: "robinhood",
    name: "Robinhood",
    logo: "robinhood.png",
    get category() { return ui("美股", "US stocks"); },
    mcp: "https://agent.robinhood.com/mcp/trading",
  },
  {
    id: "webull",
    name: "Webull",
    logo: "webull.png",
    get category() { return ui("美股", "US stocks"); },
    mcp: "https://api.webull.com/mcp",
  },
  {
    id: "fidelity",
    name: "Fidelity",
    logo: "fidelity.png",
    get category() { return ui("美股", "US stocks"); },
  },
  {
    id: "schwab",
    name: "Charles Schwab",
    logo: "schwab.png",
    get category() { return ui("美股", "US stocks"); },
    get note() { return ui("部分产品需先取得平台接入权限", "Some products need platform access first"); },
  },
  {
    id: "ibkr",
    name: "Interactive Brokers",
    mcp: "https://api.ibkr.com/v1/api/mcp-public",
    mcpPlan: {
      get auth() { return ui("使用 IBKR 账户登录并明确同意授权，无需共享密码或 API 密钥。", "Sign in with your IBKR account and consent explicitly; no password or API key is shared."); },
      get capabilities() { return ui("读取官方开放的账户与行情数据，工作台禁用下单和写入工具。", "Reads the account and market data the official service exposes; the workspace disables order and write tools."); },
      get requirement() { return ui("服务端识别官方授权方式并申请读取权限，账户能否使用由 IBKR 决定。", "The server discovers the official authorization method and requests read access; account availability is decided by IBKR."); },
    },
    logo: "ibkr.png",
    get category() { return ui("全球市场", "Global markets"); },
    get note() { return ui("先在 IBKR 页面准备查询 ID 和 Token", "Prepare a query ID and token on the IBKR page first"); },
  },
  {
    id: "etrade",
    name: "E*TRADE",
    logo: "etrade.png",
    get category() { return ui("美股", "US stocks"); },
  },
  {
    id: "vanguard",
    name: "Vanguard",
    logo: "vanguard.ico",
    get category() { return ui("基金", "Funds"); },
  },
  {
    id: "tastytrade",
    name: "tastytrade",
    logo: "tastytrade.png",
    get category() { return ui("期权与期货", "Options & futures"); },
  },
  {
    id: "alpaca",
    name: "Alpaca",
    logo: "alpaca.png",
    get category() { return ui("开发者账户", "Developer accounts"); },
    localMcp: "https://github.com/alpacahq/alpaca-mcp-server",
    localPlan: {
      command: "uvx alpaca-mcp-server",
      get capabilities() { return ui("美股、期权与加密资产数据，权限取决于本机配置。", "US stock, options and crypto data; permissions depend on the local setup."); },
      get setup() { return ui("需在本机配置 Alpaca API 访问权限，由本地 MCP 客户端管理进程。", "Set up Alpaca API access locally; the local MCP client manages the process."); },
    },
  },
];
export const SNAPTRADE_MCP: Broker = {
  id: "snaptrade",
  name: "SnapTrade",
  logo: "snaptrade.png",
  get category() { return ui("多券商数据服务", "Multi-broker data service"); },
  mcp: "https://mcp.snaptrade.com/mcp",
};
export const ADDITIONAL_MCP_BROKERS: Broker[] = [
  {
    id: "okx",
    name: "OKX",
    logo: "okx.png",
    get category() { return ui("加密资产", "Crypto"); },
    localMcp: "https://github.com/okx/agent-trade-kit",
    localPlan: {
      command: "okx-trade-mcp --modules market --read-only",
      get capabilities() { return ui("价格、订单簿、K 线与资金费率。", "Prices, order books, candlesticks and funding rates."); },
      get setup() { return ui("官方包安装后，在本地 MCP 客户端中使用此命令，只载入 market 模块并开启只读限制。", "After installing the official package, use this command in a local MCP client to load only the market module in read-only mode."); },
    },
  },
  {
    id: "bybit",
    name: "Bybit",
    logo: "bybit.svg",
    get category() { return ui("加密资产", "Crypto"); },
    localMcp: "https://github.com/bybit-exchange/trading-mcp",
    localPlan: {
      command: "npx bybit-official-trading-server@latest",
      get capabilities() { return ui("价格、订单簿、K 线与期权市场数据。", "Prices, order books, candlesticks and options market data."); },
      get setup() { return ui("仅使用公共行情时不配置 API 密钥。官方服务也包含交易工具，需在本地客户端限制可用工具与权限。", "Do not configure an API key when using public market data only. The official service also includes trading tools; limit the available tools and permissions in the local client."); },
    },
  },
  {
    id: "futu",
    get name() { return ui("富途", "Futu"); },
    logo: "futu.png",
    get category() { return ui("多市场证券", "Multi-market securities"); },
    mcp: "https://mcp.futunn.com/mcp",
    mcpPlan: {
      get auth() { return ui("OAuth 2.1 授权，无需 API 密钥或本地 OpenD。", "OAuth 2.1 authorization; no API key or local OpenD needed."); },
      get capabilities() { return ui("行情与交易数据读取。只读方案使用 quote:read、trade:read，不启用写入权限。", "Reads market and trading data. The read-only plan uses quote:read and trade:read and does not enable write access."); },
      get requirement() { return ui("服务端识别官方授权方式，仅申请行情与交易数据读取权限。", "The server discovers the official authorization method and requests read access to market and trading data only."); },
    },
  },
  {
    id: "binance",
    name: "Binance",
    logo: "binance.png",
    get category() { return ui("加密资产", "Crypto"); },
    mcp: "https://agent.binance.com/mcp/agentic",
    mcpMode: "public-data",
    mcpPlan: {
      get auth() { return ui("仅连接公共行情；若官方网关要求授权即停止，不请求账户权限。", "Connects to public market data only; if the official gateway requires authorization, this flow stops and does not request account access."); },
      get capabilities() { return ui("只接受公开市场行情工具，不启用账户与交易工具。", "Accepts public market data tools only; account and trading tools are not enabled."); },
      get requirement() { return ui("当前官方网关拒绝免授权访问，工作台不会转为账户登录。", "The official gateway currently rejects access without authorization; the workspace will not switch to account sign-in."); },
    },
  },
];
