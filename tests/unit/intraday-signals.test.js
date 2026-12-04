'use strict';
const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const { pacificDay, normalizeIntradaySignals } = loadTs(path.join(__dirname, '../../web/src/lib/intradaySignals.ts'));

describe('intraday signals', () => {
  it('uses the Pacific calendar date across the UTC midnight boundary', () => {
    assert.equal(pacificDay(new Date('2026-10-13T06:59:00Z')), '2026-10-12');
    assert.equal(pacificDay(new Date('2026-10-13T07:00:00Z')), '2026-10-13');
  });

  it('follows daylight saving time', () => {
    // PDT (UTC-7) until 2026-11-01 02:00 local, PST (UTC-8) after.
    assert.equal(pacificDay(new Date('2026-07-01T06:59:00Z')), '2026-06-30');
    assert.equal(pacificDay(new Date('2026-11-02T07:59:00Z')), '2026-11-01');
    assert.equal(pacificDay(new Date('2026-11-02T08:00:00Z')), '2026-11-02');
  });

  it('drops entries with a bad type or time', () => {
    const kept = normalizeIntradaySignals([
      { time: 1790000000, type: 'buy', reason: 'a' },
      { time: '2026-10-12T14:00:00Z', type: 'sell', reason: 'b' },
      { time: 1790000300, type: 'hold', reason: 'c' },
      { time: 'not a time', type: 'buy', reason: 'd' },
      { time: null, type: 'buy', reason: 'e' },
      null,
    ]);
    assert.deepEqual(kept.map(s => s.reason), ['a', 'b']);
    assert.deepEqual(normalizeIntradaySignals(undefined), []);
  });
});
