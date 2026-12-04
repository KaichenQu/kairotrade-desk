const { test, expect } = require('@playwright/test');

// Two blocks of pasted trade plan text.
const FIRST = `TXN 买入 277.06 / 止损 258.17 / 止盈 334.03，R 3.02
ADI 买入 390.39 / 止损 371.37 / 止盈 445.91，R 2.92
MSFT 买入 503.49 / 止损 471.64 / 止盈 551.15，R 1.50
PLTR 买入 187.79 / 止损 182.86 / 止盈 212.94，R 5.10
AMZN 买入 241.60 / 止损 229.68 / 止盈 287.20，R 3.83
AAPL 买入 326.66 / 止损 309.60 / 止盈 351.73，R 1.47
DDOG 买入 252.85 / 止损 222.14 / 止盈 300.68，R 1.56
CME 买入 287.90 / 止损 276.83 / 止盈 309.40，R 1.94
V 买入 386.11 / 止损 377.37 / 止盈 414.60，R 3.26
MA 买入 593.46 / 止损 578.97 / 止盈 633.29，R 2.75
GME 买入 23.05 / 止损 21.70 / 止盈 28.30，R 3.89
REGN 买入 796.13 / 止损 781.14 / 止盈 859.34，R 4.22
LLY 买入 1210.12 / 止损 1188.90 / 止盈 1321.21，R 5.23
TMO 买入 641.95 / 止损 599.44 / 止盈 705.79，R 1.50
UNH 买入 383.06 / 止损 357.00 / 止盈 461.62，R 3.01
EMR 买入 156.03 / 止损 148.90 / 止盈 166.35，R 1.45
TT 买入 442.38 / 止损 423.00 / 止盈 505.87，R 3.28
RVTY 买入 146.18 / 止损 141.76 / 止盈 166.25，R 4.54
FDS 买入 303.29 / 止损 286.83 / 止盈 339.83，R 2.22
XLE 买入 65.79 / 止损 63.86 / 止盈 69.86，R 2.10
XLP 买入 86.21 / 止损 84.62 / 止盈 89.99，R 2.37
XLV 买入 172.74 / 止损 169.75 / 止盈 182.25，R 3.18`;
const SECOND = `CRM 买入 239.49 / 止损 229.00 / 止盈 268.27，R 2.74
SHOP 买入 160.38 / 止损 152.88 / 止盈 180.88，R 2.73
DRI 买入 208.33 / 止损 202.26 / 止盈 229.76，R 3.53
CTAS 买入 211.21 / 止损 203.21 / 止盈 226.67，R 1.93`;
const SAMPLE = `${FIRST}\n\n${SECOND}`;
const ENTRY = Object.fromEntries(SAMPLE.split('\n').filter(Boolean).map(line => [line.split(' ')[0], Number(line.split(' ')[2])]));

async function openPlan(page, quotes) {
  const requests = [];
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Mock-only test' } }));
  if (quotes) await page.route('**/api/quotes?*', route => {
    const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
    requests.push(symbols);
    return route.fulfill({ json: { quotes: Object.fromEntries(symbols.map(symbol => [symbol, { price: quotes[symbol] ?? ENTRY[symbol], prevClose: ENTRY[symbol], changePct: 0, asOf: '2026-10-27T14:30:00Z' }])) } });
  });
  await page.goto('/plan');
  const bypass = page.locator('.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  const text = page.getByRole('textbox', { name: '计划文本' });
  await expect(text).toBeVisible();
  return { text, requests };
}

const chartRows = page => page.getByRole('group', { name: '交易计划区间图' }).locator('g[data-symbol]');
const tableSymbols = page => page.locator('.tp-table-scroll tbody tr').evaluateAll(rows => rows.map(row => row.dataset.symbol));

test('两次末尾粘贴样例后汇总 26 条，区间图按 R 降序且首行为 LLY', async ({ page }) => {
  const { text } = await openPlan(page);
  await text.fill(FIRST);
  // A synthetic paste at the end of a non-empty line: the page adds the line break itself.
  await text.evaluate((field, pasted) => {
    field.setSelectionRange(field.value.length, field.value.length);
    const data = new DataTransfer();
    data.setData('text/plain', pasted);
    field.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
  }, SECOND);
  await expect(page.getByRole('status').filter({ hasText: /^26 条$/ })).toBeVisible();
  await expect(page.locator('.tp-summary .ui-stat').filter({ has: page.getByText('条数', { exact: true }) }).locator('.ui-stat-value')).toHaveText('26');
  await expect(page.locator('.tp-summary .ui-stat').filter({ has: page.getByText('≥2R 条数', { exact: true }) }).locator('.ui-stat-value')).toHaveText('19');
  await expect(chartRows(page)).toHaveCount(26);
  await expect(chartRows(page).first()).toHaveAttribute('data-symbol', 'LLY');
  await expect(chartRows(page).first().locator('.tp-r')).toHaveText('5.24');
  const shown = (await page.locator('.tp-rows .tp-r').allTextContents()).map(Number);
  expect(shown).toEqual([...shown].sort((a, b) => b - a));
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('点击风险% 表头按风险% 升序重排表格，区间图顺序不变', async ({ page }) => {
  const { text } = await openPlan(page);
  await text.fill(SAMPLE);
  await expect(chartRows(page)).toHaveCount(26);
  const riskPct = Object.fromEntries(SAMPLE.split('\n').filter(Boolean).map(line => {
    const [symbol, , entry, , , stop] = line.split(' ');
    return [symbol, (Number(entry) - Number(stop)) / Number(entry)];
  }));
  const header = page.locator('.tp-table-scroll th').nth(6);
  await page.getByRole('button', { name: '按风险%升序' }).click();
  await expect(header).toHaveAttribute('aria-sort', 'ascending');
  expect(await tableSymbols(page)).toEqual(Object.keys(riskPct).sort((a, b) => riskPct[a] - riskPct[b]));
  await page.getByRole('button', { name: '按风险%降序' }).press('Enter');
  await expect(header).toHaveAttribute('aria-sort', 'descending');
  expect((await tableSymbols(page))[0]).toBe('DDOG');
  await expect(chartRows(page).first()).toHaveAttribute('data-symbol', 'LLY');
  // R is the second column, so a phone sees it without scrolling the table.
  await page.setViewportSize({ width: 430, height: 900 });
  const rHeader = await page.getByRole('button', { name: '按R升序' }).boundingBox();
  expect(rHeader.x + rHeader.width).toBeLessThanOrEqual(430);
});

test('刷新后保留计划文本和每笔风险，风险金额加出股数与名义金额', async ({ page }) => {
  const { text } = await openPlan(page);
  await text.fill(SAMPLE);
  const risk = page.getByRole('textbox', { name: '每笔风险 $' });
  await risk.fill('1000');
  await expect(page.locator('tr[data-symbol="TXN"] td').nth(8)).toHaveText('52');
  await expect(page.locator('.tp-summary')).toContainText('总风险金额');
  // From 1280 the details run full width under the chart, so all 14 columns fit without scrolling the table.
  const region = page.getByRole('region', { name: '交易计划明细' });
  for (const width of [1280, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await expect.poll(() => region.evaluate(node => node.scrollWidth <= node.clientWidth), `${width}px`).toBe(true);
  }
  await page.reload();
  await expect(text).toHaveValue(SAMPLE);
  await expect(risk).toHaveValue('1000');
  await expect(page.getByRole('button', { name: '按股数升序' })).toBeVisible();
  await risk.fill('1.234');
  await expect(risk).toHaveAttribute('aria-invalid', 'true');
  await expect(page.getByRole('button', { name: '按股数升序' })).toHaveCount(0);
});

test('一次批量取价，现价跌破止损的行显示失效，其余已触发', async ({ page }) => {
  const { text, requests } = await openPlan(page, { TXN: 250 });
  await text.fill(SAMPLE);
  const txn = page.locator('tr[data-symbol="TXN"]');
  await expect(txn.locator('td').nth(2)).toHaveText('250.00');
  await expect(txn.locator('td').first().locator('.tp-sub > span')).toHaveText(['做多', '失效']);
  await expect(page.locator('tr[data-symbol="ADI"] td').first()).toContainText('已触发');
  await expect(chartRows(page).locator('.tp-marker')).toHaveCount(26);
  await expect(page.locator('g[data-symbol="TXN"]')).toHaveClass(/is-invalidated/);
  expect(requests).toHaveLength(1);
  expect(requests[0]).toHaveLength(26);
  await page.locator('g[data-symbol="TXN"]').focus();
  await expect(page.getByRole('tooltip').locator('.tp-tooltip-title > span')).toHaveText(['TXN', '做多', '失效']);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('tooltip')).toHaveCount(0);
});

test('风险金额溢出时显示输入错误并隐藏金额派生列', async ({ page }) => {
  const { text } = await openPlan(page);
  await text.fill('AAPL Buy 100 Stop 99.99 Target 115');
  await expect(chartRows(page)).toHaveCount(1);
  const risk = page.getByRole('textbox', { name: '每笔风险 $' });
  for (const amount of ['9'.repeat(309), `1${'0'.repeat(308)}`]) {
    await risk.fill(amount);
    await expect(risk).toHaveAttribute('aria-invalid', 'true');
    await expect(page.getByRole('button', { name: '按股数升序' })).toHaveCount(0);
    await expect(page.locator('.tp-page')).not.toContainText(/NaN|∞|Infinity/);
  }
});

test('追加以 CR 开头的文本不多加空行，选区粘贴仍保持替换语义', async ({ page }) => {
  const { text } = await openPlan(page);
  const first = 'AAPL Buy 100 Stop 95 Target 115';
  const second = 'MSFT Buy 100 Stop 95 Target 115';
  await text.fill(first);
  const atEndPrevented = await text.evaluate((field, pasted) => {
    field.setSelectionRange(field.value.length, field.value.length);
    const data = new DataTransfer();
    data.setData('text/plain', pasted);
    const event = new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true });
    field.dispatchEvent(event);
    return event.defaultPrevented;
  }, `\r${second}`);
  expect(atEndPrevented).toBe(false);
  const prevented = await text.evaluate(field => {
    field.setSelectionRange(0, 4);
    const data = new DataTransfer();
    data.setData('text/plain', 'TSLA');
    const event = new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true });
    field.dispatchEvent(event);
    return event.defaultPrevented;
  });
  expect(prevented).toBe(false);
});

test('补取缺失的报价保留旧价但标记过期，自动补取只发生一次', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-10-27T14:30:00Z') });
  await page.clock.pauseAt(new Date('2026-10-27T14:30:01Z'));
  const { text } = await openPlan(page);
  let requests = 0;
  await page.route('**/api/quotes?*', route => {
    requests++;
    const quotes = requests === 1 ? { AAPL: { price: 100, asOf: '2026-10-27T14:30:00Z' } }
      : { MSFT: { price: 100, asOf: '2026-10-27T14:30:00Z' } };
    return route.fulfill({ json: { quotes, ...(requests > 1 ? { pending: ['AAPL'], retryAfterSeconds: 1 } : {}) } });
  });
  await text.fill('AAPL Buy 100 Stop 95 Target 115');
  await page.clock.runFor(200);
  const apple = page.locator('tr[data-symbol="AAPL"] td').nth(2);
  await expect(apple).toHaveText('100.00');
  await text.fill('AAPL Buy 100 Stop 95 Target 115\nMSFT Buy 100 Stop 95 Target 115');
  await page.clock.runFor(200);
  await expect(apple).toContainText('行情已过期');
  await expect(page.locator('g[data-symbol="AAPL"] .tp-marker')).toHaveClass(/is-stale/);
  await page.clock.runFor(1200);
  await expect.poll(() => requests).toBe(3);
  await page.clock.runFor(10000);
  expect(requests).toBe(3);
  await expect(apple).toContainText('100.00');
  await expect(apple).toContainText('行情已过期');
});

test('超过 50 个代码分批取价，响应缺失代码显示未知且不画标记', async ({ page }) => {
  const { text } = await openPlan(page);
  const batches = [];
  await page.route('**/api/quotes?*', route => {
    const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
    batches.push(symbols);
    return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter(symbol => symbol !== 'S50').map(symbol => [symbol, { price: 100 }])) } });
  });
  await text.fill(Array.from({ length: 51 }, (_, index) => `S${String(index).padStart(2, '0')} Buy 100 Stop 95 Target 115`).join('\n'));
  await expect(chartRows(page)).toHaveCount(51);
  const unavailable = page.locator('tr[data-symbol="S50"] td.is-num').filter({ hasText: '行情不可用' });
  await expect(unavailable).toContainText('行情不可用');
  const alignment = await unavailable.evaluate(cell => {
    const figure = document.createRange();
    figure.selectNodeContents(cell.firstChild);
    const label = document.createRange();
    label.selectNodeContents(cell.querySelector('.tp-sub'));
    return Math.abs(figure.getBoundingClientRect().right - label.getBoundingClientRect().right);
  });
  expect(alignment).toBeLessThanOrEqual(1);
  await expect(page.locator('g[data-symbol="S50"]')).toHaveAttribute('aria-label', /状态未知/);
  await expect(page.locator('.tp-marker')).toHaveCount(50);
  expect(batches.map(batch => batch.length).sort((a, b) => a - b)).toEqual([1, 50]);
  expect(new Set(batches.flat()).size).toBe(51);
});

test('代码变更及卸载取消补取定时器，旧响应不会覆盖新代码', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-10-27T14:30:00Z') });
  await page.clock.pauseAt(new Date('2026-10-27T14:30:01Z'));
  const { text } = await openPlan(page);
  const requests = [];
  let release;
  await page.route('**/api/quotes?*', async route => {
    const symbol = new URL(route.request().url()).searchParams.get('symbols');
    if (!['AAPL', 'MSFT', 'TXN', 'ADI'].includes(symbol)) return route.fulfill({ json: { quotes: {} } });
    requests.push(symbol);
    if (symbol === 'AAPL') await new Promise(resolve => { release = resolve; });
    await route.fulfill({ json: { quotes: symbol === 'AAPL' ? { AAPL: { price: 1 } } : {}, pending: [symbol], retryAfterSeconds: 1 } });
  });
  await text.fill('AAPL Buy 100 Stop 95 Target 115');
  await page.clock.runFor(200);
  await expect.poll(() => requests).toEqual(['AAPL']);
  await text.fill('MSFT Buy 100 Stop 95 Target 115');
  await page.clock.runFor(200);
  await expect(page.locator('tr[data-symbol="MSFT"]')).toContainText('行情待更新');
  release();
  await expect(page.locator('tr[data-symbol="AAPL"]')).toHaveCount(0);
  await text.fill('TXN Buy 100 Stop 95 Target 115');
  await page.clock.runFor(200);
  await expect(page.locator('tr[data-symbol="TXN"]')).toContainText('行情待更新');
  // 行情待更新 already shows while TXN is in flight; the retry button needs its answer, which arms the follow-up.
  await expect(page.getByRole('button', { name: '重试行情', exact: true })).toHaveAttribute('aria-busy', 'false');
  await page.clock.runFor(1200);
  await expect.poll(() => requests).toEqual(['AAPL', 'MSFT', 'TXN', 'TXN']);
  await text.fill('ADI Buy 100 Stop 95 Target 115');
  await page.clock.runFor(200);
  await expect(page.locator('tr[data-symbol="ADI"]')).toContainText('行情待更新');
  await page.getByRole('link', { name: '市场', exact: true }).click();
  await expect(text).toHaveCount(0);
  await page.clock.runFor(10000);
  expect(requests).toEqual(['AAPL', 'MSFT', 'TXN', 'TXN', 'ADI']);
});

test('1440px shared sections keep three visible detail columns clean with fixture plans', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await require('./helpers/account').mockAccount(page, { signedIn: false });
  const { text } = await openPlan(page, ENTRY);
  await text.fill(FIRST.split('\n').slice(0, 3).join('\n'));
  await expect(chartRows(page)).toHaveCount(3);
  await page.waitForLoadState('networkidle');
  await require('./helpers/layout-guard').expectCleanLayout(page, 'WP6-plan-fixture');
});
