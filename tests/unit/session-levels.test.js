'use strict';
const { describe, it, beforeEach } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');
const compileLib = (name, deps) => loadTs(path.join(__dirname, '../../web/src/lib', name), deps);
const storage = compileLib('storage.ts', { './privateStorage': compileLib('privateStorage.ts') });
const { sessionLevels, readSessionLevels, saveSessionLevels, defaultSessionLevels } = compileLib('sessionLevels.ts', { './storage': storage });

// [year, month (1-based), day, hour UTC, minute UTC]
const at = (y, m, d, h, min) => Date.UTC(y, m - 1, d, h, min) / 1000;
const bar = (t, high, low, close, volume = 10) => ({ t, open: close, high, low, close, volume });
const near = (actual, expected, epsilon = 1e-9) => assert.ok(Math.abs(actual - expected) < epsilon, `${actual} != ${expected}`);
const price = (result, key) => result.levels.find(level => level.key === key)?.price;

// October 2026 is EDT (UTC-4): RTH 09:30-16:00 ET is 13:30-20:00 UTC.
const monday = [
  bar(at(2026, 10, 12, 13, 30), 110, 95, 105),
  bar(at(2026, 10, 12, 13, 35), 112, 100, 108),
  bar(at(2026, 10, 12, 19, 55), 107, 101, 103, 5),
];
const overnight = [
  bar(at(2026, 10, 12, 20, 0), 120, 102, 110), // 16:00 ET is already ETH
  bar(at(2026, 10, 12, 22, 0), 121, 99, 100),
  bar(at(2026, 10, 13, 7, 0), 118, 97, 98),
  bar(at(2026, 10, 13, 13, 0), 119, 98, 99),
];
const tuesday = [
  bar(at(2026, 10, 13, 13, 30), 101, 99, 100, 100),
  bar(at(2026, 10, 13, 13, 35), 103, 100, 102, 200),
  bar(at(2026, 10, 13, 13, 40), 104, 101, 103, 100),
  bar(at(2026, 10, 13, 13, 45), 110, 90, 100, 100),
];

// 1h bars open on the hour: 09:00 ET (13:00 UTC) spans 09:00-10:00 and overlaps RTH, 16:00 ET does not.
const hourlyMonday = [13, 14, 15, 16, 17, 18, 19].map((h, i) => bar(at(2026, 10, 12, h, 0), 110 + i, 100 + i, 105 + i)); // 09:00 ET ... 15:00 ET
hourlyMonday[0] = bar(at(2026, 10, 12, 13, 0), 130, 90, 100); // 09:00 bar holds the session extremes
const hourlyOvernight = [
  bar(at(2026, 10, 12, 20, 0), 140, 104, 110), // 16:00 ET
  bar(at(2026, 10, 12, 23, 0), 120, 80, 100),
  bar(at(2026, 10, 13, 7, 0), 118, 97, 98),
];
const hourlyTuesday = [
  bar(at(2026, 10, 13, 13, 0), 101, 99, 100, 100), // 09:00 ET
  bar(at(2026, 10, 13, 14, 0), 103, 100, 102, 200), // 10:00 ET
];

describe('session levels', () => {
  it('treats the 1h 09:00 bar as RTH for prior levels and VWAP but not overnight', () => {
    const result = sessionLevels([...hourlyMonday, ...hourlyOvernight, ...hourlyTuesday], '1h', 15);
    assert.equal(price(result, 'priorHigh'), 130);
    assert.equal(price(result, 'priorLow'), 90);
    assert.equal(price(result, 'priorClose'), 111);
    assert.equal(price(result, 'onHigh'), 140);
    assert.equal(price(result, 'onLow'), 80);
    assert.equal(price(result, 'orHigh'), undefined);
    assert.deepEqual(result.vwap.map(point => point.t), hourlyTuesday.map(b => b.t));
    near(result.vwap[0].value, 100);
  });

  it('keeps the 5m 09:25 bar out of RTH', () => {
    const early = bar(at(2026, 10, 13, 13, 25), 500, 1, 50);
    const result = sessionLevels([...monday, early, ...tuesday], '5m', 15);
    assert.equal(price(result, 'onHigh'), 500);
    assert.equal(price(result, 'orHigh'), 104);
    assert.equal(result.vwap[0].t, tuesday[0].t);
  });

  it('derives prior RTH, overnight, opening range and VWAP across the overnight boundary', () => {
    const result = sessionLevels([...monday, ...overnight, ...tuesday], '5m', 15);
    assert.equal(price(result, 'priorHigh'), 112);
    assert.equal(price(result, 'priorLow'), 95);
    assert.equal(price(result, 'priorClose'), 103);
    assert.equal(price(result, 'onHigh'), 121);
    assert.equal(price(result, 'onLow'), 97);
    assert.equal(price(result, 'orHigh'), 104);
    assert.equal(price(result, 'orLow'), 99);
    assert.deepEqual(result.vwap.map(point => point.t), tuesday.map(b => b.t));
    near(result.vwap[0].value, 100);
    near(result.vwap[1].value, (100 * 100 + (305 / 3) * 200) / 300);
    near(result.vwap[2].value, (100 * 100 + (305 / 3) * 200 + (308 / 3) * 100) / 400);
    near(result.vwap[3].value, (100 * 100 + (305 / 3) * 200 + (308 / 3) * 100 + 100 * 100) / 500);
  });

  it('uses a narrower opening range for 5 minutes and skips it for coarser bars', () => {
    const five = sessionLevels([...monday, ...overnight, ...tuesday], '5m', 5);
    assert.equal(price(five, 'orHigh'), 101);
    assert.equal(price(five, 'orLow'), 99);
    const fifteen = sessionLevels([...monday, ...overnight, ...tuesday], '15m', 5);
    assert.equal(price(fifteen, 'orHigh'), undefined);
    assert.equal(price(fifteen, 'orLow'), undefined);
    assert.equal(price(sessionLevels([...monday, ...overnight, ...tuesday], '15m', 15), 'orHigh'), 104);
    assert.equal(price(sessionLevels([...monday, ...overnight, ...tuesday], '1h', 30), 'orHigh'), undefined);
  });

  it('classifies RTH by New York time across the March 2026 DST switch', () => {
    const friday = [
      bar(at(2026, 3, 6, 14, 30), 50, 40, 45), // 09:30 EST
      bar(at(2026, 3, 6, 14, 35), 52, 44, 51),
      bar(at(2026, 3, 6, 20, 55), 49, 46, 47), // 15:55 EST
      bar(at(2026, 3, 6, 21, 0), 60, 46, 58), // 16:00 EST, ETH
    ];
    const mondayDst = [
      bar(at(2026, 3, 9, 13, 0), 55, 41, 53), // 09:00 EDT, ETH
      bar(at(2026, 3, 9, 13, 30), 54, 50, 52, 20), // 09:30 EDT, RTH
    ];
    const result = sessionLevels([...friday, ...mondayDst], '5m', 15);
    assert.equal(price(result, 'priorHigh'), 52);
    assert.equal(price(result, 'priorLow'), 40);
    assert.equal(price(result, 'priorClose'), 47);
    assert.equal(price(result, 'onHigh'), 60);
    assert.equal(price(result, 'onLow'), 41);
    assert.deepEqual(result.vwap.map(point => point.t), [at(2026, 3, 9, 13, 30)]);
    near(result.vwap[0].value, (54 + 50 + 52) / 3);
  });

  it('anchors to the next session when the last bar is ETH, with no OR or VWAP', () => {
    const result = sessionLevels([...monday, ...overnight, ...tuesday, bar(at(2026, 10, 13, 22, 0), 105, 95, 101)], '5m', 15);
    assert.equal(price(result, 'priorHigh'), 110);
    assert.equal(price(result, 'priorLow'), 90);
    assert.equal(price(result, 'priorClose'), 100);
    assert.equal(price(result, 'onHigh'), 105);
    assert.equal(price(result, 'onLow'), 95);
    assert.equal(price(result, 'orHigh'), undefined);
    assert.equal(result.vwap, null);
  });

  it('rolls a Friday-evening last bar over to Monday', () => {
    const result = sessionLevels([
      bar(at(2026, 10, 9, 13, 30), 10, 8, 9),
      bar(at(2026, 10, 9, 22, 0), 12, 7, 11),
    ], '5m', 15);
    assert.equal(price(result, 'priorHigh'), 10);
    assert.equal(price(result, 'onHigh'), 12);
    assert.equal(result.vwap, null);
  });

  it('returns null for non-intraday intervals and empty input', () => {
    assert.equal(sessionLevels([...monday, ...tuesday], '1d', 15), null);
    assert.equal(sessionLevels([], '5m', 15), null);
  });

  it('skips VWAP when the session has no volume', () => {
    const result = sessionLevels([bar(at(2026, 10, 13, 13, 30), 101, 99, 100, 0)], '5m', 15);
    assert.equal(result.vwap, null);
  });
});

describe('session levels config', () => {
  let store;
  beforeEach(() => {
    store = new Map();
    global.localStorage = { getItem: key => store.has(key) ? store.get(key) : null, setItem: (key, value) => store.set(key, value) };
  });
  it('defaults to everything off with a 15 minute range', () => {
    assert.deepEqual(readSessionLevels(), defaultSessionLevels());
    assert.equal(readSessionLevels().orMinutes, 15);
    assert.ok(Object.entries(readSessionLevels()).every(([key, value]) => key === 'orMinutes' || value === false));
  });
  it('round-trips and normalizes unknown input', () => {
    saveSessionLevels({ priorHigh: true, vwap: true, orMinutes: 30, onLow: 'yes', bogus: true });
    const saved = JSON.parse(store.get('ab-session-levels'));
    assert.equal(saved.priorHigh, true);
    assert.equal(saved.vwap, true);
    assert.equal(saved.onLow, false);
    assert.equal(saved.orMinutes, 30);
    assert.equal('bogus' in saved, false);
    assert.deepEqual(readSessionLevels(), saved);
    store.set('ab-session-levels', JSON.stringify({ orMinutes: 7, orHigh: true }));
    assert.equal(readSessionLevels().orMinutes, 15);
    assert.equal(readSessionLevels().orHigh, true);
    store.set('ab-session-levels', '{broken');
    assert.deepEqual(readSessionLevels(), defaultSessionLevels());
  });
});
