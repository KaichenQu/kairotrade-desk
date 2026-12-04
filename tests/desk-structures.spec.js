const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const T0 = Date.parse('2026-10-12T13:30:00Z') / 1000;
const at = index => T0 + index * 300;

// Bar i opens at 200 + i, ranges 199 + i to 201 + i and closes at 200.5 + i, like the drawing fixtures.
const bars = Array.from({ length: 80 }, (_, index) => ({
  time: new Date(at(index) * 1000).toISOString(),
  open: 200 + index, high: 201 + index, low: 199 + index, close: 200.5 + index, volume: 10000,
}));
const low = index => ({ time: at(index), price: 199 + index, side: 'low' });
const high = index => ({ time: at(index), price: 201 + index, side: 'high' });
// The newest structure sits on the loaded bars; the second starts an hour before the first bar, so it is left out.
const doubleBottom = { kind: 'double_bottom', anchors: [low(20), high(40), low(60)], lines: [{ from: low(20), to: low(60) }, { from: { time: at(20), price: 241 }, to: { time: at(60), price: 241 } }] };
const older = { kind: 'descending_channel', anchors: [high(-12), low(-6), high(10)], lines: [{ from: high(-12), to: high(10) }] };
const LONG = { side: 'long', entry: 241, stop: 219, target: 263 };
const SHORT = { side: 'short', entry: 225, stop: 245, target: 205 };
const report = (plans, asOf = at(79)) => ({ structures: [doubleBottom, older], plans, asOf });

// Opaque plot pixels within 24 of an RGB colour.
const pixels = (page, [r, g, b]) => page.locator('#chart canvas').evaluateAll((canvases, [r, g, b]) => canvases.reduce((count, canvas) => {
  const context = canvas.getContext('2d');
  if (!context || canvas.clientWidth < 100 || canvas.clientHeight < 100) return count;
  const data = context.getImageData(0, 0, canvas.width, canvas.height).data;
  for (let i = 0; i < data.length; i += 4) if (data[i + 3] > 200 && Math.abs(data[i] - r) < 24 && Math.abs(data[i + 1] - g) < 24 && Math.abs(data[i + 2] - b) < 24) count++;
  return count;
}, 0), [r, g, b]);
// Light-theme structure colours, newest first (Chart.tsx palette).
const FIRST = [0xa8, 0x48, 0x00], SECOND = [0x89, 0x44, 0xab];

async function openDesk(page, answers) {
  const requests = [];
  await page.route(/\/api\/price-action\/structures/, route => {
    const request = route.request();
    requests.push({ method: request.method(), url: new URL(request.url()), body: request.postData() });
    const answer = answers[Math.min(requests.length, answers.length) - 1];
    return answer.status ? route.fulfill({ status: answer.status, json: { error: '形态暂时无法计算。' } }) : route.fulfill({ json: answer });
  });
  await page.goto(`${BASE}/desk`);
  await expect(page.locator('.workspace-shell').or(page.locator('button.login-bypass'))).toBeVisible();
  const bypass = page.locator('button.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.studio-price')).toContainText('279.5');
  return requests;
}
const aiButton = page => page.getByRole('button', { name: '形态', exact: true });
const shortButton = page => page.getByRole('button', { name: '空头', exact: true });
const status = page => page.locator('.studio-chart-canvas p[role=status]');

test.describe('交易台 形态', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem('ab-theme-v2', 'light');
      localStorage.setItem('ab-lang', 'zh');
      localStorage.setItem('ab-market-colors', 'us');
      localStorage.setItem('ab-symbol', 'NVDA');
      localStorage.setItem('ab-exchange', 'NASDAQ');
      localStorage.setItem('ab-interval-v2', '5m');
    });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未启用此服务。' } }));
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars } }));
    await page.setViewportSize({ width: 1440, height: 1000 });
  });

  test('通道的限价入场叫回踩位和反弹位', async ({ page }) => {
    const channel = { kind: 'ascending_channel', anchors: [low(20), high(40), low(60)], lines: [{ from: low(20), to: low(60) }, { from: high(40), to: high(60) }] };
    await openDesk(page, [{ structures: [channel], plans: [{ ...LONG, limit: true }, { ...SHORT, limit: true }], asOf: at(79) }]);
    await aiButton(page).click();
    await expect(status(page)).toHaveText('上升通道，回踩位 241.00，失效位 219.00，目标位 263.00');
    await shortButton(page).click();
    await expect(status(page)).toContainText('反弹位 225.00');
    await expect(status(page)).not.toContainText('突破位');
  });

  test('打开后按标的和周期向服务端要形态，画出最新形态和三条虚线价位', async ({ page }) => {
    const requests = await openDesk(page, [report([LONG, SHORT])]);
    const before = await pixels(page, FIRST);
    await expect(shortButton(page)).toHaveCount(0);
    await aiButton(page).click();
    await expect(aiButton(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(status(page)).toHaveText('双底，突破位 241.00，失效位 219.00，目标位 263.00');
    expect(requests).toHaveLength(1);
    const [request] = requests;
    expect(request.method).toBe('GET');
    expect(request.body).toBeNull();
    expect(Object.fromEntries(request.url.searchParams)).toEqual({ symbol: 'NVDA', exchange: 'NASDAQ', interval: '5m' });
    await expect.poll(() => pixels(page, FIRST)).toBeGreaterThan(before + 40);
    // The channel's anchors start before the first loaded bar: it is not drawn anywhere.
    expect(await pixels(page, SECOND)).toBe(0);
    await aiButton(page).click();
    await expect(status(page)).toHaveCount(0);
    await expect.poll(() => pixels(page, FIRST)).toBe(before);
  });

  test('止损和目标远在 K 线范围外时价格轴把它们收进来', async ({ page }) => {
    // The fixture bars all close up, so the light-theme stop red appears only on the stop level.
    await openDesk(page, [report([{ side: 'long', entry: 241, stop: 150, target: 330 }])]);
    const STOP = [0xcd, 0x00, 0x14];
    expect(await pixels(page, STOP)).toBe(0);
    await aiButton(page).click();
    await expect(status(page)).toContainText('失效位 150.00，目标位 330.00');
    // A 1px dashed line and its label: few pixels match exactly once anti-aliased, but off the axis there are none.
    await expect.poll(() => pixels(page, STOP)).toBeGreaterThan(0);
  });

  test('空头默认关闭，打开后不再请求就画出两组价位，刷新后仍记得', async ({ page }) => {
    const requests = await openDesk(page, [report([LONG, SHORT])]);
    await aiButton(page).click();
    await expect(shortButton(page)).toHaveAttribute('aria-pressed', 'false');
    await expect(status(page)).toContainText('突破位 241.00，失效位 219.00，目标位 263.00');
    await shortButton(page).click();
    await expect(shortButton(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(status(page)).toHaveText('双底，突破位 241.00，失效位（多头） 219.00，目标位（多头） 263.00，跌破位 225.00，失效位（空头） 245.00，目标位（空头） 205.00');
    expect(requests).toHaveLength(1);
    await page.reload();
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await aiButton(page).click();
    await expect(shortButton(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(status(page)).toContainText('跌破位 225.00，失效位（空头） 245.00，目标位（空头） 205.00');
    expect(await page.evaluate(() => Object.keys(localStorage).filter(key => key.startsWith('kairo-desk-short-v1:')).map(key => localStorage.getItem(key)))).toEqual(['1']);
  });

  test('只有空头价位时：空头关着只画形态，开着画跌破位 / 失效位 / 目标位；没有价位时只画形态', async ({ page }) => {
    await openDesk(page, [report([SHORT])]);
    await aiButton(page).click();
    await expect(status(page)).toHaveText('双底');
    await shortButton(page).click();
    await expect(status(page)).toHaveText('双底，跌破位 225.00，失效位 245.00，目标位 205.00');
    await page.unroute(/\/api\/price-action\/structures/);
    await page.route(/\/api\/price-action\/structures/, route => route.fulfill({ json: report([]) }));
    await page.locator('.desk-patterns-toggle').click();
    await page.locator('.desk-patterns-toggle').click();
    await expect(status(page)).toHaveText('双底');
  });

  test('请求失败时显示 形态暂时不可用', async ({ page }) => {
    await openDesk(page, [{ status: 502 }]);
    await aiButton(page).click();
    await expect(status(page)).toHaveText('形态暂时不可用');
  });

  test('英文界面用同一套词和逗号，不出现买卖字样', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    await openDesk(page, [report([LONG, SHORT])]);
    await page.getByRole('button', { name: 'Patterns', exact: true }).click();
    await page.getByRole('button', { name: 'Short side', exact: true }).click();
    await expect(status(page)).toHaveText('Double bottom, Breakout 241.00, Invalidation (long side) 219.00, Target (long side) 263.00, Breakdown 225.00, Invalidation (short side) 245.00, Target (short side) 205.00');
    await expect(status(page)).not.toHaveText(/Buy|Sell|Cover|No trade|，/);
  });

  test('清除全部画线不动形态层', async ({ page }) => {
    await openDesk(page, [report([LONG])]);
    const before = await pixels(page, FIRST);
    await aiButton(page).click();
    await expect.poll(() => pixels(page, FIRST)).toBeGreaterThan(before + 40);
    const drawn = await pixels(page, FIRST);
    const box = await page.locator('#chart').boundingBox();
    await page.mouse.click(box.x + box.width * 0.3, box.y + box.height * 0.6, { button: 'right' });
    await page.getByRole('menuitem', { name: /^在 \S+ 画水平线$/ }).click();
    await page.mouse.click(box.x + box.width * 0.3, box.y + box.height * 0.2, { button: 'right' });
    await page.getByRole('menuitem', { name: '清除全部画线' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: '清除', exact: true }).click();
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
    await expect(status(page)).toHaveText('双底，突破位 241.00，失效位 219.00，目标位 263.00');
    expect(await pixels(page, FIRST)).toBe(drawn);
  });

  test('换标的时旧标的的形态一帧也不画，新回答到之前状态行为空', async ({ page }) => {
    let release;
    const held = new Promise(resolve => { release = resolve; });
    await openDesk(page, [report([LONG])]);
    // Registered after openDesk's route, so this one answers: the first request at once, the next only once released.
    const requests = [];
    await page.route(/\/api\/price-action\/structures/, async route => {
      requests.push(new URL(route.request().url()));
      if (requests.length > 1) await held;
      return route.fulfill({ json: report([LONG]) });
    });
    const before = await pixels(page, FIRST);
    await aiButton(page).click();
    await expect.poll(() => pixels(page, FIRST)).toBeGreaterThan(before + 40);
    // Every frame after the switch counts the first structure colour, so a single stale frame shows.
    await page.evaluate(([r, g, b]) => {
      window.__stale = 0;
      const sample = () => {
        let count = 0;
        for (const canvas of document.querySelectorAll('#chart canvas')) {
          const context = canvas.getContext('2d');
          if (!context || canvas.clientWidth < 100 || canvas.clientHeight < 100) continue;
          const data = context.getImageData(0, 0, canvas.width, canvas.height).data;
          for (let i = 0; i < data.length; i += 4) if (data[i + 3] > 200 && Math.abs(data[i] - r) < 24 && Math.abs(data[i + 1] - g) < 24 && Math.abs(data[i + 2] - b) < 24) count++;
        }
        window.__stale = Math.max(window.__stale, count);
        if (!window.__stop) requestAnimationFrame(after);
      };
      // Read once the frame's own animation callbacks (the chart's repaint among them) have run: what that frame shows.
      const after = () => setTimeout(sample, 0);
      // Sampling starts with the commit that puts AAPL in the headline, so only frames after the switch count.
      const observer = new MutationObserver(() => {
        if (!document.querySelector('.studio-heading-main')?.textContent?.includes('AAPL')) return;
        observer.disconnect();
        window.__stale = 0;
        requestAnimationFrame(after);
      });
      observer.observe(document.body, { subtree: true, childList: true, characterData: true });
    }, FIRST);
    await page.getByRole('button', { name: /搜索标的或页面/ }).click();
    const search = page.getByRole('dialog').getByRole('combobox');
    await search.fill('AAPL');
    await search.press('Enter');
    await expect.poll(() => requests.length).toBe(2);
    expect(requests[1].searchParams.get('symbol')).toBe('AAPL');
    await page.waitForTimeout(300);
    await page.evaluate(() => { window.__stop = true; });
    expect(await page.evaluate(() => window.__stale)).toBeLessThanOrEqual(before + 40);
    await expect(status(page)).toHaveCount(0);
    release();
    await expect(status(page)).toContainText('突破位 241.00');
  });

  test('流式新 K 线：每根新收盘的 K 线问一次，落后时按周期定时重试，新 K 线不重置定时，回答跟上后停止', async ({ page }) => {
    // A stream that stays open; window.__bar pushes one bar through it.
    await page.addInitScript(() => {
      window.EventSource = class extends EventTarget {
        constructor(url) { super(); this.url = url; this.readyState = 1; window.__bar = bar => this.dispatchEvent(new MessageEvent('bar', { data: JSON.stringify(bar) })); }
        close() { this.readyState = 2; }
      };
    });
    const bar = index => ({ time: new Date(at(index) * 1000).toISOString(), open: 200 + index, high: 201 + index, low: 199 + index, close: 200.5 + index, volume: 10000 });
    // recheckAt as the server gives it on 5m: the end of the bar after asOf.
    let asOf = at(78);
    let plan = LONG;
    const requests = [];
    await page.clock.install({ time: new Date((at(80) + 10) * 1000) });
    await page.route(/\/api\/price-action\/structures/, route => { requests.push(new URL(route.request().url())); return route.fulfill({ json: { ...report([plan], asOf), recheckAt: asOf + 600 } }); });
    await page.goto(`${BASE}/desk`);
    const bypass = page.locator('button.login-bypass');
    await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await aiButton(page).click();
    await expect(status(page)).toContainText('突破位 241.00');
    await page.getByRole('button', { name: '实时更新', exact: true }).click();
    await expect.poll(() => page.evaluate(() => typeof window.__bar)).toBe('function');
    // The first answer is behind the chart's closed bar 79, which that request already asked for: no second request.
    await page.clock.runFor(20_000);
    expect(requests).toHaveLength(1);
    // A forming bar 80 closes nothing new, and must not restart the 5-minute retry.
    await page.evaluate(b => window.__bar(b), bar(80));
    await expect(page.locator('.studio-price')).toContainText('280.5');
    await page.clock.runFor(4 * 60_000);
    expect(requests).toHaveLength(1);
    // Bar 81 arrives just after 80 closed: one request for 80.
    await page.evaluate(b => window.__bar(b), bar(81));
    await expect.poll(() => requests.length).toBe(2);
    // Five minutes after the first answer the retry fires all the same: bars 80 and 81 did not reset it, so it comes
    // well before five minutes after bar 81.
    await page.clock.runFor(60_000);
    await expect.poll(() => requests.length).toBe(3);
    // The server catches up on the next retry (bar 81 has closed by then); nothing is asked after that.
    // A new plan with the caught-up answer shows when the page has applied it, which is what stops the retry.
    asOf = at(81);
    plan = { ...LONG, entry: 242 };
    await page.clock.runFor(5 * 60_000);
    await expect.poll(() => requests.length).toBe(4);
    await expect(status(page)).toContainText('突破位 242.00');
    await page.clock.runFor(20 * 60_000);
    expect(requests).toHaveLength(4);
  });

  test('截图分析在右键菜单里，截图页的胶囊回到 K 线研究', async ({ page }) => {
    await openDesk(page, [report([LONG])]);
    await expect(page.locator('.instrumentbar').getByRole('button', { name: '截图', exact: true })).toHaveCount(0);
    const box = await page.locator('#chart').boundingBox();
    await page.mouse.click(box.x + box.width * 0.4, box.y + box.height * 0.5, { button: 'right' });
    await page.getByRole('menuitem', { name: '截图分析' }).click();
    await expect(page).toHaveURL(/[?&]tab=shot/);
    const back = page.getByRole('navigation', { name: '交易页视图' }).getByRole('button', { name: 'K 线研究', exact: true });
    await back.click();
    await expect(page).not.toHaveURL(/tab=shot/);
    await expect(aiButton(page)).toBeVisible();
  });

  test('不认识的形态和空的 plans 也照画，名字用「形态」', async ({ page }) => {
    const unknown = { kind: 'wedge_rising', anchors: [], lines: [{ from: low(20), to: low(60) }] };
    await openDesk(page, [{ structures: [unknown], plans: null, asOf: at(79) }]);
    const before = await pixels(page, FIRST);
    await aiButton(page).click();
    await expect(status(page)).toHaveText('形态');
    await expect.poll(() => pixels(page, FIRST)).toBeGreaterThan(before + 40);
  });

  test('390px 上从图表视图按钮进入截图分析', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openDesk(page, [report([LONG])]);
    const entry = page.getByRole('group', { name: '图表视图' }).getByRole('button', { name: '截图分析', exact: true });
    await expect(entry).toBeInViewport();
    await entry.click();
    await expect(page).toHaveURL(/[?&]tab=shot/);
  });

  test('切到走势图和日线后重新挂上，日线按新周期再要一次', async ({ page }) => {
    // The stop sits far below the bars: only a layer attached to the visible series puts it on the axis.
    const requests = await openDesk(page, [report([{ side: 'long', entry: 241, stop: 150, target: 330 }])]);
    const STOP = [0xcd, 0x00, 0x14];
    const before = await pixels(page, FIRST);
    await aiButton(page).click();
    await expect.poll(() => pixels(page, FIRST)).toBeGreaterThan(before + 40);
    await page.getByRole('button', { name: '走势', exact: true }).click();
    await expect(page.getByRole('button', { name: '走势', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect.poll(() => pixels(page, FIRST)).toBeGreaterThan(before + 40);
    await expect.poll(() => pixels(page, STOP)).toBeGreaterThan(0);
    expect(requests).toHaveLength(1);
    await page.locator('.studio-periods button', { hasText: '日线' }).click();
    await expect.poll(() => requests.length).toBe(2);
    expect(requests[1].url.searchParams.get('interval')).toBe('1d');
    await expect(status(page)).toContainText('突破位 241.00');
  });

  test('形态打开时指标不在图右缘画标题，价位标签不压在标题上，关掉后标题回来', async ({ page }) => {
    // The stop sits just under EMA 20's last value (about 270), where the EMA's title box is drawn at the plot's right edge.
    await openDesk(page, [report([{ side: 'long', entry: 285, stop: 268, target: 302 }])]);
    await expect(page.locator('.studio-overlay-legend')).toContainText('EMA 20');
    const EMA = [0xab, 0x89, 0x00];
    // EMA-coloured pixels in the plot's right 40 px, past the last bar: only the title box is drawn there.
    const edge = () => page.locator('#chart canvas').evaluateAll((canvases, [r, g, b]) => canvases.reduce((count, canvas) => {
      const context = canvas.getContext('2d');
      if (!context || canvas.clientWidth < 100 || canvas.clientHeight < 100) return count;
      const from = canvas.width - Math.round(40 * canvas.width / canvas.clientWidth);
      const data = context.getImageData(from, 0, canvas.width - from, canvas.height).data;
      for (let i = 0; i < data.length; i += 4) if (data[i + 3] > 200 && Math.abs(data[i] - r) < 24 && Math.abs(data[i + 1] - g) < 24 && Math.abs(data[i + 2] - b) < 24) count++;
      return count;
    }, 0), EMA);
    await expect.poll(edge).toBeGreaterThan(40);
    await aiButton(page).click();
    await expect(status(page)).toContainText('失效位 268.00');
    await expect.poll(edge).toBeLessThan(10);
    await expect(page.locator('.studio-overlay-legend')).toContainText('EMA 20');
    await aiButton(page).click();
    await expect.poll(edge).toBeGreaterThan(40);
  });

  test('空头打开后失效位标签不盖住形态名：双顶第二顶靠近右缘，止损就在顶上方，三种窗口都看得见名字', async ({ page }) => {
    // Every canvas text the page draws, as the rectangle its patch fills, in canvas pixels.
    await page.addInitScript(() => {
      const fillText = CanvasRenderingContext2D.prototype.fillText;
      window.__texts = [];
      CanvasRenderingContext2D.prototype.fillText = function (text, x, y, ...rest) {
        const m = this.getTransform(), wide = this.measureText(text).width;
        window.__texts.push({ text, width: this.canvas.width, height: this.canvas.height, left: m.a * (x - 2) + m.e, right: m.a * (x + wide + 2) + m.e, top: m.d * (y - 13) + m.f, bottom: m.d * y + m.f });
        return fillText.call(this, text, x, y, ...rest);
      };
    });
    // Shaped like production NVDA daily: a fall, a double top mid-chart whose second top is two bars from the last, then
    // lower bars, and a short plan whose stop sits just above the tops.
    const close = index => index < 60 ? 300 - index : index <= 69 ? 240 + (index - 60) * 0.5 : index <= 73 ? 244.5 - (index - 69) * 1.5 : index <= 77 ? 238.5 + (index - 73) * 1.5 : 244.5 - (index - 77) * 4;
    const dropping = Array.from({ length: 80 }, (_, index) => ({ time: new Date(at(index) * 1000).toISOString(), open: close(index), high: close(index) + 1, low: close(index) - 1, close: close(index), volume: 10000 }));
    const top = index => ({ time: at(index), price: close(index) + 1, side: 'high' });
    const doubleTop = { kind: 'double_top', anchors: [top(69), { time: at(73), price: close(73) - 1, side: 'low' }, top(77)], lines: [{ from: top(69), to: top(77) }, { from: { time: at(69), price: 237.5 }, to: { time: at(77), price: 237.5 } }] };
    const plan = { side: 'short', entry: 237.5, stop: 246.5, target: 228.5 };
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: dropping } }));
    await page.route(/\/api\/price-action\/structures/, route => route.fulfill({ json: { structures: [doubleTop], plans: [plan], asOf: at(79) } }));
    await page.goto(`${BASE}/desk`);
    const bypass = page.locator('button.login-bypass');
    await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    await expect(page.locator('.studio-price')).toContainText('236.5');
    await aiButton(page).click();
    await shortButton(page).click();
    await expect(status(page)).toContainText('失效位 246.50');
    const overlapping = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
    for (const [width, height] of [[1440, 900], [864, 534], [390, 844]]) {
      await page.setViewportSize({ width, height });
      await page.evaluate(() => { window.__texts = []; });
      await expect.poll(() => page.evaluate(() => window.__texts.filter(item => item.text === '双顶').length)).toBeGreaterThan(0);
      // The last frame's name and level labels.
      const texts = await page.evaluate(() => window.__texts);
      const name = texts.findLast(item => item.text === '双顶');
      const labels = ['失效位 246.50', '跌破位 237.50', '目标位 228.50'].map(text => texts.findLast(item => item.text === text));
      expect.soft(labels.every(Boolean), `${width}x${height} labels drawn`).toBe(true);
      const inside = name.left >= 0 && name.top >= 0 && name.right <= name.width && name.bottom <= name.height;
      expect.soft(inside, `${width}x${height} name inside the plot`).toBe(true);
      for (const label of labels.filter(Boolean)) expect.soft(overlapping(name, label), `${width}x${height} name under ${label.text}`).toBe(false);
    }
  });

  test('先切到走势图再开形态，形态画在走势上', async ({ page }) => {
    const requests = await openDesk(page, [report([{ side: 'long', entry: 241, stop: 150, target: 330 }])]);
    const STOP = [0xcd, 0x00, 0x14];
    await page.getByRole('button', { name: '走势', exact: true }).click();
    await expect(page.getByRole('button', { name: '走势', exact: true })).toHaveAttribute('aria-pressed', 'true');
    const before = await pixels(page, FIRST);
    await aiButton(page).click();
    await expect(status(page)).toContainText('突破位 241.00');
    await expect.poll(() => pixels(page, FIRST)).toBeGreaterThan(before + 40);
    await expect.poll(() => pixels(page, STOP)).toBeGreaterThan(0);
    expect(requests).toHaveLength(1);
  });

  test('请求失败或回答里还没有收盘 K 线时按周期重试，拿到形态后停止', async ({ page }) => {
    await page.clock.install({ time: new Date((at(80) + 10) * 1000) });
    const requests = await openDesk(page, [{ status: 502 }, { structures: [], plans: [], asOf: null }, report([LONG])]);
    await aiButton(page).click();
    await expect(status(page)).toContainText('形态暂时不可用');
    await page.clock.runFor(5 * 60_000 - 1000);
    expect(requests).toHaveLength(1);
    await page.clock.runFor(1000);
    await expect.poll(() => requests.length).toBe(2);
    await expect(status(page)).not.toContainText('形态暂时不可用');
    await page.clock.runFor(5 * 60_000);
    await expect.poll(() => requests.length).toBe(3);
    await expect(status(page)).toContainText('突破位 241.00');
    await page.clock.runFor(30 * 60_000);
    expect(requests).toHaveLength(3);
  });
});

// Daily bars: the newest opened an hour ago, so the chart itself sees nothing newly closed for a day; when a newer
// closed bar can exist is the server's recheckAt.
const NOW = T0 + 79 * 86400 + 3600;
const daily = bars.map((bar, index) => ({ ...bar, time: new Date((T0 + index * 86400) * 1000).toISOString() }));
const dailyAnswer = (recheckAt, plan = LONG) => ({ ...report([plan]), asOf: T0 + 78 * 86400, recheckAt });

test.describe('交易台 形态 日线重新请求', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem('ab-theme-v2', 'light');
      localStorage.setItem('ab-lang', 'zh');
      localStorage.setItem('ab-symbol', 'NVDA');
      localStorage.setItem('ab-exchange', 'NASDAQ');
      localStorage.setItem('ab-interval-v2', '1d');
      window.__visibility = 'visible';
      Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => window.__visibility });
    });
    await page.clock.install({ time: new Date(NOW * 1000) });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未启用此服务。' } }));
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: daily } }));
    await page.setViewportSize({ width: 1440, height: 1000 });
  });
  // fastForward, not runFor: hours of the desk's second-by-second timers outlast the test timeout, and each due timer fires once.
  const show = (page, state) => page.evaluate(next => { window.__visibility = next; document.dispatchEvent(new Event('visibilitychange')); }, state);

  test('recheckAt 之前不再问，到点问一次，没跟上按小时重试，跟上后停止', async ({ page }) => {
    // The caught-up answer carries another plan, so the page shows when it has applied it and stopped the hourly retry.
    const requests = await openDesk(page, [dailyAnswer(NOW + 3 * 3600), dailyAnswer(NOW + 3 * 3600), dailyAnswer(NOW + 27 * 3600, { ...LONG, entry: 242 })]);
    await aiButton(page).click();
    await expect(status(page)).toContainText('突破位 241.00');
    await page.clock.fastForward(3 * 3600_000 - 60_000);
    expect(requests).toHaveLength(1);
    await page.clock.fastForward(60_000);
    await expect.poll(() => requests.length).toBe(2);
    await page.clock.fastForward(3600_000);
    await expect.poll(() => requests.length).toBe(3);
    await expect(status(page)).toContainText('突破位 242.00');
    await page.clock.fastForward(20 * 3600_000);
    expect(requests).toHaveLength(3);
  });

  test('隐藏的标签页什么都不问，回到前台时补问一次', async ({ page }) => {
    const requests = await openDesk(page, [dailyAnswer(NOW + 3 * 3600)]);
    await aiButton(page).click();
    await expect(status(page)).toContainText('突破位 241.00');
    await show(page, 'hidden');
    await page.clock.fastForward(5 * 3600_000);
    expect(requests).toHaveLength(1);
    await show(page, 'visible');
    await expect.poll(() => requests.length).toBe(2);
    await page.clock.fastForward(5_000);
    expect(requests).toHaveLength(2);
    // Still behind: the hourly retry, which a hidden tab skips as well and makes up on return.
    await show(page, 'hidden');
    await page.clock.fastForward(3 * 3600_000);
    expect(requests).toHaveLength(2);
    await show(page, 'visible');
    await expect.poll(() => requests.length).toBe(3);
    await page.clock.fastForward(3600_000 - 60_000);
    expect(requests).toHaveLength(3);
    await page.clock.fastForward(60_000);
    await expect.poll(() => requests.length).toBe(4);
  });
});
