const OFFLINE_CACHE = 'kairo-offline-v4';
const OFFLINE_PATH = '/offline.html';
// The offline page's script; the CSP forbids inlining it, so it is cached beside the page.
const OFFLINE_SCRIPT = '/offline.js';
const KIT_ASSETS = ['/kit/0.1.0/motion.css', '/kit/0.1.0/motion.js'];
const KIT_CACHE = 'kairo-motion-kit-0.1.0';

self.addEventListener('install', event => {
  event.waitUntil((async () => {
    const cache = await caches.open(OFFLINE_CACHE);
    await cache.addAll([OFFLINE_PATH, OFFLINE_SCRIPT].map(path => new Request(new URL(path, self.location.origin), {
      credentials: 'omit', cache: 'reload',
    })));
    try {
      const kit = await caches.open(KIT_CACHE);
      await kit.addAll(KIT_ASSETS.map(path => new Request(new URL(path, self.location.origin), {
        credentials: 'omit', cache: 'reload',
      })));
    } catch {
      // The reconnect page works with its own script when the optional motion cache is unavailable.
    }
    await self.skipWaiting();
  })());
});

self.addEventListener('activate', event => {
  event.waitUntil((async () => {
    for (const key of await caches.keys()) {
      if (key.startsWith('kairo-offline-') && key !== OFFLINE_CACHE) await caches.delete(key);
    }
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', event => {
  const request = event.request;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== self.location.origin) return;
  let fallback;
  if (url.pathname === OFFLINE_SCRIPT || KIT_ASSETS.includes(url.pathname)) fallback = url.pathname;
  // Auth callbacks, APIs, assets and mutations always use the network directly.
  else if (request.mode === 'navigate' && !/^\/(?:api|auth|login)(?:\/|$)/.test(url.pathname)) fallback = OFFLINE_PATH;
  else return;
  event.respondWith((async () => {
    try {
      return await fetch(request);
    } catch {
      const offline = await caches.match(fallback, { cacheName: KIT_ASSETS.includes(fallback) ? KIT_CACHE : OFFLINE_CACHE });
      return offline || Response.error();
    }
  })());
});
