const { test, mock } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const Module = require('node:module');
const ts = require('../../web/node_modules/typescript');
const filename = require('node:path').resolve(__dirname, '../../web/src/lib/intradayStoreCore.ts');
const loaded = new Module(filename, module);
loaded._compile(ts.transpileModule(fs.readFileSync(filename, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 } }).outputText, filename);
const { IntradayStore, mergeIntradayBars, INTRADAY_REFRESH_MS, QUOTE_REFRESH_MS } = loaded.exports;

const settle = () => new Promise(resolve => setImmediate(resolve));
const series = (timestamps, closes, previousClose) => ({ timestamp: timestamps, close: closes, ...(previousClose ? { previousClose } : {}) });

test('timestamp merge replaces the partial bar, appends new bars, and drops the prior window', () => {
  const first = mergeIntradayBars([], series([1, 2, 3], [10, 11, 12]));
  const next = mergeIntradayBars(first, series([2, 3, 4, 4], [11, 13, null, 14]));
  assert.deepEqual(next, [{ t: 2, v: 11 }, { t: 3, v: 13 }, { t: 4, v: 14 }]);
  assert.equal(mergeIntradayBars(next, series([2, 3, 4], [11, 13, 14])), next);
  assert.deepEqual(mergeIntradayBars(next, series([100, 101], [20, 21])), [{ t: 100, v: 20 }, { t: 101, v: 21 }]);
  const gapped = mergeIntradayBars([], series([1, 2, 3], [10, null, 12]));
  assert.deepEqual(gapped, [{ t: 1, v: 10 }, { t: 2, v: null }, { t: 3, v: 12 }]);
});

test('strict-style duplicate registration coalesces the batch and preserves unchanged symbol identity', async () => {
  let now = 1000;
  const calls = [];
  let spyClose = 102;
  const store = new IntradayStore({
    now: () => now,
    spark: async (symbols, range) => {
      calls.push([range, symbols]);
      return Object.fromEntries(symbols.map(symbol => [symbol, range === '1d'
        ? series([1, 2], [100, symbol === 'SPY' ? spyClose : 202], 100)
        : series([1, 2], [90, 91])]));
    },
    quotes: async symbols => { calls.push(['quotes', symbols]); return { quotes: {} }; },
  });
  const offA = store.register(['SPY', 'QQQ']);
  offA();
  const offB = store.register(['QQQ', 'SPY']);
  await settle();
  assert.deepEqual(calls.map(call => call[0]), ['1d', 'quotes', '1mo']);
  assert.deepEqual(calls[0][1], ['QQQ', 'SPY']);
  const qqq = store.get('QQQ');
  const spy = store.get('SPY');
  now += INTRADAY_REFRESH_MS;
  await store.refresh();
  assert.equal(store.get('QQQ'), qqq);
  assert.equal(store.get('SPY'), spy);
  assert.equal(calls.filter(call => call[0] === 'quotes').length, 1);
  assert.equal(calls.filter(call => call[0] === '1mo').length, 1);
  spyClose = 103;
  now += INTRADAY_REFRESH_MS;
  await store.refresh();
  assert.equal(store.get('QQQ'), qqq);
  assert.notEqual(store.get('SPY'), spy);
  assert.equal(store.get('SPY').price, 103);
  offB();
});

test('quote supplies missing previous close, then 1d takes precedence at 150 seconds', async () => {
  let now = 1000;
  let intraday = series([1, 2], [100, 102]);
  const calls = { quote: 0, intraday: 0, month: 0 };
  const store = new IntradayStore({
    now: () => now,
    spark: async (symbols, range) => {
      calls[range === '1d' ? 'intraday' : 'month']++;
      return { SPY: range === '1d' ? intraday : series([1, 2], [90, 91]) };
    },
    quotes: async () => {
      calls.quote++;
      return { quotes: { SPY: { price: 99, prevClose: 98, changePct: 1.02, stale: true } } };
    },
  });
  const off = store.register(['SPY']);
  await settle();
  assert.equal(store.get('SPY').price, 99);
  assert.equal(store.get('SPY').change, 1);
  assert.equal(store.get('SPY').source, 'intraday');
  assert.equal(store.get('SPY').stale, true);
  intraday = series([1, 2, 3], [100, 102, 103], 100);
  now += INTRADAY_REFRESH_MS;
  await store.refresh();
  assert.equal(store.get('SPY').price, 103);
  assert.equal(store.get('SPY').change, 3);
  assert.equal(store.get('SPY').changePct, 3);
  assert.equal(store.get('SPY').stale, false);
  assert.equal(calls.quote, 1);
  now += QUOTE_REFRESH_MS - INTRADAY_REFRESH_MS;
  await store.refresh();
  assert.equal(calls.quote, 2);
  assert.equal(calls.month, 1);
  off();
});

test('more than 20 subscribed symbols split into bounded batches', async () => {
  const batches = [];
  const store = new IntradayStore({
    spark: async (symbols, range) => { if (range === '1d') batches.push(symbols); return {}; },
    quotes: async () => ({ quotes: {} }),
  });
  const off = store.register(Array.from({ length: 23 }, (_, index) => `X${index}`));
  await settle();
  assert.deepEqual(batches.map(batch => batch.length), [20, 3]);
  off();
});

test('US class-share spark keys use Yahoo spelling while quote keys stay original', async () => {
  const store = new IntradayStore({
    spark: async (_symbols, range) => range === '1d'
      ? { 'BRK-B': series([1, 2], [400, 402], 400) }
      : { 'BRK-B': series([1, 2], [390, 391]) },
    quotes: async () => ({ quotes: { 'BRK.B': { price: 399, prevClose: 398, changePct: 0.25 } } }),
  });
  const off = store.register(['BRK.B']);
  await settle();
  assert.equal(store.get('BRK.B').source, 'intraday');
  assert.equal(store.get('BRK.B').price, 402);
  assert.equal(store.get('BRK.B').changePct, 0.5);
  off();
});

test('pending or failed intraday refresh falls back to quote and marks cached bars stale', async () => {
  let now = 1000;
  let mode = 'ready';
  const store = new IntradayStore({
    now: () => now,
    spark: async (_symbols, range) => {
      if (range === '1mo') return {};
      if (mode === 'failed') throw new Error('offline');
      if (mode === 'pending') return { _snapshot: { pending: ['SPY'] } };
      return { SPY: series([1, 2], [100, 102], 100) };
    },
    quotes: async () => ({ quotes: { SPY: { price: 99, prevClose: 98, changePct: 1.02 } } }),
  });
  const off = store.register(['SPY']);
  await settle();
  assert.equal(store.get('SPY').price, 102);
  mode = 'failed';
  now += INTRADAY_REFRESH_MS;
  await store.refresh();
  assert.equal(store.get('SPY').price, 102);
  assert.equal(store.get('SPY').stale, true);
  mode = 'pending';
  now += INTRADAY_REFRESH_MS;
  await store.refresh();
  assert.equal(store.get('SPY').price, 99);
  assert.equal(store.get('SPY').pending, true);
  off();
});

test('a first intraday refresh that fails leaves the symbol pending, never stale', async () => {
  const store = new IntradayStore({
    now: () => 1000,
    spark: async () => { throw new Error('offline'); },
    quotes: async () => { throw new Error('offline'); },
  });
  const off = store.register(['SPY']);
  await settle();
  assert.equal(store.get('SPY').pending, true);
  assert.equal(store.get('SPY').stale, false);
  off();
});

test('fallback numbers share price and previous close even if quote percent disagrees', async () => {
  const store = new IntradayStore({
    spark: async () => ({ SPY: series([1, 2], [100, 105]) }),
    quotes: async () => ({ quotes: { SPY: { price: 99, prevClose: 100, changePct: 5 } } }),
  });
  const off = store.register(['SPY']);
  await settle();
  assert.equal(store.get('SPY').price, 99);
  assert.equal(store.get('SPY').change, -1);
  assert.equal(store.get('SPY').changePct, -1);
  off();
});

test('live closes update the same shared numbers and final point, then restore the snapshot', async () => {
  const store = new IntradayStore({
    spark: async () => ({ SPY: series([1, 2], [100, 102], 100) }),
    quotes: async () => ({ quotes: { SPY: { price: 99, prevClose: 100, changePct: -1 } } }),
  });
  const off = store.register(['SPY']);
  await settle();
  store.setLivePrice('SPY', 98);
  assert.equal(store.get('SPY').price, 98);
  assert.equal(store.get('SPY').change, -2);
  assert.equal(store.get('SPY').changePct, -2);
  assert.equal(store.get('SPY').points.at(-1).v, 98);
  store.setLivePrice('SPY', null);
  assert.equal(store.get('SPY').price, 102);
  assert.equal(store.get('SPY').changePct, 2);
  assert.equal(store.get('SPY').points.at(-1).v, 102);
  off();
});

test('a failed spark and quote fetch retry after 15s instead of blanking until the stamps expire', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    let now = 1000;
    let fail = true;
    const calls = [];
    const store = new IntradayStore({
      now: () => now,
      spark: async (_symbols, range) => {
        calls.push(range);
        if (range === '1mo') return {};
        if (fail) throw new Error('502');
        return { SPY: series([1, 2], [100, 102], 100) };
      },
      quotes: async () => {
        calls.push('quotes');
        if (fail) throw new Error('502');
        return { quotes: { SPY: { price: 99, prevClose: 98, changePct: 1.02 } } };
      },
    });
    const off = store.register(['SPY']);
    await settle();
    assert.equal(store.get('SPY').changePct, null);
    assert.equal(store.get('SPY').quoteError, true);
    fail = false;
    now += 15_000;
    mock.timers.tick(15_000);
    await settle();
    assert.equal(store.get('SPY').price, 102);
    assert.notEqual(store.get('SPY').changePct, null);
    assert.equal(store.get('SPY').quoteError, false);
    assert.equal(calls.filter(call => call === 'quotes').length, 2);
    off();
  } finally { mock.timers.reset(); }
});

test('retries back off 15s, 30s, 60s and then stop until the next interval', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    let now = 1000;
    let attempts = 0;
    const store = new IntradayStore({
      now: () => now,
      spark: async (_symbols, range) => { if (range !== '1mo') attempts++; throw new Error('502'); },
      quotes: async () => { throw new Error('502'); },
    });
    const off = store.register(['SPY']);
    await settle();
    assert.equal(attempts, 1);
    for (const [index, delay] of [15_000, 30_000, 60_000].entries()) {
      mock.timers.tick(delay - 1);
      await settle();
      assert.equal(attempts, index + 1);
      mock.timers.tick(1);
      await settle();
      assert.equal(attempts, index + 2);
    }
    mock.timers.tick(10 * 60_000);
    await settle();
    assert.equal(attempts, 4);
    off();
  } finally { mock.timers.reset(); }
});

test('1d batch reads each series own stale flag and falls back to the snapshot flag', async () => {
  const run = async (a, b) => {
    const store = new IntradayStore({
      spark: async (symbols, range) => (range === '1d' ? { _snapshot: { stale: true }, SPY: { ...series([1, 2], [100, 101]), ...a }, QQQ: { ...series([1, 2], [200, 201]), ...b } } : {}),
      quotes: async () => ({ quotes: {} }),
    });
    const off = store.register(['SPY', 'QQQ']);
    await settle();
    const out = [store.get('SPY').stale, store.get('QQQ').stale];
    off();
    return out;
  };
  assert.deepEqual(await run({ stale: true }, { stale: false }), [true, false]);
  assert.deepEqual(await run({}, {}), [true, true]);
});

test('a pending quote and a 1mo answer without a series are asked again on the next tick', async t => {
  let now = 1000;
  let serverReady = false; // the minute tick lands the snapshots about a minute after registration
  const calls = { quotes: [], '1d': 0, '1mo': [] };
  const store = new IntradayStore({
    now: () => now,
    // Yahoo has no intraday spark for these symbols, so 1d stays pending and the row depends on the quote and month.
    spark: async (symbols, range) => {
      if (range === '1d') { calls['1d']++; return { _snapshot: { pending: symbols, retryAfterSeconds: 60 } }; }
      calls['1mo'].push(symbols);
      const ready = symbols.filter(symbol => serverReady || symbol === 'AAPL');
      return { ...Object.fromEntries(ready.map(symbol => [symbol, series([1, 2], [10, 11])])),
        _snapshot: { pending: symbols.filter(symbol => !ready.includes(symbol)), retryAfterSeconds: 60 } };
    },
    quotes: async symbols => {
      calls.quotes.push(symbols);
      const ready = symbols.filter(symbol => serverReady || symbol === 'AAPL');
      return { quotes: Object.fromEntries(ready.map(symbol => [symbol, { price: 11, prevClose: 10, changePct: 10, asOf: '2026-11-24T21:00:00Z' }])),
        pending: symbols.filter(symbol => !ready.includes(symbol)), retryAfterSeconds: 60 };
    },
  });
  const off = store.register(['PDD', 'AAPL']);
  t.after(off); // a failed assertion must not leave the refresh interval holding the process open
  await settle();
  assert.equal(store.get('PDD').price, null);
  assert.equal(store.get('AAPL').price, 11);
  serverReady = true;
  now += INTRADAY_REFRESH_MS;
  await store.refresh();
  assert.equal(store.get('PDD').price, 11);
  assert.ok(store.get('PDD').points.length > 1);
  assert.deepEqual(calls.quotes, [['PDD', 'AAPL'], ['PDD']]);
  assert.deepEqual(calls['1mo'], [['PDD', 'AAPL'], ['PDD']]);
  for (let i = 0; i < 8; i++) { now += INTRADAY_REFRESH_MS; await store.refresh(); }
  assert.equal(calls.quotes.length, 2, 'an answered quote keeps its 12-hour cadence');
  assert.equal(calls['1mo'].length, 2, 'an answered month is not asked again');
});

test('a row drawn from intraday bars does not ask again for a missing 1mo series', async t => {
  let now = 1000;
  const months = [];
  const store = new IntradayStore({
    now: () => now,
    spark: async (symbols, range) => {
      if (range === '1mo') { months.push(symbols); return { _snapshot: { pending: symbols, retryAfterSeconds: 60 } }; }
      return Object.fromEntries(symbols.map(symbol => [symbol, series([1, 2], [100, 101], 99)]));
    },
    quotes: async () => ({ quotes: {}, pending: [] }),
  });
  t.after(store.register(['MES=F']));
  await settle();
  for (let i = 0; i < 3; i++) { now += INTRADAY_REFRESH_MS; await store.refresh(); }
  assert.equal(store.get('MES=F').source, 'intraday');
  assert.ok(months.length <= 2, `1mo asked ${months.length} times for a row the 1d lane draws`);
});
