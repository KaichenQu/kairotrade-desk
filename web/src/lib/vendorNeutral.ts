// Outlets and data providers: a name of theirs at the edge of a line is a credit.
const OUTLETS = /\b(?:Finnhub|Yahoo(?: Finance)?|Quiver(?: Quantitative|Quant)?|Alpaca|SnapTrade|Reuters|CNBC|TradingView|Forex ?Factory|Kalshi|Polymarket|StockTwits|Reddit|AI-Trader|ai4trade)\b|雅虎财经|路透社?/gi;
// Agencies are also the subject of stories ("SEC: new rule", "the Commission (SEC) said"). Capitals only, so "30 sec" and "Fred Smith" never match.
const AGENCIES = /\b(?:SEC(?: EDGAR)?|EDGAR|BLS|CFTC|FINRA|FRED)\b|美国证券交易委员会|美国劳工统计局|商品期货交易委员会/g;

// Body text (headlines, summaries, answers, quotes) keeps a regulator or company named in the story; only links and credit lines go.
const LINK = /(?:https?:\/\/|www\.)[^\s<>"'`]+/gi;
const SOURCE_NOTE = /\s*[（(]\s*(?:Sources?|来源|数据来源|消息来源)\s*[:：][^)）]*[)）]|(?:^|(?<=[。.!?！？]))\s*(?:Sources?|来源|数据来源|消息来源)\s*[:：][^\n]*$/gm;
const trailing = (names: RegExp) => `(?:\\s*[—–]+|\\s+-|\\s+via)\\s*(?:${names.source})(?=\\s*(?:$|[.,;:!?。，；：！？)）]))`;
// An outlet is credited by a leading "Name:", a "(Name)" or a trailing "— Name" / "via Name"; an agency only by the trailing forms.
const OUTLET_CREDIT = new RegExp(`^\\s*(?:${OUTLETS.source})\\s*[:：]\\s*|\\s*[（(]\\s*(?:${OUTLETS.source})\\s*[)）]|${trailing(OUTLETS)}`, "gim");
const AGENCY_CREDIT = new RegExp(trailing(AGENCIES), "gm");

export function withoutAttribution(text: string): string {
  return text.replace(LINK, "").replace(SOURCE_NOTE, "").replace(OUTLET_CREDIT, "").replace(AGENCY_CREDIT, "");
}

// Source labels (agent names, authors, status lines) lose every provider name.
export function neutralLabel(label: string, fallback: string): string {
  return label.replace(OUTLETS, "").replace(AGENCIES, "").replace(/^[\s:：·–-]+/, "").trim() || fallback;
}
