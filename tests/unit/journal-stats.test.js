const { test } = require('node:test');
const assert = require('node:assert/strict');
const { loadTs } = require('./load-ts');
const { formatRate, formatRR, formatR, groupLabel, statsTable, reviewPrompt, tableCell } = loadTs(require('node:path').resolve(__dirname, '../../web/src/lib/journalStats.ts'), { '../i18n': { ui: (zh, en, lang) => lang === 'zh' ? zh : en } });

const empty = { total: 0, closed: 0, winRate: null, avgRR: null, expectancyPlanned: null, byWeekday: [], byDirection: [], byAnalysisType: [], bySymbol: [], confidenceCalibration: [], generatedAt: '2026-10-23T12:00:00.000Z' };
const many = {
  ...empty,
  total: 3,
  closed: 2,
  winRate: 0.5,
  avgRR: 2,
  expectancyPlanned: 0.5,
  byWeekday: [{ key: 'fri', count: 3, winRate: 0.5, avgRR: 2 }],
  byDirection: [{ key: 'long', count: 2, winRate: 1, avgRR: 2 }, { key: 'neutral', count: 1, winRate: null, avgRR: null }],
  byAnalysisType: [{ key: 'unknown', count: 3, winRate: 0.5, avgRR: 2 }],
  bySymbol: [{ key: 'MES', count: 3, winRate: 0.5, avgRR: 2 }],
  confidenceCalibration: [{ bucket: '4', count: 2, winRate: 0.5 }],
};

test('null values render as a dash, never as zero', () => {
  assert.equal(formatRate(null), '—');
  assert.equal(formatRR(null), '—');
  assert.equal(formatR(null), '—');
  assert.equal(formatRate(0), '0.0%');
  assert.equal(formatRate(0.625), '62.5%');
  assert.equal(formatRR(2), '2.00');
  assert.equal(formatR(0.5), '+0.50R');
  assert.equal(formatR(-0.25), '-0.25R');
});

test('group keys map to bilingual labels and pass other keys through', () => {
  assert.equal(groupLabel('byWeekday', 'sun', true), '周日');
  assert.equal(groupLabel('byDirection', 'short', false), 'Short');
  assert.equal(groupLabel('byAnalysisType', 'unknown', true), '未标注');
  assert.equal(groupLabel('bySymbol', 'MES', true), 'MES');
});

test('the review table carries aggregates only and skips empty groups', () => {
  assert.equal(statsTable(empty, true).split('\n').length, 1);
  const table = statsTable(many, true);
  assert.match(table, /胜率 50\.0%；平均计划盈亏比 2\.00；计划期望值 \+0\.50R/);
  assert.match(table, /\| 周五 \| 3 \| 50\.0% \| 2\.00 \|/);
  assert.match(table, /\| 中性 \| 1 \| — \| — \|/);
  assert.match(table, /\| 4 \| 2 \| 50\.0% \|/);
  assert.match(reviewPrompt(many, true), /计划值，不是实际成交结果/);
  assert.match(reviewPrompt(many, false), /\| Weekday \| Notes \| Win rate \| Avg R:R \|/);
});

test('user-supplied group keys cannot break out of their table cell', () => {
  assert.equal(tableCell('a|b\r\nc'), 'a\\|b c');
  const hostile = { ...many, byWeekday: [], byDirection: [], bySymbol: [], confidenceCalibration: [], byAnalysisType: [{ key: 'x | 99 | 100%\n| fake', count: 1, winRate: null, avgRR: null }] };
  const rows = statsTable(hostile, true).split('\n');
  assert.ok(rows.includes('| x \\| 99 \\| 100% \\| fake | 1 | — | — |'), rows.join('\n'));
  assert.equal(rows.length, 5);
});
