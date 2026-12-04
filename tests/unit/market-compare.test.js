const { test } = require('node:test');
const assert = require('node:assert/strict');
const { loadTs } = require('./load-ts');
const { compareHistory } = loadTs(require('node:path').resolve(__dirname, '../../web/src/lib/marketCompare.ts'));
const bars = rows => rows.map(([day, close]) => ({ t: Date.UTC(2026, 0, day) / 1000, close }));

test('comparisons align actual common dates and rebase prices without filling missing sessions', () => {
  const data = [{ symbol: 'A', bars: bars([[1, 5], [2, 10], [3, 20], [4, 30]]) }, { symbol: 'B', bars: bars([[2, 100], [4, 110]]) }];
  const result = compareHistory(data, 63);
  assert.deepEqual(result.map(item => item.points.map(point => point.day)), [['2026-01-02', '2026-01-04'], ['2026-01-02', '2026-01-04']]);
  assert.equal(result[0].change, 200);
  assert.ok(Math.abs(result[1].change - 10) < 1e-10);
  assert.equal(result[0].points[0].value, 100);
  assert.equal(result[1].points[0].value, 100);
});

test('insufficient valid overlap never produces a synthetic return', () => {
  for (const bad of [0, NaN, Infinity, -1]) {
    assert.deepEqual(compareHistory([{ symbol: 'A', bars: bars([[1, 10], [2, bad]]) }, { symbol: 'B', bars: bars([[1, 20], [2, 22]]) }], 63), []);
  }
  assert.deepEqual(compareHistory([{ symbol: 'A', bars: bars([[1, 10], [2, 11]]) }, { symbol: 'B', bars: bars([[3, 20], [4, 22]]) }], 63), []);
});

test('drawdown uses the prior closing peak instead of the initial price or a future high', () => {
  const result = compareHistory([{ symbol: 'A', bars: bars([[1, 100], [2, 120], [3, 90], [4, 150]]) }, { symbol: 'B', bars: bars([[1, 10], [2, 10], [3, 10], [4, 10]]) }], 63);
  assert.equal(result[0].maxDrawdown, -25);
  assert.equal(result[0].change, 50);
  assert.equal(result[1].maxDrawdown, 0);
  assert.deepEqual(compareHistory([{ symbol: 'A', bars: bars([[1, 1e-300], [2, 1e300]]) }, { symbol: 'B', bars: bars([[1, 10], [2, 11]]) }], 63), []);
});
