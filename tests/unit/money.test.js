'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const { formatKits, creditsBadge, planMultiple } = loadTs(path.join(__dirname, '../../web/src/lib/money.ts'), { '../i18n': { getLang: () => 'zh', ui: zh => zh } });
const UNITS_PER_YUAN = 100_000_000; // internal/llm/flash_price.go UnitsPerYuan: 1e6 units = 1 Kit

test('formatKits rounds down so a short balance never reads as enough', () => {
  assert.equal(formatKits(999600, UNITS_PER_YUAN, true, 2), '0.99 Kits');
  assert.equal(formatKits(999900, UNITS_PER_YUAN, true, 6), '0.9999 Kits');
  assert.equal(formatKits(123456789, UNITS_PER_YUAN, false), '123.456789');
  assert.equal(formatKits(undefined, UNITS_PER_YUAN), null);
});

test('creditsBadge: Basic shows remaining/limit and unused welcome chats, paid plans only their name', () => {
  const basic = { enabled: true, balance: 0, freeQuestionsRemaining: 3, dailyFreeQuestionsLimit: 10, welcomeQuestionsRemaining: 2, welcomeQuestionsLimit: 100 };
  assert.deepEqual(creditsBadge(basic), { plan: 'Basic', paid: false, count: '3/10', gift: 2 });
  assert.deepEqual(creditsBadge({ ...basic, plan: 'free', welcomeQuestionsRemaining: 0 }), { plan: 'Basic', paid: false, count: '3/10', gift: null });
  // An inconsistent or missing pair shows no count rather than a wrong one.
  for (const bad of [{ freeQuestionsRemaining: 11 }, { freeQuestionsRemaining: -1 }, { dailyFreeQuestionsLimit: 0 }, { freeQuestionsRemaining: undefined }])
    assert.equal(creditsBadge({ ...basic, ...bad }).count, null, JSON.stringify(bad));
  for (const [plan, name] of [['pro', 'Pro'], ['max', 'Max']])
    assert.deepEqual(creditsBadge({ ...basic, plan, planFlashRemaining: 12, planFlashLimit: 200 }), { plan: name, paid: true, count: null, gift: null });
});

test('planMultiple shows at most one decimal and nothing without a valid Basic number', () => {
  assert.equal(planMultiple(100, 10), '10x Basic');
  assert.equal(planMultiple(15, 10), '1.5x Basic');
  assert.equal(planMultiple(30, 5), '6x Basic');
  assert.equal(planMultiple(100, 30), '3.3x Basic');
  for (const [daily, basicDaily] of [[100, undefined], [100, 0], [100, 2.5], [undefined, 10], [NaN, 10]])
    assert.equal(planMultiple(daily, basicDaily), null, JSON.stringify([daily, basicDaily]));
});
