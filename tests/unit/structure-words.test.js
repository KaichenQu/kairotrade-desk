const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs } = require('./load-ts');

let lang = 'zh';
const { WORDS } = loadTs(path.resolve(__dirname, '../../web/src/features/desk/structures/words.ts'), {
  '../../../i18n': { ui: (zh, en) => (lang === 'en' ? en : zh) },
});

test('a run of pushes is named by its count in both languages', () => {
  const names = {
    three_push_up: [['三推上涨', 'Three pushes up'], ['四推上涨', 'Four pushes up'], ['五推上涨', 'Five pushes up']],
    three_push_down: [['三推下跌', 'Three pushes down'], ['四推下跌', 'Four pushes down'], ['五推下跌', 'Five pushes down']],
  };
  for (const [kind, byCount] of Object.entries(names)) {
    byCount.forEach(([zh, en], k) => {
      lang = 'zh';
      assert.equal(WORDS.kind(kind, k + 3), zh);
      lang = 'en';
      assert.equal(WORDS.kind(kind, k + 3), en);
    });
  }
  lang = 'zh';
});

test('a count outside three to five keeps the kind name, and an unknown kind is a pattern', () => {
  lang = 'zh';
  assert.equal(WORDS.kind('three_push_down', 2), '三推下跌');
  assert.equal(WORDS.kind('three_push_up', 6), '三推上涨');
  assert.equal(WORDS.kind('double_top', 3), '双顶');
  assert.equal(WORDS.kind('wedge_rising', 3), '形态');
});
