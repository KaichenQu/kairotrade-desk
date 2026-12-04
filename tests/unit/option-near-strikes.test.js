'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const { nearStrikeRows } = loadTs(path.join(__dirname, '../../web/src/lib/optionGamma.ts'));

const strikes = (result) => result.rows.map(row => row.strike);
const quote = (mid) => (mid === undefined ? undefined : { bid: mid - 0.1, ask: mid + 0.1 });
const row = (strike, call, put) => ({ strike, call: quote(call), put: quote(put) });
const ladder = Array.from({ length: 20 }, (_, i) => row(100 + i * 10));

describe('nearStrikeRows', () => {
  it('takes four strikes at or below the spot and four above, with the divider between', () => {
    const result = nearStrikeRows(ladder, 147);
    assert.deepEqual(strikes(result), [110, 120, 130, 140, 150, 160, 170, 180]);
    assert.equal(result.spotIndex, 4);
  });

  it('puts the divider first when the spot is below every strike', () => {
    const result = nearStrikeRows(ladder, 50);
    assert.deepEqual(strikes(result), [100, 110, 120, 130]);
    assert.equal(result.spotIndex, 0);
  });

  it('puts the divider last when the spot is above every strike', () => {
    const result = nearStrikeRows(ladder, 999);
    assert.deepEqual(strikes(result), [260, 270, 280, 290]);
    assert.equal(result.spotIndex, 4);
  });

  it('counts a strike equal to the spot as below it', () => {
    const result = nearStrikeRows(ladder, 150);
    assert.deepEqual(strikes(result), [120, 130, 140, 150, 160, 170, 180, 190]);
    assert.equal(result.spotIndex, 4);
  });

  it('anchors on put-call parity when there is no spot, and reports no divider', () => {
    // Call mid falls and put mid rises with the strike; they meet at 150.
    const rows = ladder.map(r => row(r.strike, 15 - (r.strike - 100) / 10, 5 + (r.strike - 100) / 10));
    for (const spot of [0, NaN, -1]) {
      const result = nearStrikeRows(rows, spot);
      assert.deepEqual(strikes(result), [120, 130, 140, 150, 160, 170, 180, 190]);
      assert.equal(result.spotIndex, null);
    }
  });

  it('returns every row when there is neither a spot nor a pair of quotes', () => {
    const rows = [row(100, 5), row(110, undefined, 5), row(120)];
    const result = nearStrikeRows(rows, -1);
    assert.equal(result.rows, rows);
    assert.equal(result.spotIndex, null);
  });
});
