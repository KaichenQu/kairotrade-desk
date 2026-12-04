const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function worker(network = async () => new Response('online'), addAll) {
  const listeners = {}, writes = [], deleted = [];
  const offline = new Response('offline', { headers: { 'Content-Type': 'text/html' } });
  vm.runInNewContext(fs.readFileSync('web/public/sw.js', 'utf8'), {
    URL, Request, Response,
    fetch: network,
    self: { location: { origin: 'https://trade.test' }, clients: { claim: async () => {} }, skipWaiting: async () => {}, addEventListener: (name, fn) => { listeners[name] = fn; } },
    caches: {
      open: async key => ({ addAll: async requests => { writes.push({ key, requests }); return addAll?.(key); } }),
      keys: async () => ['kairo-offline-v1', 'kairo-offline-v2', 'kairo-offline-v3', 'kairo-offline-v4', 'unrelated-app'],
      delete: async key => { deleted.push(key); },
      match: async (path, options) => { assert.equal(options.cacheName, 'kairo-offline-v4'); return path === '/offline.html' ? offline : script; },
    },
  });
  return { listeners, writes, deleted, offline, script };
}
const script = new Response('offline script', { headers: { 'Content-Type': 'application/javascript' } });

test('offline install stores only a public page without credentials and activation preserves unrelated caches', async () => {
  const w = worker();
  let pending;
  w.listeners.install({ waitUntil: promise => { pending = promise; } });
  await pending;
  assert.deepEqual(w.writes.map(write => write.key), ['kairo-offline-v4', 'kairo-motion-kit-0.1.0']);
  assert.deepEqual(Array.from(w.writes[0].requests, request => request.url), ['https://trade.test/offline.html', 'https://trade.test/offline.js']);
  assert.deepEqual(Array.from(w.writes[1].requests, request => request.url), ['https://trade.test/kit/0.1.0/motion.css', 'https://trade.test/kit/0.1.0/motion.js']);
  for (const write of w.writes) for (const request of write.requests) assert.equal(request.credentials, 'omit');
  w.listeners.activate({ waitUntil: promise => { pending = promise; } });
  await pending;
  assert.deepEqual(w.deleted, ['kairo-offline-v1', 'kairo-offline-v2', 'kairo-offline-v3']);
});

test('install requires the reconnect assets and tolerates a failed optional motion cache', async () => {
  for (const failed of ['kairo-offline-v4', 'kairo-motion-kit-0.1.0']) {
    const w = worker(undefined, key => { if (key === failed) throw new TypeError('Fetch failed'); });
    let install;
    w.listeners.install({ waitUntil: promise => { install = promise; } });
    if (failed === 'kairo-offline-v4') await assert.rejects(install, /Fetch failed/);
    else await install;
    assert.equal(w.writes.at(-1).key, failed);
  }
});

test('offline page carries no inline script, so the CSP script-src self allows it; its script is served from cache offline', async () => {
  const html = fs.readFileSync('web/public/offline.html', 'utf8');
  const scripts = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/g)];
  assert.deepEqual(scripts.map(([, attributes, body]) => [attributes.trim(), body.trim()]), [['src="/offline.js" defer', '']]);
  const w = worker(async () => { throw new TypeError('offline'); });
  let pending;
  w.listeners.fetch({ request: { url: 'https://trade.test/offline.js', mode: 'no-cors', method: 'GET' }, respondWith: promise => { pending = promise; } });
  assert.equal(await pending, w.script);
});

test('API, OAuth, assets, external destinations and mutations never enter offline handling', () => {
  const w = worker(() => { throw new Error('Must not handle this request'); });
  for (const changes of [
    { url: 'https://trade.test/api/credits' }, { url: 'https://trade.test/api' },
    { url: 'https://trade.test/auth/callback?code=private-code' },
    { url: 'https://trade.test/login' }, { url: 'https://auth.test/auth/callback' },
    { url: 'https://trade.test/assets/app.js', mode: 'cors' }, { method: 'POST' },
  ]) {
    let handled = false;
    w.listeners.fetch({ request: { url: 'https://trade.test/desk', mode: 'navigate', method: 'GET', ...changes }, respondWith: () => { handled = true; } });
    assert.equal(handled, false);
  }
  assert.equal(w.writes.length, 0);
});

test('online navigation and server errors are returned unchanged; only network failure shows the public offline page', async () => {
  for (const status of [200, 401, 503]) {
    const response = new Response('network response', { status });
    const w = worker(async () => response);
    let pending;
    w.listeners.fetch({ request: { url: 'https://trade.test/journal', mode: 'navigate', method: 'GET' }, respondWith: promise => { pending = promise; } });
    assert.equal(await pending, response);
    assert.equal(w.writes.length, 0);
  }
  const w = worker(async () => { throw new TypeError('offline'); });
  let pending;
  w.listeners.fetch({ request: { url: 'https://trade.test/desk', mode: 'navigate', method: 'GET' }, respondWith: promise => { pending = promise; } });
  assert.equal(await pending, w.offline);
  assert.equal(w.writes.length, 0);
});
