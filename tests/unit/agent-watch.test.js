const { test } = require('node:test');
const assert = require('node:assert/strict');
const { loadTs: compile } = require('./load-ts');
const filename = require('node:path').resolve(__dirname, '../../web/src/lib/agentWatch.ts');
class ApiError extends Error {
  constructor(message, status = 0, data = {}) { super(message); this.status = status; this.data = data; }
}
let respond = async () => ({});
let lang = 'zh';
const vendorNeutral = compile(require('node:path').resolve(__dirname, '../../web/src/lib/vendorNeutral.ts'), {});
const stubs = { '../i18n': { ui: (zh, en) => (lang === 'en' ? en : zh) }, './apiOrigin': { ApiError, apiJSON: (...args) => respond(...args) }, './vendorNeutral': vendorNeutral };
const { oddsGroup, consensusRows, fetchAgentWatchSource, localizeHeader } = compile(filename, stubs);

const uiPrimitives = {
  '../../components/ui/Section': compile(require('node:path').resolve(__dirname, '../../web/src/components/ui/Section.tsx'), {}),
  '../../components/ui/StateLine': compile(require('node:path').resolve(__dirname, '../../web/src/components/ui/StateLine.tsx'), {}),
};

const row = (over) => ({ source: 'stocktwits', agent: 'Account A', url: 'https://stocktwits.com/symbol/NVDA', observedAt: '2026-10-24T00:00:00Z', id: Math.random().toString(36), ...over });
const detail = (over) => ({ source: 'kalshi-fed', label: 'Kalshi 联储决议', sourceUrl: 'https://kalshi.com/markets/kxfeddecision', enabled: true, snapshotId: 's', observedAt: '2026-10-24T00:00:00Z', stale: false, code: '', count: 0, nextRefreshAt: null, records: [], ...over });

test('odds keep only the nearest event and title it by the shared event text', () => {
  const records = [
    row({ source: 'kalshi-fed', agent: 'Hold', symbol: 'KXFED-26DEC', direction: 'yes', score: 0.71, text: 'Fed decision in Dec 2026' }),
    row({ source: 'kalshi-fed', agent: 'Cut 25bps', symbol: 'KXFED-26DEC', direction: 'yes', score: 0.27, text: 'Fed decision in Dec 2026' }),
    row({ source: 'kalshi-fed', agent: 'Hold', symbol: 'KXFED-27JAN', direction: 'yes', score: 0.6, text: 'Fed decision in Jan 2027' }),
  ];
  const group = oddsGroup(detail({ records }));
  assert.equal(group.title, 'Fed decision in Dec 2026');
  assert.deepEqual(group.rows.map(r => r.agent), ['Hold', 'Cut 25bps']);
  const poly = oddsGroup(detail({ source: 'polymarket-fed', records: [row({ symbol: 'fed-cuts', score: 0.4, text: 'No cuts?' }), row({ symbol: 'fed-cuts', score: 0.3, text: '1 cut?' })] }));
  assert.equal(poly.title, null, 'markets with their own questions get no title, never the source slug');
  assert.equal(oddsGroup(detail({ records: [row({ symbol: 'X' })] })), null);
});

test('consensus counts distinct agents per side, skips prediction-market rows and follows an overlapping watchlist', () => {
  const records = [
    row({ agent: 'Account A', symbol: 'nvda', direction: 'long', since: '2026-10-02', pnl: 100 }),
    row({ agent: 'Account A', symbol: 'NVDA', direction: 'long', since: '2026-09-30', pnl: -20 }),
    row({ agent: 'Account B', symbol: 'NVDA', direction: 'short' }),
    row({ agent: 'Account C', symbol: 'TSLA', direction: 'buy' }),
    row({ source: 'kalshi-fed', agent: 'Hold', symbol: 'KXFED', direction: 'yes', score: 0.7 }),
    row({ agent: 'Account D', symbol: 'AAPL' }),
  ];
  assert.deepEqual(consensusRows(records, []).rows, [
    { symbol: 'NVDA', long: 1, short: 1, since: '2026-09-30', pnl: 80 },
    { symbol: 'TSLA', long: 1, short: 0, since: null, pnl: null },
  ]);
  assert.deepEqual(consensusRows(records, ['TSLA']).rows.map(r => r.symbol), ['TSLA']);
  assert.equal(consensusRows(records, ['TSLA']).filtered, true);
  // A watchlist with no shared symbol (futures only) leaves the table whole.
  const futures = consensusRows(records, ['MES', 'MNQ']);
  assert.equal(futures.filtered, false);
  assert.deepEqual(futures.rows.map(r => r.symbol), ['NVDA', 'TSLA']);
});

test('source cards display returns as percentage points with two decimal places', () => {
  const path = require('node:path');
  const React = require('../../web/node_modules/react');
  const { renderToStaticMarkup } = require('../../web/node_modules/react-dom/server');
  const agentWatch = compile(filename, stubs);
  const { SourceCards } = compile(path.resolve(__dirname, '../../web/src/features/agentwatch/SourceCards.tsx'), {
    ...uiPrimitives,
    '../../i18n': stubs['../i18n'],
    '../../lib/agentWatch': agentWatch,
    '../../lib/vendorNeutral': vendorNeutral,
    '../../components/ui/button': { Button: 'button' },
    'lucide-react': { ArrowUpRight: () => null, Quote: () => null, RefreshCw: () => null },
  });
  const records = [
    row({ source: 'quiver-ai', score: 9.74 }),
    row({ source: 'ai4trade', score: 271.58378772680726 }),
    row({ source: 'ai4trade', score: -1.236 }),
    row({ source: 'quiver-ai', score: 0 }),
    row({ source: 'ai4trade' }),
    row({ source: 'kalshi-fed', score: 0.71, direction: 'yes' }),
    row({ source: 'stocktwits', symbol: 'ORCL', score: 23.556 }),
  ];
  const html = renderToStaticMarkup(React.createElement(SourceCards, {
    cards: [{ ...detail({}), top: records }], failed: [], retrying: [], onRetry() {}, onQuote() {},
  }));
  assert.doesNotMatch(html, /<a\b|href=/);
  const values = [...html.matchAll(/class="aw-card-value">((?:<span>[^<]*<\/span>)+|[^<]*)<\/span>/g)].map(match => match[1].replace(/<[^>]*>/g, ''));
  assert.deepEqual(values, ['9.74%', '271.58%', '-1.24%', '0.00%', '—', '71.0%', 'ORCL']);
});

test('a bare HTTP failure becomes plain copy while a server error text passes through', async () => {
  respond = async (path) => { assert.equal(path, '/api/agent-watch?source=kalshi-fed'); throw new ApiError('raw', 502, {}); };
  await assert.rejects(fetchAgentWatchSource('kalshi-fed', new AbortController().signal), /Agent 观察数据暂时不可用/);
  respond = async () => { throw new ApiError('请选择有效的来源。', 400, { error: '请选择有效的来源。' }); };
  await assert.rejects(fetchAgentWatchSource('x', new AbortController().signal), /请选择有效的来源/);
});

test('source labels and state codes follow the language; unknown codes keep the server text', () => {
  const quiver = detail({ source: 'quiver-ai', label: 'Quiver AI 策略', code: 'SOURCE_DISABLED', message: '该来源尚未启用。' });
  const unknown = detail({ source: 'new-source', label: 'Quiver 新来源', code: 'SOURCE_NEW', message: '服务端说明。' });
  lang = 'en';
  try {
    assert.deepEqual([localizeHeader(quiver).label, localizeHeader(quiver).message], ['AI strategy portfolios', 'Not enabled.']);
    assert.equal(localizeHeader(detail({})).label, 'Fed decision odds');
    assert.deepEqual([localizeHeader(unknown).label, localizeHeader(unknown).message], ['新来源', '服务端说明。']);
  } finally {
    lang = 'zh';
  }
  assert.deepEqual([localizeHeader(quiver).label, localizeHeader(quiver).message], ['AI 策略组合', '未启用。']);
  assert.equal(localizeHeader(detail({ code: '' , message: '' })).message, '');
});
