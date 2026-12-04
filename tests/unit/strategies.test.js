const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

let lang = 'zh';
class ApiError extends Error { constructor(message, status = 0, data = {}) { super(message); this.status = status; this.data = data; } }
const calls = [];
let answer = async () => ({});
const apiOrigin = { ApiError, apiJSON: async (...args) => { calls.push(args); return answer(...args); } };
const scan = loadTs(path.resolve(__dirname, '../../web/src/lib/scan.ts'), { './apiOrigin': apiOrigin });
const s = loadTs(path.resolve(__dirname, '../../web/src/lib/strategies.ts'), { './apiOrigin': apiOrigin, './scan': scan, '../i18n': { ui: (zh, en) => (lang === 'en' ? en : zh) } });
const both = (fn) => { lang = 'zh'; const zh = fn(); lang = 'en'; const en = fn(); lang = 'zh'; return { zh, en }; };

test('status and direction labels read in both languages; an unknown code prints as itself', () => {
  assert.deepEqual(['pending', 'open', 'target', 'stop', 'exit', 'unresolved'].map(s.statusLabel), ['待成交', '持仓', '止盈', '止损', '离场', '未结']);
  assert.deepEqual(both(() => ['pending', 'open', 'target', 'stop', 'exit', 'unresolved'].map(s.statusLabel)).en, ['Awaiting fill', 'Open', 'Target hit', 'Stopped', 'Exited', 'Unresolved']);
  assert.deepEqual(both(() => ['long', 'short', 'both'].map(s.directionLabel)), { zh: ['多', '空', '共用'], en: ['Long', 'Short', 'Shared'] });
  assert.equal(s.statusLabel('new_status'), 'new_status');
  assert.deepEqual(['series', 'entry', 'exit', 'risk'].map(s.kindLabel), ['定义', '入场', '离场', '风控']);
});

test('the filter splits in-play signals from the three exits', () => {
  const status = ['pending', 'open', 'target', 'stop', 'exit', 'unresolved'];
  assert.deepEqual(status.filter(code => s.matchesFilter(code, 'open')), ['pending', 'open', 'unresolved']);
  assert.deepEqual(status.filter(code => s.matchesFilter(code, 'ended')), ['target', 'stop', 'exit']);
  assert.equal(status.filter(code => s.matchesFilter(code, 'all')).length, 6);
  assert.deepEqual(['open', 'ended', 'all', 'x', null].map(s.parseFilter), ['open', 'ended', 'all', 'all', 'all']);
});

test('a strategy shows licence metadata when a licence or copyright is present', () => {
  assert.equal(s.hasLicenseNotice({ license: 'MIT' }), true);
  assert.equal(s.hasLicenseNotice({ copyright: 'Copyright Example' }), true);
  assert.equal(s.hasLicenseNotice({ author: 'Example', url: 'https://example.com/source' }), false);
  assert.equal(s.hasLicenseNotice(null), false);
});

test('the risk rule is written from its risk fields in both languages; series, entry and exit rules print their expression', () => {
  // The shape internal/strategy/describe.go emits: the risk data sits under `risk`.
  const fields = { atr: 'atrValue', stop_multiplier: 2, reward_risk: 1.5, enabled: true, relock_on_signal: true, fill: 'next_open', both_in_bar: 'stop' };
  const risk = { direction: 'long', kind: 'risk', risk: fields };
  assert.deepEqual(both(() => s.ruleText(risk)), {
    zh: '止损 = 成交价 − 2 × ATR（atrValue），目标 = 1.5 × 风险；成交当根生效；同向再次出信号时重新锁定 ATR；同根同时触及按止损',
    en: 'Stop = fill − 2 × ATR (atrValue); target = 1.5 × risk; Applies from the fill bar; ATR is locked again on a repeat signal in the same direction; Both touched in one bar counts as the stop',
  });
  assert.equal(s.ruleText({ direction: 'short', kind: 'risk', risk: { ...fields, relock_on_signal: false, both_in_bar: 'target' } }), '止损 = 成交价 + 2 × ATR（atrValue），目标 = 1.5 × 风险；成交当根生效；同根同时触及按目标');
  assert.equal(s.ruleText({ ...risk, risk: { ...fields, enabled: false } }), '未启用');
  assert.equal(s.ruleText({ direction: 'long', kind: 'risk' }), '—');
  assert.equal(s.ruleText({ direction: 'both', kind: 'series', name: 'ma', expression: 'EMA(close, 50)' }), 'ma = EMA(close, 50)');
  assert.equal(s.ruleText({ direction: 'long', kind: 'entry', expression: '(close > ma)' }), '(close > ma)');
  assert.equal(s.ruleText({ direction: 'short', kind: 'exit' }), '');
});

test('times are New York wall time as MM-DD HH:mm, across the daylight-saving change; missing is a dash', () => {
  assert.equal(s.newYorkTime('2026-11-11T19:30:00Z'), '11-11 14:30');
  assert.equal(s.newYorkTime('2026-07-01T13:30:00Z'), '07-01 09:30');
  assert.equal(s.newYorkTime('2026-11-11T05:00:00Z'), '11-11 00:00');
  assert.equal(s.newYorkTime(null), '—');
  assert.equal(s.newYorkTime('not a time'), '—');
});

test('a null price is a dash, never 0; a pending row shows the signal close and is provisional', () => {
  assert.deepEqual([null, undefined, 141.2, 0.5].map(s.formatPrice), ['—', '—', '141.20', '0.5000']);
  const base = { symbol: 'X', direction: 'long', status: 'open', referencePrice: 10, entryPrice: 10.1, provisional: false };
  assert.equal(s.referencePrice(base), 10.1);
  assert.equal(s.referencePrice({ ...base, entryPrice: null }), null);
  assert.equal(s.referencePrice({ ...base, status: 'pending', entryPrice: null }), 10);
  assert.equal(s.isProvisional(base), false);
  assert.equal(s.isProvisional({ ...base, status: 'pending' }), true);
  assert.equal(s.isProvisional({ ...base, provisional: true }), true);
});

test('null slices become empty ones', () => {
  assert.deepEqual(JSON.parse(JSON.stringify(s.normalizeList({ strategies: null }))), { strategies: [], canImport: false });
  assert.equal(s.normalizeList({ strategies: [], canImport: true }).canImport, true);
  assert.deepEqual(JSON.parse(JSON.stringify(s.normalizeDetail({ slug: 'a', rules: null, signals: null }))), { slug: 'a', rules: [], signals: [] });
});

test('unavailable: the list treats 404 and an unavailable body as not live; the detail treats 404 as not found', async () => {
  const list = async (failure) => { answer = async () => { if (failure) throw failure; return { status: 'unavailable' }; }; return (await s.fetchStrategies(null)).kind; };
  assert.equal(await list(null), 'unavailable');
  assert.equal(await list(new ApiError('x', 404)), 'unavailable');
  assert.equal(await list(new ApiError('x', 503, { status: 'unavailable' })), 'unavailable');
  await assert.rejects(list(new ApiError('x', 500)));
  const detail = async (failure) => { answer = async () => { throw failure; }; return (await s.fetchStrategy('a/b', null)).kind; };
  assert.equal(await detail(new ApiError('x', 404)), 'notFound');
  assert.equal(await detail(new ApiError('x', 404, { status: 'unavailable' })), 'unavailable');
  assert.equal(await detail(new ApiError('x', 503, { status: 'unavailable' })), 'unavailable');
  await assert.rejects(detail(new ApiError('x', 500)));
  assert.equal(calls.at(-1)[0], '/api/strategies/a%2Fb');
});

test('a 401 on either read is the signed-out page, and neither read sends the reader to /login', async () => {
  answer = async () => { throw new ApiError('x', 401, { code: 'AUTH_REQUIRED' }); };
  assert.equal((await s.fetchStrategies(null)).kind, 'signedOut');
  assert.equal(calls.at(-1)[2].signIn, false);
  assert.equal((await s.fetchStrategy('a', null)).kind, 'signedOut');
  assert.equal(calls.at(-1)[2].signIn, false);
});

test('empty strategy metadata has no licence notice', () => {
  assert.equal(s.hasLicenseNotice({ author: '', license: '', copyright: '', url: '', commit: '', path: '' }), false);
  assert.equal(s.hasLicenseNotice(null), false);
  assert.equal(s.hasLicenseNotice({ author: '', license: 'MIT', url: '', commit: '', path: '' }), true);
});

test('the import call waits up to 100 s and sends the script with its source', async () => {
  answer = async () => ({ strategy: { slug: 'new' }, rules: [] });
  await s.importStrategy({ script: 'x', source: { url: 'https://a.example', commit: '', path: '', author: '', license: '' } });
  const [url, init, options] = calls.at(-1);
  assert.equal(url, '/api/strategies/import');
  assert.equal(init.method, 'POST');
  assert.deepEqual(JSON.parse(init.body), { script: 'x', source: { url: 'https://a.example', commit: '', path: '', author: '', license: '' } });
  assert.equal(options.timeoutMs, 100000);
  assert.equal(s.byteLength('é中'), 5);
  assert.equal(s.IMPORT_MAX_BYTES, 65536);
});
