'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const load = require('./load-ts').loadTs;

const loadTs = (name, dependencies) => load(path.join(__dirname, '../../web/src/lib', name), dependencies);
const storage = loadTs('storage.ts', { './privateStorage': loadTs('privateStorage.ts') });
const i18n = { ui: (_zh, en) => en };
const indicators = loadTs('indicators.ts', { './storage': storage, '../i18n': i18n });
const helpers = loadTs('helpers.ts', { './indicators': indicators, '../i18n': i18n });
const { buildMarketStructure } = loadTs('marketStructure.ts', { './helpers': helpers });
const start = Date.parse('2026-10-12T13:30:00Z') / 1000;
function bar(index, fields = {}) {
  return { t: start + index * 300, open: 100 + index, high: 102 + index, low: 99 + index, close: 101 + index, volume: 10, ...fields };
}

describe('ATR footer', () => {
  it('matches the last value of the chart ATR 14 indicator (Wilder smoothing)', () => {
    const bars = Array.from({ length: 40 }, (_, index) => bar(index, { high: 102 + index + (index % 5) * 3, low: 99 + index - (index % 3) * 2 }));
    const points = indicators.calculateIndicator(bars, indicators.createIndicator('atr')).lines[0].points;
    const expected = points[points.length - 1].value;
    assert.ok(Number.isFinite(expected));
    assert.equal(helpers.computeATR(bars).atr, expected);
    assert.equal(helpers.computeATR(bars).pct, expected / bars.at(-1).close * 100);
    assert.equal(helpers.computeATR(bars.slice(0, 13)), null);
    // The structure card shows the same ATR as the footer, seeded over the full series rather than the 20-bar window.
    assert.deepEqual(buildMarketStructure(bars).atr14, helpers.computeATR(bars));
    assert.notDeepEqual(buildMarketStructure(bars).atr14, helpers.computeATR(bars.slice(-20)));
  });
});

describe('observable candle structure', () => {
  it('uses only the latest20 candles for counts, range, volume and open-to-close return', () => {
    const bars = Array.from({ length: 25 }, (_, index) => bar(index));
    bars[5] = bar(5, { open: 106, close: 105, volume: 30 });
    bars[6] = bar(6, { open: 106, close: 106, volume: 50 });
    const original = JSON.stringify(bars);
    const value = buildMarketStructure(bars);
    assert.equal(value.available, true);
    assert.equal(value.windowBars, 20);
    assert.deepEqual([value.upBars, value.downBars, value.flatBars], [18, 1, 1]);
    assert.deepEqual([value.upVolume, value.downVolume, value.neutralVolume], [180, 30, 50]);
    assert.equal(value.rangeLow, 104);
    assert.equal(value.rangeHigh, 126);
    assert.equal(value.rangePositionPercent, 21 / 22 * 100);
    assert.equal(value.returnPercent, (125 / 106 - 1) * 100);
    assert.equal(value.asOf, new Date(bars.at(-1).t * 1000).toISOString());
    assert.equal(value.provisional, true);
    assert.equal(value.ema20, helpers.ema(bars.map(bar => bar.close), 20).at(-1));
    assert.equal(value.trend, 'up');
    assert.deepEqual(value.atr14, helpers.computeATR(bars, 14));
    assert.equal(JSON.stringify(bars), original);
    assert.equal(value.probability, undefined);
    assert.equal(value.orderFlow, undefined);
  });

  it('uses price and EMA slope jointly, with no directional claim for flat prices', () => {
    const falling = Array.from({ length: 30 }, (_, index) => bar(index, { open: 200 - index, high: 201 - index, low: 198 - index, close: 199 - index }));
    assert.equal(buildMarketStructure(falling).trend, 'down');
    const flat = Array.from({ length: 20 }, (_, index) => bar(index, { open: 100, high: 100, low: 100, close: 100 }));
    const value = buildMarketStructure(flat);
    assert.equal(value.trend, 'mixed');
    assert.equal(value.rangePositionPercent, null);
    assert.equal(value.returnPercent, 0);
    assert.equal(value.flatBars, 20);
    assert.equal(value.neutralVolume, 200);
    assert.equal(value.atr14.atr, 0);
  });

  it('does not drop invalid rows or bridge unordered timestamps into valid metrics', () => {
    const bars = Array.from({ length: 25 }, (_, index) => bar(index));
    for (const fields of [{ close: '100' }, { high: 99 }, { low: -1 }, { open: NaN }, { t: Infinity }, { t: 0 }, { t: start + 0.5 }]) {
      const invalid = [...bars]; invalid[10] = { ...invalid[10], ...fields };
      const value = buildMarketStructure(invalid);
      assert.equal(value.available, false);
      assert.equal(value.reason, 'invalid_data');
      assert.equal(value.upBars, null);
      assert.equal(value.ema20, null);
      assert.equal(value.elderRay, null);
    }
    const duplicate = [...bars]; duplicate[10] = { ...duplicate[10], t: duplicate[9].t };
    assert.equal(buildMarketStructure(duplicate).reason, 'unordered_data');
    assert.equal(buildMarketStructure([...bars].reverse()).reason, 'unordered_data');
  });

  it('distinguishes known continuous-session missing bars from normal unverified session gaps', () => {
    const bars = Array.from({ length: 20 }, (_, index) => bar(index));
    bars[19] = { ...bars[19], t: bars[19].t + 86400 };
    assert.equal(buildMarketStructure(bars).available, true);
    const strict = buildMarketStructure(bars, { expectedIntervalSeconds: 300 });
    assert.equal(strict.available, false);
    assert.equal(strict.reason, 'missing_bars');
    assert.equal(buildMarketStructure(bars, { expectedIntervalSeconds: 0 }).reason, 'invalid_data');
  });

  it('reports absent, negative, overflowing or all-zero volume as unavailable without inventing buying pressure', () => {
    const bars = Array.from({ length: 20 }, (_, index) => bar(index));
    for (const volume of [undefined, null, -1, NaN, Infinity]) {
      const invalid = [...bars]; invalid[10] = { ...invalid[10], volume };
      const value = buildMarketStructure(invalid);
      assert.equal(value.available, true);
      assert.equal(value.volumeAvailable, false);
      assert.equal(value.upVolume, null);
      assert.equal(value.downVolume, null);
      assert.equal(value.neutralVolume, null);
    }
    assert.equal(buildMarketStructure(bars.map(bar => ({ ...bar, volume: 0 }))).volumeAvailable, false);
    assert.equal(buildMarketStructure(bars.map(bar => ({ ...bar, volume: 1e308 }))).volumeAvailable, false);
  });

  it('returns empty metrics until20 valid bars are supplied and refuses arithmetic overflow', () => {
    for (const bars of [[], [bar(0)], Array.from({ length: 19 }, (_, index) => bar(index))]) {
      const value = buildMarketStructure(bars);
      assert.equal(value.reason, 'insufficient_data');
      assert.equal(value.trend, 'insufficient');
      assert.equal(value.lastPrice, null);
      assert.equal(value.returnPercent, null);
      assert.equal(value.atr14, null);
      assert.equal(value.elderRay, null);
    }
    assert.equal(buildMarketStructure(null).reason, 'invalid_data');
    const bars = Array.from({ length: 20 }, (_, index) => bar(index, { open: Number.MIN_VALUE, low: Number.MIN_VALUE, close: 1e308, high: 1e308 }));
    assert.equal(buildMarketStructure(bars).available, false);
  });
});

describe('Elder Ray signed technical pressure', () => {
  it('uses high and low relative to EMA13, retaining negative bull power and positive bear power', () => {
    const background = Array.from({ length: 32 }, (_, index) => bar(index, { open: 100, high: 102, low: 98, close: 100 }));
    const constant = buildMarketStructure(background).elderRay;
    assert.equal(constant.ema13, 100);
    assert.equal(constant.bullPower, 2);
    assert.equal(constant.bearPower, -2);
    assert.equal(constant.history.length, 20);
    for (const [close, high, low, expectedSign] of [[80, 82, 78, -1], [120, 122, 118, 1]]) {
      const bars = [...background, bar(32, { open: close, close, high, low })];
      const value = buildMarketStructure(bars).elderRay;
      const expectedEma = close * (2 / 14) + 100 * (1 - 2 / 14);
      assert.equal(value.ema13, expectedEma);
      assert.equal(value.bullPower, high - expectedEma);
      assert.equal(value.bearPower, low - expectedEma);
      assert.equal(Math.sign(value.bullPower), expectedSign);
      assert.equal(Math.sign(value.bearPower), expectedSign);
    }
  });

  it('uses all supplied history, omits warm-up points and preserves causal values when later bars arrive', () => {
    const bars = Array.from({ length: 40 }, (_, index) => bar(index, {
      open: index < 20 ? 1000 : 100,
      high: index < 20 ? 1002 : 102,
      low: index < 20 ? 998 : 98,
      close: index < 20 ? 1000 : 100,
    }));
    const twenty = buildMarketStructure(bars.slice(0, 20)).elderRay;
    assert.equal(twenty.history.length, 8);
    assert.equal(twenty.history[0].t, bars[12].t);
    const before = buildMarketStructure(bars.slice(0, 32)).elderRay;
    const after = buildMarketStructure(bars).elderRay;
    assert.equal(after.ema13, helpers.ema(bars.map(bar => bar.close), 13).at(-1));
    assert.notEqual(after.ema13, 100);
    assert.equal(after.history.length, 20);
    assert.equal(after.history.at(-1).t, bars.at(-1).t);
    assert.equal(after.history.at(-1).bull, after.bullPower);
    assert.equal(after.history.at(-1).bear, after.bearPower);
    for (const point of after.history) {
      const prior = before.history.find(item => item.t === point.t);
      if (prior) assert.deepEqual(point, prior);
      const index = bars.findIndex(bar => bar.t === point.t);
      const causalEma = helpers.ema(bars.slice(0, index + 1).map(bar => bar.close), 13).at(-1);
      assert.equal(point.bull, bars[index].high - causalEma);
      assert.equal(point.bear, bars[index].low - causalEma);
      assert.ok(Number.isFinite(point.bull) && Number.isFinite(point.bear));
    }
  });
});
