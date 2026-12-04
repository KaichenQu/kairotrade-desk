const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const { ladderGeometry, shareCount, accountDigits, formatLevel, BELOW, ABOVE } = loadTs(path.resolve(__dirname, '../../web/src/lib/scanLadder.ts'));
const { normalizeScan } = loadTs(path.resolve(__dirname, '../../web/src/lib/scan.ts'), { './apiOrigin': { ApiError: class {}, apiJSON: async () => ({}) } });

const close = (actual, expected) => assert.ok(Math.abs(actual - expected) < 0.005, `${actual} ≉ ${expected}`);
const TTEK = { entry: 40.37, stop: 38.49, target1: 44.13, noChase: 41.58, price: 40.1 };

test('the TTEK row sits on the shared axis: entry at one third, 1 % of price = 1/30 of the track', () => {
  assert.equal(BELOW + ABOVE, 30);
  const g = ladderGeometry(TTEK);
  close(g.entry, 100 / 3);
  close(g.stop, 17.81);
  close(g.target, 64.38);
  close(g.noChase, 43.32);
  close(g.price, 31.10);
  // Dot and tick sit between stop and target, so the labels anchor on the bar ends.
  assert.equal(g.stopLabel, g.stop);
  assert.equal(g.targetLabel, g.target);
  assert.equal(g.stopClipped, false);
  assert.equal(g.targetClipped, false);
});

test('a no-chase tick beyond target 1 (tiny R) moves the target label past the tick', () => {
  const g = ladderGeometry({ entry: 50, stop: 49.8, target1: 50.4, noChase: 51.5, price: 50.1 });
  assert.ok(g.noChase > g.target);
  assert.equal(g.targetLabel, g.noChase);
  assert.equal(g.stopLabel, g.stop);
});

test('a price below the stop moves the stop label left of the dot', () => {
  const g = ladderGeometry({ ...TTEK, price: 37.9 });
  assert.ok(g.price < g.stop);
  assert.equal(g.stopLabel, g.price);
  assert.equal(g.targetLabel, g.target);
});

test('no price leaves the dot out and the labels on the bar ends', () => {
  const g = ladderGeometry({ ...TTEK, price: null });
  assert.equal(g.price, null);
  assert.equal(g.stopLabel, g.stop);
});

test('an R wider than 10 % or a 2R past 20 % clamps to the track ends and flags the clipped end', () => {
  const g = ladderGeometry({ entry: 10, stop: 8.5, target1: 13, noChase: 10.4, price: 9.9 });
  assert.equal(g.stop, 0);
  assert.equal(g.target, 100);
  assert.equal(g.stopLabel, 0);
  assert.equal(g.targetLabel, 100);
  assert.equal(g.stopClipped, true);
  assert.equal(g.targetClipped, true);
  // A stop exactly at −10 % and a target exactly at +20 % end on the scale, not beyond it.
  const edge = ladderGeometry({ entry: 10, stop: 9, target1: 12, noChase: 10.4, price: null });
  assert.equal(edge.stopClipped, false);
  assert.equal(edge.targetClipped, false);
  // The SOUN fixture row: R 12 % clips only the stop side when the target is near.
  const one = ladderGeometry({ entry: 10.31, stop: 9.07, target1: 11.5, noChase: 10.84, price: 10.18 });
  assert.equal(one.stopClipped, true);
  assert.equal(one.targetClipped, false);
});

test('shares = floor(account × 1 % ÷ R), exact multiples included, undefined without an account or R', () => {
  assert.equal(shareCount(25000, 1.88, 40.37), 132);
  assert.equal(shareCount(700, 0.07, 3), 100);
  assert.equal(shareCount(2900, 0.29, 20), 100);
  for (const [account, r] of [[null, 1], [undefined, 1], [0, 1], [-5, 1], [25000, 0], [25000, -1]]) assert.equal(shareCount(account, r, 10), undefined);
});

test('shares never exceed what the account buys at entry', () => {
  // A 0.25 % R would size 4× the account; the cap is floor(10000 / 50) = 200.
  assert.equal(shareCount(10000, 0.125, 50), 200);
  assert.equal(shareCount(1000, 0.07, 7), 142);
  assert.equal(shareCount(700, 0.07, 7), 100);
});

test('the account field keeps whole dollars, at most 12 digits', () => {
  assert.equal(accountDigits('10000.00'), '10000');
  assert.equal(accountDigits('25,000'), '25000');
  assert.equal(accountDigits(' 25 000 '), '25000');
  assert.equal(accountDigits('1,234.5.6'), '1234');
  assert.equal(accountDigits('.5'), '');
  assert.equal(accountDigits('1234567890123456'), '123456789012');
});

test('a run with null or missing arrays reads them as empty', () => {
  const row = { ticker: 'TTEK', sources: null, flags: null, riskFlags: null };
  const run = normalizeScan({ date: '2026-11-11', candidates: [row, { ticker: 'CSCO' }], excluded: null });
  assert.deepEqual(run.excluded, []);
  assert.deepEqual(run.candidates.map(c => [c.sources, c.flags, c.riskFlags]), [[[], [], []], [[], [], []]]);
  assert.deepEqual(normalizeScan({ candidates: null }).candidates, []);
  const kept = normalizeScan({ candidates: [{ sources: ['momentum'], flags: ['earnings'], riskFlags: ['x'] }], excluded: [{ ticker: 'HES', reason: 'locked' }] });
  assert.deepEqual(kept.candidates[0].sources, ['momentum']);
  assert.deepEqual(kept.excluded, [{ ticker: 'HES', reason: 'locked' }]);
});

test('levels print with the API decimals', () => {
  assert.equal(formatLevel(4.91, 3), '4.910');
  assert.equal(formatLevel(38.49, 2), '38.49');
});
