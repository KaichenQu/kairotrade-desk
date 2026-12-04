const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');
const { mockScan } = require('./helpers/scan-fixture');
const { DRAFT, PRIVATE, UNKNOWN_COUNT, IMPORTED, DETAILS, STRATEGIES, detailOf, mockStrategies } = require('./helpers/strategy-fixture');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

// Catch-all first: Playwright tries the last registered route first, so the fixtures win for their own paths.
async function setup(page, { theme = 'light', lang = 'zh', signedIn = true, ...options } = {}) {
  await page.addInitScript(({ theme, lang }) => {
    localStorage.setItem('ab-theme-v2', theme);
    localStorage.setItem('ab-lang', lang);
    localStorage.setItem('ab-engine', 'false');
  }, { theme, lang });
  await mockAccount(page, { signedIn });
  await page.context().route('**/*', route => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockScan(page);
  return mockStrategies(page, options);
}
const table = page => page.getByRole('table');
const signal = (page, symbol) => page.locator(`tr[data-symbol="${symbol}"]`);
const cells = row => row.locator('td').allTextContents();
const tableSymbols = page => page.locator('tr[data-symbol]').evaluateAll(rows => rows.map(row => row.dataset.symbol));
const libraryRow = (page, name) => page.getByRole('row').filter({ has: page.getByRole('link', { name, exact: true }) });
const filter = page => page.getByRole('group', { name: '信号筛选' });
const visibility = page => page.getByRole('group', { name: '公开范围' });
// Tabs from the top of the document until `target` holds focus: proves the control is reachable from the keyboard alone.
async function tabTo(page, target, limit = 60) {
  await page.evaluate(() => document.activeElement?.blur());
  for (let step = 0; step < limit; step++) {
    await page.keyboard.press('Tab');
    if (await target.evaluate(el => el === document.activeElement || el.contains(document.activeElement))) return;
  }
  throw new Error('not reachable by Tab');
}

test('列表：第一行是内置 Scan，其后每个策略一行，带公开范围与草稿标签', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies`);
  await expect(page.getByRole('heading', { level: 1, name: '策略' })).toBeAttached();
  await expect(page.getByRole('row')).toHaveCount(5);
  await expect(page.getByRole('columnheader')).toHaveText(['名称', '周期', '持仓', '最近 K 线 ET']);
  const names = await page.locator('tbody tr').evaluateAll(rows => rows.map(row => row.querySelector('a').textContent));
  expect(names).toEqual(['中短线 Scan', 'C41 Core Strategy v2', 'RSI Reversal', 'Range Break']);
  await expect(page.getByRole('link', { name: '中短线 Scan', exact: true })).toHaveAttribute('href', '/strategies/scan');
  const c41 = libraryRow(page, 'C41 Core Strategy v2');
  await expect(c41.locator('.ui-badge')).toHaveText(['公开']);
  expect(await cells(c41)).toEqual(['C41 Core Strategy v2公开', '30m', '3', '11-11 15:30']);
  await expect(libraryRow(page, 'RSI Reversal').locator('.ui-badge')).toHaveText(['私密']);
  const draft = libraryRow(page, 'Range Break');
  await expect(draft.locator('.ui-badge')).toHaveText(['私密', '草稿']);
  expect((await cells(draft)).slice(2)).toEqual(['0', '—']);
  await expect(page.getByRole('button', { name: '导入策略' })).toHaveCount(0);
});

test('列表：持仓未知显示破折号，已知零持仓仍显示零', async ({ page }) => {
  await setup(page, { strategies: [UNKNOWN_COUNT, { ...UNKNOWN_COUNT, slug: 'null-count', name: 'Null Count', openCount: null }, DRAFT] });
  await page.goto(`${BASE}/strategies`);
  await expect(libraryRow(page, 'Unknown Count').locator('[data-col="open"]')).toHaveText('—');
  await expect(libraryRow(page, 'Null Count').locator('[data-col="open"]')).toHaveText('—');
  await expect(libraryRow(page, 'Range Break').locator('[data-col="open"]')).toHaveText('0');
});

test('一行就是一个链接：点行内任意位置进入策略页', async ({ page }) => {
  await setup(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/strategies`);
  const box = await libraryRow(page, 'C41 Core Strategy v2').locator('td').nth(2).boundingBox();
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
  await expect(page).toHaveURL(`${BASE}/strategies/c41-core-v2`);
  await expect(page.getByRole('heading', { level: 1, name: 'C41 Core Strategy v2' })).toBeVisible();
});

test('列表：未开放（unavailable、404）仍显示 Scan 行，没有错误，没有导入按钮', async ({ page }) => {
  let answer = { json: { status: 'unavailable' } };
  const calls = await setup(page, { list: () => answer });
  await page.goto(`${BASE}/strategies`);
  await expect(page.getByRole('status').filter({ hasText: '策略库暂未开放' })).toBeVisible();
  await expect(page.getByRole('link', { name: '中短线 Scan', exact: true })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
  await expect(page.getByRole('button', { name: '导入策略' })).toHaveCount(0);
  answer = { status: 404, json: { error: 'not found' } };
  await page.reload();
  await expect(page.getByRole('status').filter({ hasText: '策略库暂未开放' })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(calls.list).toBeGreaterThan(1);
});

test('列表加载失败显示错误，重试后出表', async ({ page }) => {
  let answer = { status: 500, json: { error: 'boom' } };
  await setup(page, { list: () => answer });
  await page.goto(`${BASE}/strategies`);
  const alert = page.getByRole('alert').filter({ hasText: '策略加载失败' });
  await expect(alert).toBeVisible();
  answer = undefined;
  await alert.getByRole('button', { name: '重试' }).click();
  await expect(libraryRow(page, 'C41 Core Strategy v2')).toBeVisible();
});

test('未登录不请求策略，显示登录入口', async ({ page }) => {
  const calls = await setup(page, { signedIn: false });
  await page.goto(`${BASE}/strategies`);
  const login = page.getByRole('status').filter({ hasText: '登录后查看策略' });
  await expect(page.locator('.login-bypass').or(login).first()).toBeVisible();
  if (await page.locator('.login-bypass').isVisible()) await page.locator('.login-bypass').click();
  await expect(login.getByRole('button', { name: '登录' })).toBeVisible();
  expect(calls.list).toBe(0);
});

test('会话过期（401）：列表和策略页显示未登录状态，不是加载失败，也不跳走', async ({ page }) => {
  const expired = () => ({ status: 401, json: { code: 'AUTH_REQUIRED', error: '请先登录。' } });
  await setup(page, { list: expired, detail: expired });
  for (const path of ['/strategies', '/strategies/c41-core-v2']) {
    await page.goto(`${BASE}${path}`);
    await expect(page.getByRole('status').filter({ hasText: '登录后查看策略' }).getByRole('button', { name: '登录' })).toBeVisible();
    await expect(page.getByText('策略加载失败')).toHaveCount(0);
    await expect(page).toHaveURL(`${BASE}${path}`);
  }
});

test('Scan 搬到 /strategies/scan：旧的 ?date= 链接带着查询转过去，侧栏仍高亮策略', async ({ page }) => {
  await setup(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/strategies?date=2026-11-10`);
  await expect(page).toHaveURL(`${BASE}/strategies/scan?date=2026-11-10`);
  await expect(page.getByRole('table', { name: '中短线 Scan' })).toBeVisible();
  await expect(page.locator('.workspace-nav-link.active')).toHaveText('策略');
  await expect(page.locator('.workspace-nav-link[aria-current="page"]')).toHaveCount(1);
  await page.goto(`${BASE}/strategies`);
  await page.getByRole('link', { name: '中短线 Scan', exact: true }).click();
  await expect(page).toHaveURL(`${BASE}/strategies/scan`);
  await expect(page.getByRole('table', { name: '中短线 Scan' })).toBeVisible();
});

test('策略页保留许可与版权，公开策略无编辑开关', async ({ page }) => {
  await setup(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  await expect(page.getByRole('heading', { level: 1, name: 'C41 Core Strategy v2' })).toBeVisible();
  await expect(page.locator('.workspace-nav-link.active')).toHaveText('策略');
  const source = page.locator('.strategy-source');
  await expect(source).toContainText('MIT');
  await expect(source).toContainText('Copyright (c) 2026 Capital41');
  await expect(source.getByRole('link')).toHaveCount(0);
  await expect(visibility(page)).toHaveCount(0);
  await expect(page.locator('.ui-page-actions .ui-badge')).toHaveText(['公开']);
  const notes = page.locator('.strategy-notes');
  await expect(notes).toContainText('非投资建议');
  await expect(notes).toContainText('行情延迟 15 分钟');
  await expect(notes).not.toContainText('TradingView');
});

test('窄屏策略检查器展开后可读许可，无源码链接', async ({ page }) => {
  await setup(page);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  for (const width of [390, 1024]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto(`${BASE}/strategies/c41-core-v2`);
    const inspector = page.getByRole('complementary', { name: '策略定义' });
    const grabber = inspector.getByRole('button', { name: '策略定义' });
    const notice = inspector.locator('.strategy-source');
    for (const expanded of [false, true]) {
      await expect(grabber).toHaveAttribute('aria-expanded', String(expanded));
      await expect(inspector.getByRole('link', { name: '源码' })).toHaveCount(0);
      if (expanded) await expect(notice).toContainText('Copyright (c) 2026 Capital41');
      if (!expanded) await grabber.click();
    }
  }
});

test('窄屏的延迟行情备注可在收起的检查器上方读到', async ({ page }) => {
  await setup(page);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 390, height: 1000 });
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  const note = page.getByText('行情延迟 15 分钟', { exact: true });
  await expect(note).toBeVisible();
  const aboveInspector = () => note.evaluate(element =>
    element.getBoundingClientRect().bottom <= document.querySelector('.strategy-inspector').getBoundingClientRect().top
  );
  await expect.poll(aboveInspector).toBe(true);
  await page.setViewportSize({ width: 390, height: 700 });
  await page.locator('.workspace-content').evaluate(element => { element.scrollTop = element.scrollHeight; });
  await expect.poll(aboveInspector).toBe(true);
  await expect(note).toBeInViewport({ ratio: 1 });
});

test('旧策略链接不显示为文字或链接', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies/rsi-reversal`);
  await expect(page.locator('.strategy-page')).not.toContainText('http://example.com/rsi');
  await expect(page.locator('.strategy-source a')).toHaveCount(0);
});

test('来源各项都是空字符串时不渲染来源行', async ({ page }) => {
  const blank = { ...PRIVATE, source: { author: '', license: '', copyright: '', url: '', commit: '', path: '' } };
  await setup(page, { details: { ...DETAILS, [PRIVATE.slug]: detailOf(blank, { signals: [] }) } });
  await page.goto(`${BASE}/strategies/rsi-reversal`);
  await expect(page.getByRole('heading', { level: 1, name: 'RSI Reversal' })).toBeVisible();
  await expect(page.locator('.strategy-source')).toHaveCount(0);
  await expect(page.locator('.ui-page-meta')).toHaveCount(0);
});

test('信号表：每个状态一行，方向标签、纽约时间、空值为 —', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  await expect(page.getByRole('columnheader')).toHaveText(['标的', '方向', '信号时间 ET', '参考价', '止损', '目标', '状态']);
  expect(await tableSymbols(page)).toEqual(['NVDA', 'TSLA', 'AAPL', 'MSFT', 'META', 'QQQ', 'IWM']);
  expect(await page.locator('tr[data-symbol]').evaluateAll(rows => rows.map(row => row.dataset.status))).toEqual(['open', 'target', 'stop', 'exit', 'unresolved', 'pending', 'open']);
  expect(await cells(signal(page, 'NVDA'))).toEqual(['NVDA', '多', '11-11 14:30', '141.35', '138.90', '145.03', '持仓']);
  expect((await cells(signal(page, 'TSLA'))).slice(1)).toEqual(['空', '11-11 10:00', '250.10', '256.00', '241.25', '止盈']);
  expect((await cells(signal(page, 'AAPL'))).at(-1)).toBe('止损');
  expect((await cells(signal(page, 'MSFT'))).at(-1)).toBe('离场');
  // Null prices are dashes, never 0.
  expect((await cells(signal(page, 'META'))).slice(3)).toEqual(['—', '—', '—', '未结']);
  expect((await cells(signal(page, 'IWM'))).slice(3)).toEqual(['219.80', '—', '—', '持仓']);
  await expect(page.locator('tr[data-symbol] td', { hasText: /^0(\.0+)?$/ })).toHaveCount(0);
  await expect(signal(page, 'NVDA').getByRole('link', { name: 'NVDA' })).toHaveAttribute('href', '/desk?symbol=NVDA');
  await expect(signal(page, 'NVDA').locator('.ui-badge')).toHaveAttribute('data-tone', 'up');
  await expect(signal(page, 'TSLA').locator('.ui-badge')).toHaveAttribute('data-tone', 'down');
});

test('待成交行：参考价是信号收盘价，三个价位标为预估（弱化文字加 aria-label）', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  const pending = signal(page, 'QQQ');
  // allTextContents does not wait: read once the row has rendered.
  await expect(pending).toBeVisible();
  expect((await cells(pending)).slice(3)).toEqual(['480.12', '474.30', '488.85', '待成交']);
  const provisional = pending.locator('td[data-provisional]');
  await expect(provisional).toHaveCount(3);
  await expect(provisional.nth(0)).toHaveAttribute('aria-label', '预估 480.12');
  await expect(provisional.nth(1)).toHaveAttribute('aria-label', '预估 474.30');
  await expect(provisional.nth(2)).toHaveAttribute('aria-label', '预估 488.85');
  const muted = await provisional.first().evaluate(el => getComputedStyle(el).color);
  const normal = await signal(page, 'NVDA').locator('td').nth(3).evaluate(el => getComputedStyle(el).color);
  expect(muted).not.toBe(normal);
  await expect(signal(page, 'NVDA').locator('td[data-provisional]')).toHaveCount(0);
});

test('规则默认折叠，展开后按共用 / 多 / 空分组，组内每类一个标签，风控行用中文写出', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  const rules = page.locator('.strategy-inspector details').filter({ has: page.locator('summary', { hasText: '规则' }) });
  await expect(rules).not.toHaveAttribute('open', '');
  await expect(rules.locator('li').first()).toBeHidden();
  await rules.locator('summary').click();
  await expect(rules.locator('.strategy-rule-group > .ui-badge')).toHaveText(['共用', '多', '空']);
  const groups = rules.locator('.strategy-rule-group');
  // One label per kind inside a direction group, never a badge per row.
  await expect(groups.nth(0).locator('.strategy-rule-label')).toHaveText(['定义']);
  await expect(groups.nth(1).locator('.strategy-rule-label')).toHaveText(['入场', '离场', '风控']);
  await expect(groups.nth(2).locator('.strategy-rule-label')).toHaveText(['入场', '离场', '风控']);
  await expect(rules.locator('li .ui-badge')).toHaveCount(0);
  await expect(groups.nth(0).locator('li')).toHaveCount(19);
  await expect(groups.nth(0).locator('li').first()).toHaveText('ma = EMA(close, 50)');
  const kind = (group, label) => group.locator('.strategy-rule-kind').filter({ has: page.locator('.strategy-rule-label', { hasText: label }) }).locator('li');
  await expect(kind(groups.nth(1), '入场')).toHaveText(['(((trendLong and rsiLong) and wrLong) and not (longSetup[1]))']);
  await expect(rules.locator('li.strategy-code').first()).toBeVisible();
  await expect(kind(groups.nth(1), '风控')).toHaveText(['止损 = 成交价 − 2 × ATR（atrValue），目标 = 1.5 × 风险；成交当根生效；同向再次出信号时重新锁定 ATR；同根同时触及按止损']);
  await expect(kind(groups.nth(2), '风控')).toHaveText(['止损 = 成交价 + 2 × ATR（atrValue），目标 = 1.5 × 风险；成交当根生效；同向再次出信号时重新锁定 ATR；同根同时触及按止损']);
  await expect(kind(groups.nth(1), '风控')).not.toHaveClass(/strategy-code/);
});

test('没有这个策略（404）显示未找到，不是未开放；返回按钮回到列表', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies/nope`);
  const line = page.getByRole('status').filter({ hasText: '没有找到这个策略' });
  await expect(line).toBeVisible();
  await expect(page.getByText('暂未开放')).toHaveCount(0);
  await line.getByRole('button', { name: '返回策略库' }).click();
  await expect(page).toHaveURL(`${BASE}/strategies`);
});

test('策略页未开放（unavailable）与加载失败', async ({ page }) => {
  let answer = { status: 503, json: { status: 'unavailable', error: 'strategies unavailable' } };
  await setup(page, { detail: () => answer });
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  await expect(page.getByRole('status').filter({ hasText: '策略库暂未开放' })).toBeVisible();
  answer = { status: 500, json: { error: 'boom' } };
  await page.reload();
  const alert = page.getByRole('alert').filter({ hasText: '策略加载失败' });
  await expect(alert).toBeVisible();
  answer = undefined;
  await alert.getByRole('button', { name: '重试' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'C41 Core Strategy v2' })).toBeVisible();
});

test('筛选写在地址里：持仓含待成交与未结，已结束是止盈、止损、离场；方向键切换', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  const group = filter(page);
  await expect(group.getByRole('button', { name: '全部' })).toHaveAttribute('aria-pressed', 'true');
  await group.getByRole('button', { name: '持仓' }).click();
  // The URL changes before React renders the filtered rows, so the rows are polled, not read once.
  await expect(page).toHaveURL(`${BASE}/strategies/c41-core-v2?filter=open`);
  await expect.poll(() => tableSymbols(page)).toEqual(['NVDA', 'META', 'QQQ', 'IWM']);
  await group.getByRole('button', { name: '已结束' }).click();
  await expect(page).toHaveURL(`${BASE}/strategies/c41-core-v2?filter=ended`);
  await expect.poll(() => tableSymbols(page)).toEqual(['TSLA', 'AAPL', 'MSFT']);
  await group.getByRole('button', { name: '全部' }).click();
  await expect(page).toHaveURL(`${BASE}/strategies/c41-core-v2`);
  await expect.poll(() => tableSymbols(page)).toHaveLength(7);
  await page.goto(`${BASE}/strategies/c41-core-v2?filter=ended`);
  await expect(group.getByRole('button', { name: '已结束' })).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => tableSymbols(page)).toEqual(['TSLA', 'AAPL', 'MSFT']);
  await page.goto(`${BASE}/strategies/c41-core-v2?filter=bogus`);
  await expect(group.getByRole('button', { name: '全部' })).toHaveAttribute('aria-pressed', 'true');
  await tabTo(page, group);
  await expect(group.getByRole('button', { name: '全部' })).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await expect(page).toHaveURL(`${BASE}/strategies/c41-core-v2?filter=open`);
  await expect(group.getByRole('button', { name: '持仓' })).toBeFocused();
});

test('没有符合筛选的信号、没有任何信号时显示空状态', async ({ page }) => {
  const open = DETAILS['c41-core-v2'].signals.filter(item => item.status === 'open');
  await setup(page, { details: { ...DETAILS, 'c41-core-v2': detailOf(DETAILS['c41-core-v2'], { signals: open }) } });
  await page.goto(`${BASE}/strategies/c41-core-v2?filter=ended`);
  await expect(page.getByRole('status').filter({ hasText: '没有符合筛选的信号' })).toBeVisible();
  await page.goto(`${BASE}/strategies/rsi-reversal`);
  await expect(page.getByRole('status').filter({ hasText: '暂无信号' })).toBeVisible();
});

test('公开范围开关：发出 PATCH，按返回值更新；键盘可达', async ({ page }) => {
  const calls = await setup(page);
  await page.goto(`${BASE}/strategies/rsi-reversal`);
  const group = visibility(page);
  await expect(group.getByRole('button', { name: '私密' })).toHaveAttribute('aria-pressed', 'true');
  await tabTo(page, group);
  await expect(group.getByRole('button', { name: '私密' })).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await expect.poll(() => calls.patch).toEqual([{ slug: 'rsi-reversal', body: { visibility: 'public' } }]);
  await expect(group.getByRole('button', { name: '公开' })).toHaveAttribute('aria-pressed', 'true');
  await expect(group.getByRole('button', { name: '私密' })).toHaveAttribute('aria-pressed', 'false');
  await expect(page.getByRole('alert')).toHaveCount(0);
});

// Moving between two strategy pages keeps the route mounted and only changes the slug (back / forward does this).
test('回到另一个策略时，上一个策略的修改错误不带过去', async ({ page }) => {
  await setup(page, { patch: () => ({ status: 403, json: { error: 'forbidden' } }) });
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  await expect(page.getByRole('heading', { level: 1, name: 'C41 Core Strategy v2' })).toBeVisible();
  await page.evaluate(() => { history.pushState(null, '', '/strategies/rsi-reversal'); dispatchEvent(new PopStateEvent('popstate')); });
  await expect(page.getByRole('heading', { level: 1, name: 'RSI Reversal' })).toBeVisible();
  await visibility(page).getByRole('button', { name: '公开' }).click();
  await expect(page.getByRole('alert').filter({ hasText: '没有权限修改公开范围' })).toBeVisible();
  await page.goBack();
  await expect(page.getByRole('heading', { level: 1, name: 'C41 Core Strategy v2' })).toBeVisible();
  await expect(page.locator('.strategy-error')).toHaveCount(0);
});

test('公开范围 PATCH 返回 403：开关退回原值，旁边显示行内错误', async ({ page }) => {
  const calls = await setup(page, { patch: () => ({ status: 403, json: { error: 'forbidden' } }) });
  await page.goto(`${BASE}/strategies/rsi-reversal`);
  const group = visibility(page);
  await group.getByRole('button', { name: '公开' }).click();
  await expect.poll(() => calls.patch.length).toBe(1);
  await expect(page.locator('.ui-page-actions').getByRole('alert').filter({ hasText: '没有权限修改公开范围' })).toBeVisible();
  await expect(group.getByRole('button', { name: '私密' })).toHaveAttribute('aria-pressed', 'true');
  await expect(group.getByRole('button', { name: '公开' })).toHaveAttribute('aria-pressed', 'false');
});

// 400 and 404 reload the strategy, so a switch the reader may no longer use goes away; 503 keeps the page as it is.
for (const { status, body, after, line, reloaded } of [
  { status: 400, body: { code: 'INVALID_STRATEGY_UPDATE', error: '策略修改无效。' }, after: { json: detailOf({ ...PRIVATE, canEdit: false }, { signals: [] }) }, line: '策略修改无效。', reloaded: true },
  { status: 404, body: { code: 'STRATEGY_NOT_FOUND', error: '策略不存在。' }, after: { status: 404, json: { code: 'STRATEGY_NOT_FOUND', error: '策略不存在。' } }, line: null, reloaded: true },
  { status: 503, body: { status: 'unavailable', code: 'STRATEGIES_UNAVAILABLE', error: '策略暂不可用。' }, after: undefined, line: '策略暂不可用。', reloaded: false },
]) test(`公开范围 PATCH 返回 ${status}：显示对应的行${reloaded ? '，并重新加载策略' : ''}`, async ({ page }) => {
  let patched = false;
  const calls = await setup(page, {
    patch: () => { patched = true; return { status, json: body }; },
    detail: slug => (slug === PRIVATE.slug && patched ? after : undefined),
  });
  await page.goto(`${BASE}/strategies/rsi-reversal`);
  await expect(page.getByRole('heading', { level: 1, name: 'RSI Reversal' })).toBeVisible();
  // StrictMode may fetch twice on mount; only the loads after the PATCH count.
  const loaded = calls.detail.length;
  await visibility(page).getByRole('button', { name: '公开' }).click();
  await expect.poll(() => calls.patch.length).toBe(1);
  if (status === 404) await expect(page.getByRole('status').filter({ hasText: '没有找到这个策略' })).toBeVisible();
  else await expect(page.locator('.ui-page-actions').getByRole('alert').filter({ hasText: line })).toBeVisible();
  if (status === 400) await expect(visibility(page)).toHaveCount(0);
  if (status === 503) await expect(visibility(page).getByRole('button', { name: '私密' })).toHaveAttribute('aria-pressed', 'true');
  // The reload request can land after the alert renders.
  await expect.poll(() => calls.detail.length - loaded).toBe(reloaded ? 1 : 0);
});

test('草稿页：不显示信号，规则展开，启用后发出 PATCH 并换成正式页面', async ({ page }) => {
  let activated = false;
  const calls = await setup(page, {
    patch: () => { activated = true; return { json: { ...DRAFT, status: 'active' } }; },
    detail: slug => (slug === 'range-break' && activated ? { json: detailOf({ ...DRAFT, status: 'active' }) } : undefined),
  });
  await page.goto(`${BASE}/strategies/range-break`);
  await expect(page.getByRole('heading', { level: 1, name: 'Range Break' })).toBeVisible();
  await expect(page.locator('.ui-page-actions .ui-badge')).toHaveText(['草稿']);
  await expect(page.locator('.strategy-inspector details').filter({ has: page.locator('summary', { hasText: '规则' }) })).toHaveAttribute('open', '');
  await expect(page.locator('.strategy-inspector details').filter({ has: page.locator('summary', { hasText: '规则' }) }).locator('li').first()).toBeVisible();
  await expect(table(page)).toHaveCount(0);
  await expect(page.locator('.strategy-notes')).toHaveCount(0);
  await page.getByRole('button', { name: '启用' }).click();
  await expect.poll(() => calls.patch).toEqual([{ slug: 'range-break', body: { status: 'active' } }]);
  await expect(table(page)).toBeVisible();
  await expect(page.getByRole('button', { name: '启用' })).toHaveCount(0);
});

test('草稿启用被拒（403）：留在草稿页并显示行内错误', async ({ page }) => {
  await setup(page, { patch: () => ({ status: 403, json: { error: 'forbidden' } }) });
  await page.goto(`${BASE}/strategies/range-break`);
  await page.getByRole('button', { name: '启用' }).click();
  await expect(page.getByRole('alert').filter({ hasText: '没有权限启用' })).toBeVisible();
  await expect(page.getByRole('button', { name: '启用' })).toBeEnabled();
});

test.describe('导入对话框', () => {
  const importButton = page => page.getByRole('button', { name: '导入策略' });
  const dialog = page => page.getByRole('dialog', { name: '导入策略' });
  const open = async (page, options = {}) => {
    const calls = await setup(page, { canImport: true, details: { ...DETAILS, [IMPORTED.slug]: detailOf(IMPORTED) }, ...options });
    await page.goto(`${BASE}/strategies`);
    await importButton(page).click();
    await expect(dialog(page)).toBeVisible();
    return calls;
  };
  const fill = async (page, script = '//@version=6\nstrategy("x")') => {
    await dialog(page).getByLabel('源码').fill(script);
    await dialog(page).getByLabel('来源链接').fill('https://github.com/example/x');
  };
  const submit = page => dialog(page).getByRole('button', { name: /^(导入|正在导入)$/ });

  test('canImport 时有按钮；字段都有标签，焦点进入源码，字节数实时显示', async ({ page }) => {
    await open(page);
    await expect(dialog(page).getByLabel('源码')).toBeFocused();
    for (const label of ['来源链接', 'commit', '文件路径', '作者', '许可']) await expect(dialog(page).getByLabel(label, { exact: true })).toBeVisible();
    await expect(dialog(page)).toContainText('0 / 65536 字节');
    await dialog(page).getByLabel('源码').fill('中a');
    await expect(dialog(page)).toContainText('4 / 65536 字节');
  });

  test('空源码、超过 64 KB、非 https 链接都在对话框内报错，不发请求', async ({ page }) => {
    const calls = await open(page);
    await submit(page).click();
    await expect(dialog(page).getByRole('alert').filter({ hasText: '请粘贴源码' })).toBeVisible();
    await dialog(page).getByLabel('源码').fill('a'.repeat(65537));
    await expect(dialog(page).getByRole('alert').filter({ hasText: '源码超过 64 KB' })).toBeVisible();
    await expect(dialog(page)).toContainText('65537 / 65536 字节');
    await submit(page).click();
    // The cap counts UTF-8 bytes: 21846 characters of 3 bytes each are 65538 bytes.
    await dialog(page).getByLabel('源码').fill('中'.repeat(21846));
    await expect(dialog(page)).toContainText('65538 / 65536 字节');
    await expect(dialog(page).getByRole('alert').filter({ hasText: '源码超过 64 KB' })).toBeVisible();
    await dialog(page).getByLabel('源码').fill('strategy("x")');
    await dialog(page).getByLabel('来源链接').fill('http://github.com/example/x');
    await submit(page).click();
    await expect(dialog(page).getByRole('alert').filter({ hasText: '来源链接须以 https:// 开头' })).toBeVisible();
    expect(calls.import).toEqual([]);
  });

  test('提交期间按钮忙碌且不能重复提交，对话框不可关闭；成功后进入草稿页', async ({ page }) => {
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    const calls = await open(page, { importResult: async () => { await gate; } });
    await fill(page);
    await dialog(page).getByLabel('作者').fill(' Example Author ');
    await submit(page).click();
    await expect(submit(page)).toHaveAttribute('aria-busy', 'true');
    await expect(submit(page)).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(dialog(page)).toBeVisible();
    release();
    await expect(page).toHaveURL(`${BASE}/strategies/imported-draft`);
    await expect(page.getByRole('heading', { level: 1, name: 'Imported Draft' })).toBeVisible();
    expect(calls.import).toEqual([{ script: '//@version=6\nstrategy("x")', source: { url: 'https://github.com/example/x', commit: '', path: '', author: 'Example Author', license: '' } }]);
  });

  test('422 unsupported：逐条列出写法和行号，对话框保持打开', async ({ page }) => {
    await open(page, { importResult: () => ({ status: 422, json: { code: 'unsupported', unsupported: [{ construct: 'request.security', line: 12 }, { construct: 'strategy.entry', line: 40 }] } }) });
    await fill(page);
    await submit(page).click();
    const failure = dialog(page).getByRole('alert').filter({ hasText: '以下写法暂不支持' });
    await expect(failure.locator('li')).toHaveText(['request.security 第 12 行', 'strategy.entry 第 40 行']);
    await expect(submit(page)).toBeEnabled();
    // The box is scrolled fully into the dialog body with room under it, not left flush on the scroll edge.
    await expect(dialog(page).locator('.strategy-failure-focus')).toBeFocused();
    const room = await dialog(page).evaluate(el => {
      const body = el.querySelector('.ui-dialog-body').getBoundingClientRect();
      const box = el.querySelector('.strategy-failure').getBoundingClientRect();
      return { top: box.top - body.top, bottom: body.bottom - box.bottom };
    });
    expect(room.top, JSON.stringify(room)).toBeGreaterThanOrEqual(0);
    expect(room.bottom, JSON.stringify(room)).toBeGreaterThanOrEqual(8);
    await expect(page).toHaveURL(`${BASE}/strategies`);
  });

  test('422 invalid_definition：列出每条错误', async ({ page }) => {
    const errors = [{ zh: '未知名称 foo', en: 'unknown name "foo"' }, { zh: '回看长度须为正整数', en: 'lookback must be a positive integer' }];
    await open(page, { importResult: () => ({ status: 422, json: { code: 'invalid_definition', errors } }) });
    await fill(page);
    await submit(page).click();
    const failure = dialog(page).getByRole('alert').filter({ hasText: '定义未通过校验' });
    await expect(failure.locator('li')).toHaveText(['未知名称 foo', '回看长度须为正整数']);
  });

  test('JSON 转义后请求体超过 80 KB 时同样报超限，不发请求', async ({ page }) => {
    const calls = await open(page);
    // 41000 quotes are 41000 bytes decoded and 82000 escaped, over the server's 81920-byte body cap.
    await fill(page, '"'.repeat(41000));
    await expect(dialog(page)).toContainText('41000 / 65536 字节');
    await expect(dialog(page).getByRole('alert').filter({ hasText: '源码超过 64 KB' })).toBeVisible();
    await submit(page).click();
    await expect(dialog(page)).toBeVisible();
    expect(calls.import).toEqual([]);
  });

  test('503 unavailable：对话框内显示稍后再试，保持打开且内容不丢', async ({ page }) => {
    await open(page, { importResult: () => ({ status: 503, json: { status: 'unavailable', code: 'STRATEGIES_UNAVAILABLE', error: '策略暂不可用。', strategies: [], signals: [], canImport: true } }) });
    await fill(page);
    await submit(page).click();
    await expect(dialog(page).getByRole('alert')).toHaveText('导入暂时不可用，请稍后再试。');
    await expect(dialog(page).getByLabel('源码')).toHaveValue('//@version=6\nstrategy("x")');
    await expect(dialog(page).getByLabel('来源链接')).toHaveValue('https://github.com/example/x');
  });

  // The import route's own bodies. Chinese UI shows the server text; English UI swaps it for the errorCopy line of its code.
  for (const { status, body, en } of [
    { status: 400, body: { code: 'INVALID_STRATEGY_IMPORT', error: '策略导入请求无效。' }, en: 'Check the script and the source fields.' },
    { status: 429, body: { code: 'STRATEGY_IMPORT_BUSY', error: '已有策略正在导入，请稍后再试。' }, en: 'Another import is running. Try again shortly.' },
    { status: 403, body: { code: 'STRATEGY_FORBIDDEN', error: '仅所有者可以修改策略。' }, en: 'Only the owner can do this.' },
  ]) for (const lang of ['zh', 'en']) test(`${status} ${body.code}（${lang}）：显示对应的行，对话框保持打开`, async ({ page }) => {
    const text = (zh, english) => (lang === 'zh' ? zh : english);
    await setup(page, { canImport: true, lang, importResult: () => ({ status, json: body }) });
    await page.goto(`${BASE}/strategies`);
    await page.getByRole('button', { name: text('导入策略', 'Import strategy') }).click();
    const box = page.getByRole('dialog', { name: text('导入策略', 'Import strategy') });
    await box.getByLabel(text('源码', 'Script')).fill('//@version=6\nstrategy("x")');
    await box.getByRole('button', { name: text('导入', 'Import'), exact: true }).click();
    await expect(box.getByRole('alert')).toHaveText(text(body.error, en));
    await expect(box.getByLabel(text('源码', 'Script'))).toHaveValue('//@version=6\nstrategy("x")');
  });

  test('403 显示错误；Tab 不离开对话框；Esc 关闭后焦点回到导入按钮', async ({ page }) => {
    await open(page, { importResult: () => ({ status: 403, json: { error: 'forbidden' } }) });
    await fill(page);
    await submit(page).click();
    await expect(dialog(page).getByRole('alert')).toBeVisible();
    // The busy button was disabled under the pointer; focus comes back to the failure, inside the dialog.
    await expect(dialog(page).locator('.strategy-failure-focus')).toBeFocused();
    for (let step = 0; step < 14; step++) {
      await page.keyboard.press('Tab');
      expect(await dialog(page).evaluate(el => el.contains(document.activeElement))).toBe(true);
    }
    await page.keyboard.press('Escape');
    await expect(dialog(page)).toBeHidden();
    await expect(importButton(page)).toBeFocused();
    await importButton(page).click();
    await expect(dialog(page).getByLabel('源码')).toHaveValue('');
  });

  test('键盘可达：Tab 走到导入按钮，Enter 打开对话框', async ({ page }) => {
    await setup(page, { canImport: true });
    await page.goto(`${BASE}/strategies`);
    await expect(importButton(page)).toBeVisible();
    await tabTo(page, importButton(page));
    await page.keyboard.press('Enter');
    await expect(dialog(page)).toBeVisible();
  });
});

for (const theme of ['light', 'dark']) for (const width of [1440, 390]) {
  test(`${width}px ${theme}: 列表、策略页与对话框没有横向滚动`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await setup(page, { theme, canImport: true });
    const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);
    await page.goto(`${BASE}/strategies`);
    await expect(libraryRow(page, 'C41 Core Strategy v2')).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    expect(await fits()).toBe(true);
    await page.getByRole('button', { name: '导入策略' }).click();
    const box = await page.getByRole('dialog', { name: '导入策略' }).boundingBox();
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    await page.keyboard.press('Escape');
    for (const path of ['/strategies/c41-core-v2', '/strategies/rsi-reversal', '/strategies/range-break']) {
      await page.goto(`${BASE}${path}`);
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
      await page.locator('.strategy-inspector details').filter({ has: page.locator('summary', { hasText: '规则' }) }).evaluate(el => { el.open = true; });
      expect(await fits(), path).toBe(true);
    }
    // The signals stay inside their region; at phone width each signal is two lines, so nothing scrolls sideways and
    // every cell of a row is on screen.
    await page.goto(`${BASE}/strategies/c41-core-v2`);
    const region = page.getByRole('region', { name: '信号表' });
    await expect(region).toBeVisible();
    const regionBox = await region.boundingBox();
    expect(regionBox.x + regionBox.width).toBeLessThanOrEqual(width);
    if (width === 390) {
      expect(await region.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
      for (const cell of await signal(page, 'NVDA').locator('td').evaluateAll(cells => cells.map(td => td.getBoundingClientRect().toJSON()))) {
        expect(cell.left, JSON.stringify(cell)).toBeGreaterThanOrEqual(regionBox.x - 1);
        expect(cell.right, JSON.stringify(cell)).toBeLessThanOrEqual(regionBox.x + regionBox.width + 1);
      }
    }
  });
}

// The secondary-page frame: the title and the tabs row under it share a left edge at least one gutter in from the
// content area, the title sits at least page-pad-top under the header, and /strategies/scan measures the same.
for (const width of [1440, 390]) test(`${width}px: 策略库、策略页与 Scan 用同一页面外框`, async ({ page }) => {
  await page.setViewportSize({ width, height: 900 });
  await setup(page);
  const frame = async (path, ready) => {
    await page.goto(`${BASE}${path}`);
    await expect(ready).toBeVisible();
    // The h1 renders before the strategy data; the tabs row the evaluate measures comes with the data on a strategy page.
    await expect(page.locator('#workspace-content .ui-page-tabs').first()).toBeVisible();
    return page.evaluate(() => {
      const content = document.querySelector('#workspace-content');
      const token = name => { const probe = content.appendChild(document.createElement('div')); probe.style.cssText = `position:absolute;width:var(${name})`; const px = probe.getBoundingClientRect().width; probe.remove(); return px; };
      const left = content.getBoundingClientRect().left;
      const header = document.querySelector('.workspace-header').getBoundingClientRect();
      const card = content.querySelector('.ui-page-tabs').getBoundingClientRect();
      const title = document.querySelector('.ui-page-header h1')?.getBoundingClientRect();
      const shown = title && title.width > 1;
      return { gutter: token('--space-gutter'), padTop: token('--page-pad-top'), card: Math.round(card.left - left), title: shown ? Math.round(title.left - left) : null, top: shown ? title.top - header.bottom : null };
    });
  };
  const scan = await frame('/strategies/scan', page.getByRole('table', { name: '中短线 Scan' }));
  expect(scan.card).toBeGreaterThanOrEqual(scan.gutter);
  for (const path of ['/strategies', '/strategies/c41-core-v2']) {
    const own = await frame(path, page.getByRole('heading', { level: 1 }));
    expect(own.title, path).toBe(own.card);
    expect(own.card, path).toBe(scan.card);
    expect(own.card, path).toBeGreaterThanOrEqual(own.gutter);
    expect(own.top, path).toBeGreaterThanOrEqual(own.padTop - 1);
  }
});

// Under 600 px the list drops the author column, so its four columns fit without a sideways scroll.
for (const width of [375, 390]) test(`${width}px: 策略列表四列放得下，不横向滚动`, async ({ page }) => {
  await page.setViewportSize({ width, height: 844 });
  await setup(page);
  await page.goto(`${BASE}/strategies`);
  await expect(libraryRow(page, 'C41 Core Strategy v2')).toBeVisible();
  const region = page.getByRole('region', { name: '策略列表' });
  expect(await region.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  const headers = region.getByRole('columnheader');
  await expect(headers).toHaveText(['名称', '周期', '持仓', '最近 K 线 ET']);
  for (const box of await headers.evaluateAll(cells => cells.map(cell => cell.getBoundingClientRect().toJSON()))) {
    expect(box.left, JSON.stringify(box)).toBeGreaterThanOrEqual(0);
    expect(box.right, JSON.stringify(box)).toBeLessThanOrEqual(width);
  }
});

// At 390 each signal is two lines (symbol, side, reference price; time, status, stop, target): the box has nothing to
// its right, so it carries no data-more-end and no fade, and every figure keeps its own label.
test('390px: 信号两行显示，不横向滚动', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await setup(page);
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  await expect(signal(page, 'NVDA')).toBeVisible();
  const region = page.getByRole('region', { name: '信号表' });
  const state = await region.evaluate(el => ({ more: el.hasAttribute('data-more-end'), mask: getComputedStyle(el).maskImage, scrolls: el.scrollWidth > el.clientWidth }));
  expect(state).toEqual({ more: false, mask: 'none', scrolls: false });
  const nvda = signal(page, 'NVDA');
  for (const text of ['NVDA', '多', '11-11 14:30', '141.35', '138.90', '145.03', '持仓']) await expect(nvda.getByText(text, { exact: true })).toBeVisible();
  // The second line (time, status, stop, target) starts under the first (symbol, side, reference price).
  const lines = await nvda.locator('td').evaluateAll(cells => cells.map(td => td.getBoundingClientRect().toJSON()));
  const firstBottom = Math.max(...[0, 1, 3].map(index => lines[index].bottom));
  for (const index of [2, 4, 5, 6]) expect(lines[index].top, String(index)).toBeGreaterThanOrEqual(firstBottom - 1);
});

test('规则卷起时带展开标记，点击和回车都能切换，键盘聚焦有焦点环', async ({ page }) => {
  await setup(page);
  await page.goto(`${BASE}/strategies/c41-core-v2`);
  const rules = page.locator('.strategy-inspector details').filter({ has: page.locator('summary', { hasText: '规则' }) });
  const summary = rules.locator('summary');
  const marker = summary.locator('svg');
  await expect(rules).not.toHaveAttribute('open', '');
  await expect(marker).toBeVisible();
  await summary.click();
  await expect(rules).toHaveAttribute('open', '');
  await expect(marker).toHaveCSS('transform', /^matrix\(-1,/);
  await summary.click();
  await expect(rules).not.toHaveAttribute('open', '');
  // Reached by Tab, so the focus ring is the keyboard one.
  await tabTo(page, summary);
  await page.keyboard.press('Enter');
  await expect(rules).toHaveAttribute('open', '');
  await expect(summary).toHaveCSS('outline-style', 'solid');
});

test('列表静默刷新：切回前台后显示新数据，不重载；内容没变时行元素不动', async ({ page }) => {
  let answer;
  const calls = await setup(page, { list: () => answer });
  await page.goto(`${BASE}/strategies`);
  const c41 = libraryRow(page, 'C41 Core Strategy v2');
  await expect(c41).toBeVisible();
  const hide = hidden => page.evaluate(hidden => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => (hidden ? 'hidden' : 'visible') });
    document.dispatchEvent(new Event('visibilitychange'));
  }, hidden);
  await page.evaluate(() => {
    window.__marker = 'same-document';
    window.__busy = false;
    window.__mutations = 0;
    document.querySelector('tr:has(a[href="/strategies/c41-core-v2"])').__probe = 1;
    new MutationObserver(() => { if (document.querySelector('[aria-busy="true"]')) window.__busy = true; })
      .observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['aria-busy'] });
    new MutationObserver(records => { window.__mutations += records.length; }).observe(document.querySelector('table'), { subtree: true, childList: true, attributes: true, characterData: true });
  });

  // Same payload: the request happens, the DOM does not move.
  const same = calls.list;
  await hide(true);
  await hide(false);
  await expect.poll(() => calls.list).toBeGreaterThan(same);
  await page.waitForTimeout(300);
  expect(await page.evaluate(() => ({ mutations: window.__mutations, probe: document.querySelector('tr:has(a[href="/strategies/c41-core-v2"])').__probe }))).toEqual({ mutations: 0, probe: 1 });

  // Changed payload: the timeframe cell updates in place.
  answer = { json: { strategies: [{ ...STRATEGIES[0], timeframe: '1h' }, ...STRATEGIES.slice(1)], canImport: false } };
  await hide(true);
  await hide(false);
  await expect.poll(async () => (await cells(c41))[1]).toBe('1h');
  expect(await page.evaluate(() => ({ marker: window.__marker, busy: window.__busy }))).toEqual({ marker: 'same-document', busy: false });
});
