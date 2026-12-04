const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { mockCompanyLogos } = require('./helpers/company-logo');
const { expectCleanLayout } = require('./helpers/layout-guard');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

const news = { translationStatus: 'translated', articles: Array.from({ length: 12 }, (_, index) => ({ id: String(index), title: `市场快讯 ${index + 1}`, url: `https://example.com/${index}`, sources: ['Reuters'], translation_status: 'translated', tickers: [['NVDA', 'AAPL'], ['SPY'], ['BRK-B', 'MSFT', 'TSLA', 'QQQ']][index] || [], published_at: new Date(Date.now() - (index + 1) * 3600_000).toISOString() })) };

test.beforeEach(async ({ page }) => {
  await mockPreviewAccount(page);
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.route('**/api/news*', route => route.fulfill({ json: news }));
});

async function open(page) {
  await page.goto(`${BASE}/`);
  const bypass = page.locator('button.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.market-home')).toBeVisible();
}

test('1440px 概览：左栏行情、宏观，右栏研究输入和快讯', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  const main = page.locator('.mh-main'), rail = page.locator('.mh-rail');
  await expect(main.getByRole('heading', { level: 2 })).toHaveText(['行情', '宏观']);
  const question = rail.locator('.mh-ask').getByRole('textbox', { name: '研究问题', exact: true });
  await expect(question).toBeVisible();
  // The placeholder stays on one line in the 400px column (a wrapped one grew the field to two lines).
  expect(await question.evaluate(field => field.getBoundingClientRect().height < 2 * parseFloat(getComputedStyle(field).lineHeight))).toBe(true);
  await expect(rail.getByRole('region', { name: '新闻速递' })).toBeVisible();
  const railBox = await rail.boundingBox();
  expect(railBox.width).toBeCloseTo(400, 1);
  expect(Math.abs(railBox.y - (await main.boundingBox()).y)).toBeLessThan(1);
  await expect(page.locator('.news-item:visible')).toHaveCount(12);
  await expect(page.getByRole('button', { name: '更多', exact: true })).toHaveCount(0);
  await expectCleanLayout(page, 'market-home-1440');
});

test('681px 行情领头，研究输入是行情之后不高于 56px 的一行，没有按键提示', async ({ page }) => {
  await page.setViewportSize({ width: 681, height: 900 });
  await open(page);
  const question = page.locator('.mh-ask').getByRole('textbox', { name: '研究问题', exact: true });
  await expect(question).toBeVisible();
  // The tape already lists the index symbols, so no tile row repeats them: the quotes are the first block.
  expect(await page.locator('.rw-home').evaluate(home => [...home.querySelectorAll('.mh-section')].filter(node => node.getClientRects().length)[0].classList.contains('mh-markets'))).toBe(true);
  const [table, ask, form] = await Promise.all(['.mh-markets', '.mh-ask', '.mh-ask .rw-composer'].map(target => page.locator(target).boundingBox()));
  expect(table.y + table.height).toBeLessThanOrEqual(ask.y);
  expect(table.y).toBeLessThan(900);
  expect(form.height).toBeLessThanOrEqual(56);
  // Question, pickers and send share one line.
  const field = await question.boundingBox(), send = await page.locator('.mh-ask .rw-send').boundingBox(), tools = await page.locator('.mh-ask .rw-composer-tools').boundingBox();
  for (const box of [send, tools]) expect(Math.abs((box.y + box.height / 2) - (field.y + field.height / 2))).toBeLessThan(4);
  await expect(page.locator('.mh-ask .rw-key-hint')).toHaveText('');
  await expect(page.locator('.mh-ask .rw-config-state')).toHaveCount(0);
});

test('最近研究放在研究卡片里：桌面在输入框下方，手机排在宏观之后', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('kairo-research-history-v1:preview', JSON.stringify([{ id: 'saved', question: '研究已有市场证据', answer: '测试结论', sources: [], createdAt: '2026-10-17T12:00:00.000Z' }])));
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  const card = page.locator('.rw-home');
  const recent = page.locator('.mh-research').getByRole('region', { name: '最近研究' });
  await expect(recent.locator('.rw-history-row')).toHaveCount(1);
  expect((await recent.boundingBox()).y).toBeGreaterThan((await card.locator('.rw-composer').boundingBox()).y);
  expect(await page.locator('.mh-rail > .mh-section').evaluateAll(nodes => nodes.map(node => node.className.match(/mh-(ask|research|news)/)?.[1]))).toEqual(['ask', 'research', 'news']);
  await page.setViewportSize({ width: 390, height: 844 });
  // The phone layout re-renders after the resize; read the order once it is in place.
  await expect(page.locator('.mh-ask').getByRole('button', { name: '研究', exact: true })).toBeVisible();
  const order = await page.locator('.rw-home > .mh-section').evaluateAll(nodes => nodes.filter(node => node.getClientRects().length).map(node => node.className.match(/mh-(markets|news|macro|research)/)?.[1]));
  expect(order).toEqual(['markets', 'news', 'macro', 'research']);
  await expect(page.locator('.rw-home > .mh-research').getByRole('region', { name: '最近研究' }).locator('.rw-history-row')).toHaveCount(1);
});

test('390px 按行情、快讯、宏观排列，快讯先显示 6 条', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  await expect(page.locator('.mh-ask').getByRole('button', { name: '研究', exact: true })).toBeVisible();
  const order = await page.locator('.rw-home > .mh-section').evaluateAll(nodes => nodes.filter(node => node.getClientRects().length).map(node => node.className.match(/mh-(markets|news|macro)|rw-(discover)/)?.slice(1).find(Boolean)));
  expect(order).toEqual(['markets', 'news', 'macro']);
  // Rows keep symbol, trend, price and change %; names, logos and the absolute change drop out.
  const row = page.locator('.rw-market-table tbody tr').first();
  await expect(row.locator('small')).toBeHidden();
  await expect(row.locator('.rw-desktop-cell')).toBeHidden();
  await expect(page.locator('.news-item:visible')).toHaveCount(6);
  await page.locator('.mh-news').getByRole('button', { name: '更多', exact: true }).click();
  await expect(page.locator('.news-item:visible')).toHaveCount(12);
  // The ticker tape is sticky, so a scrolled page would lay it over the rows below it.
  await page.evaluate(() => document.querySelectorAll('*').forEach(node => { if (node.scrollTop) node.scrollTop = 0; }));
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await expectCleanLayout(page, 'market-home-390');
});

// Use synthetic artwork to exercise the optional image plate on a public checkout.
for (const theme of ['dark', 'light']) test(`${theme === 'dark' ? '深色' : '浅色'}主题下行情表标志${theme === 'dark' ? '放在浅色底板上' : '保持透明底'}`, async ({ page }) => {
  await mockCompanyLogos(page, ['AAPL']);
  await page.addInitScript(theme => {
    localStorage.setItem('ab-theme-v2', theme);
    localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:AAPL']));
  }, theme);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/?market=favorites`);
  const bypass = page.locator('button.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
  const logo = page.locator('.rw-market-table tbody tr').filter({ hasText: 'AAPL' }).locator('.wl-company-logo');
  await expect(logo.locator('img')).toBeVisible();
  const style = await logo.evaluate(el => { const s = getComputedStyle(el); return { background: s.backgroundColor, radius: s.borderTopLeftRadius, width: el.offsetWidth }; });
  expect(style.width).toBe(32);
  if (theme === 'light') return expect(style.background).toBe('rgba(0, 0, 0, 0)');
  const plate = await page.evaluate(() => {
    const probe = document.body.appendChild(document.createElement('div'));
    probe.style.cssText = 'background: var(--logo-plate); border-radius: var(--logo-plate-radius)';
    const s = getComputedStyle(probe);
    const resolved = { background: s.backgroundColor, radius: s.borderTopLeftRadius };
    probe.remove();
    return resolved;
  });
  expect(plate.background).not.toBe('rgba(0, 0, 0, 0)');
  expect(style).toEqual({ ...plate, width: 32 });
});
