const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');
const { SCAN, mockScan } = require('./helpers/scan-fixture');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

// Catch-all first: Playwright tries the last registered route first, so the scan fixture wins for /api/scan.
async function setup(page, { theme = 'light', signedIn = true, respond } = {}) {
  await page.addInitScript(theme => {
    localStorage.setItem('ab-theme-v2', theme);
    localStorage.setItem('ab-lang', 'zh');
    localStorage.setItem('ab-engine', 'false');
  }, theme);
  await mockAccount(page, { signedIn });
  await page.context().route('**/*', route => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  return mockScan(page, respond);
}
const table = page => page.getByRole('table', { name: '中短线 Scan' });
async function open(page, path = '/strategies/scan') {
  await page.goto(`${BASE}${path}`);
  await expect(table(page)).toBeVisible();
}
const row = (page, ticker) => page.locator(`.scan-row-body[data-ticker="${ticker}"]`);
const detailOf = async (page, ticker) => page.locator(`[id="${await row(page, ticker).getByRole('button').getAttribute('aria-controls')}"]`);
// StrictMode mounts twice in dev, so a page load can ask twice for the same date; compare distinct steps.
const steps = dates => dates.filter((date, index) => index === 0 || date !== dates[index - 1]);
// The row button's ::after covers the row, so a click anywhere on it lands on the button; Playwright's own click
// would report the overlay as intercepting, so click by coordinates the way a pointer does.
async function clickRow(page, ticker) {
  const box = await row(page, ticker).locator('.c-lad').boundingBox();
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
}

test('Scan 骨架屏在请求仍未完成时停止扫光，减少动态效果时保持静止', async ({ page }) => {
  await setup(page);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  let releaseScan;
  const holdScan = new Promise(resolve => { releaseScan = resolve; });
  await page.route('**/api/scan*', async route => {
    await holdScan;
    await route.fallback();
  });
  const loading = page.locator('.scan-list[aria-busy="true"]');
  const skeleton = loading.locator('.scan-row-skeleton');
  const sweeps = () => loading.evaluate(node => node.getAnimations({ subtree: true })
    .filter(animation => animation instanceof CSSAnimation)
    .map(animation => animation.effect.getComputedTiming().iterations));
  try {
    await page.goto('/strategies/scan');
    await expect(skeleton).toHaveCount(5);
    expect(await sweeps()).toEqual(Array(20).fill(1));
    await expect.poll(sweeps, { timeout: 3000 }).toEqual([]);
    await expect(skeleton.first()).toBeVisible();

    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.reload();
    await expect(skeleton).toHaveCount(5);
    expect(await sweeps()).toEqual([]);
  } finally {
    releaseScan();
  }
  await expect(table(page)).toBeVisible();
  await expect(loading).toHaveCount(0);
});

test('两组按动量与回踩分组，组名带最长持有日，不出现 Setup 字样', async ({ page }) => {
  await setup(page);
  await open(page);
  await expect(page.locator('.scan-group')).toHaveText([/^动量最长 5 日$/, /^回踩最长 15 日$/]);
  await expect(page.locator('.scan-row-body')).toHaveCount(10);
  expect(await page.locator('.scan-row-body').evaluateAll(rows => rows.map(r => r.dataset.ticker))).toEqual(['JOBY', 'TTEK', 'RIOT', 'PATH', 'GRAB', 'GOOGL', 'SOUN', 'CSCO', 'TJX', 'WMT']);
  await expect(page.locator('.scan-page')).not.toContainText(/Setup/i);
  await expect(page.locator('.scan-row-head [role="columnheader"]')).toHaveText(['标的', '涨幅', '量比', '价位止损目标入场', '股数', '质量', /^点评/]);
  await expect(row(page, 'PATH').locator('.ui-badge')).toHaveText(['财报']);
  await expect(row(page, 'PATH').getByRole('img', { name: '2 个来源', exact: true })).toHaveCount(0);
  await expect(row(page, 'RIOT').locator('.ui-badge')).toHaveText(['止损宽']);
  await expect(row(page, 'RIOT').locator('.ui-badge')).toHaveAttribute('data-tone', 'warn');
  await expect(row(page, 'WMT').locator('.ui-badge')).toHaveText(['财报']);
  await expect(row(page, 'GOOGL').locator('.ui-badge')).toHaveText(['财报', '分钟线']);
  await expect(row(page, 'TTEK').locator('.c-chg')).toHaveText('▲ +5.8%');
  await expect(row(page, 'TTEK').locator('.c-rv')).toHaveText('3.4×');
  await expect(row(page, 'TTEK').getByRole('img', { name: '质量 高' })).toBeVisible();
  await expect(row(page, 'RIOT').getByRole('img', { name: '质量 低' })).toBeVisible();
  await expect(row(page, 'TTEK').getByRole('link', { name: 'TTEK' })).toHaveAttribute('href', '/desk?symbol=TTEK');
  const footer = page.getByRole('region', { name: '离场', exact: true });
  await expect(footer.locator('li')).toHaveCount(3);
  await expect(footer.locator('li').nth(2)).toHaveText('每笔风险 ≤ 账户 1%，股数 = 账户 × 1% ÷ R，不超过账户 ÷ 入场价');
  await expect(footer).toContainText('已排除 2 只锁价股：HES、CTLT');
  await expect(footer).toContainText('行情延迟 15 分钟');
  await expect(footer).not.toContainText('期权流 Scan 未启用');
  await expect(footer).toContainText('非投资建议');
});

test('TTEK 价位条上印出止损、目标与入场，读屏名称列出五个价位', async ({ page }) => {
  await setup(page);
  await open(page);
  const ladder = row(page, 'TTEK').getByRole('img', { name: /^止损/ });
  await expect(ladder).toHaveAccessibleName('止损 38.49，入场 40.37，不追价 41.58，目标 44.13，现价 40.12');
  await expect(ladder.locator('.scan-lb')).toHaveText(['38.49', '44.13', '40.37']);
  await expect(row(page, 'GRAB').locator('.scan-lb')).toHaveText(['4.670', '5.390', '4.910']);
  // One axis for every row: the entry tick sits at the same x in each row, and a wider R% draws a longer hatched bar.
  const axes = await page.locator('.scan-row-body .scan-axis').evaluateAll(els => els.map(el => Math.round(el.getBoundingClientRect().x)));
  expect(new Set(axes).size).toBe(1);
  const risk = async ticker => (await row(page, ticker).locator('.scan-risk').boundingBox()).width;
  expect(await risk('RIOT')).toBeGreaterThan(await risk('TTEK'));
  // A 12 % R runs past both axis ends: each end gets a break cap and the name says so.
  await expect(row(page, 'SOUN').getByRole('img', { name: /^止损/ })).toHaveAccessibleName('止损 9.07（超出刻度），入场 10.31，不追价 10.84，目标 12.79（超出刻度），现价 10.18');
  await expect(row(page, 'SOUN').locator('.scan-cut')).toHaveCount(2);
  await expect(row(page, 'TTEK').locator('.scan-cut')).toHaveCount(0);
});

test('点击整行展开全部字段，再按 Enter 收起；只有一层', async ({ page }) => {
  await setup(page);
  await open(page);
  const toggle = row(page, 'TTEK').getByRole('button', { name: 'TTEK 详情' });
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await clickRow(page, 'TTEK');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  const detail = await detailOf(page, 'TTEK');
  await expect(detail).toBeVisible();
  const pairs = await detail.locator('dl > div').evaluateAll(items => items.map(item => `${item.querySelector('dt').textContent}=${item.querySelector('dd').textContent}`));
  expect(pairs).toEqual(['现价=40.12', '入场=40.37', '不追价=41.58', '止损=38.49', 'R=1.88 (4.66%)', '目标 1=44.13', '最长持有=5 日']);
  await expect(detail.locator('p')).toHaveAttribute('lang', 'zh-CN');
  await expect(detail).toContainText('跳空后全天站稳 VWAP');
  await toggle.focus();
  await page.keyboard.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(detail).toBeHidden();

  await clickRow(page, 'PATH');
  const path = await detailOf(page, 'PATH');
  await expect(path).not.toContainText('来源');
  await expect(path).toContainText('催化财报在 7 天内');
  await expect(path.locator('dd[lang="zh-CN"]')).toHaveText(['财报在 7 天内']);
  await clickRow(page, 'RIOT');
  await expect(await detailOf(page, 'RIOT')).toContainText('风险止损距离超过 8%');
});

test('输入账户规模后股数 = 账户 × 1% ÷ R，刷新后仍记得', async ({ page }) => {
  await setup(page);
  await open(page);
  await expect(row(page, 'TTEK').locator('.c-sh')).toHaveText('—');
  const account = page.getByRole('textbox', { name: '账户 $' });
  await expect(account).toHaveAttribute('inputmode', 'numeric');
  await account.fill('25000');
  await expect(row(page, 'TTEK').locator('.c-sh')).toHaveText('132');
  await expect(row(page, 'JOBY').locator('.c-sh')).toHaveText('320');
  await page.reload();
  await expect(account).toHaveValue('25000');
  await expect(row(page, 'TTEK').locator('.c-sh')).toHaveText('132');
  await clickRow(page, 'TTEK');
  await expect(await detailOf(page, 'TTEK')).toContainText('股数132');
  // Whole dollars: the decimal part is cut, spaces and thousands commas go, at most 12 digits stay.
  await expect(account).toHaveAttribute('maxlength', '12');
  await account.fill('10000.00');
  await expect(account).toHaveValue('10000');
  await expect(row(page, 'TTEK').locator('.c-sh')).toHaveText('53');
  await account.fill('25,000');
  await expect(account).toHaveValue('25000');
  await account.fill('1234567890123');
  await expect(account).toHaveValue('123456789012');
  await account.fill('');
  await expect(row(page, 'TTEK').locator('.c-sh')).toHaveText('—');
});

test('日期步进写入 ?date= 并按该日重新请求，两端按钮禁用', async ({ page }) => {
  const dates = await setup(page);
  // The account size never leaves the browser: /api/scan only ever carries `date`.
  const queryKeys = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === '/api/scan') for (const [key] of url.searchParams) queryKeys.push(key);
  });
  await open(page);
  await page.getByRole('textbox', { name: '账户 $' }).fill('25000');
  const prev = page.getByRole('button', { name: '前一日' });
  const next = page.getByRole('button', { name: '后一日' });
  const label = page.locator('.scan-step-date');
  await expect(label).toHaveText('11/11定稿');
  await expect(next).toBeDisabled();
  expect(steps(dates)).toEqual([null]);
  await prev.click();
  await expect(page).toHaveURL(`${BASE}/strategies/scan?date=2026-11-10`);
  await expect(label).toHaveText('11/10定稿');
  await expect.poll(() => dates.at(-1)).toBe('2026-11-10');
  await prev.click();
  await expect(page).toHaveURL(`${BASE}/strategies/scan?date=2026-11-07`);
  await expect(label).toHaveText('11/7定稿');
  await expect(prev).toBeDisabled();
  await next.click();
  await expect(page).toHaveURL(`${BASE}/strategies/scan?date=2026-11-10`);
  await expect(label).toHaveText('11/10定稿');
  await expect.poll(() => steps(dates)).toEqual([null, '2026-11-10', '2026-11-07', '2026-11-10']);
  expect(queryKeys.length).toBeGreaterThan(0);
  expect(queryKeys.every(key => key === 'date')).toBe(true);
});

test('无效 ?date 不发给接口并从地址移除；未收录的日期显示实际返回的最近一日', async ({ page }) => {
  const dates = await setup(page);
  const label = page.locator('.scan-step-date');
  await page.goto(`${BASE}/strategies/scan?date=abc`);
  await expect(table(page)).toBeVisible();
  await expect(page).toHaveURL(`${BASE}/strategies/scan`);
  await expect(label).toHaveText('11/11定稿');
  expect(dates.every(date => date === null)).toBe(true);

  dates.length = 0;
  // 11/8 is a Sunday: the API serves 11/7, the label and the URL follow the served date, and 11/7 is not asked again.
  await page.goto(`${BASE}/strategies/scan?date=2026-11-08`);
  await expect(label).toHaveText('11/7定稿');
  await expect(page).toHaveURL(`${BASE}/strategies/scan?date=2026-11-07`);
  await expect(page.getByRole('button', { name: '前一日' })).toBeDisabled();
  await expect(page.getByRole('button', { name: '后一日' })).toBeEnabled();
  expect(steps(dates)).toEqual(['2026-11-08']);
  await page.getByRole('button', { name: '后一日' }).click();
  await expect(page).toHaveURL(`${BASE}/strategies/scan?date=2026-11-10`);
  await expect(label).toHaveText('11/10定稿');
});

test('未知的标记代码可见，策略来源不显示', async ({ page }) => {
  const odd = { ...SCAN.candidates[1], sources: ['momentum', 'new_source'], flags: ['new_flag', 'wide_stop'] };
  await setup(page, { respond: () => ({ json: { ...SCAN, candidates: [odd] } }) });
  await open(page);
  const badges = row(page, 'TTEK').locator('.ui-badge');
  await expect(badges).toHaveText(['new_flag', '止损宽']);
  await expect(badges.first()).not.toHaveAttribute('data-tone', /./);
  await clickRow(page, 'TTEK');
  await expect(await detailOf(page, 'TTEK')).not.toContainText('new_source');
});

test('未开放（unavailable 或 404）显示空状态，不报错', async ({ page }) => {
  let answer = { json: { status: 'unavailable' } };
  await setup(page, { respond: () => answer });
  await page.goto(`${BASE}/strategies/scan`);
  await expect(page.getByRole('status').filter({ hasText: 'Scan 暂未开放' })).toBeVisible();
  await expect(page.locator('.scan-page [role="alert"]')).toHaveCount(0);
  await expect(table(page)).toHaveCount(0);
  answer = { status: 503, json: { status: 'unavailable', error: 'scan unavailable' } };
  await page.reload();
  await expect(page.getByRole('status').filter({ hasText: 'Scan 暂未开放' })).toBeVisible();
  answer = { status: 404, json: { error: 'not found' } };
  await page.reload();
  await expect(page.getByRole('status').filter({ hasText: 'Scan 暂未开放' })).toBeVisible();
  await expect(page.locator('.scan-page [role="alert"]')).toHaveCount(0);
});

test('加载失败显示错误与重试，重试后出表；空候选显示空状态', async ({ page }) => {
  let answer = { status: 500, json: { error: 'boom' } };
  await setup(page, { respond: () => answer });
  await page.goto(`${BASE}/strategies/scan`);
  const alert = page.getByRole('alert').filter({ hasText: 'Scan 加载失败' });
  await expect(alert).toBeVisible();
  // More locked names than the capped list holds: the count comes from excludedCounts.
  answer = { json: { ...SCAN, candidates: [], excludedCounts: { locked: 51 } } };
  await alert.getByRole('button', { name: '重试' }).click();
  await expect(page.getByRole('status').filter({ hasText: '当日没有候选' })).toBeVisible();
  const footer = page.getByRole('region', { name: '离场', exact: true });
  await expect(footer).toContainText('非投资建议');
  await expect(footer).toContainText('已排除 51 只锁价股：HES、CTLT');
});

test('未登录不请求 Scan，显示登录入口', async ({ page }) => {
  const dates = await setup(page, { signedIn: false });
  await page.goto(`${BASE}/strategies/scan`);
  const login = page.getByRole('status').filter({ hasText: '登录后查看 Scan' });
  await expect(page.locator('.login-bypass').or(login).first()).toBeVisible();
  if (await page.locator('.login-bypass').isVisible()) await page.locator('.login-bypass').click();
  await expect(login.getByRole('button', { name: '登录' })).toBeVisible();
  expect(dates).toEqual([]);
});

test('kairo-high 点评档位是普通标签，kairo-low 是打开档位弹窗的按钮', async ({ page }) => {
  let model = 'kairo-high';
  await setup(page, { respond: () => ({ json: { ...SCAN, commentModel: model } }) });
  await open(page);
  const head = page.locator('.scan-row-head .c-note');
  await expect(head.locator('.ui-badge')).toHaveText('kairo-high');
  await expect(head.locator('.ui-badge')).toHaveAttribute('data-tone', 'accent');
  await expect(head.getByRole('button')).toHaveCount(0);
  model = 'kairo-low';
  await page.reload();
  const upgrade = head.getByRole('button', { name: 'kairo-low，升级到 kairo-high', exact: true });
  await expect(upgrade).toHaveText('kairo-low');
  await upgrade.click();
  await expect(page.getByRole('dialog', { name: '订阅' })).toBeVisible();
  model = null;
  await page.goto(`${BASE}/strategies/scan`);
  await expect(table(page)).toBeVisible();
  await expect(head.locator('.ui-badge')).toHaveCount(0);
});

test('首页策略区块列出前 5 行、免责声明与全部链接，没有档位标签', async ({ page }) => {
  await setup(page, { respond: () => ({ json: { ...SCAN, commentModel: 'kairo-low' } }) });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/`);
  const block = page.getByRole('region', { name: '策略', exact: true });
  // The block mounts once the account resolves on a cold home page; give that its own wait before the rows, as open() does.
  await expect(block).toBeVisible();
  await expect(block.locator('.scan-row-body')).toHaveCount(5);
  await expect(block.locator('.scan-row-head [role="columnheader"]')).toHaveText(['标的', '涨幅', '量比', '价位止损目标入场', '质量']);
  await expect(block).toContainText('非投资建议');
  await expect(block.locator('.ui-badge').filter({ hasText: /kairo/ })).toHaveCount(0);
  await block.getByRole('link', { name: '全部', exact: true }).click();
  await expect(page).toHaveURL(`${BASE}/strategies/scan`);
  await expect(table(page)).toBeVisible();
});

test('首页：未开放时整个区块不出现；加载失败在区块内显示错误，重试后出表', async ({ page }) => {
  let answer = { json: { status: 'unavailable' } };
  const dates = await setup(page, { respond: () => answer });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/`);
  await expect.poll(() => dates.length).toBeGreaterThan(0);
  await expect(page.locator('.mh-strategies')).toBeHidden();
  await expect(page.getByText('Scan 暂未开放')).toHaveCount(0);

  answer = { status: 500, json: { error: 'boom' } };
  await page.reload();
  const block = page.getByRole('region', { name: '策略', exact: true });
  const alert = block.getByRole('alert').filter({ hasText: 'Scan 加载失败' });
  await expect(alert).toBeVisible();
  answer = { json: SCAN };
  await alert.getByRole('button', { name: '重试' }).click();
  await expect(block.locator('.scan-row-body')).toHaveCount(5);
});

for (const theme of ['light', 'dark']) for (const width of [1440, 390]) {
  test(`${width}px ${theme}: 无横向滚动，价位标签与现价点互不重叠`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await setup(page, { theme });
    await open(page);
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    const collisions = await page.locator('.scan-row-body .scan-lad').evaluateAll(ladders => ladders.flatMap(ladder => {
      const boxes = [...ladder.querySelectorAll('.scan-lb, .scan-px')].map(el => ({ name: el.className, box: el.getBoundingClientRect() }));
      const hits = [];
      for (let i = 0; i < boxes.length; i++) for (let j = i + 1; j < boxes.length; j++) {
        const a = boxes[i].box, b = boxes[j].box;
        if (a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom) hits.push(`${ladder.closest('[data-ticker]').dataset.ticker}: ${boxes[i].name} × ${boxes[j].name}`);
      }
      return hits;
    }));
    expect(collisions).toEqual([]);
    // The ticker and its badges wrap inside their cell: none overlaps another, the quality, change or RVOL cell.
    const tickerHits = await page.locator('.scan-row-body').evaluateAll(rows => rows.flatMap(row => {
      const own = [...row.querySelectorAll('.c-tk > *')].map(el => ({ name: el.textContent, box: el.getBoundingClientRect() }));
      const cells = [...row.querySelectorAll('.c-q, .c-chg, .c-rv')].map(el => ({ name: el.className, box: el.getBoundingClientRect() }));
      const overlap = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
      const hits = [];
      own.forEach((a, i) => {
        for (const b of [...own.slice(i + 1), ...cells]) if (overlap(a.box, b.box)) hits.push(`${row.dataset.ticker}: ${a.name} × ${b.name}`);
      });
      return hits;
    }));
    expect(tickerHits).toEqual([]);
    // Every ladder label stays inside the table.
    const bounds = await table(page).boundingBox();
    for (const box of await page.locator('.scan-row-body .scan-lb').evaluateAll(els => els.map(el => el.getBoundingClientRect().toJSON()))) {
      expect(box.left).toBeGreaterThanOrEqual(bounds.x - 1);
      expect(box.right).toBeLessThanOrEqual(bounds.x + bounds.width + 1);
    }
  });
}

// Phones drop the comment column, and each comment opens with its row, so the head keeps 点评 and its tier.
test('390px: 点评列收起时表头仍标点评档位，展开行可读到点评', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await setup(page);
  await open(page);
  const head = page.locator('.scan-row-head .c-note');
  await expect(head).toBeVisible();
  await expect(head).toContainText('点评');
  await expect(head.locator('.ui-badge')).toHaveText('kairo-high');
  await expect(row(page, 'TTEK').locator('.c-note')).toBeHidden();
  await clickRow(page, 'TTEK');
  await expect((await detailOf(page, 'TTEK')).locator('p')).toHaveText('跳空后全天站稳 VWAP，回调幅度小，结构干净。');
});

// Hides or shows the tab the way the browser does: the two getters plus a visibilitychange event.
const setHidden = (page, hidden) => page.evaluate(hidden => {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => (hidden ? 'hidden' : 'visible') });
  document.dispatchEvent(new Event('visibilitychange'));
}, hidden);
// Flags `window.__busy` the moment any element reports aria-busy="true" (the loading skeleton's wrapper).
const watchBusy = page => page.evaluate(() => {
  window.__busy = false;
  new MutationObserver(() => { if (document.querySelector('[aria-busy="true"]')) window.__busy = true; })
    .observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['aria-busy'] });
});
const INTRADAY = { ...SCAN, phase: 'intraday' };
const SHORT = { ...SCAN, candidates: SCAN.candidates.slice(0, 3) };

test('切回前台后静默刷新：盘中换成定稿，不重载、不出骨架；隐藏期间不请求，过一分钟也不请求', async ({ page }) => {
  await page.clock.install();
  let answer = { json: INTRADAY };
  const dates = await setup(page, { respond: () => answer });
  await open(page);
  const label = page.locator('.scan-step-date');
  await expect(label).toHaveText('11/11盘中');
  await expect(page.locator('.scan-row-body')).toHaveCount(10);
  await watchBusy(page);
  await page.evaluate(() => { window.__marker = 'same-document'; });

  await setHidden(page, true);
  answer = { json: SHORT };
  const hiddenCount = dates.length;
  await page.clock.runFor(120_000);
  await page.waitForTimeout(300);
  expect(dates.length).toBe(hiddenCount);
  await expect(label).toHaveText('11/11盘中');

  await setHidden(page, false);
  await expect(label).toHaveText('11/11定稿');
  await expect(page.locator('.scan-row-body')).toHaveCount(3);
  expect(dates.length).toBeGreaterThan(hiddenCount);
  expect(await page.evaluate(() => ({ marker: window.__marker, busy: window.__busy }))).toEqual({ marker: 'same-document', busy: false });
});

test('页面一直可见时每分钟刷新一次：时钟走满 60 秒后显示新的一版', async ({ page }) => {
  await page.clock.install();
  let answer = { json: SCAN };
  const dates = await setup(page, { respond: () => answer });
  await open(page);
  await expect(page.locator('.scan-row-body')).toHaveCount(10);
  await watchBusy(page);
  const before = dates.length;
  await page.clock.runFor(30_000);
  await page.waitForTimeout(200);
  expect(dates.length).toBe(before);
  answer = { json: SHORT };
  await page.clock.runFor(30_000);
  await expect(page.locator('.scan-row-body')).toHaveCount(3);
  expect(await page.evaluate(() => window.__busy)).toBe(false);
});

test('内容没变的刷新不动 DOM：行元素保留，没有节点变动，滚动位置不变', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 500 });
  const dates = await setup(page);
  await open(page);
  await expect(page.locator('.scan-row-body')).toHaveCount(10);
  const scrolled = await page.evaluate(() => {
    const isScroller = el => /(auto|scroll)/.test(getComputedStyle(el).overflowY) && el.scrollHeight > el.clientHeight;
    let scroller = document.scrollingElement;
    for (let el = document.querySelector('.scan-page'); el; el = el.parentElement) if (isScroller(el)) { scroller = el; break; }
    window.__scroller = scroller;
    scroller.scrollTop = 120;
    document.querySelector('.scan-row-body[data-ticker="JOBY"]').__probe = 1;
    window.__mutations = 0;
    new MutationObserver(records => { window.__mutations += records.length; }).observe(document.querySelector('.scan-page'), { subtree: true, childList: true, attributes: true, characterData: true });
    return scroller.scrollTop;
  });
  expect(scrolled).toBeGreaterThan(0);
  const before = dates.length;
  const refetched = page.waitForResponse(response => new URL(response.url()).pathname === '/api/scan');
  await setHidden(page, true);
  await setHidden(page, false);
  await refetched;
  await expect.poll(() => dates.length).toBeGreaterThan(before);
  // The response has arrived; give React a real moment to (not) commit.
  await page.waitForTimeout(300);
  expect(await page.evaluate(() => ({
    mutations: window.__mutations,
    probe: document.querySelector('.scan-row-body[data-ticker="JOBY"]').__probe,
    scroll: window.__scroller.scrollTop,
  }))).toEqual({ mutations: 0, probe: 1, scroll: scrolled });
});

test('指定 ?date= 的页面：同一日从盘中到定稿，刷新后标签显示定稿', async ({ page }) => {
  await page.clock.install();
  let phase = 'intraday';
  const dates = await setup(page, { respond: url => ({ json: { ...SCAN, date: url.searchParams.get('date') ?? SCAN.date, phase } }) });
  await open(page, '/strategies/scan?date=2026-11-10');
  const label = page.locator('.scan-step-date');
  await expect(label).toHaveText('11/10盘中');
  const before = dates.length;
  phase = 'final';
  await page.clock.runFor(60_000);
  await expect(label).toHaveText('11/10定稿');
  await expect(page).toHaveURL(`${BASE}/strategies/scan?date=2026-11-10`);
  expect(dates.length).toBeGreaterThan(before);
  expect(dates.at(-1)).toBe('2026-11-10');
});
