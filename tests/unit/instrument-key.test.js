'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const lib = path.join(__dirname, '../../web/src/lib');
const futures = loadTs(path.join(lib, 'futuresContracts.ts'));
const sectors = loadTs(path.join(lib, 'sectors.ts'));
const { instrumentKey, aliasesOf, deskFuture } = loadTs(path.join(lib, 'instrumentKey.ts'), { './futuresContracts': futures, './sectors': sectors });

test('every spelling of one ticker names one instrument', () => {
  const table = [
    ['NYSE:DELL', 'NYSE:DELL'], // watchlist stock under its own exchange
    ['NASDAQ:DELL', 'NYSE:DELL'], // watchlist stock under a wrong US exchange (header kept the last one, a typed link)
    ['US:DELL', 'NYSE:DELL'],
    ['NYSE:F', 'US:F'], // a US stock outside the watchlist goes to the US auto market
    ['NASDAQ:ACME', 'US:ACME'],
    ['US:ACME', 'US:ACME'],
    ['CME_MINI:MNQ', 'CME_MINI:MNQ1!'], // a futures root under its own exchange
    ['CME_MINI:MNQ1!', 'CME_MINI:MNQ1!'],
    ['NASDAQ:MNQ1!', 'CME_MINI:MNQ1!'], // a contract under any exchange
    ['CME:MES1!', 'CME_MINI:MES1!'],
    ['NYSEARCA:MGC', 'US:MGC'], // an ETF sharing a futures root
    ['HKEX:BABA', 'HKEX:BABA'], // outside the US: as given
  ];
  for (const [input, expected] of table) assert.equal(instrumentKey(input), expected, input);
});

test('aliases are exactly the saved spellings that name the instrument, from the same rule', () => {
  const saved = ['NYSE:DELL', 'NASDAQ:DELL', 'US:DELL', 'HKEX:DELL', 'CME:MES1!', 'CME_MINI:MES', 'NASDAQ:MES', 'NYSEARCA:MGC', 'COMEX_MINI:MGC', 'NASDAQ:ACME'];
  assert.deepEqual(aliasesOf('NYSE:DELL', saved), ['NASDAQ:DELL', 'US:DELL']);
  assert.deepEqual(aliasesOf('CME_MINI:MES1!', saved), ['CME:MES1!', 'CME_MINI:MES']);
  assert.deepEqual(aliasesOf('COMEX_MINI:MGC1!', saved), ['COMEX_MINI:MGC']);
  assert.deepEqual(aliasesOf('US:MGC', saved), ['NYSEARCA:MGC']);
  assert.deepEqual(aliasesOf('US:ACME', saved), ['NASDAQ:ACME']);
  for (const name of ['NYSE:DELL', 'CME_MINI:MES1!', 'US:MGC']) for (const alias of aliasesOf(name, saved)) assert.equal(instrumentKey(alias), name);
});

test('a futures root counts only with no exchange or its own; a contract always does', () => {
  assert.equal(deskFuture('MGC')?.s, 'MGC1!');
  assert.equal(deskFuture('MGC', 'COMEX_MINI')?.s, 'MGC1!');
  assert.equal(deskFuture('MGC', 'NYSEARCA'), undefined);
  assert.equal(deskFuture('MGC1!', 'NYSEARCA')?.s, 'MGC1!');
});
