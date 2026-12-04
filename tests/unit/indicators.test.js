'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const filename = path.join(__dirname, '../../web/src/lib/indicators.ts');
const compileLib = (name, deps) => loadTs(path.join(__dirname, '../../web/src/lib', name), deps);
const storage = compileLib('storage.ts', { './privateStorage': compileLib('privateStorage.ts') });
const { calculateIndicator, createIndicator, defaultIndicators, normalizeIndicators, readIndicators, saveIndicators, INDICATOR_CATALOG } = compileLib('indicators.ts', { './storage': storage, '../i18n': { ui: (_zh, en) => en } });
const start = 1_790_000_000;
const bars = values => values.map((close, i) => ({ t: start + i * 60, open: close, high: close + 1, low: close - 1, close, volume: 100 }));
function calculate(kind, values, params = {}, extra = {}) { return calculateIndicator(bars(values), { ...createIndicator(kind), params: { ...createIndicator(kind).params, ...params }, ...extra }); }
const values = (result, key = 'value') => result.lines.find(line => line.key === key).points.map(point => point.value);
const near = (actual, expected, epsilon = 1e-9) => assert.ok(Math.abs(actual - expected) < epsilon, `${actual} != ${expected}`);

describe('local indicator mathematics', () => {
  it('uses complete moving windows, recent-heavy WMA and SMA-seeded EMA', () => {
    const sample = [1, 2, 6, 4, 10];
    assert.deepEqual(values(calculate('sma', sample, { period: 3 })), [3, 4, 20 / 3]);
    assert.deepEqual(values(calculate('wma', [1, 2, 3, 4], { period: 3 })), [14 / 6, 20 / 6]);
    assert.deepEqual(values(calculate('ema', sample, { period: 3 })), [3, 3.5, 6.75]);
    for (const kind of ['sma', 'ema', 'wma']) {
      assert.deepEqual(values(calculate(kind, [5], { period: 1 })), [5]);
      assert.equal(values(calculate(kind, sample, { period: 6 })).length, 0);
      assert.equal(calculate(kind, sample, { period: 3 }).lines[0].points[0].t, start + 120);
    }
  });

  it('uses population standard deviation for Bollinger bands', () => {
    const result = calculate('bollinger', [1, 2, 3], { period: 3, multiplier: 2 });
    assert.equal(result.pane, 'overlay');
    assert.deepEqual(values(result, 'middle'), [2]);
    near(values(result, 'upper')[0], 2 + 2 * Math.sqrt(2 / 3));
    near(values(result, 'lower')[0], 2 - 2 * Math.sqrt(2 / 3));
    const flat = calculate('bollinger', Array(25).fill(100));
    assert.deepEqual(values(flat, 'upper'), values(flat, 'lower'));
  });

  it('matches the Wilder RSI reference, then smooths subsequent gains and losses', () => {
    const sample = [44.34, 44.09, 44.15, 43.61, 44.33, 44.83, 45.10, 45.42, 45.84, 46.08, 45.89, 46.03, 45.61, 46.28, 46.28, 46.00];
    const result = calculate('rsi', sample);
    assert.equal(result.lines[0].points[0].t, start + 14 * 60);
    near(values(result)[0], 70.46413502109705);
    near(values(result)[1], 66.24961855355505);
    assert.deepEqual(values(calculate('rsi', [1, 2, 3, 4], { period: 3 })), [100]);
    assert.deepEqual(values(calculate('rsi', [4, 3, 2, 1], { period: 3 })), [0]);
    assert.deepEqual(values(calculate('rsi', [2, 2, 2, 2], { period: 3 })), [50]);
  });

  it('includes close-to-next-bar gaps in true range and Wilder ATR smoothing', () => {
    const input = [
      { t: start, open: 10, high: 11, low: 9, close: 10, volume: 0 },
      { t: start + 60, open: 14, high: 15, low: 13, close: 14, volume: 0 },
      { t: start + 120, open: 14, high: 16, low: 13, close: 15, volume: 0 },
      { t: start + 180, open: 15, high: 17, low: 13, close: 16, volume: 0 },
    ];
    const output = calculateIndicator(input, { ...createIndicator('atr'), params: { period: 3 } });
    near(values(output)[0], 10 / 3);
    near(values(output)[1], 32 / 9);
    assert.equal(output.lines[0].points[0].t, start + 120);
  });

  it('separates MACD, signal warmup and unscaled histogram', () => {
    const result = calculate('macd', Array.from({ length: 40 }, (_, i) => i + 1));
    assert.equal(result.pane, 'separate');
    assert.equal(result.lines.find(line => line.key === 'histogram').type, 'histogram');
    assert.equal(result.lines[0].points[0].t, start + 25 * 60);
    assert.equal(result.lines[1].points[0].t, start + 33 * 60);
    for (const value of values(result, 'macd')) near(value, 7);
    for (const value of values(result, 'signal')) near(value, 7);
    for (const value of values(result, 'histogram')) near(value, 0);
    assert.equal(calculate('macd', [1, 2, 3], { fast: 30, slow: 20 }).error, 'MACD_PERIODS');
  });

  it('preserves every past point when future candles are appended and leaves inputs untouched', () => {
    const all = bars(Array.from({ length: 85 }, (_, i) => 100 + Math.sin(i / 3) * 20 + i));
    const before = JSON.stringify(all);
    for (const entry of INDICATOR_CATALOG) {
      const config = createIndicator(entry.kind);
      const first = calculateIndicator(all.slice(0, 55), config), extended = calculateIndicator(all, config);
      assert.equal(first.error, undefined);
      assert.equal(extended.error, undefined);
      for (const line of first.lines) assert.deepEqual(extended.lines.find(value => value.key === line.key).points.filter(p => p.t <= all[54].t), line.points);
    }
    assert.equal(JSON.stringify(all), before);
  });

  it('uses the selected OHLC source and rejects malformed or unordered windows without bridging rows', () => {
    const input = bars([10, 20, 30]);
    input.forEach(bar => { bar.open -= 0.5; });
    const config = { ...createIndicator('sma'), source: 'ohlc4', params: { period: 1 } };
    assert.deepEqual(values(calculateIndicator(input, config)), [9.875, 19.875, 29.875]);
    for (const fields of [{ high: 0 }, { close: NaN }, { t: Infinity }, { low: '1' }, { t: start }]) {
      const broken = input.map(bar => ({ ...bar })); broken[1] = { ...broken[1], ...fields };
      const output = calculateIndicator(broken, config);
      assert.deepEqual(output.lines, []); assert.equal(output.error, 'INVALID_BARS');
    }
    assert.deepEqual(calculateIndicator(input, { ...config, enabled: false }).lines, []);
  });
});

describe('bounded custom expression parser', () => {
  it('evaluates precedence, unary signs, scalar broadcasts, series functions and ta aliases', () => {
    const sample = [1, 2, 6, 4, 10];
    const custom = expression => calculate('custom', sample, {}, { expression });
    assert.deepEqual(values(custom('1+2*3')), [7, 7, 7, 7, 7]);
    assert.deepEqual(values(custom('-(close-2)/2')), [0.5, 0, -2, -1, -4]);
    assert.deepEqual(values(custom('ta.ema(close,3)-sma(close,3)')), [0, -0.5, 6.75 - 20 / 3]);
    assert.deepEqual(values(custom('highest(close,3)-lowest(close,3)')), [5, 4, 6]);
    assert.deepEqual(values(custom('max(abs(-close),3)-min(close,3)')), [2, 1, 3, 1, 7]);
    assert.deepEqual(values(custom('ema(sma(close,3),2)')), [3.5, 20 / 3 * (2 / 3) + 3.5 / 3]);
    assert.deepEqual(values(custom('wma(close,3)')), values(calculate('wma', sample, { period: 3 })));
    assert.deepEqual(values(custom('rsi(close,3)')), values(calculate('rsi', sample, { period: 3 })));
    assert.deepEqual(values(custom('atr(3)')), values(calculate('atr', sample, { period: 3 })));
  });

  it('never executes JavaScript and rejects unsupported names, syntax, argument counts and periods', () => {
    global.__indicatorExecuted = false;
    const invalid = ['globalThis.__indicatorExecuted=true', 'constructor.constructor("return 1")()', 'close[0]', 'close;alert(1)', 'Math.max(close,1)', 'volume', 'foo(close)', 'sma(close)', 'abs(close,2)', 'min(close)', 'atr(close,3)', 'sma(close,0)', 'ema(close,501)', 'wma(close,2.5)', 'sma(close,close)', '((close)', 'close close', '1e999', '', '('.repeat(20) + 'close' + ')'.repeat(20), 'close+'.repeat(100) + 'close', '1'.repeat(513)];
    for (const expression of invalid) {
      const result = calculate('custom', [1, 2, 3], {}, { expression });
      assert.match(result.error, /^[A-Z_]+$/, expression); assert.deepEqual(result.lines, []);
    }
    assert.equal(global.__indicatorExecuted, false);
    delete global.__indicatorExecuted;
  });

  it('reports divide-by-zero and overflow without emitting nonfinite points', () => {
    for (const expression of ['close/0', '1e308*1e308', 'close/(close-close)']) {
      const result = calculate('custom', [1, 2, 3], {}, { expression });
      assert.match(result.error, /^FORMULA_(NUMBER|OVERFLOW)$/); assert.deepEqual(result.lines, []);
    }
  });
});

describe('indicator settings persistence', () => {
  it('defaults to only EMA20 and preserves an explicitly empty selection', () => {
    const defaults = defaultIndicators();
    assert.equal(defaults.length, 1); assert.equal(defaults[0].kind, 'ema');
    assert.equal(defaults[0].params.period, 20); assert.equal(defaults[0].enabled, true);
    assert.deepEqual(normalizeIndicators([]), []);
    assert.equal(createIndicator('custom').pane, 'separate');
    assert.equal(normalizeIndicators([{ kind: 'custom' }])[0].pane, 'separate');
    assert.equal(calculate('custom', [1, 2], {}, { expression: 'close', pane: 'overlay' }).pane, 'overlay');
    defaults[0].params.period = 3;
    assert.equal(defaultIndicators()[0].params.period, 20);
  });

  it('bounds count, IDs, colors, numeric parameters, source and formula without retaining unknown fields', () => {
    const item = { ...createIndicator('rsi'), id: 'same', color: 'url(evil)', params: { period: Infinity }, source: '__proto__', extra: 'discard' };
    const normalized = normalizeIndicators(Array(20).fill(item));
    assert.equal(normalized.length, 12); assert.equal(new Set(normalized.map(item => item.id)).size, 12);
    assert.equal(normalized[0].params.period, 14); assert.equal(normalized[0].source, 'close');
    assert.equal(normalized[0].extra, undefined); assert.match(normalized[0].color, /^#/);
    assert.equal(normalizeIndicators([{ ...item, params: { period: -10 } }])[0].params.period, 1);
    assert.equal(normalizeIndicators([{ ...item, params: { period: 999 } }])[0].params.period, 500);
    assert.deepEqual(normalizeIndicators([{ kind: 'javascript' }]), []);
  });

  it('round-trips local settings and tolerates unavailable, corrupt and oversized storage', () => {
    const previous = Object.getOwnPropertyDescriptor(global, 'localStorage');
    let saved = null;
    Object.defineProperty(global, 'localStorage', { configurable: true, writable: true, value: { getItem: key => { assert.equal(key, 'kairo-chart-indicators-v1'); return saved; }, setItem: (key, value) => { assert.equal(key, 'kairo-chart-indicators-v1'); saved = value; } } });
    try {
      assert.equal(readIndicators()[0].kind, 'ema');
      const config = { ...createIndicator('custom'), expression: 'highest(high,20)', pane: 'separate', enabled: false };
      saveIndicators([config]); assert.deepEqual(readIndicators(), normalizeIndicators([config]));
      saveIndicators([]); assert.deepEqual(readIndicators(), []);
      saved = '{'; assert.equal(readIndicators()[0].kind, 'ema');
      saved = ' '.repeat(24001); assert.equal(readIndicators()[0].kind, 'ema');
      global.localStorage = { getItem() { throw Error('blocked'); }, setItem() { throw Error('blocked'); } };
      assert.equal(readIndicators()[0].kind, 'ema'); assert.doesNotThrow(() => saveIndicators([config]));
      delete global.localStorage; assert.equal(readIndicators()[0].kind, 'ema');
    } finally { if (previous === undefined) delete global.localStorage; else Object.defineProperty(global, 'localStorage', previous); }
  });
});

describe('indicator error codes', () => {
  it('every code the library emits has user-facing copy in the manager', () => {
    const library = fs.readFileSync(filename, 'utf8');
    const manager = fs.readFileSync(path.join(__dirname, '../../web/src/components/IndicatorManager.tsx'), 'utf8');
    const codes = new Set([...library.matchAll(/(?:new Error\(|error: )'([A-Z_]{4,})'/g)].map(match => match[1]));
    codes.delete('CALC_FAILED'); // falls through to the generic copy
    assert.ok(codes.size >= 15);
    for (const code of codes) assert.ok(manager.includes(`${code}: () => ui(`), code);
  });
});
