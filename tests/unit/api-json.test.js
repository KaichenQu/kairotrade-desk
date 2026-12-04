const { test, mock } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { loadTs } = require('./load-ts');
const filename = require('node:path').resolve(__dirname, '../../web/src/lib/apiOrigin.ts');
const dispatched = [];
globalThis.window = { location: { origin: 'http://localhost:5192' }, dispatchEvent: event => dispatched.push(event) };
const i18n = { ui: zh => zh, getLang: () => 'zh', languageTag: () => 'zh-CN' };
const supabaseModule = { supabase: null };
const compileLib = (name, deps) => loadTs(require('node:path').resolve(__dirname, '../../web/src/lib', name), deps);
const stubs = {
  './accountAccess': { accountAccess: () => ({ authenticated: true }), publicAPI: () => true, previewAPI: () => false, requireAccount: () => true, LoginRequiredError: class LoginRequiredError extends Error {} },
  '../i18n': i18n,
  './money': { localDateTime: () => null },
  './errorCopy': compileLib('errorCopy.ts', { '../i18n': i18n }),
  './sse': compileLib('sse.ts', { '../i18n': i18n }),
  './supabase': supabaseModule,
};
const source = fs.readFileSync(filename, 'utf8').replace('import.meta.env.VITE_API_BASE_URL', '""').replace('import.meta.env.VITE_API_BASE', '""').replace('import.meta.env.DEV', 'false');
const origin = loadTs(filename, stubs, source);
const { apiJSON, fetchWithAuth, ApiError, ApiTimeoutError, NeedCreditsError, SnapshotPendingError } = origin;
const api = compileLib('api.ts', {
  './apiOrigin': origin,
  './errorCopy': stubs['./errorCopy'],
  '../i18n': i18n,
  './intradaySignals': { normalizeIntradaySignals: signals => signals },
  './privateStorage': { privateStorageKey: key => `${key}:user-A` },
  './storage': {},
  './accountAccess': stubs['./accountAccess'],
  './localModel': {},
});
const auth = compileLib('auth.ts', {
  '@capacitor/core': { Capacitor: {} },
  '../i18n': i18n,
  './supabase': supabaseModule,
  './storage': { removeAuthSession: key => removedSessions.push(key) },
});
const removedSessions = [];

test('all API fetches send the current language, including after a switch', async () => {
  const headers = [];
  const fetch = mock.method(globalThis, 'fetch', async (_url, options) => {
    headers.push(options.headers.get('Accept-Language'));
    return new Response('{}');
  });
  try {
    await apiJSON('/api/news');
    const language = mock.method(i18n, 'languageTag', () => 'en');
    try {
      await apiJSON('/api/news');
    } finally {
      language.mock.restore();
    }
    assert.deepEqual(headers, ['zh-CN', 'en']);
  } finally {
    fetch.mock.restore();
  }
});

const respond = (body, init = {}) => { globalThis.fetch = async () => new Response(body, init); };

test('an HTML 502 maps to the unreachable copy and never to a JSON syntax error', async () => {
  respond('<html>Bad gateway</html>', { status: 502, headers: { 'X-Request-Id': 'req-502' } });
  const failure = await apiJSON('/api/news').catch(error => error);
  assert.ok(failure instanceof ApiError && !(failure instanceof SyntaxError));
  assert.equal(failure.message, '服务暂时无法连接');
  assert.equal(failure.status, 502);
  assert.equal(failure.requestId, 'req-502');
});

test('a 200 with a non-JSON body is an ApiError, an empty 200 resolves undefined, JSON is parsed', async () => {
  respond('<html>fallback</html>', { status: 200 });
  await assert.rejects(apiJSON('/api/news'), error => error instanceof ApiError && error.status === 200);
  respond(null, { status: 204 });
  assert.equal(await apiJSON('/api/journal/1', { method: 'DELETE' }), undefined);
  respond('{"articles":[]}', { status: 200 });
  assert.deepEqual(await apiJSON('/api/news'), { articles: [] });
});

test('401 asks the shell to sign in', async () => {
  dispatched.length = 0;
  respond('{"error":"unauthorized"}', { status: 401 });
  const failure = await apiJSON('/api/credits').catch(error => error);
  assert.equal(failure.status, 401);
  assert.equal(failure.message, '登录已失效，请重新登录后继续。');
  assert.deepEqual(dispatched.map(event => event.type), ['kairo:sign-in-required']);
});

test('402 with needCredits becomes NeedCreditsError, a bare 402 stays an ApiError', async () => {
  respond('{"needCredits":true,"balance":1,"need":3,"balanceUnits":10,"needUnits":30}', { status: 402 });
  const failure = await apiJSON('/api/chat').catch(error => error);
  assert.ok(failure instanceof NeedCreditsError);
  assert.deepEqual([failure.balance, failure.need, failure.balanceUnits, failure.needUnits], [1, 3, 10, 30]);
  respond('{}', { status: 402 });
  assert.ok((await apiJSON('/api/chat').catch(error => error)) instanceof ApiError);
});

test('503 SNAPSHOT_PENDING becomes SnapshotPendingError with a clamped retry', async () => {
  respond('{"code":"SNAPSHOT_PENDING","retryAfterSeconds":9999}', { status: 503 });
  const failure = await apiJSON('/api/bars').catch(error => error);
  assert.ok(failure instanceof SnapshotPendingError);
  assert.equal(failure.retryAfterSeconds, 300);
});

test('other statuses surface the server error text, else generic copy', async () => {
  respond('{"error":"symbol is required","requestId":"body-id"}', { status: 400 });
  const withText = await apiJSON('/api/bars').catch(error => error);
  assert.equal(withText.message, 'symbol is required');
  assert.equal(withText.requestId, 'body-id');
  respond('nope', { status: 418 });
  assert.equal((await apiJSON('/api/bars').catch(error => error)).message, '请求失败（HTTP 418）');
});

test('a network failure maps to the unreachable copy', async () => {
  globalThis.fetch = async () => { throw new TypeError('Failed to fetch'); };
  const failure = await apiJSON('/api/news').catch(error => error);
  assert.ok(failure instanceof ApiError && !(failure instanceof ApiTimeoutError));
  assert.equal(failure.message, '服务暂时无法连接');
});

// Like real fetch: never settles on its own, rejects on abort, including a signal already aborted when it is called.
let fetchStarted;
const hang = (url, init) => new Promise((resolve, reject) => {
  fetchStarted?.();
  if (init.signal.aborted) reject(init.signal.reason);
  init.signal.addEventListener('abort', () => reject(init.signal.reason));
});

test('a hung request times out as ApiTimeoutError after timeoutMs', async () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    globalThis.fetch = hang;
    const started = new Promise(resolve => { fetchStarted = resolve; });
    const pending = apiJSON('/api/news', {}, { timeoutMs: 20000 }).catch(error => error);
    await started;
    mock.timers.tick(19999);
    mock.timers.tick(1);
    const failure = await pending;
    assert.ok(failure instanceof ApiTimeoutError);
    assert.equal(failure.message, '服务暂时无法连接');
  } finally { mock.timers.reset(); fetchStarted = undefined; }
});

test('a caller abort stays an AbortError and is not reported as a timeout', async () => {
  globalThis.fetch = hang;
  const controller = new AbortController();
  const pending = apiJSON('/api/news', { signal: controller.signal }).catch(error => error);
  controller.abort();
  const failure = await pending;
  assert.equal(failure.name, 'AbortError');
  assert.ok(!(failure instanceof ApiError));
});

test('the bearer comes from getSession at call time, never from a copy cached in sessionStorage', async () => {
  // A hidden tab outlived the JWT: the old mirror still holds the expired value while auth-js refreshes inside getSession.
  globalThis.sessionStorage = { getItem: key => (key === 'sb-access-token' ? 'expired-cached' : null) };
  supabaseModule.supabase = { auth: { getSession: async () => ({ data: { session: { access_token: 'fresh-from-session' } } }) } };
  let sent;
  globalThis.fetch = async (url, init) => { sent = init.headers.get('Authorization'); return new Response('{}', { status: 200 }); };
  try {
    await fetchWithAuth('/api/credits');
    assert.equal(sent, 'Bearer fresh-from-session');
    supabaseModule.supabase = { auth: { getSession: async () => ({ data: { session: null } }) } };
    await fetchWithAuth('/api/credits');
    assert.equal(sent, null);
  } finally {
    supabaseModule.supabase = null;
    delete globalThis.sessionStorage;
  }
});

test('importNotes is metered: success and failure both ask the credits badge to refresh', async () => {
  dispatched.length = 0;
  respond('{"imported":[],"skipped":[],"errors":[],"charged":1}', { status: 200 });
  assert.equal((await api.importNotes({ notes: [] })).charged, 1);
  respond('{"error":"bad"}', { status: 400 });
  await assert.rejects(api.importNotes({ notes: [] }));
  assert.deepEqual(dispatched.map(event => [event.type, event.detail.settling]), [['kairo-usage-change', false], ['kairo-usage-change', false]]);
});

test('sign-out falls back to the local scope, then to a teardown that needs no server', async () => {
  const calls = [];
  const client = (failures, fail = () => ({ error: new Error('network') })) => ({
    storageKey: 'sb-ref-auth-token',
    signOut: async options => { calls.push(options?.scope ?? 'global'); return failures-- > 0 ? fail() : { error: null }; },
    stopAutoRefresh: async () => { calls.push('stopAutoRefresh'); },
  });
  await auth.signOut(client(1));
  assert.deepEqual(calls, ['global', 'local']);
  calls.length = 0;
  await auth.signOut(client(0));
  assert.deepEqual(calls, ['global']);
  assert.deepEqual(removedSessions, []);
  // A sustained outage: both scopes fail, so the stored session is dropped without the SDK.
  calls.length = 0;
  await auth.signOut(client(2));
  assert.deepEqual(calls, ['global', 'local', 'stopAutoRefresh']);
  assert.deepEqual(removedSessions, ['sb-ref-auth-token']);
  // Both calls rejecting instead of returning an error still reach the teardown, and signOut itself never throws.
  calls.length = 0;
  removedSessions.length = 0;
  await auth.signOut(client(2, () => { throw new TypeError('Failed to fetch'); }));
  assert.deepEqual(calls, ['global', 'stopAutoRefresh']);
  assert.deepEqual(removedSessions, ['sb-ref-auth-token']);
});

test('the session lookup yields to the request timeout and to an abort, without calling fetch', async () => {
  let fetched = 0;
  globalThis.fetch = async () => { fetched++; return new Response('{}', { status: 200 }); };
  supabaseModule.supabase = { auth: { getSession: () => new Promise(() => {}) } };
  try {
    const started = Date.now();
    const failure = await apiJSON('/api/news', {}, { timeoutMs: 50 }).catch(error => error);
    assert.ok(failure instanceof ApiTimeoutError);
    assert.ok(Date.now() - started < 1000);
    const aborted = AbortSignal.abort();
    const early = await fetchWithAuth('/api/news', { signal: aborted }).catch(error => error);
    assert.equal(early.name, 'AbortError');
    const viaJSON = await apiJSON('/api/news', { signal: aborted }).catch(error => error);
    assert.equal(viaJSON.name, 'AbortError');
    assert.equal(fetched, 0);
  } finally {
    supabaseModule.supabase = null;
  }
});
