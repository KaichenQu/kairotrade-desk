'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const lib = file => path.join(__dirname, '../../web/src/lib', file);
const load = favs => {
  const sectors = loadTs(lib('sectors.ts'));
  const chartCache = loadTs(lib('chartCache.ts'), { './chartData': {}, './storage': { KEYS: {}, readRaw: () => '', writeJSON() {} }, './sectors': sectors });
  const futures = loadTs(lib('futuresContracts.ts'));
  return loadTs(lib('symbolLookup.ts'), {
    './chartCache': chartCache,
    './futuresContracts': futures,
    './instrumentKey': loadTs(lib('instrumentKey.ts'), { './futuresContracts': futures, './sectors': sectors }),
    './sectors': sectors,
    './storage': { KEYS: { watchlistFavs: 'favs' }, readJSON: () => favs },
  });
};

describe('lookupSymbol exchange for tiles', () => {
  for (const [symbol, old, exchange] of [['QBTS', 'NYSE', 'NASDAQ'], ['ITA', 'AMEX', 'CBOE']]) {
    it(`${symbol} resolves to ${exchange} over a saved ${old} favourite`, () => {
      const { lookupSymbol } = load([`${old}:${symbol}`]);
      assert.deepEqual({ ...lookupSymbol(symbol) }, { symbol, exchange, listed: true });
    });
    it(`${symbol} keeps an exchange typed with it`, () => {
      assert.equal(load([]).lookupSymbol(`${old}:${symbol}`).exchange, old);
    });
  }
  it('BABA keeps a saved non-US HKEX favourite', () => {
    const { lookupSymbol } = load(['HKEX:BABA']);
    assert.deepEqual({ ...lookupSymbol('BABA') }, { symbol: 'BABA', exchange: 'HKEX', listed: true });
  });
  it('BABA with no favourite resolves to its tile exchange', () => {
    assert.equal(load([]).lookupSymbol('BABA').exchange, 'NYSE');
  });
});
