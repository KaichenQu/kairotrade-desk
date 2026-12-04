const { test } = require('node:test');
const assert = require('node:assert/strict');
const { loadTs } = require('./load-ts');
const { lastBarClosed, priceActionInput, structureRetrySeconds } = loadTs(require('node:path').resolve(__dirname, '../../web/src/lib/priceAction.ts'), { './apiOrigin': { apiJSON: async () => ({}) } });

const bar = t => ({ t, open: 1, high: 2, low: 0.5, close: 1.5, volume: 1 });
const t0 = Date.UTC(2026, 8, 1, 14, 30) / 1000;

test('an intraday bar is closed only after its interval has elapsed', () => {
  assert.equal(lastBarClosed([bar(t0)], '5m', (t0 + 299) * 1000), false);
  assert.equal(lastBarClosed([bar(t0)], '5m', (t0 + 300) * 1000), true);
});

test('a historical daily bar is closed and the current one is not', () => {
  assert.equal(lastBarClosed([bar(t0)], '1d', (t0 + 3 * 86400) * 1000), true);
  assert.equal(lastBarClosed([bar(t0)], '1d', (t0 + 3600) * 1000), false);
});

test('a weekly bar closes at the first Saturday 00:00 UTC after it opens, so the weekend reads it closed', () => {
  // Stocks: Monday 09:30 ET; futures: Sunday 18:00 ET (23:00 UTC).
  for (const open of [Date.UTC(2026, 10, 23, 14, 30), Date.UTC(2026, 10, 22, 23, 0)]) {
    assert.equal(lastBarClosed([bar(open / 1000)], '1w', Date.UTC(2026, 10, 27, 23, 59)), false);
    assert.equal(lastBarClosed([bar(open / 1000)], '1w', Date.UTC(2026, 10, 28)), true);
  }
  // A bar dated Saturday runs to the next one.
  assert.equal(lastBarClosed([bar(Date.UTC(2026, 10, 28) / 1000)], '1w', Date.UTC(2026, 11, 4, 23, 59)), false);
});

test('a 4-hour bar closes after 4 hours', () => {
  assert.equal(lastBarClosed([bar(t0)], '4h', (t0 + 4 * 3600 - 1) * 1000), false);
  assert.equal(lastBarClosed([bar(t0)], '4h', (t0 + 4 * 3600) * 1000), true);
});

test('a monthly bar closes at the start of the next calendar month', () => {
  const feb = Date.UTC(2026, 1, 1) / 1000;
  assert.equal(lastBarClosed([bar(feb)], '1M', Date.UTC(2026, 1, 28, 23, 59)), false);
  assert.equal(lastBarClosed([bar(feb)], '1M', Date.UTC(2026, 2, 1)), true);
  const oct = Date.UTC(2026, 9, 1) / 1000;
  assert.equal(lastBarClosed([bar(oct)], '1M', Date.UTC(2026, 9, 31, 23, 59)), false);
  assert.equal(lastBarClosed([bar(oct)], '1M', Date.UTC(2026, 10, 1)), true);
  const dec = Date.UTC(2026, 11, 1) / 1000;
  assert.equal(lastBarClosed([bar(dec)], '1M', Date.UTC(2026, 11, 31, 23, 59)), false);
  assert.equal(lastBarClosed([bar(dec)], '1M', Date.UTC(2027, 0, 1)), true);
});

test('no bars or an unknown interval is not closed, and the input carries the flag', () => {
  assert.equal(lastBarClosed([], '1d', Date.now()), false);
  assert.equal(lastBarClosed([bar(t0)], '2d', Date.now()), false);
  assert.equal(priceActionInput([bar(t0)], 'NVDA', '1d').lastBarClosed, true);
});

test('structures are asked again once per bar on every chart period, between 5 minutes and an hour', () => {
  const periods = ['3m', '5m', '15m', '30m', '45m', '1h', '2h', '3h', '4h', '1d', '1w', '1M'];
  assert.deepEqual(periods.map(structureRetrySeconds), [300, 300, 900, 1800, 2700, 3600, 3600, 3600, 3600, 3600, 3600, 3600]);
});
