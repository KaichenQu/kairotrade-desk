const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const { parseTradePlan, planSummary, positionSize, planState } = loadTs(path.resolve(__dirname, '../../web/src/lib/tradePlan.ts'));

// Two blocks of trade plan text separated by a blank line.
const SAMPLE = `TXN 买入 277.06 / 止损 258.17 / 止盈 334.03，R 3.02
ADI 买入 390.39 / 止损 371.37 / 止盈 445.91，R 2.92
MSFT 买入 503.49 / 止损 471.64 / 止盈 551.15，R 1.50
PLTR 买入 187.79 / 止损 182.86 / 止盈 212.94，R 5.10
AMZN 买入 241.60 / 止损 229.68 / 止盈 287.20，R 3.83
AAPL 买入 326.66 / 止损 309.60 / 止盈 351.73，R 1.47
DDOG 买入 252.85 / 止损 222.14 / 止盈 300.68，R 1.56
CME 买入 287.90 / 止损 276.83 / 止盈 309.40，R 1.94
V 买入 386.11 / 止损 377.37 / 止盈 414.60，R 3.26
MA 买入 593.46 / 止损 578.97 / 止盈 633.29，R 2.75
GME 买入 23.05 / 止损 21.70 / 止盈 28.30，R 3.89
REGN 买入 796.13 / 止损 781.14 / 止盈 859.34，R 4.22
LLY 买入 1210.12 / 止损 1188.90 / 止盈 1321.21，R 5.23
TMO 买入 641.95 / 止损 599.44 / 止盈 705.79，R 1.50
UNH 买入 383.06 / 止损 357.00 / 止盈 461.62，R 3.01
EMR 买入 156.03 / 止损 148.90 / 止盈 166.35，R 1.45
TT 买入 442.38 / 止损 423.00 / 止盈 505.87，R 3.28
RVTY 买入 146.18 / 止损 141.76 / 止盈 166.25，R 4.54
FDS 买入 303.29 / 止损 286.83 / 止盈 339.83，R 2.22
XLE 买入 65.79 / 止损 63.86 / 止盈 69.86，R 2.10
XLP 买入 86.21 / 止损 84.62 / 止盈 89.99，R 2.37
XLV 买入 172.74 / 止损 169.75 / 止盈 182.25，R 3.18

CRM 买入 239.49 / 止损 229.00 / 止盈 268.27，R 2.74
SHOP 买入 160.38 / 止损 152.88 / 止盈 180.88，R 2.73
DRI 买入 208.33 / 止损 202.26 / 止盈 229.76，R 3.53
CTAS 买入 211.21 / 止损 203.21 / 止盈 226.67，R 1.93`;

const close = (actual, expected, tolerance = 1e-9) => assert.ok(Math.abs(actual - expected) <= tolerance, `${actual} ≉ ${expected}`);
const one = line => {
  const { rows, issues } = parseTradePlan(line);
  assert.deepEqual(issues.filter(issue => issue.flag === 'invalid'), []);
  assert.equal(rows.length, 1);
  return rows[0];
};
const median = values => {
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
};

test('the owner sample parses every line and each computed R matches the pasted R', () => {
  const { rows, issues } = parseTradePlan(SAMPLE);
  assert.deepEqual(issues, []);
  assert.equal(rows.length, 26);
  for (const row of rows) {
    assert.equal(row.direction, 'long', row.symbol);
    assert.ok(Math.abs(row.computedR - row.suppliedR) <= 0.01, `${row.symbol}: ${row.computedR} vs ${row.suppliedR}`);
    assert.deepEqual(row.flags, [], row.symbol);
  }
  // Line numbers count the blank line between the two pastes.
  assert.deepEqual([rows[21].symbol, rows[21].lineNumber, rows[22].symbol, rows[22].lineNumber], ['XLV', 22, 'CRM', 24]);
  const txn = rows[0];
  close(txn.risk, 277.06 - 258.17);
  close(txn.reward, 334.03 - 277.06);
  close(txn.riskPct, (277.06 - 258.17) / 277.06 * 100);
  close(txn.rewardPct, (334.03 - 277.06) / 277.06 * 100);
  // The pasted 5.23 is off by 0.005: the prices give 5.2352, which displays as 5.24.
  close(rows.find(row => row.symbol === 'LLY').computedR, 111.09 / 21.22);
  assert.equal(rows.find(row => row.symbol === 'LLY').computedR.toFixed(2), '5.24');
});

test('English labels parse a long row', () => {
  const row = one('AAPL Buy 100 Stop 95 Target 115');
  assert.equal(row.symbol, 'AAPL');
  assert.equal(row.direction, 'long');
  close(row.computedR, 3);
  assert.equal(row.suppliedR, undefined);
});

test('a symbol that is also a metric label stays the symbol', () => {
  for (const symbol of ['R', 'TP', 'SL']) {
    const row = one(`${symbol} Buy 100 Stop 95 Target 115 R 3`);
    assert.equal(row.symbol, symbol);
    assert.equal(row.computedR, 3);
    assert.equal(row.suppliedR, 3);
  }
});

test('a short row derives its direction from the prices', () => {
  const row = one('XYZ 卖出 100 / 止损 105 / 止盈 85');
  assert.equal(row.direction, 'short');
  assert.deepEqual([row.risk, row.reward], [5, 15]);
  close(row.computedR, 3);
});

test('lines without R and without any labels fall back to position', () => {
  const noR = one('MSFT 买入 100 / 止损 90 / 止盈 125');
  close(noR.computedR, 2.5);
  assert.equal(noR.suppliedR, undefined);
  const positional = one('NVDA 120 110 150');
  assert.deepEqual([positional.entry, positional.stop, positional.target, positional.direction], [120, 110, 150, 'long']);
  close(positional.computedR, 3);
  const withR = one('nvda 120 110 150 3');
  assert.deepEqual([withR.symbol, withR.suppliedR, withR.flags], ['NVDA', 3, []]);
});

test('malformed lines become errors with their line number and original text', () => {
  const { rows, issues } = parseTradePlan('AAPL Buy 100 Stop 95 Target 115\n  BAD 买入 100 / 止损 95 / 止盈 90  \n\nTHIN 买入 100 / 止损 95\n买入 100 / 止损 95 / 止盈 110');
  assert.deepEqual(rows.map(row => row.symbol), ['AAPL']);
  assert.deepEqual(issues, [
    { lineNumber: 2, raw: 'BAD 买入 100 / 止损 95 / 止盈 90', flag: 'invalid', reason: 'geometry', symbol: 'BAD' },
    { lineNumber: 4, raw: 'THIN 买入 100 / 止损 95', flag: 'invalid', reason: 'format', symbol: 'THIN' },
    { lineNumber: 5, raw: '买入 100 / 止损 95 / 止盈 110', flag: 'invalid', reason: 'format' },
  ]);
});

test('a repeated symbol keeps only the later line and flags it', () => {
  const { rows, issues } = parseTradePlan('AAPL 买入 100 / 止损 95 / 止盈 115\nMSFT 买入 100 / 止损 90 / 止盈 125\nAAPL 买入 200 / 止损 190 / 止盈 230');
  assert.deepEqual(rows.map(row => [row.symbol, row.lineNumber, row.entry, row.flags]), [
    ['MSFT', 2, 100, []],
    ['AAPL', 3, 200, ['duplicate']],
  ]);
  assert.deepEqual(issues, [{ lineNumber: 3, raw: 'AAPL 买入 200 / 止损 190 / 止盈 230', flag: 'duplicate', symbol: 'AAPL', previousLine: 1 }]);
  const lower = parseTradePlan('AAPL Buy 100 Stop 95 Target 115\naapl Buy 102 Stop 96 Target 120').rows;
  assert.deepEqual(lower.map(row => [row.symbol, row.entry, row.previousLine]), [['AAPL', 102, 1]]);
  close(lower[0].computedR, 3);
});

test('a bad last line for a symbol removes its earlier plan', () => {
  const { rows, issues } = parseTradePlan('AAPL Buy 100 Stop 95 Target 115\nMSFT Buy 100 Stop 90 Target 125\nAAPL Buy 100 Stop 105 Target 110\nBuy 1 Stop 2 Target 3');
  assert.deepEqual(rows.map(row => row.symbol), ['MSFT']);
  assert.deepEqual(issues.map(issue => [issue.lineNumber, issue.flag, issue.reason, issue.symbol]), [[3, 'invalid', 'geometry', 'AAPL'], [4, 'invalid', 'format', undefined]]);
});

test('direction words must agree with the prices, and prices must be positive and on both sides', () => {
  const reason = line => parseTradePlan(line).issues.map(issue => issue.reason);
  assert.deepEqual(reason('IBM Sell 100 Stop 95 Target 115'), ['direction']);
  assert.deepEqual(reason('IBM 做多 100 / 止损 105 / 止盈 85'), ['direction']);
  assert.deepEqual(reason('IBM 买入 100 / 止损 100 / 止盈 110'), ['geometry']);
  assert.deepEqual(reason('IBM 买入 0 / 止损 0 / 止盈 110'), ['price']);
  assert.equal(one('MSFT 入场 100 SL 95 TP 110').direction, 'long');
  const short = one('TSLA 做空 200 / 止损 210 / 目标 170，R 3.00');
  assert.deepEqual([short.direction, short.riskPct, short.rewardPct], ['short', 5, 15]);
});

test('Stop Loss, Take Profit, a dollar sign and : or = after labels are accepted', () => {
  const row = one('AAPL Buy: $100 Stop Loss = $95 Take Profit: $115 R=3');
  assert.deepEqual([row.entry, row.stop, row.target, row.suppliedR, row.flags], [100, 95, 115, 3, []]);
  assert.equal(one('ＡＤＩ　买入：１００／止损：９５／止盈：１１５，Ｒ：３．００').symbol, 'ADI');
});

test('a pasted R that disagrees with the prices is flagged', () => {
  const row = one('AAPL 买入 100 / 止损 95 / 止盈 115，R 2.00');
  assert.equal(row.suppliedR, 2);
  assert.deepEqual(row.flags, ['rMismatch']);
  assert.deepEqual(one('AAPL Buy 100 SL 95 TP 115 R: 3.04').flags, []);
  assert.deepEqual(one('AAPL Buy 100 SL 95 TP 115 R=3.06').flags, ['rMismatch']);
  // A difference of exactly 0.05 is within tolerance.
  assert.deepEqual(one('AAPL Buy 100 SL 95 TP 115 R 3.05').flags, []);
  assert.deepEqual(one('AAPL Buy 100 SL 95 TP 115 R 2.95').flags, []);
  const ibm = parseTradePlan('IBM Buy 100 Stop 95 Target 115 R 2.80');
  assert.deepEqual(ibm.issues.map(issue => [issue.flag, issue.symbol, issue.suppliedR]), [['rMismatch', 'IBM', 2.8]]);
  close(ibm.issues[0].computedR, 3);
});

test('full-width punctuation, full-width digits and thousands separators normalise', () => {
  const lly = one('LLY 买入 1,210.12 / 止损 1,188.90 / 止盈 1,321.21，R 5.23');
  assert.deepEqual([lly.entry, lly.stop, lly.target, lly.suppliedR], [1210.12, 1188.9, 1321.21, 5.23]);
  assert.deepEqual(lly.flags, []);
  const wide = one('ＴＸＮ　买入：２７７．０６／止损：２５８．１７／止盈：３３４．０３；Ｒ　３．０２');
  assert.deepEqual([wide.symbol, wide.entry, wide.stop, wide.target, wide.suppliedR], ['TXN', 277.06, 258.17, 334.03, 3.02]);
  const listed = one('1. AAPL、买入 100，止损 95，止盈 115');
  assert.deepEqual([listed.symbol, listed.entry, listed.stop, listed.target], ['AAPL', 100, 95, 115]);
  assert.deepEqual(one('AAPL Buy 100 Stop 95 Target 115 trailing note -3').flags, []);
});

test('signed and malformed prices never turn into different positive prices', () => {
  for (const value of ['-95', '−95', '－９５', '.95', '9e1']) {
    const { rows, issues } = parseTradePlan(`AAPL Buy 100 Stop ${value} Target 115`);
    assert.deepEqual(rows, [], value);
    assert.equal(issues[0].reason, 'price', value);
  }
  const { rows, issues } = parseTradePlan('AAPL Buy 100 Stop 95 Target 115\nAAPL Buy 100 Stop -95 Target 115');
  assert.deepEqual(rows, []);
  assert.equal(issues[0].lineNumber, 2);
  assert.deepEqual(parseTradePlan('AAPL Buy 100 Stop 95 Target 115 R -3').rows, []);
});

test('prices, supplied R and derived metrics must stay finite', () => {
  const huge = '9'.repeat(309);
  for (const line of [
    `AAPL Buy 100 Stop 95 Target ${huge}`,
    `AAPL Buy 100 Stop 95 Target 115 R ${huge}`,
    `AAPL Buy 0.${'0'.repeat(307)}1 Stop 0.${'0'.repeat(308)}1 Target 100`,
  ]) {
    const { rows, issues } = parseTradePlan(line);
    assert.deepEqual(rows, []);
    assert.equal(issues[0].reason, 'price');
  }
});

test('plan summary and position size come from the parsed data', () => {
  const { rows } = parseTradePlan(SAMPLE);
  const summary = planSummary(rows);
  assert.equal(summary.count, 26);
  close(summary.medianR, median(rows.map(row => row.computedR)));
  assert.equal(summary.atLeast2R, rows.filter(row => row.computedR >= 2).length);
  close(summary.medianRiskPct, median(rows.map(row => (Math.abs(row.entry - row.stop) / row.entry) * 100)));
  assert.deepEqual([summary.medianR.toFixed(2), summary.atLeast2R, summary.medianRiskPct.toFixed(1)], ['2.83', 19, '4.4']);
  assert.deepEqual(planSummary([]), { count: 0, medianR: null, atLeast2R: 0, medianRiskPct: null });

  const txn = rows[0];
  const size = positionSize(txn, 1000);
  assert.equal(size.shares, 52);
  close(size.notional, 52 * 277.06);
  for (const bad of [0, -5, Number.NaN, Number.POSITIVE_INFINITY]) assert.deepEqual(positionSize(txn, bad), { shares: 0, notional: 0 });
  assert.equal(positionSize(one('AAPL Buy 100 Stop 99.99 Target 115'), 1e308), undefined);
});

test('plan state comes from where the current price sits, with stop, entry and target inclusive', () => {
  const long = one('AAPL Buy 100 Stop 95 Target 115');
  assert.deepEqual([undefined, 0, Number.NaN, 94, 95, 99, 100, 114, 115, 130].map(price => planState(long, price)),
    ['unknown', 'unknown', 'unknown', 'invalidated', 'invalidated', 'waiting', 'triggered', 'triggered', 'reached', 'reached']);
  const short = one('TSLA 做空 200 / 止损 210 / 目标 170');
  assert.deepEqual([215, 210, 205, 200, 170].map(price => planState(short, price)), ['invalidated', 'invalidated', 'waiting', 'triggered', 'reached']);
  const txn = parseTradePlan(SAMPLE).rows[0];
  assert.equal(planState(txn, txn.stop), 'invalidated');
  assert.equal(planState(txn, txn.target), 'reached');
});
