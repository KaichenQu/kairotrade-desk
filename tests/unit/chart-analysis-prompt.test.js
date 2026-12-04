'use strict';
// Golden for the desk's AI chart prompt: its bytes feed the server chat cache key, so any drift re-bills cached answers.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { loadTs: compile } = require('./load-ts');

const lib = name => path.resolve(__dirname, '../../web/src/lib', name);
const storage = compile(lib('storage.ts'), { './privateStorage': compile(lib('privateStorage.ts')) });
let language = 'zh';
const i18n = { ui: (zh, en) => language === 'zh' ? zh : en };
const helpers = compile(lib('helpers.ts'), { './indicators': compile(lib('indicators.ts'), { './storage': storage, '../i18n': i18n }), '../i18n': i18n });

const { chartAnalysisPrompt } = compile(path.resolve(__dirname, '../../web/src/features/desk/chartAnalysisPrompt.ts'), { '../../lib/helpers': helpers, '../../i18n': i18n });

const bar = (t, close) => ({ t, open: close - 1, high: close + 2, low: close - 3, close, volume: 1000 + close });
// 2026-10-23 13:30 UTC onward, 5-minute bars: 26 bars put two in CONTEXT and 24 in FOCUS.
const intraday = Array.from({ length: 26 }, (_, i) => bar(1792762200 + i * 300, 5800 + (i % 7) - (i % 3) * 2));
const daily = [bar(1792540800, 181.5), bar(1792627200, 179.25), bar(1792713600, 183)];

test('intraday prompt wraps the PT focus window', () => {
  assert.equal(chartAnalysisPrompt({ bars: intraday, symbol: 'MES1!', exchange: 'CME_MINI', interval: '5m' }), INTRADAY);
});

test('daily prompt wraps the daily window', () => {
  assert.equal(chartAnalysisPrompt({ bars: daily, symbol: 'NVDA', exchange: 'NASDAQ', interval: '1d' }), DAILY);
});

test('the English chart prompt and bar context contain no Chinese', () => {
  language = 'en';
  try {
    for (const [bars, interval] of [[intraday, '5m'], [daily, '1d']]) {
      const prompt = chartAnalysisPrompt({ bars, symbol: 'NVDA', exchange: 'NASDAQ', interval });
      assert.match(prompt, /^# Price action research\nSymbol: NASDAQ:NVDA/);
      assert.match(prompt, /\*\*Signal\*\*: \[LONG \| SHORT \| STAND ASIDE\]/);
      assert.match(prompt, /\[NOW\].*EMA20/);
      assert.doesNotMatch(prompt, /\p{Script=Han}/u);
    }
  } finally {
    language = 'zh';
  }
});

const INTRADAY = [
  '# 中文价格结构研究',
  '标的：CME_MINI:MES1!，周期：5m。',
  '仅依据以下实际 OHLCV 数据分析趋势、关键价格位置、波动和判断失效条件。不要假设用户账户信息或执行任何交易。',
  '回答顶部保留两行以便解析：',
  '**Signal**: [LONG | SHORT | STAND ASIDE]',
  '**One-liner**: [不超过20字的中文判断]',
  '然后用中文给出市场结构、依据、关键观察位和下行情景。区分数据事实和推断，不要虚构新闻或财报。',
  'OHLCV：',
  'CME_MINI:MES1! 5m — 26-bar sliding window (Pacific Time, newest last).',
  'Window High: 5808   Window Low: 5793   Last close 5802 位于 EMA20(5800.90) 上方.',
  '',
  '── CONTEXT(较早 2 根 → 定位市场周期、摆动高低、前日高低/关键位)──',
  '2026-10-23 06:30  O:5799  H:5802  L:5797  C:5800  V:6800',
  '2026-10-23 06:35  O:5798  H:5801  L:5796  C:5799  V:6799',
  '',
  '── FOCUS(最近 24 根 = 重点,bar-by-bar 读这里;[NOW]=最新棒,带 20-EMA)──',
  '[-23] 2026-10-23 06:40  O:5797  H:5800  L:5795  C:5798  V:6798  EMA20:5799.72 ↓',
  '[-22] 2026-10-23 06:45  O:5802  H:5805  L:5800  C:5803  V:6803  EMA20:5800.04 ↑',
  '[-21] 2026-10-23 06:50  O:5801  H:5804  L:5799  C:5802  V:6802  EMA20:5800.22 ↑',
  '[-20] 2026-10-23 06:55  O:5800  H:5803  L:5798  C:5801  V:6801  EMA20:5800.30 ↑',
  '[-19] 2026-10-23 07:00  O:5805  H:5808  L:5803  C:5806  V:6806  EMA20:5800.84 ↑',
  '[-18] 2026-10-23 07:05  O:5797  H:5800  L:5795  C:5798  V:6798  EMA20:5800.57 ↓',
  '[-17] 2026-10-23 07:10  O:5796  H:5799  L:5794  C:5797  V:6797  EMA20:5800.23 ↓',
  '[-16] 2026-10-23 07:15  O:5801  H:5804  L:5799  C:5802  V:6802  EMA20:5800.40 ↑',
  '[-15] 2026-10-23 07:20  O:5800  H:5803  L:5798  C:5801  V:6801  EMA20:5800.46 ↑',
  '[-14] 2026-10-23 07:25  O:5799  H:5802  L:5797  C:5800  V:6800  EMA20:5800.41 ↓',
  '[-13] 2026-10-23 07:30  O:5804  H:5807  L:5802  C:5805  V:6805  EMA20:5800.85 ↑',
  '[-12] 2026-10-23 07:35  O:5803  H:5806  L:5801  C:5804  V:6804  EMA20:5801.15 ↑',
  '[-11] 2026-10-23 07:40  O:5795  H:5798  L:5793  C:5796  V:6796  EMA20:5800.66 ↓',
  '[-10] 2026-10-23 07:45  O:5800  H:5803  L:5798  C:5801  V:6801  EMA20:5800.69 ↑',
  ' [-9] 2026-10-23 07:50  O:5799  H:5802  L:5797  C:5800  V:6800  EMA20:5800.63 ↓',
  ' [-8] 2026-10-23 07:55  O:5798  H:5801  L:5796  C:5799  V:6799  EMA20:5800.47 ↓',
  ' [-7] 2026-10-23 08:00  O:5803  H:5806  L:5801  C:5804  V:6804  EMA20:5800.81 ↑',
  ' [-6] 2026-10-23 08:05  O:5802  H:5805  L:5800  C:5803  V:6803  EMA20:5801.02 ↑',
  ' [-5] 2026-10-23 08:10  O:5801  H:5804  L:5799  C:5802  V:6802  EMA20:5801.11 ↑',
  ' [-4] 2026-10-23 08:15  O:5799  H:5802  L:5797  C:5800  V:6800  EMA20:5801.00 ↓',
  ' [-3] 2026-10-23 08:20  O:5798  H:5801  L:5796  C:5799  V:6799  EMA20:5800.81 ↓',
  ' [-2] 2026-10-23 08:25  O:5797  H:5800  L:5795  C:5798  V:6798  EMA20:5800.54 ↓',
  ' [-1] 2026-10-23 08:30  O:5802  H:5805  L:5800  C:5803  V:6803  EMA20:5800.78 ↑',
  '[NOW] 2026-10-23 08:35  O:5801  H:5804  L:5799  C:5802  V:6802  EMA20:5800.90 ↑',
].join('\n');
const DAILY = [
  '# 中文价格结构研究',
  '标的：NASDAQ:NVDA，周期：1d。',
  '仅依据以下实际 OHLCV 数据分析趋势、关键价格位置、波动和判断失效条件。不要假设用户账户信息或执行任何交易。',
  '回答顶部保留两行以便解析：',
  '**Signal**: [LONG | SHORT | STAND ASIDE]',
  '**One-liner**: [不超过20字的中文判断]',
  '然后用中文给出市场结构、依据、关键观察位和下行情景。区分数据事实和推断，不要虚构新闻或财报。',
  'OHLCV：',
  'NASDAQ:NVDA 1d — 3-bar sliding window (newest last).',
  'Window High: 185   Window Low: 176.25   Last close 183 位于 EMA20(181.45) 上方.',
  '',
  '── CONTEXT(较早 0 根 → 定位长期趋势/区间、主要摆动高低、关键周期位)──',
  '',
  '',
  '── FOCUS(最近 3 根 = 重点,bar-by-bar 读这里;[NOW]=最新棒,带 20-EMA)──',
  ' [-2] 2026-10-21  O:180.5  H:183.5  L:178.5  C:181.5  V:1181.5  EMA20:181.50 ↑',
  ' [-1] 2026-10-22  O:178.25  H:181.25  L:176.25  C:179.25  V:1179.25  EMA20:181.29 ↓',
  '[NOW] 2026-10-23  O:182  H:185  L:180  C:183  V:1183  EMA20:181.45 ↑',
].join('\n');
