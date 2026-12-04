'use strict';
// Tickers named in a research question win over the symbol field; cases mirror tests/research-workspace.spec.js
// (describe 问题里写的标的优先于标的栏).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs: compile } = require('./load-ts');

const lib = file => path.resolve(__dirname, '../../web/src/lib', file);
const questionSymbols = compile(lib('questionSymbols.ts'));
const companyLogos = compile(lib('companyLogos.ts'));

const { mentionedIn, pinSignature, unpinnedMentions } = compile(path.resolve(__dirname, '../../web/src/features/research/researchMentions.ts'), {
  '../../lib/questionSymbols': questionSymbols,
  '../../lib/companyLogos': companyLogos,
});

const field = (symbol, extra = {}) => ({ favorites: [], history: [], symbol, ...extra });

test('one ticker in the question is found even when the field holds another', () => {
  assert.deepEqual(mentionedIn('TSLA 最近的财报怎么样', field('NVDA')), ['TSLA']);
  assert.deepEqual(mentionedIn('TSLA 近期风险', field('NVDA')), ['TSLA']);
  assert.deepEqual(mentionedIn('NVDA 最近为什么波动', field('')), ['NVDA']);
});

test('several tickers, including slash-joined ones, are all returned in order', () => {
  assert.deepEqual(mentionedIn('TSLA 和 AAPL 谁的风险更大', field('NVDA')), ['TSLA', 'AAPL']);
  assert.deepEqual(mentionedIn('TSLA/AAPL 哪个更好', field('NVDA')), ['TSLA', 'AAPL']);
});

test('amounts, generic capitals and everyday-word tickers are prose', () => {
  assert.deepEqual(mentionedIn('价格能到 $100 吗', field('NVDA')), []);
  assert.deepEqual(mentionedIn('AI 行业前景，CPI 和 GDP 对 ETF 的影响，20 日 MA 走势', field('NVDA')), []);
  assert.deepEqual(mentionedIn('What should I do NOW?', field('NVDA')), []);
});

test('the personal set (watchlist, history, field) lifts the everyday-word rule', () => {
  assert.deepEqual(mentionedIn('NOW 财报', field('NVDA', { favorites: ['AAPL', 'MSFT', 'GOOGL', 'AMZN', 'META', 'NOW'] })), ['NOW']);
  assert.deepEqual(mentionedIn('NOW 财报', field('NVDA', { history: [{ symbol: 'NYSE:NOW' }] })), ['NOW']);
  assert.deepEqual(mentionedIn('NOW 财报', field('NOW')), ['NOW']);
  assert.deepEqual(mentionedIn('NOW 财报', field('NVDA', { history: [{}] })), []);
});

test('exchange-qualified symbols are kept with their prefix', () => {
  assert.deepEqual(mentionedIn('CME_MINI:ES1! 与 CPI 的关系', field('')), ['CME_MINI:ES1!']);
});

test('a pinned set is order independent; adding a ticker unpins it', () => {
  const pinned = pinSignature(mentionedIn('TSLA 和 AAPL', field('')));
  assert.equal(pinned, 'AAPL,TSLA');
  assert.deepEqual(unpinnedMentions('AAPL 和 TSLA', pinned, field('NVDA')), []);
  assert.deepEqual(unpinnedMentions('TSLA 和 AAPL 谁更稳', pinned, field('NVDA')), []);
  assert.deepEqual(unpinnedMentions('AAPL 和 TSLA 和 MSFT', pinned, field('NVDA')), ['AAPL', 'TSLA', 'MSFT']);
  assert.deepEqual(unpinnedMentions('TSLA 近期风险有哪些', '', field('AMD')), ['TSLA']);
  assert.deepEqual(unpinnedMentions('TSLA 近期风险有哪些', 'TSLA', field('AMD')), []);
  assert.equal(pinSignature([]), '');
});
