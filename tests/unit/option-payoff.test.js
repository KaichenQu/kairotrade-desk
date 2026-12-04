'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const { evaluateOptionPayoff } = loadTs(path.join(__dirname, '../../web/src/lib/optionPayoff.ts'));

const leg = (type, side, strike, premium, quantity = 1) => ({ type, side, strike, premium, quantity });
const evaluate = (legs, target = 110, extra = {}) => evaluateOptionPayoff({ expiry: '2026-12-18', legs, target, feePerContract: 0, ...extra });
const near = (actual, expected) => assert.ok(Math.abs(actual - expected) < 1e-7, `${actual} != ${expected}`);

describe('independent option expiration payoff', () => {
  it('uses premium per share and 100-share multiplier for both call and put buyers', () => {
    const call = evaluate([leg('call', 'buy', 100, 3)]);
    assert.equal(call.targetProfit, 700); assert.equal(call.maxLoss, 300); assert.equal(call.maxProfit, null);
    assert.equal(call.profitUnlimited, true); assert.deepEqual(call.breakevens, [103]);
    const put = evaluate([leg('put', 'buy', 100, 3)], 80);
    assert.equal(put.targetProfit, 1700); assert.equal(put.maxLoss, 300); assert.equal(put.maxProfit, 9700);
    assert.deepEqual(put.breakevens, [97]);
  });

  it('scales profit, premium and fees by a futures contract multiplier', () => {
    const call = evaluate([leg('call', 'buy', 100, 3)], 110, { multiplier: 5 });
    assert.equal(call.targetProfit, 35); assert.equal(call.maxLoss, 15); assert.equal(call.multiplier, 5);
    assert.deepEqual(call.breakevens, [103]);
  });

  it('recognizes unlimited short-call loss beyond the entire plotted range and bounded short-put downside', () => {
    const call = evaluate([leg('call', 'sell', 100, 3)], 1);
    assert.equal(call.maxLoss, null); assert.equal(call.lossUnlimited, true); assert.equal(call.maxProfit, 300);
    assert.deepEqual(call.breakevens, [103]);
    const put = evaluate([leg('put', 'sell', 100, 3)], 0);
    assert.equal(put.maxLoss, 9700); assert.equal(put.maxProfit, 300); assert.equal(put.lossUnlimited, false);
    assert.equal(put.targetProfit, -9700);
  });

  it('computes debit and credit vertical limits and breakevens across all strike segments', () => {
    const bullCall = evaluate([leg('call', 'buy', 100, 6), leg('call', 'sell', 110, 2)], 105);
    assert.equal(bullCall.targetProfit, 100); assert.equal(bullCall.maxLoss, 400); assert.equal(bullCall.maxProfit, 600);
    assert.deepEqual(bullCall.breakevens, [104]);
    const bearCall = evaluate([leg('call', 'sell', 100, 6), leg('call', 'buy', 110, 2)], 105);
    assert.equal(bearCall.targetProfit, -100); assert.equal(bearCall.maxLoss, 600); assert.equal(bearCall.maxProfit, 400);
    assert.deepEqual(bearCall.breakevens, [104]);
    const bearPut = evaluate([leg('put', 'buy', 110, 6), leg('put', 'sell', 100, 2)], 105);
    assert.equal(bearPut.maxLoss, 400); assert.equal(bearPut.maxProfit, 600); assert.deepEqual(bearPut.breakevens, [106]);
    const bullPut = evaluate([leg('put', 'sell', 110, 6), leg('put', 'buy', 100, 2)], 105);
    assert.equal(bullPut.maxLoss, 600); assert.equal(bullPut.maxProfit, 400); assert.deepEqual(bullPut.breakevens, [106]);
  });

  it('finds both neutral-condor breakevens without assuming market direction', () => {
    const result = evaluate([leg('put', 'buy', 90, 1), leg('put', 'sell', 95, 3), leg('call', 'sell', 105, 3), leg('call', 'buy', 110, 1)], 100);
    assert.equal(result.targetProfit, 400); assert.equal(result.netCost, -400);
    assert.equal(result.maxProfit, 400); assert.equal(result.maxLoss, 100); assert.deepEqual(result.breakevens, [91, 109]);
  });

  it('includes quantity and fees once per contract, shifts the breakeven and preserves inputs', () => {
    const input = { expiry: '2026-12-18', legs: [leg('call', 'buy', 100, 3, 2)], target: 105, spot: 101, feePerContract: .65 };
    const original = JSON.stringify(input);
    const result = evaluateOptionPayoff(input);
    near(result.targetProfit, 398.7); near(result.netCost, 601.3); near(result.maxLoss, 601.3);
    near(result.breakevens[0], 103.0065); assert.equal(result.fees, 1.3);
    assert.equal(JSON.stringify(input), original);
  });

  it('detects ratio-spread unlimited risk rather than treating a spread as automatically bounded', () => {
    const result = evaluate([leg('call', 'buy', 100, 5), leg('call', 'sell', 110, 2, 2)], 110);
    assert.equal(result.lossUnlimited, true); assert.equal(result.maxLoss, null);
    assert.equal(result.maxProfit, 900); assert.deepEqual(result.breakevens, [101, 119]);
  });

  it('represents zero-profit intervals and a completely offset position honestly', () => {
    const zeroCall = evaluate([leg('call', 'buy', 100, 0)]);
    assert.deepEqual(zeroCall.breakevenRanges, [{ from: 0, to: 100 }]); assert.deepEqual(zeroCall.breakevens, []);
    const offset = evaluate([leg('call', 'buy', 100, 3), leg('call', 'sell', 100, 3)]);
    assert.deepEqual(offset.breakevenRanges, [{ from: 0, to: null }]); assert.equal(offset.maxProfit, 0); assert.equal(offset.maxLoss, 0);
    const feeOnly = evaluate([leg('call', 'buy', 100, 3), leg('call', 'sell', 100, 3)], 110, { feePerContract: 1 });
    assert.equal(feeOnly.maxProfit, -2); assert.equal(feeOnly.maxLoss, 2); assert.deepEqual(feeOnly.breakevens, []);
  });

  it('validates the manual-input trust boundary and shared expiry without inventing absent quotes', () => {
    const good = { expiry: '2026-12-18', legs: [leg('call', 'buy', 100, 3)], target: 110, feePerContract: 0 };
    for (const patch of [{ expiry: '' }, { expiry: '2026-02-30' }, { target: NaN }, { target: -1 }, { spot: 0 }, { feePerContract: -1 }, { legs: [] }, { legs: Array(5).fill(good.legs[0]) }, { legs: [leg('call', 'buy', 0, 3)] }, { legs: [leg('call', 'buy', 100, undefined)] }, { legs: [leg('put', 'sell', 100, 2, 1.5)] }, { legs: [leg('stock', 'buy', 100, 3)] }]) {
      assert.throws(() => evaluateOptionPayoff({ ...good, ...patch }), { code: 'INVALID_OPTION_INPUT' });
    }
    const result = evaluate(good.legs);
    assert.equal(result.probability, undefined); assert.equal(result.greeks, undefined);
  });
});
