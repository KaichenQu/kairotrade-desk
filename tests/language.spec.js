const { chooseSelect } = require('./helpers/select');
const { expectCleanLayout } = require('./helpers/layout-guard');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { test, expect } = require('@playwright/test');

test.use({ storageState: { cookies: [], origins: [] }, locale: 'zh-CN' });

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const capabilities = {
  configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [],
  connections: [{ id: 'model', name: '研究模型', status: 'configured', detail: '测试配置状态。' }],
  checkedAt: '2026-10-17T12:00:00.000Z',
};

async function openWorkspace(page, path = '/research') {
  await page.goto(`${BASE}${path}`);
  const bypass = page.locator('.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.workspace-shell')).toBeVisible();
}

test.describe('Research workspace language', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'No test fixture configured.' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
  });

  test('the offline shell defaults to English and uses a stored Chinese choice', async ({ page }) => {
    await page.goto(`${BASE}/offline.html`);
    await expect(page.getByRole('heading', { name: "You're offline" })).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await page.evaluate(() => localStorage.setItem('ab-lang', 'zh'));
    await page.reload();
    await expect(page.getByRole('heading', { name: '暂时离线' })).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
  });

  test('English research controls preserve user text and Chinese answers without automatic model calls', async ({ page }) => {
    const runs = [];
    await page.route('**/api/research/run', route => {
      runs.push(route.request().postDataJSON());
      return route.fulfill({ contentType: 'text/event-stream', body: 'data: {"phase":"analysis","message":"正在分析"}\n\ndata: {"text":"这里保留中文研究结果。"}\n\ndata: [DONE]\n\n' });
    });
    await openWorkspace(page, '/');
    await expect(page.locator('.rw-market-table').getByRole('heading', { name: 'Markets', exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Research starters', exact: true })).toHaveCount(0);
    await expect(page.getByRole('group', { name: 'Market categories' }).getByRole('button', { name: 'Futures', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Stocks', exact: true })).toHaveCount(0);
    const input = page.getByRole('textbox', { name: 'Your research question', exact: true });
    await expect(input).toHaveValue('');
    expect(runs).toEqual([]);
    const question = '请研究我输入的中文问题，不要改写。';
    await page.getByRole('textbox', { name: 'Your research question', exact: true }).fill(question);
    await page.getByRole('textbox', { name: 'Stock symbol (optional)', exact: true }).fill('NVDA');
    await page.getByRole('button', { name: 'Start research', exact: true }).click();
    await expect(page.getByText('这里保留中文研究结果。', { exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: question, exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Copy', exact: true })).toBeVisible();
    expect(runs).toHaveLength(1);
    expect(runs[0].question).toBe(question);
    expect(runs[0].lang).toBe('en');
    await page.setViewportSize({ width: 375, height: 812 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  });

  test('English market categories fit at 390px', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openWorkspace(page, '/');
    const categories = page.getByRole('group', { name: 'Market categories', exact: true });
    await expect(categories.getByRole('button')).toHaveText(['Watchlist', 'Positions', 'Indices', 'Futures', 'Sectors']);
    await expectCleanLayout(page, 'english-home-390');
  });

  test('English connection headings and known service names reflect the selected language', async ({ page }) => {
    const requests = [];
    page.on('request', request => { if (request.url().includes('/api/') && request.method() !== 'GET') requests.push(request.url()); });
    await openWorkspace(page, '/connections');
    await expect(page.getByRole('heading', { name: 'Connections', exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Research model', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Refresh status', exact: true })).toHaveCount(0);
    await expect(page.locator('.rw-connection-status')).toHaveText('Configured');
    expect(requests).toEqual([]);
  });

  test('English desk chart controls, status and research log contain no Chinese', async ({ page }) => {
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: Array.from({ length: 40 }, (_, i) => ({ time: new Date(Date.parse('2026-10-12T13:30:00Z') + i * 300000).toISOString(), open: 200 + i, high: 201 + i, low: 199 + i, close: 200.5 + i, volume: 1000 + i })) } }));
    await openWorkspace(page, '/desk');
    await expect(page.locator('.chart-studio')).toBeVisible();
    await expect(page.locator('.studio-price')).not.toContainText('—');
    for (const name of ['5 min', '15 min', '1 hour', 'Daily', 'Candles', 'Line', 'Volume']) await expect(page.getByRole('button', { name, exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: '1 min', exact: true })).toHaveCount(0);
    await expect(page.locator('.studio-dock-toggle')).toContainText('Research log');
    for (const selector of ['.studio-heading', '.studio-toolbar', '.studio-ohlc', '.studio-chart-footer', '.studio-dock-toggle'])
      expect(await page.locator(selector).first().evaluate(element => element.textContent + [...element.querySelectorAll('[aria-label],[title],[placeholder]')].map(item => item.getAttribute('aria-label') + item.getAttribute('title') + item.getAttribute('placeholder')).join(''))).not.toMatch(/\p{Script=Han}/u);
    await page.getByRole('button', { name: 'Choose symbol', exact: true }).click();
    const drawer = page.getByRole('dialog', { name: 'Watchlist', exact: true });
    await expect(drawer.getByRole('textbox', { name: 'Symbol', exact: true })).toBeFocused();
    expect(await drawer.locator('.studio-symbol-form').textContent()).not.toMatch(/\p{Script=Han}/u);
    await expect(drawer.getByRole('textbox', { name: 'Symbol', exact: true })).toHaveAttribute('placeholder', 'Stock or futures symbol');
    await expect(drawer.getByRole('button', { name: 'Load chart', exact: true })).toBeVisible();
  });

  test('changing language in settings updates the workspace without losing the draft or symbol', async ({ page }) => {
    const mutations = [];
    page.on('request', request => { if (request.url().includes('/api/') && request.method() !== 'GET') mutations.push(request.url()); });
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NVDA', 'AAPL'])));
    const englishRequest = page.waitForRequest('**/api/research/capabilities*');
    await openWorkspace(page, '/');
    expect((await englishRequest).headers()['accept-language']).toBe('en');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    expect(await page.evaluate(() => localStorage.getItem('ab-lang'))).toBeNull();
    await page.getByRole('textbox', { name: 'Stock symbol (optional)', exact: true }).fill('AAPL');
    const draft = 'Keep this draft exactly as typed.';
    await page.getByRole('textbox', { name: 'Your research question', exact: true }).fill(draft);
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
    await dialog.getByRole('button', { name: 'Time & language', exact: true }).click();
    await chooseSelect(dialog.getByRole('combobox', { name: 'Display language', exact: true }), 'zh');
    await page.getByRole('button', { name: '关闭设置', exact: true }).click();
    await expect(page.getByRole('heading', { name: '行情', exact: true })).toBeVisible();
    await expect(page.getByRole('textbox', { name: '研究问题', exact: true })).toHaveValue(draft);
    await expect(page.getByRole('textbox', { name: '股票代码（可选）', exact: true })).toHaveValue('AAPL');
    await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
    expect(await page.evaluate(() => localStorage.getItem('ab-lang'))).toBe('zh');
    const chineseRequest = page.waitForRequest('**/api/research/capabilities*');
    await page.reload();
    await expect(page.getByRole('heading', { name: '行情', exact: true })).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
    expect((await chineseRequest).headers()['accept-language']).toBe('zh-CN');
    expect(mutations).toEqual([]);
  });
});
