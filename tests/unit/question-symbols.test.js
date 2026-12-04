const { test } = require('node:test');
const assert = require('node:assert/strict');
const { loadTs } = require('./load-ts');
const lib = name => require('node:path').resolve(__dirname, '../../web/src/lib', name);
const { detectQuestionSymbols: detect, canSaveResearch: canSave } = loadTs(lib('questionSymbols.ts'));
const known = ['TSLA', 'NVDA', 'AAPL', 'MA', 'NOW', 'META', 'SPY', 'QQQ'];

test('known capitalised symbols are found once, in order', () => {
  assert.deepEqual(detect('TSLA 最近的财报怎么样', known), ['TSLA']);
  assert.deepEqual(detect('NVDA 和 TSLA，再看 NVDA。', known), ['NVDA', 'TSLA']);
  assert.deepEqual(detect('TSLA.', known), ['TSLA']);
});

test('generic uppercase words, unknown words, lowercase and two-letter symbols are prose', () => {
  assert.deepEqual(detect('AI 行业前景，CPI 和 GDP 对 ETF、PE、EPS、US、CEO 的影响', known), []);
  assert.deepEqual(detect('tsla 怎么样', known), []);
  assert.deepEqual(detect('20 日 MA 走势', known), []);
  assert.deepEqual(detect('https://example.com/NVDA/page 和 xNVDA', known), []);
});

test('built-in tickers that are everyday English words need a cashtag, prefix or the personal set', () => {
  assert.deepEqual(detect('What should I do NOW?', known), []);
  assert.deepEqual(detect('$NOW 财报', known), ['NOW']);
  assert.deepEqual(detect('NASDAQ:NOW', known), ['NOW']);
  assert.deepEqual(detect('NOW 财报', known, ['NOW']), ['NOW']);
  assert.deepEqual(detect('NOW 和 TSLA', ['TSLA'], ['NOW']), ['NOW', 'TSLA']);
  assert.deepEqual(detect('META 财报怎么样', known), ['META']);
  assert.deepEqual(detect('SPY 和 QQQ 哪个更稳', known), ['SPY', 'QQQ']);
});

test('exchange-qualified symbols and cashtags count without being known', () => {
  assert.deepEqual(detect('NASDAQ:TSLA 的新闻', known), ['TSLA']);
  assert.deepEqual(detect('CME_MINI:ES1! 与 CPI', known), ['CME_MINI:ES1!']);
  assert.deepEqual(detect('$ma 和 $zzzz', known), ['MA', 'ZZZZ']);
  assert.deepEqual(detect('时间 10:30 和 note:ai', known), []);
});

test('dollar amounts are not cashtags, alphabetic cashtags and numeric exchange symbols still are', () => {
  assert.deepEqual(detect('价格能到 $100 吗', known), []);
  assert.deepEqual(detect('Will it reach $1.50?', known), []);
  assert.deepEqual(detect('NVDA 到 $200 怎么办', known), ['NVDA']);
  assert.deepEqual(detect('$BRK.B 怎么样', known), ['BRK.B']);
  assert.deepEqual(detect('SSE:600519 的新闻', known), ['SSE:600519']);
});

test('a slash between tickers is a delimiter, a slash inside a URL or path is not', () => {
  assert.deepEqual(detect('TSLA/AAPL 哪个更好', known), ['TSLA', 'AAPL']);
  assert.deepEqual(detect('$TSLA/$AAPL 哪个更好', known), ['TSLA', 'AAPL']);
  assert.deepEqual(detect('NASDAQ:AAPL/NYSE:TSLA 哪个更好', known), ['AAPL', 'TSLA']);
  assert.deepEqual(detect('https://x.com/TSLA foo/bar/TSLA docs.example/AAPL', known), []);
  assert.deepEqual(detect('$ma/$TSLA 哪个好', known), ['MA', 'TSLA']);
  assert.deepEqual(detect('BRK.B/AAPL 哪个好', [...known, 'BRK.B']), ['BRK.B', 'AAPL']);
  assert.deepEqual(detect('TSLA / AAPL', known), ['TSLA', 'AAPL']);
  assert.deepEqual(detect('比较TSLA/AAPL哪个好', known), ['TSLA', 'AAPL']);
  for (const text of ['打开/TSLA 页面', '(/TSLA)', '见/TSLA/', '打开 /TSLA 页面', 'https://x.com/TSLA', 'foo/bar/TSLA', 'docs.example/AAPL']) assert.deepEqual(detect(text, known), [], text);
});

test('持仓量 (open interest) in an options question is saveable, own-holdings questions are not', () => {
  const optionsStarter = '基于可用的 MSFT 标的历史价格研究期权相关风险情景。当前研究上下文没有期权链、隐含波动率、持仓量、希腊值或资金流数据，请明确说明，不推断其实时数值。';
  assert.equal(canSave(optionsStarter), true);
  assert.equal(canSave('Use available MSFT price history to explore options risk scenarios; no open interest data.'), true);
  for (const question of ['我的持仓有什么风险', '分析我持仓的 NVDA', '持仓量之外，我的持仓如何', '组合里 TSLA 占比', 'review my portfolio', '账户余额']) assert.equal(canSave(question), false, question);
  assert.equal(canSave('下行风险'), true);
});
