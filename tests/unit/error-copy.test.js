const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { loadTs } = require('./load-ts');

const root = path.resolve(__dirname, '../..');
let lang = 'zh';
const i18n = { ui: (zh, en, locale = lang) => (locale === 'en' ? en : zh), getLang: () => lang };
function compile(file, stubs) {
  const filename = path.join(root, 'web/src/lib', file);
  const source = fs.readFileSync(filename, 'utf8').replace('import.meta.env.VITE_API_BASE_URL', '""').replace('import.meta.env.VITE_API_BASE', '""').replace('import.meta.env.DEV', 'false');
  return loadTs(filename, stubs, source);
}
const copy = compile('errorCopy.ts', { '../i18n': i18n });
globalThis.window = { location: { origin: 'http://localhost:5192' }, dispatchEvent: () => true };
const origin = compile('apiOrigin.ts', {
  './supabase': { supabase: null },
  './accountAccess': { accountAccess: () => ({ authenticated: true }), publicAPI: () => true, previewAPI: () => false, requireAccount: () => true, LoginRequiredError: class extends Error {} },
  '../i18n': i18n,
  './money': compile('money.ts', { '../i18n': i18n }),
  './errorCopy': copy,
  './sse': compile('sse.ts', { '../i18n': i18n }),
});

// Every non-test Go source line under internal/ that names a code.
function goLines() {
  const lines = [];
  const walk = dir => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (entry.name.endsWith('.go') && !entry.name.endsWith('_test.go'))
        fs.readFileSync(full, 'utf8').split('\n').forEach((text, index) => lines.push({ where: `${path.relative(root, full)}:${index + 1}`, text }));
    }
  };
  walk(path.join(root, 'internal'));
  return lines;
}
const GO = goLines();
const CJK = /[㐀-鿿]/;
// Lines that name a code without writing a message: logging, comparisons, and the news-translation reason table.
const REFERENCE = /logFailure\(|case |== "|reason = "|errors\.New\("|translationMessages/;
// Indirect writers whose message comes from a table that is itself a checked literal line.
const INDIRECT = { 'internal/accounts/redemption.go': /failure\(\d+, "/ };

test('every zh entry is the one Go message written next to its code', () => {
  const zhCodes = Object.entries(copy.ERROR_COPY).map(([code, value]) => [code, value('zh')]).filter(([, zh]) => zh !== undefined);
  assert.ok(zhCodes.length >= 30);
  for (const [code, zh] of zhCodes) {
    const lines = GO.filter(line => line.text.includes(`"${code}"`));
    let literal = 0;
    for (const { where, text } of lines) {
      const strings = [...text.matchAll(/"((?:[^"\\]|\\.)*)"/g)].map(match => match[1]);
      if (strings.includes(zh)) {
        // No second Chinese message on the same line (a map row may also carry the English twin).
        assert.deepEqual(strings.filter(value => CJK.test(value) && value !== zh), [], `${code} at ${where}`);
        literal++;
        continue;
      }
      if (REFERENCE.test(text)) continue;
      const indirect = INDIRECT[where.split(':')[0]];
      if (indirect && indirect.test(text)) continue;
      assert.fail(`${code} is written at ${where} without the zh literal "${zh}": give it en only`);
    }
    assert.ok(literal > 0, `${code} has no literal message in internal/`);
  }
});

test('codes with several server messages carry English copy only', () => {
  for (const code of ['INVALID_INPUT', 'INVALID_MODEL_SETTINGS', 'LOCAL_PROVIDER_UNAVAILABLE', 'AUTH_REQUIRED', 'CREDITS_UNAVAILABLE', 'INVALID_SYMBOL', 'INVALID_PRICE_ACTION'])
    assert.equal(copy.ERROR_COPY[code]('zh'), undefined, code);
  for (const value of Object.values(copy.ERROR_COPY)) assert.ok(value('en') && !CJK.test(value('en')));
});

test('errorMessage: zh shows the server text, en swaps Chinese server text for English copy', () => {
  lang = 'zh';
  assert.equal(copy.errorMessage('TEXT_TOO_LONG', '内容过长，无法整段翻译。', 400), '内容过长，无法整段翻译。');
  assert.equal(copy.errorMessage('NOT_A_CODE', '服务端原文', 400), '服务端原文');
  assert.equal(copy.errorMessage(undefined, '', 404), '请求失败（HTTP 404）');
  assert.equal(copy.errorMessage(undefined, '', 502), '服务暂时无法连接');
  assert.equal(copy.errorMessage('TEXT_TOO_LONG', '', 400), '内容过长，无法整段翻译。');
  lang = 'en';
  assert.equal(copy.errorMessage('TEXT_TOO_LONG', '内容过长，无法整段翻译。', 400), 'The text is too long to translate in one piece.');
  assert.equal(copy.errorMessage('REDEEM_USED', 'This redemption code has already been used.', 409), 'This redemption code has already been used.');
  assert.equal(copy.errorMessage('NOT_A_CODE', '服务端原文', 400), 'Request failed (HTTP 400)');
  assert.equal(copy.errorMessage('NOT_A_CODE', '服务端原文', 503), 'The service is temporarily unreachable');
  assert.equal(copy.errorMessage('CHAT_FAILED', '研究请求未完成，请稍后重试。', 0), 'The request did not finish. Try again later.');
  assert.equal(copy.errorMessage(undefined, '中文', 0), 'The service is temporarily unreachable');
  lang = 'zh';
});

test('apiFailure maps a coded body through the copy and exposes ApiError.code', async () => {
  const failure = async (body, status, uiLang) => {
    lang = uiLang;
    const error = await origin.apiFailure(new Response(JSON.stringify(body), { status }));
    lang = 'zh';
    return error;
  };
  const zh = await failure({ error: '请选择支持的券商。', code: 'INVALID_BROKER' }, 400, 'zh');
  assert.equal(zh.message, '请选择支持的券商。');
  assert.equal(zh.code, 'INVALID_BROKER');
  assert.equal((await failure({ error: '请选择支持的券商。', code: 'INVALID_BROKER' }, 400, 'en')).message, 'Choose a supported broker.');
  assert.equal((await failure({ error: '未映射', code: 'UNMAPPED' }, 409, 'zh')).message, '未映射');
  assert.equal((await failure({ error: 'plain English', code: 'UNMAPPED' }, 409, 'en')).message, 'plain English');
  assert.equal((await failure({ error: '未映射' }, 409, 'en')).message, 'Request failed (HTTP 409)');
  const uncoded = await failure({ error: 'x' }, 400, 'zh');
  assert.equal(uncoded.code, undefined);
  assert.equal(new origin.ApiError('m', 400, { code: 7 }).code, undefined);
});

test('429 FREE_DAILY_EXHAUSTED states the reset in local time', async () => {
  const resetAt = '2026-10-25T00:00:00Z';
  const when = new Intl.DateTimeFormat('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }).format(new Date(resetAt));
  const exhausted = await origin.apiFailure(new Response(JSON.stringify({ error: 'free daily pips used up', code: 'FREE_DAILY_EXHAUSTED', resetAt }), { status: 429 }));
  assert.equal(exhausted.message, `今日 Basic 额度已用完，${when} 后恢复`);
  assert.equal(exhausted.status, 429);
  assert.equal(exhausted.code, 'FREE_DAILY_EXHAUSTED');
  const undated = await origin.apiFailure(new Response(JSON.stringify({ code: 'FREE_DAILY_EXHAUSTED' }), { status: 429 }));
  assert.equal(undated.message, '今日 Basic 额度已用完');
});
