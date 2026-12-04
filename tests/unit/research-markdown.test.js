'use strict';
// marked rejects "**标签：**文字"; cjkEmphasis moves the punctuation outside so the bold parses.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { marked } = require('../../web/node_modules/marked');
const { loadTs } = require('./load-ts');

const lib = path.resolve(__dirname, '../../web/src/lib');
const { cjkEmphasis, researchLink, researchMarkdownWithoutSources, researchTokens } = loadTs(path.join(lib, 'researchMarkdown.ts'), {
  './vendorNeutral': loadTs(path.join(lib, 'vendorNeutral.ts')),
});
const lex = text => marked.lexer(cjkEmphasis(text), { gfm: true, breaks: true })[0].tokens;
const strongs = tokens => tokens.filter(t => t.type === 'strong').map(t => t.text);
const literal = tokens => tokens.some(t => t.type === 'text' && t.text.includes('**'));

test('closing ** after full-width punctuation becomes strong', () => {
  assert.equal(cjkEmphasis('**确认条件：**文字'), '**确认条件**：文字');
  const tokens = lex('**确认条件：**文字');
  assert.deepEqual(strongs(tokens), ['确认条件']);
  assert.equal(literal(tokens), false);
});

test('quotes inside the bold stay and the colon moves out', () => {
  const tokens = lex('**要让“CPI 同比偏高”成立：**文字');
  assert.deepEqual(strongs(tokens), ['要让“CPI 同比偏高”成立']);
  assert.equal(literal(tokens), false);
});

test('bold that already parses is unchanged', () => {
  for (const text of ['**粗体**', '**价位 704.40**', '**确认**：文字']) assert.equal(cjkEmphasis(text), text);
  assert.deepEqual(strongs(lex('**价位 704.40**')), ['价位 704.40']);
});

test('bold pairs match left to right as whole spans', () => {
  for (const text of ['**确认**：价格站上：**704.40**以上', '**A**文字：**B**']) assert.equal(cjkEmphasis(text), text);
  assert.deepEqual(strongs(lex('**确认**：价格站上：**704.40**以上')), ['确认', '704.40']);
  assert.equal(cjkEmphasis('**失效：**跌破 **700**'), '**失效**：跌破 **700**');
});

test('code spans and fences are left alone', () => {
  for (const text of ['`a **b：**c`', '```\n**b：**c\n```']) assert.equal(cjkEmphasis(text), text);
  assert.equal(cjkEmphasis('`x` **标签：**文字'), '`x` **标签**：文字');
});

test('every kind of code is left alone', () => {
  for (const text of [
    '~~~text\n**确认条件：**文字\n~~~',
    '```text\n**确认条件：**文字',
    '````\n```\n**确认条件：**文字\n```\n````',
    '前文\n\n    **确认条件：**文字',
    '`first\n**确认条件：**文字\nlast`',
    '``literal `x` **确认条件：**文字``',
  ]) assert.equal(cjkEmphasis(text), text);
});

test('prose around code is still rewritten', () => {
  assert.equal(cjkEmphasis('~~~\ncode\n~~~\n**确认：**文字'), '~~~\ncode\n~~~\n**确认**：文字');
  assert.equal(cjkEmphasis('- **确认：**文字\n    - **失效：**文字'), '- **确认**：文字\n    - **失效**：文字');
});

test('an opener after CJK punctuation already parses in marked', () => {
  for (const text of ['结论。**粗体**后文', '前文：**粗体**后文']) {
    assert.equal(cjkEmphasis(text), text);
    assert.deepEqual(strongs(lex(text)), ['粗体']);
  }
});

test('markdown renders external targets as plain text and permits the in-app method', () => {
  assert.equal(researchLink('/methods/price-action#case-2'), '/methods/price-action#case-2');
  for (const link of ['https://example.com/research', '//example.com', 'javascript:alert(1)', 'https://handbook.example.com']) {
    assert.equal(researchLink(link), undefined);
  }
});

test('saved answers omit old attribution sections and copying preserves in-app links', () => {
  const saved = '## Price\n\n[Historical bars](https://finance.yahoo.com/quote/QQQ/)\n\n## 💬 COURSE AUTHOR SAYS\n\nOld quotation\n\n## 📚 知识依据 (Sources)\n\nOld references\n\n## Notes\n\n[Price action](/methods/price-action)';
  assert.equal(researchTokens(saved).filter(t => t.type === 'heading').map(t => t.text).join(','), 'Price,Notes');
  assert.equal(researchMarkdownWithoutSources(saved), '## Price\n\nHistorical bars\n\n## Notes\n\n[Price action](/methods/price-action)');
});
