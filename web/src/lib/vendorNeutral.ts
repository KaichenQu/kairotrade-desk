// Upstream text and legacy answers may include attribution in otherwise useful content.
export const VENDOR = /\b(?:Finnhub|Yahoo(?: Finance)?|Quiver(?: Quantitative|Quant)?|SEC(?: EDGAR)?|EDGAR|BLS|CFTC|FINRA|FRED|Alpaca|SnapTrade|Reuters|CNBC|TradingView|Forex ?Factory|Kalshi|Polymarket|StockTwits|Reddit|AI-Trader|ai4trade)\b|雅虎财经|路透社?|美国证券交易委员会|美国劳工统计局|商品期货交易委员会/gi;

export function withoutProviderNames(text: string): string {
  return text.replace(VENDOR, "");
}

export function neutralLabel(label: string, fallback: string): string {
  return withoutProviderNames(label).replace(/^[\s:：·–-]+/, "").trim() || fallback;
}
