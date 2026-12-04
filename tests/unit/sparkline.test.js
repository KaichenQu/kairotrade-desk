const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const Module = require('node:module');
const ts = require('../../web/node_modules/typescript');
const filename = require('node:path').resolve(__dirname, '../../web/src/lib/sparkline.ts');
const loaded = new Module(filename, module);
loaded._compile(ts.transpileModule(fs.readFileSync(filename, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 } }).outputText, filename);
const { sparkPoints, SPARK_WIDTH, SPARK_HEIGHT, SPARK_PADDING, sparkBaselineY } = loaded.exports;

function coordinates(data, slotCount, width, height) {
  return sparkPoints(data, slotCount, width, height).split(' ').map(point => point.split(',').map(Number));
}

test('sparkline keeps every bar and maps extrema inside the padded 64 by 24 box', () => {
  const values = [10, 12, 8, 11].map((v, i) => ({ i, v }));
  const points = coordinates(values);
  assert.equal(points.length, values.length);
  assert.equal(SPARK_WIDTH, 64);
  assert.equal(SPARK_HEIGHT, 24);
  assert.equal(SPARK_PADDING, 1);
  assert.equal(points[0][0], 1);
  assert.equal(points.at(-1)[0], 63);
  assert.equal(points[1][1], 1);
  assert.equal(points[2][1], 23);
});

test('flat series stays at mid-height and fewer than two points produces no line', () => {
  assert.deepEqual(coordinates([{ i: 0, v: 10 }, { i: 1, v: 10 }]), [[1, 12], [63, 12]]);
  assert.equal(sparkPoints([]), '');
  assert.equal(sparkPoints([{ i: 0, v: 1 }]), '');
});

test('null source slots keep their x position within the fixed padded width', () => {
  const points = coordinates([{ i: 0, v: 10 }, { i: 2, v: 20 }, { i: 4, v: 15 }], 5);
  assert.deepEqual(points, [[1, 23], [32, 1], [63, 12]]);
  assert.deepEqual(coordinates([{ i: 1, v: 10 }, { i: 3, v: 20 }], 5), [[16.5, 23], [47.5, 1]]);
});

test('explicit dimensions map to the same one-pixel padding', () => {
  assert.deepEqual(coordinates([{ i: 0, v: 10 }, { i: 1, v: 20 }], 2, 48, 32), [[1, 31], [47, 1]]);
});

test('78 five-minute bars span the padded width with monotonically increasing x values', () => {
  const values = Array.from({ length: 78 }, (_, i) => ({ i, v: 100 + Math.sin(i / 8) }));
  const points = coordinates(values);
  assert.equal(points.length, 78);
  assert.equal(points[0][0], SPARK_PADDING);
  assert.equal(points.at(-1)[0], SPARK_WIDTH - SPARK_PADDING);
  points.forEach(([x, y], i) => {
    assert.equal(x, SPARK_PADDING + (i / 77) * (SPARK_WIDTH - 2 * SPARK_PADDING));
    if (i > 0) assert.ok(x > points[i - 1][0]);
    assert.ok(y >= SPARK_PADDING && y <= SPARK_HEIGHT - SPARK_PADDING);
  });
});

test('a baseline outside the data range joins the y scale and its y matches', () => {
  const data = [{ i: 0, v: 10 }, { i: 1, v: 12 }];
  assert.deepEqual(coordinates(data, 2, 64, 24), [[1, 23], [63, 1]]);
  assert.deepEqual(sparkPoints(data, 2, 64, 24, 8).split(' ').map(p => p.split(',').map(Number)), [[1, 12], [63, 1]]);
  assert.equal(sparkBaselineY(data, 8, 24), 23);
  assert.equal(sparkPoints(data, 2, 64, 24, null), sparkPoints(data, 2, 64, 24));
});
