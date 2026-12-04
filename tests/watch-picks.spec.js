const { test, expect } = require('@playwright/test');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

const quotes = {
  NVDA: { exchange: 'NASDAQ', price: 123.45, prevClose: 121.93, changePct: 1.25 },
  AAPL: { exchange: 'NASDAQ', price: 210.5, prevClose: 215, changePct: -2.09 },
  SPY: { exchange: 'AMEX', price: 600, prevClose: 594, changePct: 1.01 },
  // Answered, but without a last price.
  ZZZ: { exchange: null, price: null, prevClose: null, changePct: null },
};
const PICKS = [
  { symbol: 'NVDA', date: '2026-11-24', close: 100 },
  { symbol: 'AAPL', date: '2026-11-24', close: 200 },
  { symbol: 'ZZZ', date: '2026-11-20', close: 10 },
];

// A signed-out visitor: no Supabase session, every other API answers 503.
async function mockApi(page, { picks = PICKS, status = 200, lang = 'zh' } = {}) {
  const calls = { picks: 0, auth: [] };
  await page.addInitScript(lang => {
    localStorage.setItem('ab-lang', lang);
    localStorage.setItem('ab-theme', 'light');
  }, lang);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Watch picks fixture' } }));
  await page.route('**/api/watch-picks', route => {
    calls.picks++;
    calls.auth.push(route.request().headers().authorization || null);
    return status === 200 ? route.fulfill({ json: { picks } }) : route.fulfill({ status, json: { code: 'WATCH_PICKS_UNAVAILABLE' } });
  });
  await page.route('**/api/quotes?*', route => {
    const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
    return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter(symbol => quotes[symbol]).map(symbol => [symbol, quotes[symbol]])) } });
  });
  await page.route('**/api/spark?*', route => route.fulfill({ json: { NVDA: { timestamp: [1, 2, 3], close: [120, 122, 123.45], previousClose: 121.93 } } }));
  return calls;
}

async function open(page, path = '/?market=positions') {
  await page.goto(`${BASE}${path}`);
  await expect(page.locator('.market-home')).toBeVisible();
}
const tab = (page, name) => page.getByRole('group', { name: '行情分类', exact: true }).getByRole('button', { name, exact: true });
const row = (page, symbol) => page.locator('.rw-market-table tbody tr').filter({ has: page.locator('strong', { hasText: new RegExp(`^${symbol}$`) }) });
const layout = page => page.evaluate(() => ({
  overflow: [document.documentElement, document.querySelector('.rw-market-head .ui-segmented'), document.querySelector('.rw-table-scroll')]
    .map(element => element.scrollWidth - element.clientWidth),
  wrapped: [...document.querySelectorAll('.rw-market-head .ui-segmented button')].filter(button => {
    const range = document.createRange();
    range.selectNodeContents(button);
    return new Set([...range.getClientRects()].map(rect => Math.round(rect.top))).size > 1;
  }).map(button => button.textContent),
}));

test('未登录访客的观察仓显示每日入选行、入选日和入选以来涨跌幅，没有添加按钮', async ({ page }) => {
  const calls = await mockApi(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  await expect(tab(page, '观察仓')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.rw-market-table thead th')).toHaveText(['代码 / 名称', '走势', '最新', '涨跌', '涨跌幅', '入选日', '入选以来']);
  await expect(page.locator('.rw-market-table tbody tr strong')).toHaveText(['NVDA', 'AAPL', 'ZZZ']);
  const nvda = row(page, 'NVDA');
  await expect(nvda.locator('td').nth(2)).toHaveText('123.45');
  await expect(nvda.locator('td').nth(5)).toHaveText('2026-11-24');
  await expect(nvda.locator('td').nth(6)).toHaveText('+23.45%');
  await expect(nvda.locator('td').nth(6)).toHaveClass(/is-up/);
  await expect(row(page, 'AAPL').locator('td').nth(6)).toHaveText('+5.25%');
  // No last price: the since-pick cell stays empty instead of showing a computed number.
  const zzz = row(page, 'ZZZ');
  await expect(zzz.locator('td').nth(2)).toHaveText('—');
  await expect(zzz.locator('td').nth(5)).toHaveText('2026-11-20');
  await expect(zzz.locator('td').nth(6)).toHaveText('—');
  await expect(zzz.locator('td').nth(6)).toHaveClass(/is-missing/);
  await expect(page.locator('.mh-markets').getByRole('button', { name: /添加|Add/ })).toHaveCount(0);
  await expect(page.locator('.mh-markets form')).toHaveCount(0);
  // Dev StrictMode mounts the effect twice; every read goes out without credentials.
  expect(calls.picks).toBeGreaterThan(0);
  expect(calls.auth.every(header => header === null)).toBe(true);
  await expect(page.locator('body')).not.toContainText(/推荐|建议|值得|买入|卖出/);
});

test('没有入选时显示暂无观察仓', async ({ page }) => {
  await mockApi(page, { picks: [] });
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  await expect(page.locator('.rw-market-table').getByRole('status').filter({ hasText: '暂无观察仓' })).toBeVisible();
  await expect(page.locator('.rw-market-table tbody tr')).toHaveCount(0);
});

test('读取失败时显示错误状态，重试后显示入选行，其他分类不受影响', async ({ page }) => {
  await mockApi(page, { status: 503 });
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  const error = page.locator('.rw-market-table').getByRole('alert');
  await expect(error).toContainText('观察仓暂不可用');
  await page.unroute('**/api/watch-picks');
  await page.route('**/api/watch-picks', route => route.fulfill({ json: { picks: PICKS } }));
  await error.getByRole('button', { name: '重试', exact: true }).click();
  await expect(row(page, 'NVDA').locator('td').nth(6)).toHaveText('+23.45%');
  await tab(page, '指数').click();
  await expect(row(page, 'SPY').locator('td').nth(2)).toHaveText('600.00');
});

test('其他分类不读取观察仓', async ({ page }) => {
  const calls = await mockApi(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, '/?market=indices');
  await expect(row(page, 'SPY').locator('td').nth(2)).toHaveText('600.00');
  expect(calls.picks).toBe(0);
  await tab(page, '观察仓').click();
  await expect(row(page, 'NVDA')).toHaveCount(1);
  expect(calls.picks).toBe(1);
});

test('390px 观察仓没有横向滚动，手机上保留走势、涨跌幅、入选日和入选以来', async ({ page }) => {
  await mockApi(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  const cells = row(page, 'NVDA').locator('td');
  await expect(cells.nth(6)).toHaveText('+23.45%');
  // Same columns as the other tabs on a phone: only the change column (4th) is hidden.
  await expect(cells.nth(1).locator('svg')).toBeVisible();
  for (const index of [0, 1, 2, 4, 5, 6]) await expect(cells.nth(index)).toBeVisible();
  await expect(cells.nth(3)).toBeHidden();
  await expect(cells.nth(5)).toHaveText('2026-11-24');
  expect(await cells.nth(5).innerText()).toBe('11-24');
  expect(await layout(page)).toEqual({ overflow: [0, 0, 0], wrapped: [] });
});

test('English at 390px: the picks tab fits without horizontal scroll', async ({ page }) => {
  await mockApi(page, { lang: 'en' });
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  const categories = page.getByRole('group', { name: 'Market categories', exact: true });
  await expect(categories.getByRole('button', { name: 'Positions', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.rw-market-table thead th').nth(5)).toHaveText('Picked');
  await expect(page.locator('.rw-market-table thead th').nth(6)).toHaveText('Since pick');
  expect(await layout(page)).toEqual({ overflow: [0, 0, 0], wrapped: [] });
});
