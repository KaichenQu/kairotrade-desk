const { test, expect } = require('@playwright/test');
const { expectDialogContract } = require('./helpers/layout-guard');

async function openCompare(page, empty = false) {
  let reads = 0;
  await page.addInitScript(() => localStorage.setItem('ab-lang', 'zh'));
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Mock-only test' } }));
  await page.route('**/api/bars?**', route => {
    reads++;
    const symbol = new URL(route.request().url()).searchParams.get('symbol');
    const slope = symbol === 'SPY' ? 0.5 : 1;
    return route.fulfill({ json: { source: 'Test daily data', delayed: true, bars: empty ? [] : Array.from({ length: 90 }, (_, i) => ({ time: new Date(Date.UTC(2026, 6, 1 + i)).toISOString(), open: 100 + i * slope, high: 102 + i * slope, low: 99 + i * slope, close: 101 + i * slope, volume: 100 })) } });
  });
  await page.goto('/');
  const bypass = page.locator('.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  const trigger = page.getByRole('button', { name: '标的对比', exact: true });
  await trigger.click();
  const dialog = page.getByRole('dialog', { name: '标的对比', exact: true });
  // Opening compares the prefilled pair once; wait for that run to settle before a test changes the routes.
  await expect(dialog.locator('.market-compare-result, .market-compare-error')).toBeVisible();
  return { dialog, reads: () => reads, trigger };
}

test('打开对比弹窗时默认标的自动对比一次，切换区间使用已加载数据', async ({ page }) => {
  const mock = await openCompare(page);
  await expect(mock.dialog.getByRole('img', { name: '区间涨跌幅对比图' })).toBeVisible();
  await expect(mock.dialog.locator('.market-compare-empty')).toHaveCount(0);
  const rows = mock.dialog.locator('tbody tr');
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(0)).toContainText('NVDA');
  await expect(rows.nth(1)).toContainText('SPY');
  expect(await rows.nth(0).locator('td').first().innerText()).not.toBe(await rows.nth(1).locator('td').first().innerText());
  expect(mock.reads()).toBe(2);
  await expect(mock.dialog.locator('footer')).not.toContainText('仅美股');
  await mock.dialog.getByRole('button', { name: '1月', exact: true }).click();
  await expect(mock.dialog.getByRole('button', { name: '1月', exact: true })).toHaveAttribute('aria-pressed', 'true');
  expect(mock.reads()).toBe(2);
  await expect(mock.dialog).toContainText('延迟行情');
  await page.screenshot({ path: '/tmp/kairo-compare-desktop.png', animations: 'disabled' });
  await page.keyboard.press('Escape');
  await expect(mock.dialog).toBeHidden();
  await expect(mock.trigger).toBeFocused();
});

test('缺失共同数据时不画对比，320px 弹窗保持可操作', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 740 });
  const mock = await openCompare(page, true);
  expect(mock.reads()).toBe(2); // the automatic run on open
  await mock.dialog.getByRole('textbox', { name: '对比标的 2' }).fill('NVDA');
  await mock.dialog.getByRole('button', { name: '对比', exact: true }).click();
  await expect(mock.dialog.getByRole('alert')).toHaveText('输入不同的股票代码');
  expect(mock.reads()).toBe(2);
  await mock.dialog.getByRole('textbox', { name: '对比标的 2' }).fill('SPY');
  await mock.dialog.getByRole('button', { name: '对比', exact: true }).click();
  await expect(mock.dialog.getByRole('alert')).toHaveText('共同交易日不足');
  await expect(mock.dialog.locator('svg[role=img]')).toHaveCount(0);
  expect(await mock.dialog.evaluate(element => element.scrollWidth <= element.clientWidth + 1)).toBe(true);
  const bounds = await mock.dialog.boundingBox();
  expect(bounds.x).toBeGreaterThanOrEqual(0);
  expect(bounds.x + bounds.width).toBeLessThanOrEqual(320);
});

test('再次对比失败时清掉旧图表，只剩错误提示', async ({ page }) => {
  const mock = await openCompare(page);
  await expect(mock.dialog.getByRole('img', { name: '区间涨跌幅对比图' })).toBeVisible();
  await page.route('**/api/bars?**', route => route.fulfill({ status: 503, json: { error: '测试行情故障' } }));
  await mock.dialog.getByRole('button', { name: '对比', exact: true }).click();
  await expect(mock.dialog.getByRole('alert')).toHaveText('测试行情故障');
  await expect(mock.dialog.locator('svg[role=img]')).toHaveCount(0);
  await expect(mock.dialog.locator('tbody tr')).toHaveCount(0);
});

test('行情服务返回 HTML 502 时对比弹窗显示服务无法连接，不暴露 JSON 解析错误', async ({ page }) => {
  const mock = await openCompare(page);
  await page.route('**/api/bars?**', route => route.fulfill({ status: 502, contentType: 'text/html', body: '<html>Bad Gateway</html>' }));
  await mock.dialog.getByRole('button', { name: '对比', exact: true }).click();
  await expect(mock.dialog.getByRole('alert')).toHaveText('服务暂时无法连接');
  await expect(mock.dialog).not.toContainText('Unexpected token');
});

test('行情请求挂起 20 秒后显示服务无法连接而不是一直加载', async ({ page }) => {
  await page.clock.install();
  const mock = await openCompare(page);
  let hung = 0;
  await page.route('**/api/bars?**', () => { hung++; });
  await mock.dialog.getByRole('button', { name: '对比', exact: true }).click();
  await expect.poll(() => hung).toBe(2);
  await page.clock.fastForward(20500);
  await expect(mock.dialog.getByRole('alert')).toHaveText('服务暂时无法连接');
});

test('对比弹窗遵守弹层约定：焦点留在弹窗内、Esc 与点击遮罩关闭、背景不滚动', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ab-lang', 'zh'));
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Mock-only test' } }));
  await page.route('**/api/bars?**', route => route.fulfill({ json: { source: 'Test daily data', bars: Array.from({ length: 90 }, (_, i) => ({ time: new Date(Date.UTC(2026, 6, 1 + i)).toISOString(), open: 100 + i, high: 102 + i, low: 99 + i, close: 101 + i, volume: 100 })) } }));
  await page.goto('/');
  if (await page.locator('.login-bypass').isVisible()) await page.locator('.login-bypass').click();
  await expectDialogContract(page, { trigger: page.getByRole('button', { name: '标的对比', exact: true }), dialog: page.getByRole('dialog', { name: '标的对比', exact: true }), firstFocus: page.getByRole('textbox', { name: '对比标的 1' }) });
});

test('改过标的但未对比时，Esc、点击遮罩和关闭按钮都不会丢掉输入', async ({ page }) => {
  const mock = await openCompare(page);
  await mock.dialog.getByRole('textbox', { name: '对比标的 2' }).fill('QQQ');
  await page.keyboard.press('Escape');
  await expect(mock.dialog).toBeVisible();
  await page.mouse.click(8, 8);
  await expect(mock.dialog).toBeVisible();
  await expect(mock.dialog.getByRole('button', { name: '关闭', exact: true })).toBeDisabled();
  await mock.dialog.getByRole('button', { name: '对比', exact: true }).click();
  await expect(mock.dialog.locator('tbody tr').nth(1)).toContainText('QQQ');
  await page.keyboard.press('Escape');
  await expect(mock.dialog).toBeHidden();
});
