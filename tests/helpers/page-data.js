// Data for the page-width checks: the shapes the specs for each page already use (agent-watch, disclosures, journal,
// trade-plan, connections, markets), so a page is measured with rows, tiles and cards in it rather than empty states.
const { disclosureInsights } = require('./disclosure-insights');

const AT = '2026-10-24T00:00:04Z';
const hash = s => [...s].reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7);
const PRICE = { SPY: 600.12, QQQ: 512.4, DIA: 432.1, IWM: 218.47, NVDA: 182.3, AAPL: 226.5, MSFT: 503.49, AMZN: 241.6, TSLA: 412.1, META: 712.8 };
const priceOf = s => PRICE[s] ?? 20 + (hash(s) % 900);
const quote = s => { const p = priceOf(s), chg = ((hash(s + 'c') % 600) - 300) / 100; return { exchange: 'NASDAQ', price: p, prevClose: +(p / (1 + chg / 100)).toFixed(2), changePct: chg, asOf: AT }; };
const spark = (s, n = 40) => { const p = priceOf(s), end = Date.parse(AT) / 1000; return { timestamp: Array.from({ length: n }, (_, i) => end - (n - i) * 300), close: Array.from({ length: n }, (_, i) => +(p * (1 + Math.sin((i + hash(s) % 7) / 4) * 0.01)).toFixed(2)), previousClose: quote(s).prevClose }; };
const symbolsOf = route => (new URL(route.request().url()).searchParams.get('symbols') || '').split(',').filter(Boolean);
const SECTORS = [['technology', '科技', 'Technology', 'XLK'], ['financials', '金融', 'Financials', 'XLF'], ['health', '医疗', 'Health Care', 'XLV'], ['energy', '能源', 'Energy', 'XLE'], ['industrials', '工业', 'Industrials', 'XLI'], ['staples', '必需消费', 'Consumer Staples', 'XLP'], ['discretionary', '可选消费', 'Consumer Discretionary', 'XLY'], ['utilities', '公用事业', 'Utilities', 'XLU'], ['materials', '材料', 'Materials', 'XLB'], ['realestate', '房地产', 'Real Estate', 'XLRE'], ['communication', '通信', 'Communication', 'XLC']]
  .map(([id, label, labelEn, ticker], i) => ({ id, label, labelEn, ticker, price: 50 + i * 17, changePct: ((i * 37) % 7) - 3 + 0.25, asOf: AT, status: 'ready', provenance: { id: 'yahoo', label: 'Yahoo Finance' } }));
const macro = { status: 'ready', asOf: '2026-09', fetchedAt: AT, source: { id: 'bls', label: 'BLS', url: 'https://www.bls.gov/cpi/' }, items: [
  { id: 'cpi-yoy', value: 2.4, unit: '%', period: '2026-09' }, { id: 'core-cpi-yoy', value: 2.9, unit: '%', period: '2026-09' }, { id: 'unemployment', value: 4.1, unit: '%', period: '2026-09' }, { id: 'payrolls', value: 14.2, unit: '万人', period: '2026-09' }, { id: 'wages-yoy', value: 3.8, unit: '%', period: '2026-09' }, { id: 'ppi-yoy', value: 2.1, unit: '%', period: '2026-09' }] };
const news = { translationStatus: 'translated', articles: Array.from({ length: 12 }, (_, i) => ({ id: String(i), title: '市场快讯 ' + (i + 1) + ' 美股科技板块午后走强', description: '半导体板块成交量抬升，主要指数收复早盘跌幅。', url: 'https://example.com/' + i, sources: ['Reuters'], translation_status: 'translated', tickers: [['NVDA', 'AAPL'], ['SPY']][i] || [], published_at: new Date(Date.parse(AT) - (i + 1) * 3600_000).toISOString() })) };

const awRecord = over => ({ observedAt: AT, id: over.source + '-' + over.agent + '-' + (over.symbol || ''), ...over });
const AW = {
  'kalshi-fed': ['Kalshi 联储决议', 'https://kalshi.com/markets/kxfeddecision', [
    awRecord({ source: 'kalshi-fed', agent: 'Hike 0bps', symbol: 'KXFEDDECISION-26DEC', direction: 'yes', since: '2026-12-10', score: 0.71, text: 'Fed decision in Dec 2026', url: 'https://kalshi.com/markets/kxfeddecision' }),
    awRecord({ source: 'kalshi-fed', agent: 'Cut 25bps', symbol: 'KXFEDDECISION-26DEC', direction: 'yes', since: '2026-12-10', score: 0.27, text: 'Fed decision in Dec 2026', url: 'https://kalshi.com/markets/kxfeddecision' })]],
  'polymarket-fed': ['Polymarket 利率', 'https://polymarket.com/event/how-many-fed-rate-cuts-in-2026', [
    awRecord({ source: 'polymarket-fed', agent: '2 cuts', symbol: 'how-many-fed-rate-cuts-in-2026', direction: 'yes', score: 0.44, text: 'Will the Fed cut twice in 2026?', url: 'https://polymarket.com/event/x' })]],
  stocktwits: ['StockTwits 热门', 'https://stocktwits.com/sentiment/trending', ['NVDA', 'TSLA', 'PLTR', 'AMD', 'AAPL', 'META'].map((symbol, i) =>
    awRecord({ source: 'stocktwits', agent: 'Trader ' + (i + 1), symbol, direction: i % 3 === 2 ? 'short' : 'long', score: 0.9 - i * 0.07, text: 'Trending rank: ' + (i + 1), url: 'https://stocktwits.com/symbol/' + symbol }))],
};
const awHeader = (source, [label, sourceUrl, records]) => ({ source, label, sourceUrl, enabled: true, snapshotId: source + ':1792800000000', observedAt: AT, stale: false, code: '', message: '', count: records.length });
const agentWatchIndex = { sources: [...Object.entries(AW).map(([id, v]) => ({ ...awHeader(id, v), top: v[2].slice(0, 3) })),
  { source: 'quiver-ai', label: 'Quiver AI 策略', sourceUrl: 'https://www.quiverquant.com/strategies/', enabled: false, snapshotId: null, observedAt: null, stale: false, code: 'SOURCE_DISABLED', message: '该来源尚未启用。', count: 0, top: [] }] };

const DISC_ACTORS = ['Nancy Pelosi', 'Dan Crenshaw', 'Ro Khanna', 'Tommy Tuberville', 'Josh Gottheimer', 'Mark Green'];
const disclosures = dataset => {
  const sourceUrl = 'https://www.quiverquant.com/congresstrading/';
  const rows = ['NVDA', 'AAPL', 'MSFT', 'AMZN', 'TSLA', 'META', 'GOOGL', 'AMD', 'PLTR', 'LLY', 'NVDA', 'MSFT'].map((ticker, i) => ({
    id: dataset + '-' + i, ticker, actor: DISC_ACTORS[i % DISC_ACTORS.length], role: i % 2 ? 'House' : 'Senate', action: i % 3 ? 'buy' : 'sell', rawAction: i % 3 ? 'Purchase' : 'Sale',
    transactionDate: '2026-10-' + String(14 - i).padStart(2, '0'), disclosureDate: '2026-10-' + String(16 - (i % 3)).padStart(2, '0'), amountRange: ['$1,001 - $15,000', '$15,001 - $50,000', '$50,001 - $100,000'][i % 3], shares: null, pricePerShare: null, sourceUrl }));
  const result = { dataset, symbol: '', configured: true, source: { name: 'Quiver Quantitative', sourceUrl, mode: 'public-web' }, status: 'ready', message: '', cached: true, fetchedAt: '2026-10-17T12:00:00Z', checkedAt: '2026-10-17T12:00:00Z', cacheMinutes: 5, coverage: { sourceRows: 300, matchedRows: rows.length, displayedRows: rows.length, pageOnly: true }, rows };
  result.insights = disclosureInsights(dataset, rows, '');
  return result;
};

const JOURNAL = ['NVDA', 'MES', 'AAPL', 'SPY', 'TSLA', 'MSFT'].map((symbol, i) => ({ id: 'entry-' + i, symbol, entry_type: ['review', 'observation', 'plan'][i % 3],
  note: ['回踩确认后入场，止损执行符合计划，第二目标位提前减仓一半，剩余仓位用移动止损保护。', '开盘区间仍未突破，等待确认。成交量低于 20 日均量，暂不追价。', '财报前减仓到三分之一，隐含波动率偏高，计划在财报后重新评估趋势结构。'][i % 3],
  created_at: new Date(Date.parse('2026-10-16T15:30:00Z') - i * 86400000).toISOString() }));
const NOTES = ['NVDA', 'SPY', 'AAPL', 'TSLA', 'MSFT', 'AMD', 'META', 'QQQ'].map((symbol, i) => ({ id: 'note-' + i, symbol_base: symbol, symbol_raw: symbol, note_date: '2026-10-' + String(16 - i).padStart(2, '0'),
  direction: i % 3 === 1 ? 'short' : 'long', entry_price: 100 + i * 10, stop_loss: 95 + i * 10, take_profit: 112 + i * 10, risk_reward: 2 + (i % 3) * 0.5, outcome: ['win', 'loss', 'open', 'win'][i % 4], confidence: (i % 5) + 1, analysis_type: i % 2 ? '价格行为' : null, source: i % 2 ? 'md_upload' : 'csv', created_at: '2026-10-' + String(16 - i).padStart(2, '0') + 'T18:00:00Z' }));
const STATS = { total: 8, closed: 6, winRate: 0.57, avgRR: 2.4, expectancyPlanned: 0.9,
  byWeekday: ['mon', 'tue', 'wed', 'thu', 'fri'].map((key, i) => ({ key, count: 2, winRate: i % 2 ? 0.5 : 1, avgRR: 2 + i * 0.2 })),
  byDirection: [{ key: 'long', count: 5, winRate: 0.6, avgRR: 2.5 }, { key: 'short', count: 3, winRate: 0.5, avgRR: 2 }],
  byAnalysisType: [{ key: 'unknown', count: 4, winRate: 0.5, avgRR: 2 }, { key: '价格行为', count: 4, winRate: 0.66, avgRR: 2.6 }],
  bySymbol: NOTES.slice(0, 6).map((n, i) => ({ key: n.symbol_base, count: 1 + (i % 2), winRate: i % 2 ? 0.5 : 1, avgRR: 2 })),
  confidenceCalibration: [1, 2, 3, 4, 5].map(b => ({ bucket: String(b), count: 2, winRate: b / 5 })), generatedAt: '2026-10-17T10:00:00.000Z' };
const pageOf = (route, rows, key) => { const q = new URL(route.request().url()).searchParams; const limit = Number(q.get('limit')) || 50, offset = Number(q.get('offset')) || 0; return { [key]: rows.slice(offset, offset + limit), has_more: rows.length > offset + limit }; };

// The first twelve lines of the owner's paste in tests/trade-plan.spec.js; quotes sit 1 % above each entry.
const PLAN = `TXN 买入 277.06 / 止损 258.17 / 止盈 334.03，R 3.02
ADI 买入 390.39 / 止损 371.37 / 止盈 445.91，R 2.92
MSFT 买入 503.49 / 止损 471.64 / 止盈 551.15，R 1.50
PLTR 买入 187.79 / 止损 182.86 / 止盈 212.94，R 5.10
AMZN 买入 241.60 / 止损 229.68 / 止盈 287.20，R 3.83
AAPL 买入 326.66 / 止损 309.60 / 止盈 351.73，R 1.47
DDOG 买入 252.85 / 止损 222.14 / 止盈 300.68，R 1.56
CME 买入 287.90 / 止损 276.83 / 止盈 309.40，R 1.94
V 买入 386.11 / 止损 377.37 / 止盈 414.60，R 3.26
MA 买入 593.46 / 止损 578.97 / 止盈 633.29，R 2.75
LLY 买入 1210.12 / 止损 1188.90 / 止盈 1321.21，R 5.23
XLE 买入 65.79 / 止损 63.86 / 止盈 69.86，R 2.10`;
const PLAN_ENTRY = Object.fromEntries(PLAN.split('\n').map(line => [line.split(' ')[0], Number(line.split(' ')[2])]));

const BROKERS = ['robinhood', 'schwab', 'fidelity', 'ibkr'];
const providerStatus = (provider, connectedBroker) => ({ provider, configured: true, status: connectedBroker ? 'connected' : 'disconnected', checkedAt: '2026-10-17T20:00:00Z', brokers: BROKERS.map(id => ({ id, status: id === connectedBroker ? 'connected' : 'disconnected' })) });
const mcpStatus = broker => broker === 'robinhood'
  ? { broker, status: 'connected', configured: true, mode: 'read-only', tools: ['get_positions', 'get_orders', 'get_quotes'].map(name => ({ name })), toolCount: 3 }
  : { broker, status: broker === 'binance' ? 'unconfigured' : 'disconnected', configured: broker !== 'binance', mode: broker === 'binance' ? 'public-data' : 'read-only', tools: [], toolCount: 0 };

// Registered after the catch-all 503 route, so these win. `stats: false` leaves /api/journal/stats failing.
async function mockPageData(page, { stats = true } = {}) {
  await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], checkedAt: AT, connections: [
    { id: 'model', name: '研究模型', status: 'configured', detail: '研究与观察使用的模型。' },
    { id: 'market-data', name: '行情数据', status: 'connected', detail: '报价、走势和板块热力。' },
    { id: 'news', name: '新闻', status: 'available', detail: '公司新闻和宏观快讯。' },
    { id: 'disclosures', name: '披露', status: 'ready', detail: '国会交易、内部人交易和 13F。' },
    { id: 'options', name: '期权', status: 'unconfigured', detail: '期权链和隐含波动率。' },
  ] } }));
  await page.route('**/api/news*', route => route.fulfill({ json: news }));
  await page.route('**/api/connections/providers', route => route.fulfill({ json: { storage: 'process-memory', providers: ['snaptrade', 'plaid'].map(id => ({ id, name: id === 'plaid' ? 'Plaid Investments' : 'SnapTrade', configured: true, mode: 'read-only', status: 'configured', brokers: BROKERS })) } }));
  await page.route('**/api/quotes?*', route => route.fulfill({ json: { quotes: Object.fromEntries(symbolsOf(route).map(s => [s, PLAN_ENTRY[s] ? { ...quote(s), price: PLAN_ENTRY[s] * 1.01, prevClose: PLAN_ENTRY[s] } : quote(s)])) } }));
  await page.route('**/api/spark?*', route => route.fulfill({ json: Object.fromEntries(symbolsOf(route).map(s => [s, spark(s)])) }));
  await page.route('**/api/hot', route => route.fulfill({ json: { date: '2026-10-23', symbols: ['NVDA', 'TSLA', 'AAPL', 'AMD', 'PLTR', 'META', 'MSFT', 'AMZN'].map(symbol => ({ symbol })) } }));
  await page.route('**/api/market-heatmap*', route => route.fulfill({ json: { market: 'us', status: 'ready', sectors: SECTORS } }));
  await page.route('**/api/macro', route => route.fulfill({ json: macro }));
  await page.route('**/api/agent-watch*', route => {
    const id = new URL(route.request().url()).searchParams.get('source');
    if (!id) return route.fulfill({ json: agentWatchIndex });
    return AW[id] ? route.fulfill({ json: { ...awHeader(id, AW[id]), nextRefreshAt: null, records: AW[id][2] } }) : route.fulfill({ status: 503, json: { error: '明细暂不可用。' } });
  });
  await page.route(/\/api\/disclosures(?:\/refresh)?\?/, route => route.fulfill({ json: disclosures(new URL(route.request().url()).searchParams.get('dataset')) }));
  await page.route(/\/api\/journal(\?|$)/, route => route.fulfill({ json: pageOf(route, JOURNAL, 'entries') }));
  await page.route(/\/api\/notes(\?|$)/, route => route.fulfill({ json: pageOf(route, NOTES, 'notes') }));
  if (stats) await page.route('**/api/journal/stats', route => route.fulfill({ json: STATS }));
  await page.route(/\/api\/connections\/(snaptrade|plaid)\/status$/, route => route.fulfill({ json: providerStatus(route.request().url().includes('snaptrade') ? 'snaptrade' : 'plaid', route.request().url().includes('snaptrade') ? 'fidelity' : undefined) }));
  await page.route(/\/api\/connections\/mcp\/[^/]+\/status$/, route => route.fulfill({ json: mcpStatus(new URL(route.request().url()).pathname.split('/')[4]) }));
}

module.exports = { mockPageData, PLAN };
