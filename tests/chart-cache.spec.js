const { test, expect } = require('@playwright/test');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const KEY = 'kairo-chart-snapshots:v1';
function bars(close = 125) {
  return Array.from({ length: 24 }, (_, index) => ({ time: new Date(Date.UTC(2026, 9, index + 1)).toISOString(), open: close - 1, high: close + 1, low: close - 2, close, volume: 1000 + index }));
}
function snapshot(symbol = 'NVDA', exchange = 'NASDAQ', interval = '1d', close = 125) {
  return { version: 1, instrument: { market: exchange === 'SZSE' ? 'cn' : 'us', symbol, exchange, interval }, bars: bars(close).map(({ time, ...bar }) => ({ ...bar, t: Date.parse(time) / 1000 })), source: 'Yahoo Finance', delayed: true, asOf: '2026-10-16T20:00:00.000Z', storedAt: Date.now() - 60000, volumeComplete: true };
}
async function open(page, path = '/desk') {
  await page.goto(BASE + path);
  const bypass = page.locator('button.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.chart-studio')).toBeVisible();
}
async function seed(page, value = [], symbol = 'NVDA', exchange = 'NASDAQ') {
  await page.addInitScript(({ key, value, symbol, exchange }) => {
    localStorage.setItem('ab-theme-v2', 'light'); localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-market-colors', 'us');
    localStorage.setItem('ab-symbol', symbol); localStorage.setItem('ab-exchange', exchange); localStorage.setItem('ab-interval-v2','1d');
    localStorage.setItem(key, JSON.stringify(value));
  }, { key: KEY, value, symbol, exchange });
}
test.describe('图表自动加载与本地恢复', () => {
  test.beforeEach(async ({ page }) => {
    await page.context().route('**/*', route => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort('blockedbyclient'));
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '此接口在测试中关闭。' } }));
  });
  test('首次自动加载一次，不启动实时订阅或模型', async ({ page }) => {
    await seed(page);
    let loads = 0, live = 0, model = 0;
    page.on('request', request => { const path = new URL(request.url()).pathname; if (path === '/api/live') live++; if (['/api/chat', '/api/research/run'].includes(path)) model++; });
    await page.route('**/api/bars?**', route => { loads++; return route.fulfill({ json: { bars: bars(), source: 'Yahoo Finance', delayed: true, asOf: '2026-10-16T20:00:00.000Z' } }); });
    await open(page);
    await expect(page.locator('.studio-price')).toHaveText('125');
    await expect(page.locator('.studio-chart-footer')).toContainText('行情');
    await page.getByRole('button', { name: '走势', exact: true }).click();
    await page.getByRole('button', { name: 'EMA 20', exact: true }).click();
    await expect.poll(() => loads).toBe(1);
    expect(live).toBe(0); expect(model).toBe(0);
  });
  test('缓存立即显示，后台刷新保留来源时间并更新新价格', async ({ page }) => {
    await seed(page, [snapshot()]);
    let release;
    await page.route('**/api/bars?**', async route => { await new Promise(resolve => { release = resolve; }); await route.fulfill({ json: { bars: bars(130), source: 'Yahoo Finance', delayed: true, asOf: '2026-10-17T20:00:00.000Z' } }); });
    await open(page);
    await expect(page.locator('.studio-price')).toHaveText('125');
    await expect(page.locator('.studio-chart-footer')).toContainText('非实时');
    await expect(page.locator('.studio-status.ui-badge')).toHaveText('更新中');
    await expect(page.locator('.studio-status.ui-badge')).not.toHaveAttribute('data-tone');
    await expect(page.locator('.studio-source-time')).toHaveAttribute('dateTime', '2026-10-16T20:00:00.000Z');
    await expect(page.getByRole('img', { name: '价格K线图', exact: true })).toBeVisible();
    await expect.poll(() => typeof release).toBe('function'); release();
    await expect(page.locator('.studio-price')).toHaveText('130');
    await expect(page.locator('.studio-chart-footer')).not.toContainText('非实时');
    const saved = await page.evaluate(key => JSON.parse(localStorage.getItem(key)), KEY);
    expect(saved[0].asOf).toBe('2026-10-17T20:00:00.000Z'); expect(saved[0].bars.at(-1).close).toBe(130);
  });
  test('后台失败保留缓存和原始时间，不伪装实时连接', async ({ page }) => {
    const cached = snapshot('XOM', 'NYSE'); await seed(page, [cached], 'XOM', 'NYSE');
    let loads = 0;
    await page.route('**/api/bars?**', route => { loads++; return route.fulfill({ status: 503, json: { error: 'source unavailable' } }); });
    await open(page);
    await expect(page.locator('.studio-price')).toHaveText('125');
    await expect(page.locator('.studio-chart-footer')).toContainText('更新失败');
    await expect(page.locator('.studio-status.ui-badge')).toHaveText('更新失败');
    await expect(page.locator('.studio-chart-footer')).not.toContainText('日线待更新');
    await expect(page.locator('.studio-source-time')).toHaveAttribute('dateTime', cached.asOf);
    await expect(page.locator('.studio-main .ui-state-error')).toBeVisible();
    await expect(page.getByRole('button', { name: '实时更新', exact: true })).toBeVisible();
    expect(await page.evaluate(key => JSON.parse(localStorage.getItem(key))[0].storedAt, KEY)).toBe(cached.storedAt);
    expect(loads).toBe(1);
  });
  test('自选标的后台失败保留缓存，只显示待更新而不报错', async ({ page }) => {
    const cached = snapshot(); await seed(page, [cached]);
    await page.route('**/api/bars?**', route => route.fulfill({ status: 503, json: { error: 'source unavailable' } }));
    await open(page);
    await expect(page.locator('.studio-price')).toHaveText('125');
    await expect(page.locator('.studio-source-time')).toHaveAttribute('dateTime', cached.asOf);
    await expect(page.locator('.studio-main .ui-state-loading')).toContainText(/正在加载行情，\d+ 秒后重试/);
    await expect(page.locator('.studio-chart-footer')).not.toContainText('更新失败');
    await expect(page.locator('.studio-main .ui-state-error')).toHaveCount(0);
    expect(await page.evaluate(key => JSON.parse(localStorage.getItem(key))[0].storedAt, KEY)).toBe(cached.storedAt);
  });
  test('拒绝坏缓存与跨市场缓存，明确显示源错误', async ({ page }) => {
    const invalid = snapshot(); invalid.bars[10].high = 1;
    await seed(page, [invalid, snapshot('000001', 'SZSE')]);
    await page.route('**/api/bars?**', route => route.fulfill({ status: 503, json: { error: 'source unavailable' } }));
    await open(page);
    await expect(page.locator('.studio-price')).toHaveText('—');
    // NVDA is a sector tile: the failed load is the snapshot-pending state, so the chart adds no line of its own.
    await expect(page.locator('.studio-main .ui-state-line')).toHaveText([/正在加载行情/]);
    await expect(page.locator('.studio-empty')).toHaveCount(0);
    await expect(page.locator('.studio-symbol b')).toHaveText('NVDA');
  });
  test('快速切换周期会取消旧请求，旧响应不能覆盖当前日线', async ({ page }) => {
    await page.addInitScript(() => { localStorage.setItem('ab-symbol', 'NVDA'); localStorage.setItem('ab-exchange', 'NASDAQ'); localStorage.setItem('ab-interval-v2','5m'); localStorage.setItem('ab-lang', 'zh'); });
    let release, first = 0;
    await page.route('**/api/bars?**', async route => {
      if (new URL(route.request().url()).searchParams.get('interval') === '5m') { first++; await new Promise(resolve => { release = resolve; }); await route.fulfill({ json: { bars: bars(80), source: 'TradingView' } }).catch(() => {}); }
      else await route.fulfill({ json: { bars: bars(135), source: 'Yahoo Finance', delayed: true } });
    });
    await open(page);
    await expect.poll(() => first).toBe(1);
    await page.getByRole('button', { name: '日线', exact: true }).click();
    await expect(page.locator('.studio-price')).toHaveText('135');
    release();
    await expect(page.locator('.studio-price')).toHaveText('135');
    await expect(page.getByRole('button', { name: '日线', exact: true })).toHaveAttribute('aria-pressed', 'true');
  });
  test('桌面和手机图表工具不溢出，暗色与低动态模式可用', async ({ page }) => {
    await seed(page, [snapshot()]);
    await page.route('**/api/bars?**', route => route.fulfill({ json: { bars: bars(), source: 'Yahoo Finance', delayed: true } }));
    await open(page); await expect(page.locator('.studio-price')).toHaveText('125');
    for (const width of [1440, 768, 375]) {
      await page.setViewportSize({ width, height: 1000 });
      if (width >= 1280) await expect(page.locator('.workspace-shell')).toHaveClass(/has-sidebar/);
      else await expect(page.locator('.workspace-shell')).not.toHaveClass(/has-sidebar/);
      await expect(page.locator('.studio-toolbar')).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      const bounds = await page.locator('.studio-main').boundingBox();
      const controls = await page.locator('.studio-main button:visible').evaluateAll(items => items.filter(item => !item.closest('.ow-dialog, .studio-toolbar')).map(item => { const r = item.getBoundingClientRect(); return { label: item.getAttribute('aria-label') || item.textContent, left: r.left, right: r.right }; }));
      expect(controls.filter(item => item.left < bounds.x - 1 || item.right > bounds.x + bounds.width + 1)).toEqual([]);
      const toolbar = await page.locator('.studio-toolbar').boundingBox();
      expect(toolbar.x).toBeGreaterThanOrEqual(bounds.x);
      expect(toolbar.x + toolbar.width).toBeLessThanOrEqual(bounds.x + bounds.width);
      if (width === 375) {
        await expect.poll(() => page.locator('.studio-chart-canvas canvas').evaluateAll(canvases => Math.max(...canvases.map(canvas => {
          if (canvas.width < 100 || canvas.height < 150) return 0;
          const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
          const columns = new Set();
          for (let i = 0; i < data.length; i += 4) if (data[i + 3] > 100 && data[i + 1] > data[i] * 1.2 && data[i + 1] > data[i + 2] * 1.1) columns.add((i / 4) % canvas.width);
          return columns.size;
        })))).toBeGreaterThan(110);
      }
      await page.screenshot({ path: `/tmp/kairo-chart-restored-${width}.png`, fullPage: true, animations: 'disabled' });
    }
    await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'dark' });
    await page.getByRole('button', { name: '切换深色模式', exact: true }).click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.locator('.studio-chart-canvas canvas').first()).toBeVisible();
  });
});
