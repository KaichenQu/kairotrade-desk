'use strict';
const { describe, it, beforeEach, afterEach } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const load = require('./load-ts').loadTs;
const loadTs = (name, dependencies) => load(path.join(__dirname, '../../web/src/lib', name), dependencies);
const storage = loadTs('storage.ts', { './privateStorage': loadTs('privateStorage.ts') });
const api = loadTs('chartCache.ts', { './chartData': loadTs('chartData.ts'), './storage': storage, './sectors': loadTs('sectors.ts') });
const KEY = 'kairo-chart-snapshots:v1';
function bars(count = 24) { return Array.from({ length: count }, (_, i) => ({ t: 1792180800 + i * 300, open: 100 + i, high: 102 + i, low: 99 + i, close: 101 + i, volume: 1000 + i })); }
function snapshot(symbol = 'NVDA', exchange = 'NASDAQ', interval = '5m') { return { version: 1, instrument: api.chartInstrument(symbol, exchange, interval), bars: bars(), source: 'Yahoo Finance', delayed: true, asOf: '2026-10-16T20:00:00.000Z', storedAt: Date.now(), volumeComplete: true }; }
describe('bounded validated local chart snapshots', () => {
  let previous; let values;
  beforeEach(() => { previous = Object.getOwnPropertyDescriptor(global, 'localStorage'); values = new Map(); Object.defineProperty(global, 'localStorage', { configurable: true, writable: true, value: { getItem: key => values.get(key) || null, setItem: (key, value) => values.set(key, value) } }); });
  afterEach(() => { if (previous === undefined) delete global.localStorage; else Object.defineProperty(global, 'localStorage', previous); });
  it('isolates symbol, exchange, interval and market while preserving actual source metadata', () => {
    const us = snapshot('000001', 'NASDAQ', '1d'); const cn = snapshot('000001', 'SZSE', '1d');
    api.writeChartSnapshot(us); api.writeChartSnapshot(cn);
    assert.notEqual(api.chartSnapshotKey(us.instrument), api.chartSnapshotKey(cn.instrument));
    assert.deepEqual(api.readChartSnapshot(us.instrument), us);
    assert.equal(api.readChartSnapshot(api.chartInstrument('000001', 'NASDAQ', '5m')), null);
    assert.equal(api.readChartSnapshot(cn.instrument).instrument.market, 'cn');
    assert.equal(api.readChartSnapshot(us.instrument).asOf, us.asOf);
    assert.equal(api.chartInstrument('NVDA?token=x', 'NASDAQ', '1d'), null);
  });
  it('rejects entire malformed windows without joining across a bad candle or duplicate time', () => {
    const input = bars();
    for (const changed of [{ high: 90 }, { close: '100' }, { t: 0 }, { t: Infinity }, { t: 1792180800.5 }, { t: undefined, time: "2026-02-30T00:00:00Z" }, { low: NaN }, { volume: -1 }, { open: 1e100, high: 1e100 }]) {
      const invalid = [...input]; invalid[10] = { ...invalid[10], ...changed };
      assert.equal(api.validateChartWindow(invalid), null);
    }
    assert.equal(api.validateChartWindow([...input, input.at(-1)]), null);
    assert.equal(api.validateChartWindow([...input].reverse()), null);
    const missing = input.map(({ volume, ...bar }) => bar);
    const value = api.validateChartWindow(missing);
    assert.equal(value.volumeComplete, false); assert.ok(value.bars.every(bar => bar.volume === 0));
    assert.equal(api.validateChartWindow(Array(1201).fill(input[0])), null);
  });
  it('bounds entries and bars and expires old snapshots without updating saved timestamps', () => {
    for (let i = 0; i < 12; i++) api.writeChartSnapshot(snapshot(`TEST${i}`));
    assert.equal(JSON.parse(values.get(KEY)).length, 8);
    const value = snapshot('LARGE'); value.bars = bars(1000); api.writeChartSnapshot(value);
    const hit = api.readChartSnapshot(value.instrument);
    assert.equal(hit.bars.length, 500); assert.equal(hit.storedAt, value.storedAt);
    assert.equal(api.readChartSnapshot(value.instrument, value.storedAt + 8 * 86400000), null);
    assert.equal(api.readLastChartSnapshot().instrument.symbol, 'LARGE');
  });
  it('rejects corrupted cache and source claims while retaining unknown volume status', () => {
    const good = snapshot();
    for (const change of [{ version: 7 }, { storedAt: Date.now() + 120000 }, { source: '<img>' }, { asOf: 'bad' }, { delayed: 'yes' }, { instrument: { ...good.instrument, market: 'cn' } }, { bars: [{ ...bars()[0], high: 0 }] }]) {
      values.set(KEY, JSON.stringify([{ ...good, ...change }])); assert.equal(api.readChartSnapshot(good.instrument), null);
    }
    values.set(KEY, '{bad'); assert.equal(api.readLastChartSnapshot(), null);
    good.volumeComplete = false; api.writeChartSnapshot(good); assert.equal(api.readChartSnapshot(good.instrument).volumeComplete, false);
  });
  it('ignores the retired ab-bars windows: no writer remains, so they carry no source and are never shown', () => {
    const value = snapshot(); const recent = bars().map((bar, i) => ({ ...bar, t: Math.floor(Date.now() / 1000) - (24 - i) * 300 }));
    values.set('ab-bars:NVDA:NASDAQ:5m', JSON.stringify(recent));
    assert.equal(api.readChartSnapshot(value.instrument), null);
  });
  it('tolerates storage restrictions and never requires cache access to validate source OHLC', () => {
    global.localStorage = { getItem() { throw new Error('blocked'); }, setItem() { throw new Error('quota'); } };
    assert.equal(api.readLastChartSnapshot(), null); assert.equal(api.savedChartSetting('ab-symbol', 'NVDA'), 'NVDA');
    assert.doesNotThrow(() => api.writeChartSnapshot(snapshot())); assert.equal(api.validateChartWindow(bars()).bars.length, 24);
  });
});
