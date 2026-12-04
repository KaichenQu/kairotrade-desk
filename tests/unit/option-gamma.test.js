'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const { gammaByStrike } = loadTs(path.join(__dirname, '../../web/src/lib/optionGamma.ts'));

const contract = (type, strike, gamma, openInterest, multiplier = 100) => ({ type, strike, gamma, openInterest, multiplier });

describe('local indicative gamma', () => {
  it('uses actual spot and multiplier, with calls positive and puts negative at each strike', () => {
    const contracts = [contract('call', 100, .02, 100), contract('put', 100, .01, 50), contract('put', 105, .03, 20, 50)];
    const original = JSON.stringify(contracts);
    assert.deepEqual(gammaByStrike(contracts, 100), [
      { strike: 100, call: 20000, put: 5000, net: 15000 },
      { strike: 105, call: 0, put: 3000, net: -3000 },
    ]);
    assert.equal(JSON.stringify(contracts), original);
  });

  it('excludes missing inputs instead of treating them as zero exposure', () => {
    const contracts = [contract('call', 100, null, 100), contract('put', 105, .02, null), contract('call', 110, .02, 10, null), contract('put', 115, .02, 0)];
    assert.deepEqual(gammaByStrike(contracts, 100), [{ strike: 115, call: 0, put: 0, net: 0 }]);
    assert.deepEqual(gammaByStrike(contracts, 0), []);
    assert.deepEqual(gammaByStrike(contracts, NaN), []);
  });
});
