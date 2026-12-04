const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { loadTs } = require('./load-ts');

// The golden was produced from the helpers as written inside DisclosureResearch.tsx before the feature split;
// research links are spec-visible and capped at 1950 question characters, so their bytes must not drift.
const golden = JSON.parse(fs.readFileSync(path.join(__dirname, 'fixtures/disclosure-format.golden.json'), 'utf8'));
const filename = path.resolve(__dirname, '../../web/src/features/disclosures/disclosureFormat.ts');

const load = lang => loadTs(filename, { '../../i18n': { ui: (zh, en) => (lang === 'zh' ? zh : en) } });

const congress = {
  version: 1, dataset: 'congress', symbol: '',
  window: { days: 30, startDate: '2026-09-18', endDate: '2026-10-17', basis: 'transaction_date' },
  coverage: { inputRows: 3, eligibleRows: 3, missingDateRows: 0, excludedFutureRows: 0 },
  summary: { buyEvents: 2, sellEvents: 1, otherEvents: 0, actorCount: 2, tickerCount: 1, direction: 'buy_dominant' },
  cards: [],
  tickers: [{ ticker: 'NVDA', buyEvents: 2, sellEvents: 1, totalEvents: 3, actorCount: 2, interpretation: '样本以买入为主。' }],
  sources: [{ label: 'Quiver 国会交易来源页面', url: 'https://www.quiverquant.com/congresstrading/' }],
};
const offexchange = {
  version: 1, dataset: 'offexchange', symbol: '',
  window: { days: null, startDate: null, endDate: null, basis: 'source_page_period', sourcePeriod: '' },
  coverage: { inputRows: 1, eligibleRows: 1, missingDateRows: 0, excludedFutureRows: 0 },
  summary: { buyEvents: 0, sellEvents: 0, otherEvents: 0, actorCount: 0, tickerCount: 1, direction: 'not_applicable' },
  cards: [],
  tickers: [
    { ticker: 'SPY', buyEvents: 0, sellEvents: 0, totalEvents: 1, actorCount: 0, interpretation: 'x'.repeat(2400), observedShortVolume: 1234567, observedTotalVolume: 2345678, shortVolumePercent: 52.63 },
    { ticker: 'QQQ', buyEvents: 0, sellEvents: 0, totalEvents: 1, actorCount: 0, shortVolumePercent: null },
  ],
  sources: [],
};
for (const lang of ['zh', 'en']) {
  test(`disclosure questions retain statistics and omit source details (${lang})`, () => {
    const m = load(lang);
    const want = golden[lang];
    assert.equal(m.insightResearchLink(congress, congress.tickers[0]), want.congressLink);
    assert.equal(m.insightResearchLink(offexchange, offexchange.tickers[0]), want.offexchangeLink);
    assert.equal(m.insightResearchLink(offexchange, offexchange.tickers[1]), want.offexchangeMissing);
    assert.equal(m.rowResearchLink('offexchange', 'BRK.B'), want.offexchangeRowLink);
    assert.equal(m.rowResearchLink('congress', 'BRK.B'), want.filingRowLink);
    assert.equal(m.rowResearchLink('insiders', 'BRK.B'), want.filingRowLink);
    assert.deepEqual(['house', 'Representatives', 'SENATE', 'Director'].map(m.roleName), want.roles);
    assert.deepEqual([m.formatDate('2026-10-17T12:00:00Z'), m.formatDate(null)], want.dates);
    assert.deepEqual(['congress', 'insiders', 'offexchange'].map(m.datasetName), want.datasetNames);
    assert.equal(m.count(1234567), want.count);
  });
}

test('the research question is capped at 1950 characters', () => {
  const question = new URL(load('zh').insightResearchLink(offexchange, offexchange.tickers[0]), 'http://x').searchParams.get('question');
  assert.equal(question.length, 1950);
});

test('legacy source metadata never reaches the research question', () => {
  const insights = { ...congress, sources: [{ label: 'Quiver', url: 'https://example.com/data' }] };
  const question = new URL(load('zh').insightResearchLink(insights, congress.tickers[0]), 'http://x').searchParams.get('question');
  assert.doesNotMatch(question, /Quiver|https?:\/\/|来源：/i);
});
