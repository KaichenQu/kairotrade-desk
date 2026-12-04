const { test, expect } = require('@playwright/test');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const http = require('node:http');
const { spawnSync } = require('node:child_process');

let directory, server, origin;
test.beforeAll(async () => {
  test.setTimeout(60000);
  const root = path.resolve(__dirname, '..');
  directory = fs.mkdtempSync(path.join(os.tmpdir(), 'kairo-pwa-test-'));
  const build = spawnSync(process.execPath, [path.join(root, 'web/node_modules/vite/bin/vite.js'), 'build', '--outDir', directory], {
    cwd: path.join(root, 'web'), encoding: 'utf8', timeout: 45000,
    env: { PATH: process.env.PATH, HOME: os.tmpdir(), KAIRO_NATIVE_BUILD: '1', NODE_ENV: 'production' },
  });
  expect(build.status, build.stdout + build.stderr).toBe(0);
  server = http.createServer((req, res) => {
    res.setHeader('Cache-Control', 'no-store');
    const pathname = new URL(req.url, 'http://localhost').pathname;
    if (pathname.startsWith('/api/')) {
      res.setHeader('Content-Type', 'application/json');
      if (pathname === '/api/config') return res.end(JSON.stringify({ auth: { configured: false } }));
      if (pathname === '/api/credits') {
        res.statusCode = 401;
        return res.end(JSON.stringify({ error: 'Fixture authentication required' }));
      }
      // Missing market fixtures must not redirect the production home to sign-in.
      res.statusCode = 503;
      return res.end(JSON.stringify({ error: 'Fixture data unavailable' }));
    }
    let file = path.resolve(directory, '.' + decodeURIComponent(pathname));
    if (!file.startsWith(directory + path.sep)) file = path.join(directory, 'index.html');
    if (!fs.existsSync(file) || !fs.statSync(file).isFile()) file = path.join(directory, 'index.html');
    const mime = { '.html': 'text/html', '.js': 'application/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.webmanifest': 'application/manifest+json' };
    res.setHeader('Content-Type', mime[path.extname(file)] || 'application/octet-stream');
    res.end(fs.readFileSync(file));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  origin = `http://127.0.0.1:${server.address().port}`;
});
test.afterAll(async () => {
  server?.closeAllConnections();
  if (server) await new Promise(resolve => server.close(resolve));
  if (directory) fs.rmSync(directory, { recursive: true, force: true });
});
test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); });
});

// Worker install, offline fallback and the lazy chart chunk are slower than expect's 5 s default when the whole suite loads the machine.
const SLOW = { timeout: 15000 };
async function controlled(page, pathname = '/research') {
  await page.goto(origin + pathname);
  await expect.poll(() => page.evaluate(() => Boolean(navigator.serviceWorker.controller)), SLOW).toBe(true);
}

test('production manifest and icons install as a standalone iPhone app with web authentication', async ({ page }) => {
  await page.setViewportSize({ width: 393, height: 852 });
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'standalone', { value: true });
    Object.defineProperty(navigator, 'userAgent', { value: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)' });
  });
  await page.goto(origin + '/login');
  await expect(page.locator('html')).toHaveAttribute('data-ios-standalone', 'true');
  await expect(page.locator('html')).toHaveAttribute('data-platform', 'web');
  expect(await page.getByLabel('邮箱地址', { exact: true }).evaluate(el => getComputedStyle(el).fontSize)).toBe('16px');
  const manifest = await (await page.request.get(origin + '/manifest.webmanifest')).json();
  expect(manifest).toMatchObject({ id: '/', start_url: '/', scope: '/', display: 'standalone', name: 'KairoTrade' });
  for (const [file, size] of [['apple-touch-icon.png', 180], ['icon-192.png', 192], ['icon-512.png', 512]]) {
    const response = await page.request.get(origin + '/icons/' + file);
    const bytes = await response.body();
    expect(response.headers()['content-type']).toBe('image/png');
    expect([bytes.readUInt32BE(16), bytes.readUInt32BE(20)]).toEqual([size, size]);
  }
  await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveAttribute('href', '/icons/apple-touch-icon.png');
  await page.goto(origin);
  await page.getByRole('button', { name: '切换深色模式' }).click();
  await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute('content', '#0d0d0f');
  await page.screenshot({ path: '/tmp/kairo-pwa-iphone.png', animations: 'disabled' });
});

test('real worker provides offline reconnection without caching API or account responses', async ({ page, context }) => {
  await controlled(page);
  expect(await page.evaluate(async () => (await fetch('/api/credits')).status)).toBe(401);
  expect(await page.evaluate(async () => {
    const cache = await caches.open('kairo-offline-v4');
    return (await cache.keys()).map(request => new URL(request.url).pathname);
  })).toEqual(['/offline.html', '/offline.js']);
  await context.setOffline(true);
  for (const asset of ['motion.css', 'motion.js']) {
    expect(await page.evaluate(async name => (await fetch(`/kit/0.1.0/${name}`)).ok, asset)).toBe(true);
  }
  await page.goto(origin + '/desk');
  await expect(page.getByRole('heading', { name: '暂时离线', exact: true })).toBeVisible(SLOW);
  expect(await page.evaluate(async () => { try { await fetch('/api/credits'); return false; } catch { return true; } })).toBe(true);
  expect(await page.evaluate(async () => Boolean(await caches.match('/api/credits')))).toBe(false);
  await context.setOffline(false);
  await page.getByRole('button', { name: '重新连接' }).click();
  await expect(page.locator('.chart-studio')).toBeVisible(SLOW);
});

for (const width of [1280, 393]) {
  test(`worker updates preserve the current page and unsent research text at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 852 });
    // The phone research sheet lives on the 市场 page.
    await controlled(page, '/');
    if (width === 393) await page.getByRole('button', { name: '研究', exact: true }).click();
    const input = page.getByRole('textbox', { name: '研究问题', exact: true });
    await input.fill('Keep this unsent question');
    let navigations = 0;
    page.on('framenavigated', frame => { if (frame === page.mainFrame()) navigations++; });
    fs.appendFileSync(path.join(directory, 'sw.js'), '\n// Update fixture\n');
    await page.evaluate(async () => {
      const previous = navigator.serviceWorker.controller;
      const changed = new Promise(resolve => navigator.serviceWorker.addEventListener('controllerchange', resolve, { once: true }));
      await (await navigator.serviceWorker.getRegistration()).update();
      if (navigator.serviceWorker.controller === previous) await changed;
    });
    await expect(input).toHaveValue('Keep this unsent question');
    if (width === 393) {
      const sheet = page.getByRole('dialog', { name: '研究', exact: true });
      await expect(sheet).toBeVisible();
      await sheet.getByRole('button', { name: '关闭', exact: true }).click();
      await page.getByRole('button', { name: '研究', exact: true }).click();
      await expect(input).toHaveValue('Keep this unsent question');
    }
    expect(navigations).toBe(0);
  });
}
