const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

// A year of daily bars between 124 and 243: a rise, a top and a fall, so the last 90 bars span less than the whole set.
function dailyBars(length = 250) {
  return Array.from({ length }, (_, index) => {
    const mid = 129 + 109 * (0.5 - 0.5 * Math.cos((index / (length - 1)) * Math.PI * 1.5));
    return { time: new Date(Date.parse('2025-11-03T14:30:00Z') + index * 86400000).toISOString(), open: mid - 1, high: Math.min(243, mid + 5), low: Math.max(124, mid - 5), close: mid + 1, volume: 1000000 + index * 1000 };
  });
}

// One hash per chart area: lightweight-charts lays the chart out as a table, the pane row first and the time axis last.
const view = page => page.locator('#chart table').evaluate(table => {
  const hash = canvases => canvases.map(canvas => { let value = 0; for (const char of canvas.toDataURL()) value = (value * 31 + char.charCodeAt(0)) | 0; return value; }).join(',');
  const rows = [...table.querySelectorAll(':scope > tr, :scope > tbody > tr')];
  const cells = [...rows[0].children];
  return {
    plot: hash([...cells[1].querySelectorAll('canvas')]),
    priceAxis: hash([...cells[cells.length - 1].querySelectorAll('canvas')]),
    timeAxis: hash([...rows[rows.length - 1].querySelectorAll('canvas')]),
  };
});
const settled = async page => {
  let last = null;
  await expect.poll(async () => { const now = JSON.stringify(await view(page)); const same = now === last; last = now; return same; }, { intervals: [150] }).toBe(true);
  return JSON.parse(last);
};

test.describe('交易台首屏视图', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem('ab-theme-v2', 'light');
      localStorage.setItem('ab-lang', 'zh');
      localStorage.setItem('ab-market-colors', 'us');
      localStorage.setItem('ab-symbol', 'NVDA');
      localStorage.setItem('ab-exchange', 'NASDAQ');
      localStorage.setItem('ab-interval-v2', '1d');
      localStorage.setItem('ab-engine', 'false');
    });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未启用此服务。' } }));
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: dailyBars() } }));
  });

  for (const [width, height] of [[700, 534], [864, 534], [1000, 700], [1440, 900], [1728, 900]]) {
    test(`${width}x${height}: 首次加载的日线视图与重置视图相同`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await page.goto(`${BASE}/desk`);
      const bypass = page.locator('button.login-bypass');
      await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
      if (await bypass.isVisible()) await bypass.click();
      await expect(page.getByRole('button', { name: '日线', exact: true })).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('.studio-price')).toContainText(/\d/);
      const first = await settled(page);
      // Move the view first: zoom in and drag the price axis, which turns its autoscale off.
      const zoom = name => page.getByRole('group', { name: '图表视图' }).getByRole('button', { name, exact: true });
      await zoom('放大').click();
      await zoom('放大').click();
      const box = await page.locator('#chart').boundingBox();
      await page.mouse.move(box.x + box.width - 30, box.y + box.height * 0.4);
      await page.mouse.down();
      await page.mouse.move(box.x + box.width - 30, box.y + box.height * 0.6, { steps: 5 });
      await page.mouse.up();
      await page.mouse.move(0, 0);
      expect(await settled(page)).not.toEqual(first);
      await zoom('重置视图').click();
      await page.mouse.move(0, 0);
      expect(await settled(page)).toEqual(first);
    });
  }
});
