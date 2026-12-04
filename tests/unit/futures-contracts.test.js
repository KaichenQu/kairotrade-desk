'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const { FUTURES_CONTRACTS, futuresContract, formatUsd } = loadTs(path.join(__dirname, '../../web/src/lib/futuresContracts.ts'));

describe('futures contract metadata', () => {
  it('keeps tick value equal to tick size times multiplier for every contract', () => {
    assert.equal(Object.keys(FUTURES_CONTRACTS).length, 12);
    for (const contract of Object.values(FUTURES_CONTRACTS))
      assert.ok(Math.abs(contract.tickValue - contract.tickSize * contract.multiplier) < 1e-9, contract.root);
  });

  it('resolves continuous roots with or without an exchange prefix', () => {
    assert.equal(futuresContract('MES1!').tickValue, 1.25);
    assert.equal(futuresContract('CME_MINI:ES1!').multiplier, 50);
    assert.equal(futuresContract('NQ2!').root, 'NQ');
    assert.equal(futuresContract('COMEX_MINI:MGC1!').exchange, 'COMEX');
    assert.equal(futuresContract('M2K1!').root, 'M2K');
  });

  it('returns null for equities and non-continuous roots', () => {
    assert.equal(futuresContract('AAPL'), null);
    assert.equal(futuresContract('MESA'), null);
    assert.equal(futuresContract('XX1!'), null);
    assert.equal(futuresContract(undefined), null);
  });

  it('formats whole and fractional dollars', () => {
    assert.equal(formatUsd(12.5), '$12.50');
    assert.equal(formatUsd(5), '$5');
  });
});
