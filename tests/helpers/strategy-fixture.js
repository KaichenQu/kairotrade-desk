// /api/strategies fixtures in the shapes of the strategy-service API: C41 Core v2 with the source of
// internal/strategy/library/c41-core-v2.json, one private strategy, one draft, and signals for every status.
const C41_SOURCE = { author: 'Capital41', license: 'MIT', copyright: 'Copyright (c) 2026 Capital41', url: 'https://github.com/damianpitt/capital41-indicators/blob/ce64522f7f747abb00b37503c00e2955a6d687d2/Capital41_Core%20Strategy/Capital41_Core_Strategy_v2.pine', commit: 'ce64522f7f747abb00b37503c00e2955a6d687d2', path: 'Capital41_Core Strategy/Capital41_Core_Strategy_v2.pine' };
const C41 = { slug: 'c41-core-v2', name: 'C41 Core Strategy v2', status: 'active', visibility: 'public', builtin: true, canEdit: false, source: C41_SOURCE, timeframe: '30m', lastRunAt: '2026-11-11T20:47:05Z', lastBarAt: '2026-11-11T20:30:00Z', openCount: 3 };
// An http source link: the page prints it as text.
const PRIVATE = { slug: 'rsi-reversal', name: 'RSI Reversal', status: 'active', visibility: 'private', builtin: false, canEdit: true, source: { author: 'Example Author', license: 'MIT', url: 'http://example.com/rsi', commit: 'abc1234', path: 'rsi.pine' }, timeframe: '30m', lastRunAt: '2026-11-11T20:47:05Z', lastBarAt: null, openCount: 0 };
const DRAFT = { slug: 'range-break', name: 'Range Break', status: 'draft', visibility: 'private', builtin: false, canEdit: true, source: { author: 'Example Author', license: 'MIT', url: 'https://github.com/example/range-break', commit: 'def5678', path: 'range.pine' }, timeframe: '30m', lastRunAt: null, lastBarAt: null, openCount: 0 };
// The bounded-count API omits openCount when the count is unknown.
const UNKNOWN_COUNT = { slug: 'unknown-count', name: 'Unknown Count', status: 'active', visibility: 'private', builtin: false, canEdit: true, source: null, timeframe: '30m', lastRunAt: null, lastBarAt: null };
const STRATEGIES = [C41, PRIVATE, DRAFT];

// strategy.Describe(strategy.CoreV2()) at 4d3bd375, as the detail route passes it through.
const series = (name, expression) => ({ direction: 'both', kind: 'series', name, expression });
const C41_RISK = { atr: 'atrValue', stop_multiplier: 2, reward_risk: 1.5, enabled: true, relock_on_signal: true, fill: 'next_open', both_in_bar: 'stop' };
const RULES = [
  series('ma', 'EMA(close, 50)'),
  series('trendLong', '(close > ma)'),
  series('trendShort', '(close < ma)'),
  series('rsiValue', 'RSI(close, 14)'),
  series('rsiLongTurn', '((rsiValue[1] < 35) and (rsiValue > rsiValue[1]))'),
  series('rsiShortTurn', '((rsiValue[1] > 65) and (rsiValue < rsiValue[1]))'),
  series('rsiLong', 'rsiLongTurn'),
  series('rsiShort', 'rsiShortTurn'),
  series('hh', 'HIGHEST(high, 14)'),
  series('ll', 'LOWEST(low, 14)'),
  series('rng', '(hh - ll)'),
  series('wr', 'IF((rng == 0), -50, (((hh - close) / rng) * -100))'),
  series('wrLongTurn', '((wr[1] < -80) and (wr > wr[1]))'),
  series('wrShortTurn', '((wr[1] > -20) and (wr < wr[1]))'),
  series('wrLong', 'wrLongTurn'),
  series('wrShort', 'wrShortTurn'),
  series('atrValue', 'ATR(14)'),
  series('longSetup', '((trendLong and rsiLong) and wrLong)'),
  series('shortSetup', '((trendShort and rsiShort) and wrShort)'),
  { direction: 'long', kind: 'entry', expression: '(((trendLong and rsiLong) and wrLong) and not (longSetup[1]))' },
  { direction: 'long', kind: 'exit', expression: '((close < ma) or ((trendShort and rsiShort) and wrShort))' },
  { direction: 'short', kind: 'entry', expression: '(((trendShort and rsiShort) and wrShort) and not (shortSetup[1]))' },
  { direction: 'short', kind: 'exit', expression: '((close > ma) or ((trendLong and rsiLong) and wrLong))' },
  { direction: 'long', kind: 'risk', risk: C41_RISK },
  { direction: 'short', kind: 'risk', risk: C41_RISK },
];

const signal = (symbol, direction, status, over = {}) => ({ symbol, direction, signalAt: '2026-11-11T19:30:00Z', status, referencePrice: 100, entryAt: '2026-11-11T19:30:00Z', entryPrice: 100.1, stopPrice: 97.9, targetPrice: 103.4, exitAt: null, exitPrice: null, provisional: false, ...over });
// One row per status, a pending row (signal close, estimated levels) and rows with null prices.
const SIGNALS = [
  signal('NVDA', 'long', 'open', { referencePrice: 141.2, entryPrice: 141.35, stopPrice: 138.9, targetPrice: 145.03 }),
  signal('TSLA', 'short', 'target', { signalAt: '2026-11-11T15:00:00Z', entryPrice: 250.1, stopPrice: 256, targetPrice: 241.25, exitAt: '2026-11-11T17:30:00Z', exitPrice: 241.25 }),
  signal('AAPL', 'long', 'stop', { signalAt: '2026-11-10T16:30:00Z', entryPrice: 228.4, stopPrice: 224.1, targetPrice: 234.85, exitAt: '2026-11-10T18:00:00Z', exitPrice: 224.1 }),
  signal('MSFT', 'long', 'exit', { signalAt: '2026-11-10T14:30:00Z', entryPrice: 410, stopPrice: 402, targetPrice: 422, exitAt: '2026-11-10T20:00:00Z', exitPrice: 415.5 }),
  signal('META', 'short', 'unresolved', { signalAt: '2026-11-09T14:30:00Z', entryPrice: null, stopPrice: null, targetPrice: null }),
  signal('QQQ', 'long', 'pending', { signalAt: '2026-11-11T20:00:00Z', referencePrice: 480.12, entryAt: null, entryPrice: null, stopPrice: 474.3, targetPrice: 488.85 }),
  signal('IWM', 'short', 'open', { signalAt: '2026-11-11T18:00:00Z', referencePrice: 220, entryPrice: 219.8, stopPrice: null, targetPrice: null }),
];

const detailOf = (strategy, over = {}) => ({ ...strategy, universeCount: 42, rules: RULES, signals: strategy.status === 'draft' ? [] : SIGNALS, ...over });
const DETAILS = { [C41.slug]: detailOf(C41), [PRIVATE.slug]: detailOf(PRIVATE, { signals: [] }), [DRAFT.slug]: detailOf(DRAFT) };

const IMPORTED = { ...DRAFT, slug: 'imported-draft', name: 'Imported Draft' };

// Answers /api/strategies, /api/strategies/{slug} (GET and PATCH) and /api/strategies/import; every request is recorded in `calls`.
// `list` / `detail` / `patch` / `importResult` take (request context) and return a route.fulfill argument, or undefined for the default.
async function mockStrategies(page, { canImport = false, strategies = STRATEGIES, details = DETAILS, list, detail, patch, importResult } = {}) {
  const calls = { list: 0, detail: [], patch: [], import: [] };
  await page.route(/\/api\/strategies(\/|\?|$)/, async route => {
    const request = route.request();
    const url = new URL(request.url());
    const slug = decodeURIComponent(url.pathname.replace(/^\/api\/strategies\/?/, ''));
    if (request.method() === 'POST' && slug === 'import') {
      const body = request.postDataJSON();
      calls.import.push(body);
      return route.fulfill((await importResult?.(body)) ?? { json: { strategy: IMPORTED, rules: RULES } });
    }
    if (request.method() === 'PATCH') {
      const body = request.postDataJSON();
      calls.patch.push({ slug, body });
      const custom = patch?.(slug, body);
      if (custom) return route.fulfill(custom);
      const current = strategies.find(item => item.slug === slug);
      return route.fulfill({ json: { ...current, ...body } });
    }
    if (!slug) {
      calls.list += 1;
      return route.fulfill(list?.() ?? { json: { strategies, canImport } });
    }
    calls.detail.push(slug);
    const custom = detail?.(slug);
    if (custom) return route.fulfill(custom);
    return details[slug] ? route.fulfill({ json: details[slug] }) : route.fulfill({ status: 404, json: { error: 'not found' } });
  });
  return calls;
}

module.exports = { C41, PRIVATE, DRAFT, UNKNOWN_COUNT, STRATEGIES, RULES, SIGNALS, DETAILS, IMPORTED, detailOf, mockStrategies };
