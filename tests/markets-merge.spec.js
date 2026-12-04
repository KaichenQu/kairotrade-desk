// 市场 (`/`) merges the old market home and the /research home (#174): one page, each block once, research starts here and continues on /research.
const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const capabilities = { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], connections: [], checkedAt: '2026-10-29T12:00:00.000Z' };
const sse = events => events.map(event => `data: ${JSON.stringify(event)}\r\n\r\n`).join('') + 'data: [DONE]\r\n\r\n';

test.beforeEach(async ({ page }) => {
  await mockPreviewAccount(page);
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
});

async function open(page, path = '/') {
  await page.goto(`${BASE}${path}`);
  const bypass = page.locator('button.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.workspace-shell')).toBeVisible();
}

test('1440px 市场页只有一张行情表、一个研究输入和一列快讯', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  await expect(page.locator('.market-home')).toBeVisible();
  await expect(page.locator('.rw-market-table')).toHaveCount(1);
  await expect(page.locator('.news-flash')).toHaveCount(1);
  await expect(page.locator('textarea')).toHaveCount(1);
  const rail = page.locator('.mh-rail');
  await expect(rail.locator('.mh-ask').getByRole('textbox', { name: '研究问题', exact: true })).toBeVisible();
  await expect(page.locator('.mh-main').getByRole('heading', { level: 2 })).toHaveText(['行情', '宏观']);
  expect((await rail.boundingBox()).width).toBeCloseTo(400, 1);
});

test('在市场页输入问题，发送后进入 /research 显示这次研究', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.route('**/api/research/run', route => route.fulfill({ contentType: 'text/event-stream; charset=utf-8', body: sse([{ phase: 'analysis', message: '正在分析' }, { text: '市场页发起的研究结果。' }]) }));
  const request = page.waitForRequest('**/api/research/run');
  await open(page);
  await expect(page).toHaveURL(`${BASE}/`);
  const question = page.getByRole('textbox', { name: '研究问题', exact: true });
  await expect(question).toHaveValue('');
  await question.fill('SPY 今天的关键价位');
  await question.press('Enter');
  expect((await request).postDataJSON()).toMatchObject({ question: 'SPY 今天的关键价位' });
  await expect(page).toHaveURL(/\/research(\?r=.+)?$/);
  await expect(page.locator('.rw-answer-text')).toContainText('市场页发起的研究结果。');
  // Client-side navigation back to 市场 (the nav labels belong to the shell rework): the run stays in memory.
  await page.evaluate(() => { history.pushState(null, '', '/'); dispatchEvent(new PopStateEvent('popstate')); });
  await expect(page.locator('.market-home')).toBeVisible();
  await page.getByRole('link', { name: '当前研究' }).click();
  await expect(page.locator('.rw-answer-text')).toContainText('市场页发起的研究结果。');
});

test('旧研究链接 /?question= 仍跳到 /research 并保留草稿', async ({ page }) => {
  await open(page, '/?question=MES%20%E5%85%B3%E9%94%AE%E4%BB%B7%E4%BD%8D&agent=technical');
  await expect(page).toHaveURL(/\/research\?question=/);
  await expect(page.getByRole('textbox', { name: '研究问题', exact: true })).toHaveValue('MES 关键价位');
  // /research without a conversation is the composer alone: the market and starter blocks live on /.
  await expect(page.locator('.rw-home-solo')).toBeVisible();
  await expect(page.locator('.rw-market-table')).toHaveCount(0);
});

test('390px 市场页按行情、快讯、宏观排列，研究输入在底部抽屉', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  await expect(page.locator('.mh-ask').getByRole('button', { name: '研究', exact: true })).toBeVisible();
  const order = await page.locator('.rw-home > .mh-section').evaluateAll(nodes => nodes.filter(node => node.getClientRects().length).map(node => node.className.match(/mh-(markets|news|macro)|rw-discover/)?.[0]));
  expect(order).toEqual(['mh-markets', 'mh-news', 'mh-macro']);
  await expect(page.locator('.rw-market-table')).toHaveCount(1);
  await page.getByRole('button', { name: '研究', exact: true }).click();
  await expect(page.getByRole('dialog', { name: '研究', exact: true }).getByRole('textbox', { name: '研究问题', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});


test('旧角色页跳回首页并保留其余查询与锚点，单独的旧角色参数不报错', async ({ page }) => {
  await open(page, '/agents?keep=1&agent=retired#sample');
  await expect(page).toHaveURL(`${BASE}/?keep=1&agent=retired#sample`);
  await expect(page.locator('.market-home')).toBeVisible();
  await expect(page.locator('.workspace-nav a')).toHaveText(['市场', '交易台', '研究观察', '策略', '研究', '交易计划', '交易复盘']);
});
