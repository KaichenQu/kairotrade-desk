const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { mockAccount } = require('./helpers/account');
const { mockCompanyLogos } = require('./helpers/company-logo');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

test.beforeEach(async ({ page }) => {
  await mockPreviewAccount(page);
  await page.addInitScript(() => {
    localStorage.setItem('ab-lang', 'zh');
    localStorage.setItem('ab-theme', 'light');
    localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:NVDA', 'NASDAQ:AAPL']));
  });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.route('**/api/quotes?*', route => route.fulfill({ json: {
    quotes: {
      SPY: { price: 500, prevClose: 495, changePct: 1.01 },
      QQQ: { price: 400, prevClose: 402, changePct: -0.50 },
      DIA: { price: 380, prevClose: 380, changePct: 0 },
      'MES=F': { price: 5900, prevClose: 5880, changePct: 0.34 },
      'MNQ=F': { price: 22000, prevClose: 22100, changePct: -0.45 },
      NVDA: { price: 130, prevClose: 129, changePct: 0.78 },
      AAPL: { price: 220, prevClose: 221, changePct: -0.45 },
    },
  } }));
});

async function openTape(page, path = '/', count = 7) {
  await page.goto(`${BASE}${path}`);
  const bypass = page.locator('button.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  // The shell header owns the tape on / and /research, as a second header row at every width.
  const tape = page.locator('.workspace-header').getByRole('region', { name: '行情跑马灯' });
  await expect(tape).toBeVisible();
  await expect(tape.locator('.ticker-tape-cycle').first().locator('.ticker-tape-item')).toHaveCount(count);
  return tape;
}

test('每项显示价格和带符号涨跌，有官方标志才显示标志，期货不用字母占位', async ({ page }) => {
  await mockCompanyLogos(page, ['SPY', 'QQQ']);
  const tape = await openTape(page);
  const cycle = tape.locator('.ticker-tape-cycle').first();
  await expect(cycle.locator('[data-symbol="SPY"] .ticker-tape-price')).toHaveText('500.00');
  await expect(cycle.locator('[data-symbol="SPY"] .ticker-tape-change')).toHaveText('+1.01%');
  await expect(cycle.locator('[data-symbol="QQQ"] .ticker-tape-change')).toHaveText('−0.50%');
  await expect(cycle.locator('[data-symbol="DIA"] .ticker-tape-change')).toHaveText('0.00%');
  await expect(cycle.locator('[data-symbol="MES"] .ticker-tape-price')).toHaveText('5,900.00');
  await expect(cycle.locator('[data-symbol="SPY"] .wl-company-logo img')).toHaveCount(1);
  await expect(cycle.locator('[data-symbol="MES"] .wl-company-logo')).toHaveCount(0);
});

// Synthetic image marks sit on the light logo plate in dark; light keeps the bare logo.
// Width comes from layout: the tape's moving transform leaves sub-pixel noise in getBoundingClientRect.
const logoStyle = (logo) => logo.evaluate(el => { const style = getComputedStyle(el); return { background: style.backgroundColor, radius: style.borderTopLeftRadius, width: el.offsetWidth }; });
const plateToken = (page) => page.evaluate(() => {
  const probe = document.body.appendChild(document.createElement('div'));
  probe.style.cssText = 'background: var(--logo-plate); border-radius: var(--logo-plate-radius)';
  const style = getComputedStyle(probe);
  const plate = { background: style.backgroundColor, radius: style.borderTopLeftRadius };
  probe.remove();
  return plate;
});
for (const theme of ['dark', 'light']) test(`${theme === 'dark' ? '深色' : '浅色'}主题下 SPY、QQQ 的标志${theme === 'dark' ? '放在浅色底板上' : '保持透明底'}`, async ({ page }) => {
  await mockCompanyLogos(page, ['SPY', 'QQQ']);
  await page.addInitScript(theme => localStorage.setItem('ab-theme-v2', theme), theme);
  const tape = await openTape(page);
  await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
  const plate = await plateToken(page);
  for (const symbol of ['SPY', 'QQQ']) {
    const logo = tape.locator('.ticker-tape-cycle').first().locator(`[data-symbol="${symbol}"] .wl-company-logo`);
    await expect(logo.locator('img')).toBeVisible();
    const style = await logoStyle(logo);
    expect(style.width).toBe(20);
    if (theme === 'dark') {
      expect(plate.background).not.toBe('rgba(0, 0, 0, 0)');
      expect(style).toEqual({ ...plate, width: 20 });
    } else expect(style.background).toBe('rgba(0, 0, 0, 0)');
  }
});

const trackX = (track) => track.evaluate(element => new DOMMatrix(getComputedStyle(element).transform).m41);
// Run time over the track's own --tape-duration, read together: the base follows the cycle width, which can still grow
// as logos arrive, so two separate samples may come from two widths.
const slowdown = (track) => track.evaluate(element => {
  const style = getComputedStyle(element);
  return parseFloat(style.animationDuration) / parseFloat(style.getPropertyValue('--tape-duration'));
});

for (const mode of ['no-preference', 'reduce']) {
  test(`行情持续滚动，悬停继续，键盘聚焦暂停（${mode}）`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: mode });
    const tape = await openTape(page);
    await expect(tape.getByRole('button', { name: '暂停行情' })).toHaveCount(0);
    await expect(tape.getByRole('button', { name: '下一组行情' })).toHaveCount(0);
    const track = tape.locator('.ticker-tape-track');
    await expect(track).toHaveCSS('animation-play-state', 'running');
    await expect(tape.locator('.ticker-tape-viewport')).not.toHaveCSS('overflow-x', /auto|scroll/);
    const before = await trackX(track);
    await expect.poll(() => trackX(track)).not.toBe(before);
    await tape.locator('.ticker-tape-viewport').hover();
    await expect(track).toHaveCSS('animation-play-state', 'running');
    const hovered = await trackX(track);
    await expect.poll(() => trackX(track)).not.toBe(hovered);
    const viewport = tape.locator('.ticker-tape-viewport');
    // A click on a symbol opens the desk now, so this one lands above the items.
    await viewport.click({ position: { x: 1, y: 1 } });
    await expect(track).toHaveCSS('animation-play-state', 'running');
    const clicked = await trackX(track);
    await expect.poll(() => trackX(track)).not.toBe(clicked);
    await page.keyboard.press('Shift+Tab');
    for (let tabs = 0; tabs < 60 && !(await viewport.evaluate(element => element === document.activeElement)); tabs++)
      await page.keyboard.press('Tab');
    await expect(viewport).toBeFocused();
    for (const theme of ['light', 'dark']) {
      await page.evaluate(theme => document.documentElement.dataset.theme = theme, theme);
      await expect(tape).toHaveCSS('outline-style', 'solid');
      await expect(tape).toHaveCSS('outline-width', '2px');
      await expect(tape).toHaveCSS('outline-offset', '-2px');
      await expect(tape).not.toHaveCSS('outline-color', 'rgba(0, 0, 0, 0)');
    }
    await expect(track).toHaveCSS('animation-play-state', 'paused');
    const held = await trackX(track);
    // Reproduce late layout changes: the paused pixel position must survive a wider track.
    await page.evaluate(() => {
      localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NVDA', 'AAPL', 'VERYLONGSYMBOL']));
      window.dispatchEvent(new CustomEvent('kairo-watchlist-change', { detail: 'ab-watchlist-favs:preview' }));
    });
    await expect(tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="VERYLONGSYMBOL"]')).toHaveCount(1);
    await page.waitForTimeout(500);
    expect(await trackX(track)).toBe(held);
    await page.keyboard.press('Tab');
    await expect(track).toHaveCSS('animation-play-state', 'running');
    await expect.poll(() => trackX(track)).not.toBe(held);
  });
}

test('减少动态效果时同样滚动，速度减半，无滚动条，复制的一轮不进入读屏和 Tab 顺序', async ({ page }) => {
  const tape = await openTape(page);
  const track = tape.locator('.ticker-tape-track');
  expect(await slowdown(track)).toBeCloseTo(1, 3);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect.poll(() => slowdown(track)).toBeCloseTo(2, 3);
  await expect(tape.locator('.ticker-tape-cycle[aria-hidden="true"]')).toBeVisible();
  await expect(tape.locator('.ticker-tape-cycle[aria-hidden="true"] :is(a, button, input, [tabindex])')).toHaveCount(0);
});

test('375 像素下减少动态效果也不出现横向滚动条，页面不溢出', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 375, height: 812 });
  const tape = await openTape(page);
  const viewport = tape.locator('.ticker-tape-viewport');
  await expect(viewport).toHaveCSS('overflow-x', 'hidden');
  expect(await viewport.evaluate(element => element.scrollWidth > element.clientWidth)).toBe(true);
  expect(await viewport.evaluate(element => element.offsetHeight - element.clientHeight)).toBe(0);
  await expect(tape.locator('.ticker-tape-track')).not.toHaveCSS('animation-name', 'none');
  for (const width of [375, 320]) {
    await page.setViewportSize({ width, height: 812 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  }
});

test('空自选在宽屏保持完整循环宽度', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const tape = await openTape(page);
  await page.evaluate(() => {
    localStorage.setItem('ab-watchlist-favs:preview', '[]');
    window.dispatchEvent(new CustomEvent('kairo-watchlist-change', { detail: 'ab-watchlist-favs:preview' }));
  });
  await expect(tape.locator('.ticker-tape-cycle').first().locator('.ticker-tape-item')).toHaveCount(5);
  const widths = await tape.evaluate(element => ({
    viewport: element.querySelector('.ticker-tape-viewport').clientWidth,
    cycles: [...element.querySelectorAll('.ticker-tape-cycle')].map(cycle => cycle.offsetWidth),
  }));
  expect(widths.cycles).toHaveLength(2);
  expect(widths.cycles[0]).toBeGreaterThanOrEqual(widths.viewport);
  expect(widths.cycles[1]).toBe(widths.cycles[0]);
  // No saved symbols: the whole watchlist segment is gone, not a label with a lone dash.
  for (const cycle of await tape.locator('.ticker-tape-cycle').all()) {
    await expect(cycle.getByText('自选')).toHaveCount(0);
    await expect(cycle.getByText(/^\s*—\s*$/)).toHaveCount(0);
  }
});

test('游客的跑马灯没有自选标签，也没有孤立的 —', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  // Registered after beforeEach's preview account, so this signed-out account wins for the supabase module.
  await mockAccount(page, { signedIn: false });
  const tape = await openTape(page, '/', 5);
  for (const cycle of await tape.locator('.ticker-tape-cycle').all()) {
    await expect(cycle.getByText('自选')).toHaveCount(0);
    await expect(cycle.getByText(/^\s*—\s*$/)).toHaveCount(0);
  }
});

test('滚动距离保留每轮宽度的小数像素', async ({ page }) => {
  const tape = await openTape(page);
  await tape.locator('.ticker-tape-cycle').evaluateAll(cycles => {
    // The component and this test both read the cycle's rect, which is mapped through the moving translate in float32:
    // two reads at two offsets can differ by ~1e-4 px. A still track gives both reads the same transform.
    cycles[0].parentElement.style.animation = 'none';
    const width = Math.ceil(cycles[0].getBoundingClientRect().width) + 0.375;
    cycles.forEach(cycle => { cycle.style.width = `${width}px`; });
  });
  await expect.poll(() => tape.evaluate(element => {
    const width = element.querySelector('.ticker-tape-cycle').getBoundingClientRect().width;
    const distance = parseFloat(element.querySelector('.ticker-tape-track').style.getPropertyValue('--tape-distance'));
    return { fractional: width % 1 !== 0, matches: Math.abs(width - distance) < 1e-6 };
  })).toEqual({ fractional: true, matches: true });
});

test('期货实时收盘价按昨收计算涨跌，断流退回快照', async ({ page }) => {
  await page.route('**/api/spark?*', route => route.fulfill({ json: {
    'MES=F': { timestamp: [1, 2], close: [5890, 5900], previousClose: 5880 },
  } }));
  await page.addInitScript(() => {
    window.tapeSources = [];
    window.EventSource = class {
      constructor(url) {
        this.url = url;
        this.listeners = new Map();
        window.tapeSources.push(this);
      }
      addEventListener(name, callback) { this.listeners.set(name, callback); }
      close() { this.closed = true; }
      sendBar(bar) { this.listeners.get('bar')?.({ data: JSON.stringify(bar) }); }
    };
  });
  // /research has a single tape, so the stream counts below are per symbol.
  const tape = await openTape(page, '/research');
  const mes = tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="MES"]');
  await expect(mes.locator('.ticker-tape-change')).toHaveText('+0.34%');
  await expect.poll(() => page.evaluate(() => window.tapeSources.filter(source => source.url.includes('symbol=MES1') && !source.closed).length)).toBe(1);
  await page.evaluate(() => {
    const source = window.tapeSources.find(item => item.url.includes('symbol=MES1') && !item.closed);
    source.sendBar({ time: '2026-10-24T20:00:00Z', open: 5930, high: 5960, low: 5920, close: 5950 });
  });
  await expect(mes.locator('.ticker-tape-change')).toHaveText('+1.19%');
  await page.evaluate(() => window.tapeSources.find(item => item.url.includes('symbol=MES1') && !item.closed).onerror());
  await expect(mes.locator('.ticker-tape-change')).toHaveText('+0.34%');
});

test('期货断流按 1/2/5/15/30 秒退避并在可见后重连', async ({ page }) => {
  await page.clock.install();
  await page.addInitScript(() => {
    window.tapeSources = [];
    window.EventSource = class {
      constructor(url) { this.url = url; window.tapeSources.push(this); }
      addEventListener() {}
      close() { this.closed = true; }
    };
  });
  await openTape(page, '/research');
  const count = () => page.evaluate(() => window.tapeSources.filter(source => source.url.includes('symbol=MES1')).length);
  const failActive = () => page.evaluate(() => window.tapeSources.findLast(source => source.url.includes('symbol=MES1') && !source.closed).onerror());
  const first = await count();
  for (const [index, delay] of [1000, 2000, 5000, 15000, 30000].entries()) {
    await failActive();
    await page.clock.fastForward(delay);
    await expect.poll(count).toBe(first + index + 1);
  }
  await failActive();
  const exhausted = await count();
  await page.clock.fastForward(60_000);
  expect(await count()).toBe(exhausted);
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
    document.dispatchEvent(new Event('visibilitychange'));
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => false });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await expect.poll(count).toBe(exhausted + 1);
});

test('英文模式使用英文行情标签', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
  await page.goto(`${BASE}/`);
  const bypass = page.locator('button.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  const tape = page.locator('.workspace-header').getByRole('region', { name: 'Market ticker' });
  await expect(tape).toBeVisible();
  await expect(tape.getByText('Indices', { exact: true }).first()).toBeVisible();
  await expect(tape.getByText('Watchlist', { exact: true }).first()).toBeVisible();
});

test('行情页明暗截图', async ({ page }) => {
  test.skip(!process.env.KAIRO_TICKER_SHOTS, 'Screenshots are captured for PR review only.');
  await page.setViewportSize({ width: 1440, height: 900 });
  await openTape(page);
  await page.screenshot({ path: `${process.env.KAIRO_TICKER_SHOTS}/markets-light.png`, fullPage: true });
  await page.getByRole('button', { name: '切换深色模式' }).click();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
  await expect(page.locator('.workspace-header').getByRole('region', { name: '行情跑马灯' })).toBeVisible();
  await page.screenshot({ path: `${process.env.KAIRO_TICKER_SHOTS}/markets-dark.png`, fullPage: true });
});


test('研究页跨 600px 断点始终只有顶栏一个跑马灯和一组期货实时流', async ({ page }) => {
  await page.addInitScript(() => {
    window.tapeSources = [];
    window.EventSource = class {
      constructor(url) { this.url = url; window.tapeSources.push(this); }
      addEventListener() {}
      close() { this.closed = true; }
    };
  });
  await openTape(page, '/research');
  for (const width of [1440, 601, 600, 393, 601, 1440]) {
    await page.setViewportSize({ width, height: 852 });
    await expect(page.locator('.ticker-tape')).toHaveCount(1);
    await expect(page.locator('.workspace-header > .ticker-tape')).toHaveCount(1);
    for (const symbol of ['MES1', 'MNQ1']) {
      await expect.poll(() => page.evaluate(symbol => window.tapeSources.filter(source => source.url.includes(`symbol=${symbol}`) && !source.closed).length, symbol)).toBe(1);
    }
  }
});

test('首次 spark 与 quotes 失败后 15 秒内自动重试并补齐涨跌', async ({ page }) => {
  test.setTimeout(60000);
  const failed = { spark: 0, quotes: 0 };
  await page.route('**/api/spark?*', route => failed.spark++ < 1
    ? route.fulfill({ status: 502, json: { error: 'bad gateway' } })
    : route.fulfill({ json: { 'MES=F': { timestamp: [1, 2], close: [5890, 5900], previousClose: 5880 } } }));
  await page.route('**/api/quotes?*', route => failed.quotes++ < 1
    ? route.fulfill({ status: 502, json: { error: 'bad gateway' } })
    : route.fallback());
  const tape = await openTape(page, '/research');
  const mes = tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="MES"]');
  await expect(mes.locator('.ticker-tape-change')).toHaveText('+0.34%', { timeout: 30000 });
  expect(failed.quotes).toBeGreaterThan(1);
});


test('热点排在指数之后、自选之前，重叠自选不重复', async ({ page }) => {
  await page.clock.setFixedTime(new Date('2026-11-12T15:00:00Z'));
  let calls = 0;
  await page.route('**/api/hot', route => { calls++; return route.fulfill({ json: { date: '2026-11-12', symbols: [{ symbol: 'TTEK', reason: 'gap', gapPct: 4 }, { symbol: 'NVDA', reason: 'gap', gapPct: 5 }, { symbol: 'SPY', reason: 'gap', gapPct: 5 }] } }); });
  const tape = await openTape(page, '/', 8);
  const symbols = await tape.locator('.ticker-tape-cycle').first().locator('.ticker-tape-item').evaluateAll(items => items.map(item => item.dataset.symbol));
  expect(symbols).toEqual(['SPY', 'QQQ', 'DIA', 'MES', 'MNQ', 'TTEK', 'NVDA', 'AAPL']);
  expect(calls).toBe(1);
});

for (const copy of [false, true]) {
  test(`点击${copy ? '复制一轮里的' : ''}热点打开交易台的该标的`, async ({ page }) => {
    await page.route('**/api/hot', route => route.fulfill({ json: { date: '2026-11-12', symbols: [{ symbol: 'TTEK', reason: 'gap', gapPct: 4 }] } }));
    const tape = await openTape(page, '/', 8);
    // The track never stops moving, so the click is dispatched instead of waiting for a stable box.
    await tape.locator('.ticker-tape-cycle').nth(copy ? 1 : 0).locator('[data-symbol="TTEK"]').dispatchEvent('click');
    await expect(page).toHaveURL(/\/desk$/);
    await expect(page.locator('.workspace-content')).toContainText('TTEK');
  });
}

for (const fail of [false, true]) {
  test(`热点${fail ? '失败' : '为空'}时保留原跑马灯`, async ({ page }) => {
    await page.route('**/api/hot', route => route.fulfill(fail ? { status: 503, json: {} } : { json: { symbols: [] } }));
    const tape = await openTape(page);
    expect(await tape.locator('.ticker-tape-cycle').first().locator('.ticker-tape-item').evaluateAll(items => items.map(item => item.dataset.symbol))).toEqual(['SPY', 'QQQ', 'DIA', 'MES', 'MNQ', 'NVDA', 'AAPL']);
  });
}

const makeVisible = page => page.evaluate(() => {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => false });
  document.dispatchEvent(new Event('visibilitychange'));
});

for (const viaVisibility of [false, true]) {
  test(`昨日热点在纽约 09:06 后只刷新一次（${viaVisibility ? '恢复可见' : '持续可见'}）`, async ({ page }) => {
    await page.clock.install({ time: new Date('2026-11-12T13:30:00Z') });
    await page.addInitScript(() => { Math.random = () => 0; });
    let calls = 0;
    await page.route('**/api/hot', route => {
      calls++;
      return route.fulfill({ headers: { 'Cache-Control': 'public, max-age=300' }, json: { date: calls === 1 ? '2026-11-11' : '2026-11-12', symbols: [{ symbol: calls === 1 ? 'TTEK' : 'TSLA' }] } });
    });
    const tape = await openTape(page, '/', 8);
    expect(calls).toBe(1); // StrictMode must reuse the initial request.
    await makeVisible(page);
    expect(calls).toBe(1);
    if (viaVisibility) {
      // A suspended tab can miss its timer; visibility must catch it up.
      await page.clock.setSystemTime(new Date('2026-11-12T14:07:00Z'));
      await makeVisible(page);
    } else {
      await page.clock.fastForward(36 * 60_000);
    }
    await expect(tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="TSLA"]')).toHaveCount(1);
    expect(calls).toBe(2);
    await makeVisible(page);
    await page.clock.fastForward(60 * 60_000);
    expect(calls).toBe(2);
  });
}

test('热点三次失败重试耗尽后仍执行 09:06 和 09:21 的独立刷新', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-11-12T13:30:00Z') });
  await page.addInitScript(() => { Math.random = () => 0; });
  let calls = 0;
  await page.route('**/api/hot', route => { calls++; return route.fulfill({ status: 503, json: {} }); });
  // The retry is timed from when the page has handled the 503, so wait for that before moving the clock (as research-workspace's handled).
  const handled = async trigger => {
    const response = page.waitForResponse('**/api/hot');
    await trigger();
    await (await response).finished();
    await page.evaluate(() => new Promise(resolve => { const channel = new MessageChannel(); channel.port1.onmessage = resolve; channel.port2.postMessage(0); }));
  };
  await handled(() => openTape(page));
  expect(calls).toBe(1);
  for (const [index, delay] of [60_000, 300_000, 900_000].entries()) {
    await page.clock.fastForward(delay - 1000);
    expect(calls).toBe(index + 1);
    await makeVisible(page);
    expect(calls).toBe(index + 1);
    await handled(() => page.clock.fastForward(1000));
    expect(calls).toBe(index + 2);
  }
  expect(calls).toBe(4);
  await page.clock.setSystemTime(new Date('2026-11-12T14:05:00Z'));
  await makeVisible(page);
  expect(calls).toBe(4);
  await handled(() => page.clock.fastForward(60_000));
  expect(calls).toBe(5);
  await handled(() => page.clock.fastForward(15 * 60_000));
  expect(calls).toBe(6);
  await page.clock.fastForward(120 * 60_000);
  await makeVisible(page);
  expect(calls).toBe(6);
});

test('热点请求未完成时，定时器和可见事件不产生并发请求', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-11-12T13:30:00Z') });
  await page.addInitScript(() => { Math.random = () => 0; });
  let calls = 0;
  let release;
  const waiting = new Promise(resolve => { release = resolve; });
  await page.route('**/api/hot', async route => {
    calls++;
    if (calls > 1) await waiting;
    await route.fulfill({ json: { date: calls === 1 ? '2026-11-11' : '2026-11-12', symbols: [{ symbol: 'TTEK' }] } });
  });
  await openTape(page, '/', 8);
  await page.clock.fastForward(36 * 60_000);
  await expect.poll(() => calls).toBe(2);
  await makeVisible(page);
  await makeVisible(page);
  expect(calls).toBe(2);
  release();
  await page.clock.fastForward(120_000);
  expect(calls).toBe(2);
});


test('09:06 仍为昨日热点时在 09:21 再刷新一次，后续请求绕过浏览器缓存', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-11-12T14:03:00Z') });
  await page.addInitScript(() => {
    Math.random = () => 0;
    window.hotFetchModes = [];
    const nativeFetch = window.fetch.bind(window);
    window.fetch = (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof Request ? input.url : input.href;
      if (url.endsWith('/api/hot')) window.hotFetchModes.push(init?.cache || 'default');
      return nativeFetch(input, init);
    };
  });
  const requests = [];
  await page.route('**/api/hot', route => {
    requests.push(route.request());
    return route.fulfill({ headers: { 'Cache-Control': 'public, max-age=300' }, json: {
      date: requests.length < 3 ? '2026-11-11' : '2026-11-12',
      symbols: [{ symbol: requests.length < 3 ? 'TTEK' : 'TSLA' }],
    } });
  });
  const tape = await openTape(page, '/', 8);
  expect(requests).toHaveLength(1);
  await page.clock.fastForward(3 * 60_000);
  await expect.poll(() => requests.length).toBe(2);
  await page.waitForTimeout(100);
  expect(await page.evaluate(() => window.hotFetchModes)).toEqual(['default', 'no-cache']);
  await page.clock.fastForward(15 * 60_000);
  await expect(tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="TSLA"]')).toHaveCount(1);
  expect(requests).toHaveLength(3);
  expect(await page.evaluate(() => window.hotFetchModes)).toEqual(['default', 'no-cache', 'no-cache']);
  await makeVisible(page);
  await page.clock.fastForward(60 * 60_000);
  expect(requests).toHaveLength(3);
});


test('当天有效的空榜单清除昨日热点，未生成榜单的空响应保留当前行情', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-11-12T13:30:00Z') });
  await page.addInitScript(() => { Math.random = () => 0; });
  let calls = 0;
  await page.route('**/api/hot', route => {
    calls++;
    const result = calls === 1 ? { date: '2026-11-11', symbols: [{ symbol: 'TTEK' }] }
      : calls === 2 ? { symbols: [] } : { date: '2026-11-12', symbols: [] };
    return route.fulfill({ json: result });
  });
  const tape = await openTape(page, '/', 8);
  await page.clock.fastForward(36 * 60_000);
  await expect.poll(() => calls).toBe(2);
  await page.waitForTimeout(100);
  await expect(tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="TTEK"]')).toHaveCount(1);
  await page.clock.fastForward(15 * 60_000);
  await expect(tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="TTEK"]')).toHaveCount(0);
  await expect(tape.locator('.ticker-tape-cycle').first().locator('.ticker-tape-item')).toHaveCount(7);
  await page.clock.fastForward(60 * 60_000);
  expect(calls).toBe(3);
});


test('跨日恢复不会把昨日 09:21 槽计入今日，今日 09:06 仍会刷新', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-11-12T14:03:00Z') });
  await page.addInitScript(() => { Math.random = () => 0; });
  let calls = 0;
  await page.route('**/api/hot', route => {
    calls++;
    return route.fulfill({ json: {
      date: calls < 3 ? '2026-11-11' : calls === 3 ? '2026-11-12' : '2026-11-13',
      symbols: [{ symbol: calls < 4 ? 'TTEK' : 'TSLA' }],
    } });
  });
  const tape = await openTape(page, '/', 8);
  await page.clock.fastForward(3 * 60_000);
  await expect.poll(() => calls).toBe(2);
  await page.waitForTimeout(100);
  await page.clock.setSystemTime(new Date('2026-11-13T13:00:00Z'));
  await makeVisible(page);
  await expect.poll(() => calls).toBe(3);
  await page.waitForTimeout(100);
  await page.clock.fastForward(66 * 60_000);
  await expect(tape.locator('.ticker-tape-cycle').first().locator('[data-symbol="TSLA"]')).toHaveCount(1);
  expect(calls).toBe(4);
  await makeVisible(page);
  await page.clock.fastForward(60 * 60_000);
  expect(calls).toBe(4);
});
