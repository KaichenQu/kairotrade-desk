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
    await expect(categories.getByRole('button')).toHaveText(['Saved', 'Picks', 'Indices', 'Futures', 'Sectors']);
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

test.describe('i18n review regressions', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: {} }));
  });

  async function switchToChinese(page) {
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    const settings = page.getByRole('dialog', { name: 'Settings', exact: true });
    await settings.getByRole('button', { name: 'Time & language', exact: true }).click();
    await chooseSelect(settings.getByRole('combobox', { name: 'Display language', exact: true }), 'zh');
    await page.getByRole('button', { name: '关闭设置', exact: true }).click();
  }

  test('review: English news shows localized stories and readable originals', async ({ page }) => {
    await page.route('**/api/news', route => route.fulfill({ json: { translationStatus: 'unavailable', articles: [
      { title: 'Reuters: Stocks rise', description: 'CNBC: Shares gained at the open.', url: 'https://example.com/stocks', translation_status: 'translated' },
      { title: 'Preparing English news', original_title: 'Gold holds', original_description: 'Gold held recent gains.', url: 'https://example.com/gold', translation_status: 'pending' },
      { title: 'Preparing English news', original_title: '黄金价格持稳', url: 'https://example.com/pending', translation_status: 'pending' },
      { title: 'English news unavailable', url: 'https://example.com/unavailable', translation_status: 'unavailable' },
    ] } }));
    await openWorkspace(page, '/');
    const news = page.getByRole('region', { name: 'News flash', exact: true });
    await expect(news.getByRole('heading', { name: 'Stocks rise', exact: true })).toBeVisible();
    await news.getByRole('heading', { name: 'Stocks rise', exact: true }).click();
    await expect(news.getByText('Shares gained at the open.')).toBeVisible();
    await expect(news.getByRole('heading', { name: 'Gold holds', exact: true })).toBeVisible();
    await expect(news.locator('.news-item')).toHaveCount(2);
    await expect(news.getByText(/Preparing English news|English news unavailable/)).toHaveCount(0);
    await expect(news.getByText(/Reuters|CNBC/)).toHaveCount(0);
    await expect(news.locator('a[href^="http"]')).toHaveCount(0);
  });

  test('review: sector names follow a language switch', async ({ page }) => {
    const reads = [];
    await page.route('**/api/market-heatmap*', route => {
      const zh = route.request().headers()['accept-language'] === 'zh-CN';
      reads.push(zh);
      return route.fulfill({ json: { market: 'us', status: 'ready', sectors: [{ id: 'technology', ticker: 'XLK', label: zh ? '科技' : 'Technology', leaders: [], price: 230, previousClose: 228, changePct: 0.88, status: 'ready' }] } });
    });
    await openWorkspace(page, '/?market=sectors');
    await expect(page.getByText('Technology', { exact: true })).toBeVisible();
    await switchToChinese(page);
    await expect(page.getByText('科技', { exact: true })).toBeVisible();
    await expect(page.getByText('Technology', { exact: true })).toHaveCount(0);
    expect(reads).toContain(true);
  });

  test('review: the next-event chip follows a language switch', async ({ page }) => {
    const reads = [];
    await page.route(/\/api\/calendar(?:\?|$)/, route => {
      const zh = route.request().headers()['accept-language'] === 'zh-CN';
      reads.push(zh);
      return route.fulfill({ json: { status: 'ready', stale: false, updatedAt: new Date().toISOString(), events: [{ id: 'cpi', name: zh ? '消费者物价指数' : 'CPI', impact: 'high', unofficial: false, time: new Date(Date.now() + 5 * 3600_000).toISOString() }] } });
    });
    await openWorkspace(page, '/desk');
    const chip = page.locator('.desk-event-chip');
    await expect(chip).toContainText('CPI');
    await switchToChinese(page);
    await expect(chip).toContainText('消费者物价指数');
    expect(reads).toContain(true);
  });

  test('review: English news with no English title shows no untranslated list', async ({ page }) => {
    await page.route('**/api/news', route => route.fulfill({ json: { translationStatus: 'unavailable', articles: [
      { title: 'English news unavailable', original_title: '黄金价格持稳', url: 'https://example.com/a', translation_status: 'unavailable', published_at: '2026-10-24T01:00:00Z' },
    ] } }));
    await openWorkspace(page, '/');
    const news = page.getByRole('region', { name: 'News flash', exact: true });
    await expect(news).toBeVisible();
    await expect(news.locator('.news-untranslated')).toHaveCount(0);
  });

  test('review: English payrolls renders a signed figure with the localized API unit', async ({ page }) => {
    await page.route('**/api/macro', route => route.fulfill({ json: { status: 'ready', items: [
      { id: 'payrolls', label: 'Nonfarm payrolls', value: 12.4, unit: '10,000 jobs', status: 'ready' },
    ] } }));
    await openWorkspace(page, '/');
    await expect(page.getByRole('article', { name: 'Payrolls', exact: true }).locator('.om-value')).toHaveText('+124K');
  });

  test('review: news streams override the browser language and reconnect in Chinese', async ({ page }) => {
    const streams = [];
    const reads = [];
    await page.route(/\/api\/news\/stream(?:\?|$)/, route => {
      streams.push(new URL(route.request().url()).searchParams.get('lang'));
      return route.fulfill({ status: 204 });
    });
    await page.route('**/api/news', route => {
      reads.push(route.request().headers()['accept-language']);
      return route.fulfill({ json: { articles: [] } });
    });
    await openWorkspace(page, '/');
    await expect.poll(() => streams).toContain('en');
    await switchToChinese(page);
    await expect.poll(() => streams).toContain('zh');
    await expect.poll(() => reads).toContain('zh-CN');
  });

  test('review: live chart streams carry the language and reconnect on switch', async ({ page }) => {
    const streams = [];
    await page.route(/\/api\/live\?/, route => {
      const query = new URL(route.request().url()).searchParams;
      if (query.get('symbol') === 'SPY') streams.push(query.get('lang'));
      return route.fulfill({ contentType: 'text/event-stream', body: `event: bar\ndata: ${JSON.stringify({ time: '2026-10-12T13:35:00Z', open: 100, high: 103, low: 99, close: 102, volume: 22 })}\n\n` });
    });
    await page.route('**/api/bars?*', route => route.fulfill({ json: { bars: [{ time: '2026-10-12T13:30:00Z', open: 100, high: 102, low: 99, close: 101, volume: 20 }] } }));
    await openWorkspace(page, '/desk');
    await page.getByRole('button', { name: 'Live updates', exact: true }).click();
    await expect.poll(() => streams).toContain('en');
    await switchToChinese(page);
    await expect.poll(() => streams).toContain('zh');
  });

  test('review: sentiment shows the original in English and reloads on a language switch', async ({ page }) => {
    await page.route('**/api/sentiment*', route => {
      const zh = route.request().headers()['accept-language'] === 'zh-CN';
      return route.fulfill({ json: { items: [{
        symbol: 'SPY', bias: 'neutral', themes: [], points: [{ tone: 'neutral', text: zh ? '交易量平稳' : 'Volume is steady' }],
        posts: [{ url: 'https://example.com/story', author: 'Market desk', text: 'Volume held steady today.', zh: '成交量保持平稳。', gist: zh ? '成交量平稳' : 'Steady trading' }],
      }] } });
    });
    await openWorkspace(page, '/desk?symbol=SPY');
    await expect(page.getByText('Volume is steady', { exact: true })).toBeVisible();
    await expect(page.getByText('Steady trading', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'More', exact: true }).click();
    await expect(page.getByText('Volume held steady today.', { exact: true })).toBeVisible();
    await switchToChinese(page);
    await expect(page.getByText('交易量平稳', { exact: true })).toBeVisible();
    await expect(page.getByText('Volume is steady', { exact: true })).toHaveCount(0);
  });

  for (const route of ['/login', '/', '/?market=positions']) test(`review: 320px English layout fits on ${route}`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.route('**/api/watch-picks', route => route.fulfill({ json: { picks: [{ symbol: 'NVDA', date: '2026-10-10', close: 120 }] } }));
    await page.route('**/api/quotes?*', route => route.fulfill({ json: { quotes: { NVDA: { price: 123.11, prevClose: 120, changePct: 2.59 } } } }));
    await page.route('**/api/spark?*', route => route.fulfill({ json: {} }));
    if (route === '/login') {
      await page.goto(`${BASE}/login`);
      await expect(page.locator('.auth-lang')).toBeVisible();
    } else {
      await openWorkspace(page, route);
      if (route.includes('positions')) await expect(page.locator('.rw-market-table tbody tr').first()).toContainText('+2.59%');
      const tabs = page.locator('.workspace-tabbar .workspace-tab span');
      expect(await tabs.evaluateAll(labels => labels.every(label => label.scrollWidth <= label.clientWidth + 1))).toBe(true);
    }
    await expectCleanLayout(page, `review-320-${route}`);
  });
});
