'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const { buildChartContext } = loadTs(path.join(__dirname, '../../web/src/lib/chartContext.ts'));
const base = { symbol: ' NVDA ', interval: ' 5m ', visibleRange: { from: 100.9, to: 200.2 }, indicators: [], levels: [] };

describe('chart context builder', () => {
  it('trims text and floors the range to integer seconds', () => {
    assert.deepEqual(buildChartContext(base), { symbol: 'NVDA', interval: '5m', visibleRange: { from: 100, to: 200 }, indicators: [], levels: [] });
  });

  it('swaps a reversed range', () => {
    assert.deepEqual(buildChartContext({ ...base, visibleRange: { from: 300, to: 100 } }).visibleRange, { from: 100, to: 300 });
  });

  it('returns null for missing symbol, interval or range', () => {
    assert.equal(buildChartContext({ ...base, symbol: '  ' }), null);
    assert.equal(buildChartContext({ ...base, interval: '' }), null);
    assert.equal(buildChartContext({ ...base, visibleRange: null }), null);
    assert.equal(buildChartContext({ ...base, visibleRange: { from: NaN, to: 1 } }), null);
    assert.equal(buildChartContext({ ...base, visibleRange: { from: 1, to: Infinity } }), null);
  });

  it('drops empty indicators, truncates to 40 and keeps the first 12', () => {
    const indicators = ['', '  ', 'x'.repeat(50), ...Array.from({ length: 20 }, (_, i) => `I${i}`)];
    const result = buildChartContext({ ...base, indicators }).indicators;
    assert.equal(result.length, 12);
    assert.equal(result[0], 'x'.repeat(40));
    assert.equal(result[11], 'I10');
  });

  it('truncates level names to 24, drops non-finite prices and keeps the first 12', () => {
    const levels = [
      { name: 'bad', price: NaN },
      { name: 'inf', price: Infinity },
      { name: 'n'.repeat(30), price: 1 },
      ...Array.from({ length: 20 }, (_, i) => ({ name: `L${i}`, price: i })),
    ];
    const result = buildChartContext({ ...base, levels }).levels;
    assert.equal(result.length, 12);
    assert.deepEqual(result[0], { name: 'n'.repeat(24), price: 1 });
    assert.equal(result[11].name, 'L10');
  });

  it('truncates by UTF-16 unit without splitting a surrogate pair', () => {
    const name = '𠮷'.repeat(30);
    assert.equal(name.length, 60);
    const context = buildChartContext({ ...base, indicators: [name], levels: [{ name, price: 1 }] });
    assert.equal(context.indicators[0], '𠮷'.repeat(20));
    assert.equal(context.levels[0].name, '𠮷'.repeat(12));
    assert.equal(buildChartContext({ ...base, indicators: ['均'.repeat(45)] }).indicators[0].length, 40);
    assert.equal(buildChartContext({ ...base, indicators: ['a' + '𠮷'.repeat(30)] }).indicators[0], 'a' + '𠮷'.repeat(19));
  });

  it('strips control characters and drops levels whose name ends up empty', () => {
    const context = buildChartContext({ ...base, indicators: ['EMA\n20', '\u0007'], levels: [{ name: '', price: 1 }, { name: '\t', price: 2 }, { name: 'PDH', price: 3 }] });
    assert.deepEqual(context.indicators, ['EMA 20']);
    assert.deepEqual(context.levels, [{ name: 'PDH', price: 3 }]);
  });

  it('returns null when the server would reject the symbol or interval', () => {
    for (const symbol of ['NV DA', '$NVDA', 'A'.repeat(30), 'TOOLONGEXCHANGEPREFIX:ES', '中文'])
      assert.equal(buildChartContext({ ...base, symbol }), null, symbol);
    for (const interval of ['1-min', '5 m', 'x'.repeat(17)])
      assert.equal(buildChartContext({ ...base, interval }), null, interval);
    for (const symbol of ['nvda', 'CME_MINI:MES1!', 'BTC-USD', '^GSPC', 'ES=F'])
      assert.notEqual(buildChartContext({ ...base, symbol }), null, symbol);
    for (const interval of ['1D', '5m', '1h', '1_week'])
      assert.notEqual(buildChartContext({ ...base, interval }), null, interval);
  });

  it('returns null for an empty, negative or out-of-bounds range', () => {
    for (const visibleRange of [{ from: 100, to: 100 }, { from: 100.2, to: 100.9 }, { from: -5, to: 10 }, { from: 1, to: 4102444801 }])
      assert.equal(buildChartContext({ ...base, visibleRange }), null, JSON.stringify(visibleRange));
    assert.deepEqual(buildChartContext({ ...base, visibleRange: { from: 0, to: 4102444800 } }).visibleRange, { from: 0, to: 4102444800 });
  });
});
