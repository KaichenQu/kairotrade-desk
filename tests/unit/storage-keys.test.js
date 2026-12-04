const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const root = path.resolve(__dirname, '../..');
const compile = (name, deps) => loadTs(path.join(root, 'web/src/lib', name), deps);
function memoryStorage() {
  const values = new Map();
  return {
    values,
    get length() { return values.size; },
    key: index => [...values.keys()][index] ?? null,
    getItem: key => (values.has(key) ? values.get(key) : null),
    setItem: (key, value) => values.set(key, String(value)),
    removeItem: key => values.delete(key),
  };
}
globalThis.localStorage = memoryStorage();
globalThis.sessionStorage = memoryStorage();
const privateStorage = compile('privateStorage.ts');
const storage = compile('storage.ts', { './privateStorage': privateStorage });
const { KEYS } = storage;

// Physical keys as the app wrote them before the registry existed (arch-plan §1.4). Changing any of these orphans saved data.
const FROZEN = owner => ({
  lang: 'local ab-lang',
  theme: 'local ab-theme-v2',
  marketColors: 'local ab-market-colors',
  chartSymbol: 'local ab-symbol',
  chartExchange: 'local ab-exchange',
  chartInterval: 'local ab-interval-v2',
  chartSnapshots: 'local kairo-chart-snapshots:v1',
  chartIndicators: 'local kairo-chart-indicators-v1',
  chartPaneHeights: 'local kairo-chart-pane-heights-v1',
  sessionLevels: 'local ab-session-levels',
  newsCache: 'local ab-news-zh-v1',
  newsCacheEn: 'local ab-news-en-v1',
  aiSignals: `local kairo-ai-signals:NASDAQ:NVDA:${owner}`,
  chartDrawings: `local kairo-chart-drawings-v1:NASDAQ:NVDA:${owner}`,
  watchlistFavs: `local ab-watchlist-favs:${owner}`,
  researchTasks: `local kairo-research-tasks-v1:${owner}`,
  researchHistory: `local kairo-research-history-v1:${owner}`,
  customAgent: `local kairo-custom-research-agent-v1:${owner}`,
  researchProvider: `local kairo-research-provider-v1:${owner}`,
  tradePlanText: `local kairo-trade-plan-text-v1:${owner}`,
  tradePlanRisk: `local kairo-trade-plan-risk-v1:${owner}`,
  scanAccount: `local kairo-scan-account-v1:${owner}`,
  llmCustom: `session ab-llm-custom:${owner}`,
  shotDraft: `session kairo-shot-draft:${owner}`,
  plaidAttempt: 'session kairo-plaid-link-attempt',
  snaptradePopup: 'session kairo-snaptrade-popup',
  authReturn: 'session kairo-auth-return',
  deskShort: `local kairo-desk-short-v1:${owner}`,
  sidebar: 'local kairo:sidebar',
});

test('physical keys stay byte-identical for preview, signed-in and signed-out owners', () => {
  for (const [userId, preview, owner] of [[null, true, 'preview'], ['A', false, 'user-A'], [null, false, 'signed-out'], ['a b', false, 'user-a%20b']]) {
    privateStorage.setPrivateStorageOwner(userId, preview);
    const actual = Object.fromEntries(Object.entries(KEYS).map(([name, key]) =>
      [name, `${key.area} ${storage.physicalKey(key, ['aiSignals', 'chartDrawings'].includes(name) ? 'NASDAQ:NVDA' : undefined)}`]));
    assert.deepEqual(actual, FROZEN(owner));
  }
  privateStorage.setPrivateStorageOwner(null, true);
  for (const [name, key] of Object.entries(KEYS)) assert.equal(key.version, ['theme', 'chartInterval'].includes(name) ? 2 : 1, name);
});

test('settings clears exactly the owner research and trade-plan keys', () => {
  assert.deepEqual(storage.OWNER_RESEARCH_DATA.map(key => key.base),
    ['kairo-research-history-v1', 'kairo-research-tasks-v1', 'kairo-custom-research-agent-v1', 'ab-watchlist-favs', 'kairo-trade-plan-text-v1', 'kairo-trade-plan-risk-v1']);
});

test('values the specs seed round-trip unchanged', () => {
  const fixtures = [
    [KEYS.lang, 'en'], [KEYS.theme, 'dark'], [KEYS.marketColors, 'cn'], [KEYS.chartSymbol, 'NVDA'], [KEYS.chartInterval, '5m'],
    [KEYS.authReturn, '/research?q=1'], [KEYS.researchProvider, 'byok'],
  ];
  for (const [key, value] of fixtures) {
    assert.equal(storage.writeRaw(key, value), true);
    assert.equal(storage.readRaw(key), value);
  }
  const json = [
    [KEYS.watchlistFavs, ['NASDAQ:NVDA', 'NYSE:TSM']],
    [KEYS.researchTasks, [{ id: 't1', name: '每日', question: '今天的风险？', agent: 'market', symbol: 'NVDA' }]],
    [KEYS.llmCustom, { baseUrl: 'https://api.example.com/v1', apiKey: 'sk-test', model: 'deepseek-chat' }],
    [KEYS.plaidAttempt, { broker: 'schwab', attemptId: 'a1' }],
    [KEYS.newsCache, { savedAt: 1, articles: [] }],
  ];
  for (const [key, value] of json) {
    assert.equal(storage.writeJSON(key, value), true);
    const area = key.area === 'local' ? localStorage : sessionStorage;
    assert.equal(area.getItem(storage.physicalKey(key)), JSON.stringify(value));
    assert.deepEqual(storage.readJSON(key, null), value);
  }
  assert.deepEqual(storage.readJSON(KEYS.customAgent, null), null);
  localStorage.setItem(storage.physicalKey(KEYS.customAgent), '{');
  assert.deepEqual(storage.readJSON(KEYS.customAgent, 'fallback'), 'fallback');
  storage.removeRaw(KEYS.customAgent);
  assert.equal(localStorage.getItem('kairo-custom-research-agent-v1:preview'), null);
});

test('blocked storage reads empty and writes false, never throws', () => {
  const saved = globalThis.localStorage;
  globalThis.localStorage = { getItem() { throw Error('blocked'); }, setItem() { throw Error('blocked'); }, removeItem() { throw Error('blocked'); } };
  try {
    assert.equal(storage.readRaw(KEYS.lang), null);
    assert.equal(storage.writeRaw(KEYS.lang, 'en'), false);
    assert.equal(storage.writeJSON(KEYS.researchHistory, []), false);
    assert.equal(storage.readJSON(KEYS.researchHistory, 'none'), 'none');
    assert.doesNotThrow(() => storage.removeRaw(KEYS.researchHistory));
  } finally {
    globalThis.localStorage = saved;
  }
});

test('legacy unscoped favourites and BYOK settings are still removed', () => {
  localStorage.setItem('ab-watchlist-favs', '["NYSE:TSM"]');
  localStorage.setItem('ab-watchlist-favs:preview', '["NASDAQ:NVDA"]');
  storage.dropLegacy(KEYS.watchlistFavs);
  assert.equal(localStorage.getItem('ab-watchlist-favs'), null);
  assert.equal(localStorage.getItem('ab-watchlist-favs:preview'), '["NASDAQ:NVDA"]');
  localStorage.setItem('ab-llm-custom', '{"apiKey":"old"}');
  sessionStorage.setItem('ab-llm-custom:preview', '{"apiKey":"new"}');
  storage.dropLegacy(KEYS.llmCustom);
  assert.equal(localStorage.getItem('ab-llm-custom'), null);
  assert.equal(sessionStorage.getItem('ab-llm-custom:preview'), '{"apiKey":"new"}');
  // The call sites that ran these removals before the registry still run them on every read (and BYOK on every write).
  const read = file => fs.readFileSync(path.join(root, 'web/src', file), 'utf8');
  assert.match(read('components/Watchlist.tsx'), /function loadFavsFromStorage[\s\S]{0,80}dropLegacy\(KEYS\.watchlistFavs\)/);
  const api = read('lib/api.ts');
  assert.match(api, /export function loadLlmSettings[\s\S]{0,60}dropLegacy\(KEYS\.llmCustom\)/);
  assert.match(api, /export function saveLlmSettings[\s\S]{0,140}dropLegacy\(KEYS\.llmCustom\)/);
});

test('raw browser storage is touched only by the storage layer and listed exceptions', () => {
  const allowed = new Set([
    'lib/storage.ts', 'lib/privateStorage.ts', 'main.tsx', 'lib/supabase.ts',
  ]);
  const offenders = [];
  const walk = dir => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (/\.tsx?$/.test(entry.name)) {
        const relative = path.relative(path.join(root, 'web/src'), full);
        if (!allowed.has(relative) && /(?<![.\w])(?:localStorage|sessionStorage)\./.test(fs.readFileSync(full, 'utf8'))) offenders.push(relative);
      }
    }
  };
  walk(path.join(root, 'web/src'));
  assert.deepEqual(offenders, []);
});

test('a forced sign-out removes exactly the auth-js session and its PKCE verifier', () => {
  for (const key of ['sb-ref-auth-token', 'sb-ref-auth-token-code-verifier', 'sb-other-auth-token']) localStorage.setItem(key, 'x');
  storage.removeAuthSession('sb-ref-auth-token');
  assert.deepEqual(['sb-ref-auth-token', 'sb-ref-auth-token-code-verifier', 'sb-other-auth-token'].map(key => localStorage.getItem(key)), [null, null, 'x']);
  localStorage.removeItem('sb-other-auth-token');
});

test('two tabs saving research history interleaved keep both entries', () => {
  const i18n = { ui: zh => zh, getLang: () => 'zh' };
  const research = compile('research.ts', {
    './apiOrigin': {}, './api': {}, './storage': storage, './analysisChart': { parseAnalysisChart: () => null }, '../i18n': i18n,
    './errorCopy': compile('errorCopy.ts', { '../i18n': i18n }),
  });
  const tab = () => compile('researchRun.ts', {
    react: { useSyncExternalStore: (_subscribe, snapshot) => snapshot() }, './analysisChart': {}, './api': {}, './questionSymbols': {}, './research': research, '../i18n': i18n,
  });
  const entry = id => ({ id, question: id, answer: 'a', agent: 'market', sources: [], createdAt: '2026-10-24T00:00:00Z' });
  privateStorage.setPrivateStorageOwner('tabs', false);
  storage.removeRaw(KEYS.researchHistory);
  const [a, b] = [tab(), tab()];
  // Both tabs have read their (empty) history before either saves.
  a.setActiveResearch(null);
  b.setActiveResearch(null);
  a.setResearchHistory(current => [entry('from-a'), ...current]);
  b.setResearchHistory(current => [entry('from-b'), ...current]);
  assert.deepEqual(research.loadResearchHistory().map(item => item.id), ['from-b', 'from-a']);
  // With storage blocked, the records kept only on this page stay the base for the next write.
  const saved = globalThis.localStorage;
  globalThis.localStorage = { getItem() { throw Error('blocked'); }, setItem() { throw Error('blocked'); }, removeItem() { throw Error('blocked'); } };
  try {
    const page = tab();
    page.setResearchHistory(current => [entry('memory-1'), ...current]);
    page.setResearchHistory(current => [entry('memory-2'), ...current]);
    const run = page.useResearchRun();
    assert.equal(run.storageFailed, true);
    assert.deepEqual(run.history.map(item => item.id), ['memory-2', 'memory-1']);
  } finally {
    globalThis.localStorage = saved;
  }
  privateStorage.setPrivateStorageOwner(null, true);
});

test('theme choice moved to ab-theme-v2 and the always-written ab-theme is dropped unread', () => {
  storage.removeRaw(KEYS.theme);
  localStorage.setItem('ab-theme', 'dark');
  assert.equal(storage.readRaw(KEYS.theme), null);
  storage.dropLegacy(KEYS.theme);
  assert.equal(localStorage.getItem('ab-theme'), null);
  assert.equal(storage.writeRaw(KEYS.theme, 'system'), true);
  assert.equal(localStorage.getItem('ab-theme-v2'), 'system');
});
