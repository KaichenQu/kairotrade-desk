'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const web = path.join(__dirname, '../../web/src');
const store = new Map();
global.localStorage = {
  get length() { return store.size; },
  key: index => [...store.keys()][index] ?? null,
  getItem: key => (store.has(key) ? store.get(key) : null),
  setItem: (key, value) => { store.set(key, String(value)); },
  removeItem: key => { store.delete(key); },
};
const privateStorage = loadTs(path.join(web, 'lib/privateStorage.ts'));
const storage = loadTs(path.join(web, 'lib/storage.ts'), { './privateStorage': privateStorage });
const instrumentKey = loadTs(path.join(web, 'lib/instrumentKey.ts'), { './futuresContracts': loadTs(path.join(web, 'lib/futuresContracts.ts')), './sectors': loadTs(path.join(web, 'lib/sectors.ts')) });
const { writeSignals, readSignals, mergeSignals, MAX_SIGNAL_INSTRUMENTS } = loadTs(path.join(web, 'features/desk/aiSignalHistory.ts'), { '../../lib/storage': storage, '../../lib/instrumentKey': instrumentKey });

// Mid-October 2026: later than the legacy signals' 2 January.
const BASE = Date.UTC(2026, 9, 15);
const signal = at => ({ time: '11-26 09:30', type: 'buy', reason: 'test', manual: false, ...(at === undefined ? {} : { at }) });
const owned = () => [...store.keys()].filter(key => key.startsWith('kairo-ai-signals:') && key.endsWith(':preview'));

test('past the cap the histories whose newest signal is oldest go first; the one just written and other owners stay', () => {
  store.clear();
  store.set('kairo-ai-signals:NASDAQ:OTHER:user-B', JSON.stringify([signal(1)]));
  // A history saved before signals carried a time ranks by its own time: 2 January, older than every other here.
  store.set('kairo-ai-signals:US:LEGACY:preview', JSON.stringify([{ ...signal(), time: '01-02 09:30' }]));
  for (let index = 1; index < MAX_SIGNAL_INSTRUMENTS; index++) assert.equal(writeSignals('NASDAQ', `S${index}`, [signal(BASE + 1000 + index), signal(BASE + index)]), true);
  assert.equal(owned().length, MAX_SIGNAL_INSTRUMENTS);
  writeSignals('NASDAQ', 'NEW', [signal(BASE + 5000)]);
  assert.equal(owned().length, MAX_SIGNAL_INSTRUMENTS);
  assert.equal(store.has('kairo-ai-signals:US:LEGACY:preview'), false);
  writeSignals('NASDAQ', 'LATEST', [signal(BASE + 6000)]);
  assert.equal(owned().length, MAX_SIGNAL_INSTRUMENTS);
  assert.equal(store.has('kairo-ai-signals:US:S1:preview'), false);
  assert.equal(store.has('kairo-ai-signals:US:S2:preview'), true);
  assert.deepEqual(readSignals('NASDAQ', 'LATEST'), [signal(BASE + 6000)]);
  assert.equal(store.has('kairo-ai-signals:NASDAQ:OTHER:user-B'), true);
});

test('an old instrument written again moves to the newest and survives the next prune', () => {
  store.clear();
  for (let index = 0; index < MAX_SIGNAL_INSTRUMENTS; index++) writeSignals('NASDAQ', `S${index}`, [signal(1000 + index)]);
  writeSignals('NASDAQ', 'S0', [signal(9000), signal(1000)]);
  writeSignals('NASDAQ', 'NEW', [signal(9500)]);
  assert.equal(store.has('kairo-ai-signals:US:S0:preview'), true);
  assert.equal(store.has('kairo-ai-signals:US:S1:preview'), false);
});

test('histories saved before signals carried a time rank by their newest signal time, not by key order', () => {
  store.clear();
  const legacy = time => [{ time, type: 'buy', reason: 'test', manual: false }];
  // Written oldest first, so the newest legacy history is last in key order, where a key-order prune would drop it.
  for (let index = 0; index < MAX_SIGNAL_INSTRUMENTS; index++) {
    const day = String(1 + index).padStart(2, '0');
    store.set(`kairo-ai-signals:US:L${index}:preview`, JSON.stringify(legacy(`01-${day} 09:30`)));
  }
  writeSignals('NASDAQ', 'NEW', [signal(Date.now())]);
  assert.equal(store.has('kairo-ai-signals:US:L0:preview'), false);
  assert.equal(store.has(`kairo-ai-signals:US:L${MAX_SIGNAL_INSTRUMENTS - 1}:preview`), true);
});

test('signal histories share the drawings instrument names: a spelling saved earlier is read and moved on the next write', () => {
  store.clear();
  store.set('kairo-ai-signals:NASDAQ:DELL:preview', JSON.stringify([signal(1000)]));
  assert.deepEqual(readSignals('NYSE', 'DELL'), [signal(1000)]);
  assert.equal(writeSignals('NYSE', 'DELL', mergeSignals([signal(2000)], readSignals('NYSE', 'DELL'))), true);
  assert.deepEqual(JSON.parse(store.get('kairo-ai-signals:NYSE:DELL:preview')), [signal(2000), signal(1000)]);
  assert.equal(store.has('kairo-ai-signals:NASDAQ:DELL:preview'), false);
});

test('a write keeps the history on screen even when another tab has pruned it from storage', () => {
  store.clear();
  const shown = [signal(1000), signal(900)];
  assert.deepEqual(mergeSignals([signal(2000)], readSignals('NYSE', 'DELL'), shown), [signal(2000), signal(1000), signal(900)]);
  assert.deepEqual(mergeSignals([signal(2000)], [signal(1000)], shown), [signal(2000), signal(1000), signal(900)]);
});
