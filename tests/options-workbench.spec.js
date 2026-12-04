const { chooseSelect } = require('./helpers/select');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { test, expect } = require('@playwright/test');
const { expectDialogContract } = require('./helpers/layout-guard');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

test.beforeEach(async ({ page }) => { await mockPreviewAccount(page); });

async function openDesk(page, english = false, custom = true) {
  await page.goto(`${BASE}/desk`);
  const bypass = page.locator('.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  const trigger = page.getByRole('button', { name: english ? 'Options scenarios' : '期权推演', exact: true });
  await trigger.click();
  const dialog = page.getByRole('dialog', { name: english ? 'Options scenarios' : '期权推演', exact: true });
  await expect(dialog).toBeVisible();
  if (custom) await dialog.getByRole('button', { name: english ? 'Custom' : '自定义', exact: true }).click();
  return { dialog, trigger };
}
async function fillBase(dialog, target = '110') {
  await dialog.getByLabel('到期日', { exact: true }).fill('2026-12-18');
  await dialog.getByLabel('标的价格', { exact: true }).fill('100');
  await dialog.getByLabel('目标价', { exact: true }).fill(target);
}
async function fillLeg(dialog, index, strike, premium) {
  const leg = dialog.getByRole('group', { name: `合约 ${index}`, exact: true });
  await leg.getByLabel('行权价', { exact: true }).fill(String(strike));
  await leg.getByLabel('权利金 / 股', { exact: true }).fill(String(premium));
  return leg;
}
function metric(dialog, label) { return dialog.locator('.ow-metrics > div').filter({ hasText: label }).locator('dd'); }

test.describe('本地期权推演', () => {
  test.beforeEach(async ({ page }, info) => {
    await page.addInitScript(lang => { localStorage.setItem('ab-lang', lang); localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-symbol', 'NVDA'); localStorage.setItem('ab-exchange', 'NASDAQ'); localStorage.setItem('ab-interval-v2','1d'); localStorage.setItem('ab-engine', 'false'); }, info.title.includes('English') ? 'en' : 'zh');
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'No real finance or model service in tests.' } }));
    await page.route('**/rest/v1/**', route => route.fulfill({ json: [] }));
    await page.route('**/auth/v1/**', route => route.fulfill({ status: 401, json: { error: 'Test session only.' } }));
  });

  test('空白报价不产生结果，手动费用与张数准确计入到期损益且无外部请求', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 1000 });
    const paid = [];
    page.on('request', request => { if (/optionstrat|\/api\/(?:chat|research\/run|options|connections)/.test(request.url())) paid.push(request.url()); });
    const { dialog } = await openDesk(page);
    await page.evaluate(() => Promise.all(document.getAnimations().filter(animation => animation.timeline instanceof DocumentTimeline && animation.effect?.getComputedTiming().iterations !== Infinity).map(animation => animation.finished.catch(() => undefined))));
    const header = await dialog.locator('.ui-dialog-header').evaluate(element => ({ bottom: element.getBoundingClientRect().bottom, titleBottom: element.querySelector('h2').getBoundingClientRect().bottom }));
    expect(header.titleBottom, JSON.stringify(header)).toBeLessThanOrEqual(header.bottom);
    expect(header.bottom).toBeLessThanOrEqual(await dialog.locator('.ow-fields').evaluate(element => element.getBoundingClientRect().top));
    await expect(dialog.getByText('手动报价', { exact: true })).toBeVisible();
    await expect(dialog.getByLabel('权利金 / 股', { exact: true })).toHaveValue('');
    await expect(dialog.getByRole('region', { name: '推演结果', exact: true })).toHaveCount(0);
    await expect(dialog.locator('iframe, a[href]')).toHaveCount(0);
    await fillBase(dialog);
    const leg = await fillLeg(dialog, 1, 100, 3);
    await leg.getByLabel('张数', { exact: true }).fill('2');
    await dialog.getByLabel('费用 / 张', { exact: true }).fill('0.65');
    await dialog.getByRole('button', { name: '计算推演', exact: true }).click();
    await expect(dialog.locator('.ow-result-top strong')).toContainText('1,398.70');
    await expect(metric(dialog, '最大亏损')).toContainText('601.30');
    await expect(metric(dialog, '最大盈亏')).toHaveText('无上限');
    await expect(metric(dialog, '盈亏平衡价')).toHaveText('103.0065');
    await expect(dialog.getByRole('img', { name: '到期损益图', exact: true })).toBeVisible();
    await page.screenshot({ path: '/tmp/kairo-options-desktop.png', animations: 'disabled' });
    await page.setViewportSize({ width: 375, height: 812 });
    await dialog.locator('.ow-results').scrollIntoViewIfNeeded();
    expect(await dialog.evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true);
    await page.screenshot({ path: '/tmp/kairo-options-mobile.png', animations: 'disabled' });
    await dialog.getByLabel('目标价', { exact: true }).fill('90');
    await expect(dialog.getByRole('region', { name: '推演结果', exact: true })).toHaveCount(0);
    expect(paid).toEqual([]);
  });

  test('期权推演满足对话框约定，自定义模式内层下拉 Esc 只关下拉', async ({ page }) => {
    const { dialog, trigger } = await openDesk(page, false, false);
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expectDialogContract(page, { trigger, dialog });
    await trigger.click();
    await dialog.getByRole('button', { name: '自定义', exact: true }).click();
    await dialog.getByRole('combobox', { name: '策略', exact: true }).click();
    await expect(page.locator('[data-app-select-content]')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-app-select-content]')).toHaveCount(0);
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });

  test.describe('触屏', () => {
    test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

    test('期权推演页脚不再有计算口径说明', async ({ page }) => {
      const { dialog } = await openDesk(page, false, false);
      await expect(dialog.locator('.ow-footer-units')).toBeVisible();
      await expect(dialog.getByRole('button', { name: '计算口径', exact: true })).toHaveCount(0);
      await expect(dialog).not.toContainText('不是保证金');
    });
  });

  test('卖出看涨明确无上限风险，编辑方向不会保留错误策略名称', async ({ page }) => {
    const { dialog } = await openDesk(page);
    await fillBase(dialog, '110');
    const leg = await fillLeg(dialog, 1, 100, 3);
    await chooseSelect(leg.getByRole('combobox', { name: '方向', exact: true }), 'sell');
    await expect(dialog.getByRole('combobox', { name: '策略', exact: true })).toContainText('自定义组合');
    await dialog.getByRole('button', { name: '计算推演', exact: true }).click();
    await expect(metric(dialog, '最大亏损')).toHaveText('无上限');
    await expect(metric(dialog, '最大盈亏')).toContainText('300.00');
    await expect(dialog.locator('.ow-result-top strong')).toContainText('700.00');
    await expect(dialog.locator('.ow-result-top strong')).toHaveClass(/ow-negative/);
    await expect(dialog.getByText(/概率|胜率|希腊/)).toHaveCount(0);
  });

  test('中性四腿策略支持独立报价和对比快照，错误行权价顺序被拦截', async ({ page }) => {
    const { dialog } = await openDesk(page);
    await chooseSelect(dialog.getByRole('combobox', { name: '策略', exact: true }), 'condor');
    await fillBase(dialog, '100');
    for (const [index, strike, premium] of [[1, 90, 1], [2, 95, 3], [3, 105, 3], [4, 110, 1]]) await fillLeg(dialog, index, strike, premium);
    await dialog.getByRole('button', { name: '计算推演', exact: true }).click();
    await expect(dialog.locator('.ow-result-top strong')).toContainText('400.00');
    await expect(metric(dialog, '最大亏损')).toContainText('100.00');
    await expect(metric(dialog, '盈亏平衡价')).toHaveText('91 / 109');
    await dialog.getByRole('button', { name: '加入对比', exact: true }).click();
    const comparison = dialog.getByRole('region', { name: '情景对比', exact: true });
    await expect(comparison).toContainText('铁鹰');
    await expect(comparison.locator('.ow-comparison-row small > span')).toHaveText(['2026-12-18', '100']);
    await fillLeg(dialog, 1, 99, 1);
    await dialog.getByRole('button', { name: '计算推演', exact: true }).click();
    await expect(dialog.getByRole('alert')).toContainText('行权价顺序');
    await expect(dialog.getByRole('region', { name: '推演结果', exact: true })).toHaveCount(0);
    await expect(comparison).toContainText('400.00');
  });

  test('English modal respects narrow widths and reduced motion, traps focus and restores its trigger', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const { dialog, trigger } = await openDesk(page, true);
    await expect(dialog.getByText('Manual quotes', { exact: true })).toBeVisible();
    await chooseSelect(dialog.getByRole('combobox', { name: 'Strategy', exact: true }), 'condor');
    for (const width of [320, 375, 414, 768]) {
      await page.setViewportSize({ width, height: 812 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      expect(await dialog.evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true);
    }
    expect(await dialog.evaluate(element => getComputedStyle(element).animationName)).toBe('none');
    await dialog.getByRole('button', { name: 'Close', exact: true }).focus();
    await page.keyboard.press('Shift+Tab');
    expect(await dialog.evaluate(element => element.contains(document.activeElement))).toBe(true);
    await page.setViewportSize({ width: 375, height: 812 });
    await page.screenshot({ path: '/tmp/kairo-options-mobile-english.png', animations: 'disabled' });
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await page.getByRole('button', { name: 'Switch to dark mode', exact: true }).click();
    await trigger.click();
    const dark = page.getByRole('dialog', { name: 'Options scenarios', exact: true });
    await expect(dark).toBeVisible();
    expect(await dark.evaluate(element => getComputedStyle(element).colorScheme)).toBe('dark');
    await page.screenshot({ path: '/tmp/kairo-options-dark.png', animations: 'disabled' });
  });

  test('研究结果里的入口仍为本地弹窗：只在带标的图表的完整回答下出现，价格取图表最后收盘价，缺失报价时不预填权利金', async ({ page }) => {
    let runs = 0;
    const bars = Array.from({ length: 24 }, (_, index) => ({ t: 1790000000 + index * 86400, open: 100 + index, high: 102 + index, low: 99 + index, close: 101 + index, volume: 100 }));
    const chart = { version: 1, type: 'ohlc', symbol: 'NVDA', interval: '1d', bars, levels: [], scale: { x: 'time', y: 'linear', startTime: bars[0].t, endTime: bars[23].t, minPrice: 99, maxPrice: 125 }, provisional: true, provenance: { id: 'yahoo', label: '测试行情', asOf: '2026-10-16T20:00:00.000Z', fetchedAt: '2026-10-17T12:00:00.000Z', delayed: true, verified: true } };
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], connections: [], checkedAt: '2026-10-17T12:00:00Z' } }));
    await page.route('**/api/research/run', route => { runs += 1; return route.fulfill({ contentType: 'text/event-stream', body: `data: ${JSON.stringify({ chart })}\n\ndata: {"text":"这是测试研究结果。"}\n\ndata: [DONE]\n\n` }); });
    await page.goto(`${BASE}/research`);
    const bypass = page.locator('.login-bypass');
    await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究 NVDA');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.getByText('这是测试研究结果。', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: '期权推演', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: '期权推演', exact: true });
    await dialog.getByRole('button', { name: '买入 看涨', exact: true }).click();
    await dialog.locator('.ow-optional summary').click();
    await expect(dialog.getByLabel('标的价格', { exact: true })).toHaveValue('124');
    await expect(dialog.getByLabel('权利金 / 股', { exact: true })).toHaveValue('');
    expect(runs).toBe(1);
    await page.keyboard.press('Escape');
    expect(new URL(page.url()).pathname).toBe('/research');
  });
});

test('期权链按看涨 / 看跌与买价 / 卖价选择，缺失报价留空且手动价格完整才计算', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-symbol', 'NVDA'); localStorage.setItem('ab-exchange', 'NASDAQ'); localStorage.setItem('ab-interval-v2','1d'); localStorage.setItem('ab-engine', 'false'); });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Mock only' } }));
  const { dialog } = await openDesk(page, false, false);
  const chain = dialog.getByRole('table', { name: '期权链', exact: true });
  await expect(chain.locator('.ow-chain-quote')).toHaveCount(4);
  expect(await chain.locator('.ow-chain-quote').allTextContents()).toEqual(['', '', '', '']);
  await expect(chain.getByRole('columnheader', {name:'看涨', exact:true})).toBeVisible();
  await expect(chain.getByRole('columnheader', {name:'看跌', exact:true})).toBeVisible();
  await expect(chain.getByRole('columnheader', {name:'买价', exact:true})).toHaveCount(2);
  await expect(chain.getByRole('columnheader', {name:'卖价', exact:true})).toHaveCount(2);
  await expect(chain).not.toContainText(/Calls|Puts|Bid|Ask/);
  await expect(chain.getByLabel('行权价 1', {exact:true})).toHaveValue('');
  await page.screenshot({ path: '/tmp/kairo-options-chain-empty.png', animations:'disabled' });
  await dialog.getByRole('button', { name: '卖出 看涨', exact: true }).click();
  await expect(dialog.getByRole('button', { name: '卖出 看涨', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await expect(dialog.locator('.ow-results')).toHaveCount(0);
  await dialog.getByLabel('到期日', { exact: true }).fill('2026-12-18');
  await dialog.getByLabel('行权价', { exact: true }).fill('100');
  await dialog.getByLabel('权利金 / 股', { exact: true }).fill('3');
  await dialog.getByLabel('目标价', { exact: true }).fill('110');
  await dialog.getByRole('button', { name: '查看损益', exact: true }).click();
  await expect(metric(dialog, '最大亏损')).toHaveText('无上限');
  await expect(dialog.locator('.ow-result-top strong')).toContainText('700.00');
  await dialog.getByRole('button', { name: '卖出 看跌，100', exact: true }).click();
  await expect(dialog.getByLabel('权利金 / 股', { exact: true })).toHaveValue('');
  await dialog.getByLabel('权利金 / 股', { exact: true }).fill('3');
  await expect(dialog.locator('.ow-results')).toHaveCount(0);
  await dialog.getByRole('button', { name: '查看损益', exact: true }).click();
  await expect(metric(dialog, '最大盈亏')).toContainText('300.00');
  await expect(metric(dialog, '最大亏损')).toContainText('9,700.00');
  await page.setViewportSize({ width: 320, height: 812 });
  expect(await dialog.evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true);
  await dialog.locator('.ui-dialog-header').scrollIntoViewIfNeeded();
  await page.screenshot({ path: '/tmp/kairo-options-simple-320.png', animations: 'disabled' });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.screenshot({ path: '/tmp/kairo-options-simple-desktop.png', animations: 'disabled' });
});


test('期权链支持手动多行和键盘选择，Bid/Ask 随涨跌颜色设置对调且没有报价请求', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-symbol', 'NVDA'); localStorage.setItem('ab-exchange', 'NASDAQ'); localStorage.setItem('ab-interval-v2','1d'); localStorage.setItem('ab-market-colors', 'us'); });
  const requests = [];
  await page.route('**/api/**', route => { if (/options|connections/.test(route.request().url())) requests.push(route.request().url()); return route.fulfill({ status:503,json:{error:'Mock only'} }); });
  const { dialog, trigger } = await openDesk(page, false, false);
  const bid = dialog.locator('.ow-chain thead .ow-bid').first();
  const ask = dialog.locator('.ow-chain thead .ow-ask').first();
  const before = [await bid.evaluate(el=>getComputedStyle(el).color),await ask.evaluate(el=>getComputedStyle(el).color)];
  await dialog.getByLabel('行权价 1', {exact:true}).fill('100');
  await dialog.getByRole('button',{name:'添加行权价',exact:true}).click();
  await dialog.getByLabel('行权价 2', {exact:true}).fill('105');
  const choice = dialog.getByRole('button',{name:'买入 看跌，105',exact:true});
  await choice.focus();
  await page.keyboard.press('Enter');
  await expect(choice).toHaveAttribute('aria-pressed','true');
  await expect(dialog.getByLabel('行权价',{exact:true})).toHaveValue('105');
  await expect(dialog.getByLabel('权利金 / 股',{exact:true})).toHaveValue('');
  await dialog.getByRole('button',{name:'删除行权价 1',exact:true}).click();
  await expect(choice).toHaveAttribute('aria-pressed','true');
  await expect(dialog.getByLabel('行权价 1',{exact:true})).toHaveValue('105');
  await page.keyboard.press('Escape');
  await page.locator('.workspace-settings-entry').click();
  await page.getByRole('radio',{name:'红涨绿跌',exact:true}).check();
  await page.keyboard.press('Escape');
  await trigger.click();
  const after = [await bid.evaluate(el=>getComputedStyle(el).color),await ask.evaluate(el=>getComputedStyle(el).color)];
  expect(after).toEqual([before[1],before[0]]);
  expect(requests).toEqual([]);
  await page.setViewportSize({width:375,height:812});
  await page.getByRole('dialog').screenshot({path:'/tmp/kairo-options-chain-china-mobile.png',animations:'disabled'});
});

test('已登录时只取一次参考期权链，报价选择填入权利金且 Gamma 只用完整合约', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-symbol', 'NVDA'); localStorage.setItem('ab-exchange', 'NASDAQ'); localStorage.setItem('ab-interval-v2','1d'); localStorage.setItem('ab-engine', 'false'); });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  let reads = 0;
  await page.route(/\/api\/options\/chain\?/, route => {
    reads += 1;
    expect(new URL(route.request().url()).searchParams.get('symbol')).toBe('NVDA');
    return route.fulfill({ json: {
      symbol: 'NVDA', indicative: true, fetchedAt: new Date().toISOString(), partial: true,
      expirations: ['2026-12-18', '2027-01-15'],
      contracts: [
        { symbol: 'NVDA261218C00100000', expiration: '2026-12-18', type: 'call', strike: 100, multiplier: 100, bid: 2, ask: 2.5, quoteTime: '2026-10-18T12:00:00Z', iv: .3, gamma: .02, openInterest: 100, openInterestDate: '2026-10-17' },
        { symbol: 'NVDA261218P00100000', expiration: '2026-12-18', type: 'put', strike: 100, multiplier: 100, bid: 1.5, ask: 2, quoteTime: '2026-10-18T12:00:00Z', iv: .31, gamma: .01, openInterest: 50, openInterestDate: '2026-10-17' },
        { symbol: 'NVDA261218C00105000', expiration: '2026-12-18', type: 'call', strike: 105, multiplier: 100, bid: null, ask: null, quoteTime: null, iv: null, gamma: null, openInterest: 20, openInterestDate: '2026-10-17' },
        { symbol: 'NVDA261218P00105000', expiration: '2026-12-18', type: 'put', strike: 105, multiplier: 100, bid: 3, ask: 3.5, quoteTime: '2026-10-18T12:00:00Z', iv: .32, gamma: .03, openInterest: 20, openInterestDate: '2026-10-17' },
        { symbol: 'NVDA270115C00100000', expiration: '2027-01-15', type: 'call', strike: 100, multiplier: 100, bid: 4, ask: 4.5, quoteTime: '2026-10-18T12:00:00Z', iv: .3, gamma: .015, openInterest: 80, openInterestDate: '2026-10-17' },
      ],
    } });
  });
  const { dialog } = await openDesk(page, false, false);
  expect(reads).toBe(0);
  await page.evaluate(async () => { const { setAccountAccess } = await import('/src/lib/accountAccess.ts'); setAccountAccess(true); });
  await expect(dialog.locator('.ow-manual')).toContainText('参考报价');
  expect(reads).toBe(1);
  await expect(dialog.getByRole('table', { name: '期权链' }).locator('tbody tr')).toHaveCount(2);
  await dialog.getByRole('button', { name: '买入 看涨，100', exact: true }).click();
  await expect(dialog.getByLabel('权利金 / 股', { exact: true })).toHaveValue('2.5');
  await expect(dialog.getByLabel('行权价', { exact: true })).toHaveValue('100');
  await dialog.locator('.ow-optional summary').click();
  await dialog.getByLabel('标的价格', { exact: true }).fill('100');
  const gamma = dialog.locator('.ow-gamma');
  await expect(gamma).toBeVisible();
  await expect(gamma.locator('summary > svg')).toBeVisible();
  await gamma.locator('summary').click();
  await expect(gamma.locator('.ow-gamma-row')).toHaveCount(2);
  await expect(gamma).not.toContainText('不代表做市商持仓');
  await dialog.getByRole('button', { name: '买入 看涨，105', exact: true }).click();
  await expect(dialog.getByLabel('权利金 / 股', { exact: true })).toHaveValue('');
  await chooseSelect(dialog.getByRole('combobox', { name: '到期日', exact: true }), '2027-01-15');
  await expect(dialog.getByRole('table', { name: '期权链' }).locator('.ow-chain-live-strike')).toHaveCount(1);
  await dialog.getByRole('button', { name: '手动输入行权价', exact: true }).click();
  await expect(dialog.getByLabel('行权价 1', { exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: '期权链', exact: true }).click();
  await expect(dialog.getByRole('table', { name: '期权链' }).locator('.ow-chain-live-strike')).toHaveCount(1);
  expect(reads).toBe(1);
  await expect(dialog.locator('.ow-footer')).toContainText('100 股 / 张');
});

test('capabilities.optionsChain 为 false 时不请求期权链，标注仅手动报价，期货损益按合约乘数 ×5 计算，到期日是本地化文本框', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-symbol', 'MES1!'); localStorage.setItem('ab-exchange', 'CME_MINI'); localStorage.setItem('ab-interval-v2','1d'); localStorage.setItem('ab-engine', 'false'); });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  let config = 0, chain = 0;
  await page.route(/\/api\/config(?:\?|$)/, route => { config += 1; return route.fulfill({ json: { apiVersion: 1, auth: { configured: false }, capabilities: { optionsChain: false } } }); });
  await page.route(/\/api\/options\/chain\?/, route => { chain += 1; return route.fulfill({ status: 403, json: { error: 'owner only', code: 'OPTIONS_OWNER_ONLY' } }); });
  const { dialog } = await openDesk(page, false, false);
  await page.evaluate(async () => { const { setAccountAccess } = await import('/src/lib/accountAccess.ts'); setAccountAccess(true); });
  await expect(dialog.locator('.ow-manual')).toHaveText('仅手动报价');
  expect(chain).toBe(0);
  expect(config).toBeGreaterThan(0);
  const expiry = dialog.getByLabel('到期日', { exact: true });
  await expect(expiry).toHaveAttribute('type', 'text');
  await expect(expiry).toHaveAttribute('placeholder', '年-月-日');
  await dialog.getByRole('button', { name: '卖出 看涨', exact: true }).click();
  await expiry.fill('2026-12-18');
  await dialog.getByLabel('行权价', { exact: true }).fill('100');
  await dialog.getByLabel('权利金 / 点', { exact: true }).fill('3');
  await dialog.getByLabel('目标价', { exact: true }).fill('110');
  await dialog.getByRole('button', { name: '查看损益', exact: true }).click();
  await expect(dialog.locator('.ow-result-top strong')).toContainText('35.00');
  await expect(dialog.locator('.ow-footer')).not.toContainText('100 股');
  await expect(dialog.locator('.ow-footer')).toContainText('合约乘数 $5 / 点');
  await expect(dialog.locator('.ow-footer')).toContainText('到期损益');
});

test('期权链按标的价从中间打开：只列最近 8 个行权价和标的分隔行，全部行权价可展开、收起，请求带 spot', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); });
  const bars = Array.from({ length: 24 }, (_, index) => ({ t: 1790000000 + index * 86400, open: 100 + index, high: 102 + index, low: 99 + index, close: 101 + index, volume: 100 }));
  const chart = { version: 1, type: 'ohlc', symbol: 'NVDA', interval: '1d', bars, levels: [], scale: { x: 'time', y: 'linear', startTime: bars[0].t, endTime: bars[23].t, minPrice: 99, maxPrice: 125 }, provisional: true, provenance: { id: 'yahoo', label: '测试行情', asOf: '2026-10-16T20:00:00.000Z', fetchedAt: '2026-10-17T12:00:00.000Z', delayed: true, verified: true } };
  const strikes = Array.from({ length: 25 }, (_, index) => 60 + index * 5);
  const contracts = strikes.flatMap(strike => ['call', 'put'].map(type => ({ symbol: `NVDA261218${type === 'call' ? 'C' : 'P'}${String(strike * 1000).padStart(8, '0')}`, expiration: '2026-12-18', type, strike, multiplier: 100, bid: 1, ask: 1.2, quoteTime: '2026-10-18T12:00:00Z', iv: .3, gamma: .02, openInterest: 10, openInterestDate: '2026-10-17' })));
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], connections: [], checkedAt: '2026-10-17T12:00:00Z' } }));
  await page.route('**/api/research/run', route => route.fulfill({ contentType: 'text/event-stream', body: `data: ${JSON.stringify({ chart })}\n\ndata: {"text":"这是测试研究结果。"}\n\ndata: [DONE]\n\n` }));
  const urls = [];
  await page.route(/\/api\/options\/chain\?/, route => { urls.push(new URL(route.request().url())); return route.fulfill({ json: { symbol: 'NVDA', indicative: true, fetchedAt: new Date().toISOString(), partial: false, expirations: ['2026-12-18'], contracts } }); });
  await page.goto(`${BASE}/research`);
  const bypass = page.locator('.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究 NVDA');
  await page.getByRole('button', { name: '开始研究', exact: true }).click();
  await expect(page.getByText('这是测试研究结果。', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: '期权推演', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: '期权推演', exact: true });
  await page.evaluate(async () => { const { setAccountAccess } = await import('/src/lib/accountAccess.ts'); setAccountAccess(true); });
  await expect(dialog.locator('.ow-manual')).toContainText('参考报价');
  expect(urls).toHaveLength(1);
  expect(urls[0].searchParams.get('spot')).toBe('124');
  const rows = dialog.getByRole('table', { name: '期权链' }).locator('tbody tr');
  await expect(rows).toHaveCount(9);
  // At 1440x900 the 8th strike row ends inside the dialog's visible box and no scroll container on the way up overflows.
  const fits = await rows.last().evaluate(row => {
    const dialogBox = row.closest('[role="dialog"]').getBoundingClientRect();
    const bottom = row.getBoundingClientRect().bottom;
    const clipped = [];
    for (let node = row.parentElement; node && !node.matches('[role="dialog"]'); node = node.parentElement) if (node.scrollHeight > node.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(node).overflowY)) clipped.push(node.className);
    return { inside: bottom <= dialogBox.bottom && bottom <= window.innerHeight, clipped };
  });
  expect(fits).toEqual({ inside: true, clipped: [] });
  expect(await dialog.locator('.ow-chain-live-strike').allTextContents()).toEqual(['105', '110', '115', '120', '125', '130', '135', '140']);
  await expect(rows.nth(4)).toHaveClass(/ow-chain-spot-row/);
  await expect(rows.nth(4)).toContainText('标的');
  await expect(rows.nth(4)).toContainText('124.00');
  await expect(dialog.getByRole('button', { name: '买入 看涨，60', exact: true })).toHaveCount(0);
  const toggle = dialog.getByRole('button', { name: /^全部行权价/ });
  await expect(toggle).toContainText('25');
  await toggle.click();
  await expect(rows).toHaveCount(26);
  await expect(dialog.getByRole('button', { name: '买入 看涨，60', exact: true })).toHaveCount(1);
  await expect(dialog.locator('.ow-chain-spot-row')).toBeInViewport();
  await dialog.getByRole('button', { name: '收起', exact: true }).click();
  await expect(rows).toHaveCount(9);
  await expect(dialog.getByRole('button', { name: /^全部行权价/ })).toBeVisible();
  expect(urls).toHaveLength(1);
});
