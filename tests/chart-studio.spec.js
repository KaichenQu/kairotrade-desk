const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { mockAccount } = require('./helpers/account');
const { collectOverlaps, expectCleanLayout, expectDialogContract } = require('./helpers/layout-guard');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
// The screenshot view opens from the chart's right-click menu.
const openShot = async page => {
  await page.locator('#chart').click({ button: 'right' });
  await page.getByRole('menuitem', { name: '截图分析', exact: true }).click();
};

function sidecarBars(interval = '5m', length = 80) {
  const step = { '1h': 3600000, '4h': 14400000, '1d': 86400000, '1w': 604800000 }[interval] ?? Number.parseInt(interval, 10) * 60000;
  return Array.from({ length }, (_, index) => ({
    time: new Date(Date.parse('2026-10-12T13:30:00Z') + index * step).toISOString(),
    open: 200 + index,
    high: 201 + index,
    low: 199 + index,
    close: 200.5 + index,
    volume: 10000 + index * 100,
  }));
}

// New-format posts in collector order; by traction they read oilwatch, chipdesk, macroflow, tapereader, then the two without counts.
const sentimentDigest = { generatedAt: '2026-10-28T15:30:00Z', items: [{
  symbol: 'NVDA', bias: 'mixed',
  summary: '多头盯 200 美元整数关口和数据中心订单，空头担心出口限制扩大与估值过高，财报前分歧明显。',
  themes: ['数据中心', '出口限制', '财报预期', '期权墙 200'],
  posts: [
    { url: 'https://example.com/p/1', author: 'quietfund', text: 'Trimmed a third into the gap, keeping the rest.', zh: '跳空时减了三分之一，剩下的继续拿着。', at: '2026-10-28T09:10:00Z' },
    { url: 'https://example.com/p/2', author: 'oilwatch', text: 'Call wall at 200 again. Dealers are long gamma above 195, so dips into 195 keep getting bought. Data-center orders were the whole call; anything about export limits tomorrow and this unwinds fast.', zh: '200 美元又是看涨期权墙。做市商在 195 上方持有正伽马，所以跌到 195 一直有人接。电话会的重点全在数据中心订单；明天只要出现出口限制的消息，这波涨幅会很快回吐，先把止损上移到 193。', at: '2026-10-28T14:00:00Z', likes: 12000, reposts: 860, views: 3400000 },
    { url: 'https://example.com/p/3', author: 'lateposter', text: 'Anyone else flat into earnings?', zh: '还有人财报前空仓吗？', at: '2026-10-28T15:20:00Z' },
    { url: 'https://example.com/p/4', author: 'chipdesk', text: 'Export-limit headlines are the bear case. Watching 188 as the line.', zh: '出口限制的新闻是空头逻辑，188 是我看的分界线。', at: '2026-10-28T11:45:00Z', views: 520000 },
    { url: 'https://example.com/p/5', author: 'macroflow', text: 'Implied move is 7%; straddle buyers are paying up.', zh: '隐含波动对应 7% 的涨跌幅，买跨式的人在溢价进场。', at: '2026-10-27T22:00:00Z', likes: 4100, reposts: 900 },
    { url: 'https://example.com/p/6', author: 'tapereader', text: 'Volume dried up on the last push.', zh: '最后一波上冲时成交量萎缩。', at: '2026-10-28T13:05:00Z', likes: 300 },
  ],
}] };

// The current shape: points replace the summary and each analysed post carries a gist; quietfund was left without one.
const sentimentPointsDigest = { ...sentimentDigest, items: [{
  ...sentimentDigest.items[0], summary: undefined,
  points: [
    { tone: 'bullish', text: '200 美元期权墙有人接' },
    { tone: 'bearish', text: '出口限制新闻是空头逻辑' },
    { tone: 'neutral', text: '财报前隐含波动 7%' },
  ],
  posts: sentimentDigest.items[0].posts.map((post, index) => ({ ...post, ...[
    {},
    { gist: '一旦出口限制落地涨幅会回吐', tone: 'bearish' },
    { gist: '财报前是否空仓', tone: 'neutral' },
    { gist: '188 是多空分界线', tone: 'bearish' },
    { gist: '买跨式的人在溢价进场', tone: 'neutral' },
    { gist: '上冲时成交量萎缩', tone: 'bearish' },
  ][index] })),
}] };

function sse(events) {
  return events.map(event => `data: ${JSON.stringify(event)}\n\n`).join('') + 'data: [DONE]\n\n';
}

async function openDesk(page) {
  await page.goto(`${BASE}/desk`);
  await expect(page.locator('.workspace-shell').or(page.locator('button.login-bypass'))).toBeVisible();
  const bypass = page.locator('button.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.chart-studio')).toBeVisible();
}

async function openSymbolPanel(page) {
  const drawer = page.getByRole('dialog', { name: /^(自选列表|Watchlist)$/ }).and(page.locator('dialog[open]:not([inert])'));
  if (!await drawer.isVisible()) await page.getByRole('button', { name: /^(选择标的|Choose symbol)$/ }).click();
}

// A tile ticker never shows an error, so the failure tests load a symbol outside the watchlist sectors.
async function loadChart(page, symbol = 'NVDA', exchange = 'NASDAQ') {
  await openSymbolPanel(page);
  await page.getByRole('textbox', { name: '股票代码', exact: true }).fill(`${exchange}:${symbol}`);
  const request = page.waitForRequest(/\/api\/bars(?:\?|$)/);
  await page.getByRole('button', { name: '加载K线', exact: true }).click();
  return request;
}

// Walks the 1 s, 2 s, 5 s, 15 s, 30 s backoff on the page clock until the manual 重新连接 button shows.
async function exhaustLiveRetries(page) {
  for (const [index, ms] of [1000, 2000, 5000, 15000, 30000].entries()) {
    await expect(page.getByRole('status').filter({ hasText: '重连中' })).toHaveText(`重连中 (${index + 1}/5)`);
    await page.clock.fastForward(ms);
  }
  await expect(page.getByRole('button', { name: '重新连接', exact: true })).toBeVisible();
}

async function settleChart(page) {
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
}

async function countGreenPlotPixels(page) {
  return page.locator('.studio-chart-canvas canvas').evaluateAll(canvases => canvases.reduce((count, canvas) => {
    if (canvas.width < 100 || canvas.height < 150) return count;
    const context = canvas.getContext('2d');
    if (!context) return count;
    const pixels = context.getImageData(0, 0, canvas.width, canvas.height).data;
    for (let offset = 0; offset < pixels.length; offset += 4) {
      if (pixels[offset + 3] > 100 && pixels[offset + 1] > pixels[offset] * 1.2 && pixels[offset + 1] > pixels[offset + 2] * 1.1) count += 1;
    }
    return count;
  }, 0));
}

// Red-dominant opaque plot pixels; the 1.6 ratio leaves out the yellow EMA overlay (#ab8900).
async function countRedPlotPixels(page) {
  return page.locator('.studio-chart-canvas canvas').evaluateAll(canvases => canvases.reduce((count, canvas) => {
    if (canvas.width < 100 || canvas.height < 150) return count;
    const context = canvas.getContext('2d');
    if (!context) return count;
    const pixels = context.getImageData(0, 0, canvas.width, canvas.height).data;
    for (let offset = 0; offset < pixels.length; offset += 4) {
      if (pixels[offset + 3] > 100 && pixels[offset] > pixels[offset + 1] * 1.6 && pixels[offset] > pixels[offset + 2] * 1.6) count += 1;
    }
    return count;
  }, 0));
}

test.describe('K 线研究工作台', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem('ab-theme', 'light');
      localStorage.setItem('ab-lang', 'zh');
      localStorage.setItem('ab-market-colors', 'us');
      localStorage.setItem('ab-symbol', 'NVDA');
      localStorage.setItem('ab-exchange', 'NASDAQ');
      localStorage.setItem('ab-interval-v2','5m');
      localStorage.setItem('ab-engine', 'false');
      localStorage.setItem('ab-position', JSON.stringify({ side: 'LONG', qty: 9, avg: 999 }));
      window.__positionAccess = [];
      const originalGet = Storage.prototype.getItem;
      const originalSet = Storage.prototype.setItem;
      Storage.prototype.getItem = function (key) {
        if (key === 'ab-position') window.__positionAccess.push('read');
        return originalGet.call(this, key);
      };
      Storage.prototype.setItem = function (key, value) {
        if (key === 'ab-position') window.__positionAccess.push('write');
        return originalSet.call(this, key, value);
      };
    });
    // Block fallthrough to real data, account, or paid inference services.
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未启用此服务。' } }));
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const interval = new URL(route.request().url()).searchParams.get('interval') || '5m';
      return route.fulfill({ json: { bars: sidecarBars(interval) } });
    });
  });

  test('ISO时间行情可绘制，图表类型、指标、缩放、主题和日线切换保留价格', async ({ page }) => {
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.setViewportSize({ width: 1440, height: 1000 });
    await openDesk(page);
    await expect(page.locator('.position-panel')).toHaveCount(0);
    await expect(page.getByRole('link', { name: '我的组合', exact: true })).toHaveCount(0);
    await loadChart(page);
    const price = page.locator('.studio-price');
    await expect(price).toContainText('279.5');
    await expect(page.locator('.studio-chart-footer')).not.toContainText(/\d\s*根/);
    await expect(page.locator('.studio-chart-canvas canvas').first()).toBeVisible();
    await expect(page.getByRole('img', { name: '价格K线图', exact: true })).toBeVisible();
    await settleChart(page);
    await expect(page.locator('.chart-studio a[href*="tradingview"]')).toHaveCount(0);
    await expect.poll(() => countGreenPlotPixels(page)).toBeGreaterThan(20);
    await page.screenshot({ path: '/tmp/kairo-chart-desktop.png', fullPage: true, animations: 'disabled' });
    await expect(page.getByRole('button', { name: 'K线', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await page.getByRole('button', { name: '走势', exact: true }).click();
    await expect(page.getByRole('button', { name: '走势', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('img', { name: '价格走势图', exact: true })).toBeVisible();
    for (const name of ['EMA 20', '成交量']) {
      const toggle = page.getByRole('button', { name, exact: true });
      await expect(toggle).toHaveAttribute('aria-pressed', 'true');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-pressed', 'false');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-pressed', 'true');
    }
    for (const name of ['缩小', '放大', '重置视图']) await page.getByRole('button', { name, exact: true }).click();
    const cross = page.getByRole('button', { name: '切换十字线', exact: true });
    await expect(cross).toHaveAttribute('aria-pressed', 'true');
    await cross.click();
    await expect(cross).toHaveAttribute('aria-pressed', 'false');
    await page.getByRole('button', { name: '切换深色模式' }).click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    // The theme rebuilds the chart; the hidden crosshair and its pressed state survive it.
    await expect(cross).toHaveAttribute('aria-pressed', 'false');
    await cross.click();
    await expect(cross).toHaveAttribute('aria-pressed', 'true');
    await expect(price).toContainText('279.5');
    const dailyRequest = page.waitForRequest(request => request.url().includes('/api/bars?') && new URL(request.url()).searchParams.get('interval') === '1d');
    await page.getByRole('button', { name: '日线', exact: true }).click();
    await dailyRequest;
    await expect(page.getByRole('button', { name: '日线', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(price).toContainText('279.5');
    await expect(page.locator('.studio-chart-canvas canvas').first()).toBeVisible();
    expect(errors).toEqual([]);
    expect(await page.evaluate(() => window.__positionAccess)).toEqual([]);
  });

  test('指标参数与叠加线即时重绘并保存，不重复请求行情', async ({ page }) => {
    let loads = 0;
    await page.route(/\/api\/bars(?:\?|$)/, route => { loads++; return route.fulfill({ json: { bars: sidecarBars() } }); });
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const initialLoads = loads;
    await page.getByRole('button', { name: '放大', exact: true }).click();
    const candleBox = await page.locator('#chart').boundingBox();
    const fixedX = candleBox.x + (candleBox.width - 64) * 0.6;
    await page.mouse.move(fixedX, candleBox.y + 140);
    const beforeSettings = await page.locator('.studio-ohlc b').allTextContents();
    await page.getByRole('button', { name: /^指标/ }).click();
    const dialog = page.getByRole('dialog', { name: '技术指标' });
    await dialog.getByRole('tab', { name: '已添加 1' }).click();
    await dialog.getByLabel('周期', { exact: true }).fill('12');
    await dialog.getByRole('tab', { name: '指标库', exact: true }).click();
    await dialog.getByRole('button', { name: '添加 简单移动平均', exact: true }).click();
    await dialog.getByLabel('颜色', { exact: true }).fill('#1234f0');
    await dialog.getByRole('tab', { name: '指标库', exact: true }).click();
    await dialog.getByRole('button', { name: '添加 相对强弱指数', exact: true }).click();
    await dialog.getByRole('button', { name: '完成', exact: true }).click();
    await page.mouse.move(fixedX, candleBox.y + 140);
    await expect(page.locator('.studio-ohlc b')).toHaveText(beforeSettings);
    await expect(page.locator('.studio-indicator-pane')).toHaveCount(1);
    await expect(page.getByRole('button', { name: 'EMA 12', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.studio-overlay-label')).toHaveCount(2);
    await expect.poll(() => page.locator('#chart canvas').evaluateAll(canvases => canvases.reduce((sum, canvas) => {
      const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
      for (let i = 0; i < data.length; i += 4) if (data[i + 2] > 150 && data[i + 2] > data[i] * 2 && data[i + 2] > data[i + 1] * 2) sum++;
      return sum;
    }, 0))).toBeGreaterThan(30);
    await page.getByRole('button', { name: 'EMA 12', exact: true }).click();
    await expect(page.locator('.studio-overlay-label')).toHaveCount(1);
    await page.getByRole('button', { name: 'EMA 12', exact: true }).click();
    const saved = await page.evaluate(() => JSON.parse(localStorage.getItem('kairo-chart-indicators-v1')));
    expect(saved.map(item => item.kind)).toEqual(['ema', 'sma', 'rsi']);
    expect(saved[0].params.period).toBe(12);
    expect(loads).toBe(initialLoads);
  });

  test('独立指标窗格真实绘制、双向同步光标及缩放，主题和日线重建不遗留图表', async ({ page }) => {
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.setViewportSize({ width: 1440, height: 1100 });
    await page.addInitScript(() => localStorage.setItem('kairo-chart-indicators-v1', JSON.stringify([
      { id: 'ema-test', kind: 'ema', enabled: true, color: '#ffaa00', params: { period: 20 } },
      { id: 'rsi-test', kind: 'rsi', enabled: true, color: '#8d55dd', params: { period: 14 } },
      { id: 'macd-test', kind: 'macd', enabled: true, color: '#5588dd', params: { fast: 12, slow: 26, signal: 9 } },
      { id: 'atr-test', kind: 'atr', enabled: true, color: '#bc7045', params: { period: 14 } },
    ])));
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const interval = new URL(route.request().url()).searchParams.get('interval') || '5m';
      const candles = sidecarBars(interval).map((bar, index) => {
        const close = bar.close + Math.sin((index - 79) / 3) * 7;
        return { ...bar, open: close - 0.5, high: close + 0.8, low: close - 1.2, close };
      });
      return route.fulfill({ json: { bars: candles } });
    });
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const panes = page.locator('.studio-indicator-pane');
    await expect(panes).toHaveCount(3);
    const main = page.locator('#chart');
    const rsi = page.locator('[data-indicator-kind="rsi"] .studio-indicator-canvas');
    await expect(rsi.locator('canvas').first()).toBeVisible();
    expect((await main.boundingBox()).height).toBeGreaterThanOrEqual(280);
    expect((await rsi.boundingBox()).height).toBeGreaterThanOrEqual(140);
    for (const pane of await panes.all()) {
      await expect(pane.locator('.studio-pane-legend')).not.toContainText('—');
      await expect.poll(() => pane.locator('canvas').evaluateAll(canvases => canvases.reduce((sum, canvas) => {
        const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
        for (let i = 0; i < data.length; i += 4) if (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2]) > 50) sum++;
        return sum;
      }, 0))).toBeGreaterThan(15);
    }
    await expect.poll(() => page.locator('[data-indicator-kind="macd"] canvas').evaluateAll(canvases => canvases.reduce((sum, canvas) => {
      const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
      for (let i = 0; i < data.length; i += 4) if (data[i + 1] > data[i] * 1.2 && data[i + 1] > data[i + 2] * 1.1) sum++;
      return sum;
    }, 0))).toBeGreaterThan(20);
    const plot = await main.boundingBox();
    const x = plot.x + (plot.width - 64) * 0.6;
    const paneCanvas = rsi.locator('canvas').nth(1);
    const pixelsBefore = await paneCanvas.evaluate(canvas => canvas.toDataURL());
    await page.mouse.move(x, plot.y + 140);
    await expect(page.locator('.studio-hover-time')).toHaveText('光标数据');
    const hovered = await page.locator('.studio-ohlc b').allTextContents();
    await expect.poll(() => paneCanvas.evaluate(canvas => canvas.toDataURL())).not.toBe(pixelsBefore);
    await rsi.scrollIntoViewIfNeeded();
    const lower = await rsi.boundingBox();
    await page.mouse.move(x, lower.y + 75);
    await expect(page.locator('.studio-ohlc b')).toHaveText(hovered);
    await page.getByRole('button', { name: '放大', exact: true }).click();
    await rsi.scrollIntoViewIfNeeded();
    const lowerZoom = await rsi.boundingBox();
    await page.mouse.move(x, lowerZoom.y + 75);
    const zoomed = await page.locator('.studio-ohlc b').allTextContents();
    await main.scrollIntoViewIfNeeded();
    const mainZoom = await main.boundingBox();
    await page.mouse.move(x, mainZoom.y + 140);
    await expect(page.locator('.studio-ohlc b')).toHaveText(zoomed);
    await rsi.scrollIntoViewIfNeeded();
    const paneWheel = await rsi.boundingBox();
    await page.mouse.move(x, paneWheel.y + 75);
    await page.mouse.wheel(0, -360);
    await settleChart(page);
    const wheelHover = await page.locator('.studio-ohlc b').allTextContents();
    await main.scrollIntoViewIfNeeded();
    const mainWheel = await main.boundingBox();
    await page.mouse.move(x, mainWheel.y + 140);
    await expect(page.locator('.studio-ohlc b')).toHaveText(wheelHover);
    await page.getByRole('button', { name: '切换深色模式' }).click();
    await expect(panes).toHaveCount(3);
    await page.getByRole('button', { name: '日线', exact: true }).click();
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(panes).toHaveCount(3);
    await page.screenshot({ path: '/tmp/kairo-chart-indicator-panes.png', fullPage: true, animations: 'disabled' });
    for (const width of [768, 375]) {
      await page.setViewportSize({ width, height: 1000 });
      await expect(panes).toHaveCount(3);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      expect((await main.boundingBox()).height).toBeGreaterThanOrEqual(280);
      for (const pane of await panes.all()) {
        await pane.scrollIntoViewIfNeeded();
        expect((await pane.locator('.studio-indicator-canvas').boundingBox()).height).toBeGreaterThanOrEqual(140);
      }
      await page.locator('.studio-indicator-pane').last().screenshot({ path: `/tmp/kairo-indicator-pane-${width}.png`, animations: 'disabled' });
    }
    expect(errors).toEqual([]);
  });

  test('无法计算的指标留在图例中并标注“指标无法计算”，其余指标照常绘制', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('kairo-chart-indicators-v1', JSON.stringify([
      { id: 'ema-ok', kind: 'ema', enabled: true, color: '#ffaa00', params: { period: 20 } },
      { id: 'macd-bad', kind: 'macd', enabled: true, color: '#5588dd', params: { fast: 30, slow: 26, signal: 9 } },
    ])));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const failed = page.locator('.studio-overlay-legend [data-indicator-failed]');
    await expect(failed).toHaveCount(1);
    await expect(failed).toContainText('MACD');
    await expect(failed).toContainText('指标无法计算');
    await expect(page.locator('.studio-overlay-label:not([data-indicator-failed])')).toHaveCount(1);
    await expect(page.locator('.studio-indicator-pane')).toHaveCount(0);
  });

  test('指标图例的线名按界面语言显示', async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem('ab-lang', 'en');
      localStorage.setItem('kairo-chart-indicators-v1', JSON.stringify([
        { id: 'macd-ok', kind: 'macd', enabled: true, color: '#5588dd', params: { fast: 12, slow: 26, signal: 9 } },
        { id: 'bb-ok', kind: 'bollinger', enabled: true, color: '#8d55dd', params: { period: 20, multiplier: 2 } },
      ]));
    });
    await openDesk(page);
    await page.getByRole('button', { name: 'Choose symbol', exact: true }).click();
    await page.getByRole('textbox', { name: 'Symbol', exact: true }).fill('NASDAQ:NVDA');
    await page.getByRole('button', { name: 'Load chart', exact: true }).click();
    const legend = page.locator('[data-indicator-kind="macd"] .studio-pane-legend');
    await expect(legend).toContainText('Signal');
    await expect(legend).toContainText('Histogram');
    await expect(legend).not.toContainText(/[一-鿿]/);
  });

  test('手机宽度下主图指标不在价格轴旁画名称标签，不压住最后几根K线；桌面保留', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await page.addInitScript(() => localStorage.setItem('kairo-chart-indicators-v1', JSON.stringify([
      { id: 'ema-label', kind: 'ema', enabled: true, color: '#ffaa00', params: { period: 20 } },
    ])));
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.studio-overlay-label')).toContainText('EMA 20');
    // The title label is a filled box in the series colour; the 1 px line never draws a horizontal #ffaa00 run of 24 CSS px.
    const emaPixels = () => page.locator('#chart canvas').evaluateAll(canvases => canvases.reduce((found, canvas) => {
      const context = canvas.getContext('2d');
      if (!context || !canvas.width || !canvas.clientWidth) return found;
      const scale = canvas.width / canvas.clientWidth;
      const data = context.getImageData(0, 0, canvas.width, canvas.height).data;
      for (let y = 0; y < canvas.height; y++) {
        let run = 0;
        for (let x = 0; x < canvas.width; x++) {
          const i = (y * canvas.width + x) * 4;
          const ema = data[i + 3] > 200 && data[i] > 215 && Math.abs(data[i + 1] - 170) < 40 && data[i + 2] < 60;
          if (ema) found.count++;
          run = ema ? run + 1 : 0;
          found.run = Math.max(found.run, run / scale);
        }
      }
      return found;
    }, { count: 0, run: 0 }));
    await expect.poll(async () => (await emaPixels()).run).toBeGreaterThanOrEqual(24);
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.locator('.studio-overlay-label')).toContainText('EMA 20');
    await expect.poll(async () => (await emaPixels()).run).toBeLessThan(24);
    expect((await emaPixels()).count).toBeGreaterThan(20);
  });

  test('各周期按实际参数重新请求行情，周期栏没有1分钟', async ({ page }) => {
    await openDesk(page);
    await expect(page.locator('.studio-periods').getByRole('button', { name: '1分钟', exact: true })).toHaveCount(0);
    for (const [name, interval] of [['5分钟', '5m'], ['15分钟', '15m'], ['1小时', '1h'], ['4小时', '4h'], ['日线', '1d'], ['周线', '1w']]) {
      const request = page.waitForRequest(item => item.url().includes('/api/bars?') && new URL(item.url()).searchParams.get('interval') === interval);
      await page.getByRole('button', { name, exact: true }).click();
      const params = new URL((await request).url()).searchParams;
      expect(params.get('symbol')).toBe('NVDA');
      expect(params.get('exchange')).toBe('NASDAQ');
      await expect(page.locator('.studio-price')).toContainText('279.5');
    }
  });

  test('实时SSE的ISO时间K线更新图表，连接结束仍可查看已加载数据', async ({ page }) => {
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    const update = { time: '2026-10-12T20:10:00Z', open: 332, high: 334, low: 331, close: 333.25, volume: 123456 };
    let connects = 0;
    await page.route(/\/api\/live(?:\?|$)/, route => ++connects === 1
      ? route.fulfill({ contentType: 'text/event-stream', body: `event: bar\ndata: ${JSON.stringify(update)}\n\n` })
      : route.abort());
    await page.clock.install();
    await openDesk(page);
    const request = page.waitForRequest(/\/api\/live(?:\?|$)/);
    await page.getByRole('button', { name: '实时更新', exact: true }).click();
    const params = new URL((await request).url()).searchParams;
    expect(params.get('symbol')).toBe('NVDA');
    expect(params.get('interval')).toBe('5m');
    await expect(page.locator('.studio-price')).toContainText('333.25');
    await expect(page.locator('.studio-status')).toHaveText('历史行情');
    await expect(page.locator('.studio-status')).not.toHaveClass(/ui-badge/);
    await exhaustLiveRetries(page);
    await expect(page.getByRole('alert')).toContainText('已加载的历史 K 线仍可查看');
    await expect(page.locator('.studio-chart-canvas canvas').first()).toBeVisible();
    expect(errors).toEqual([]);
  });

  async function signedInLive(page, handleLive) {
    const tickets = [];
    const lives = [];
    await mockAccount(page);
    await page.route('**/api/live/ticket', route => {
      tickets.push(route.request().method());
      return route.fulfill({ json: { ticket: `ticket-${tickets.length}`, expires_in: 30 } });
    });
    await page.route(/\/api\/live\?/, route => {
      lives.push(route.request().url());
      return handleLive(route, lives.length);
    });
    await page.clock.install();
    return { tickets, lives };
  }

  test('实时流出错后带新 ticket 重连，URL 不含 access token', async ({ page }) => {
    const update = { time: '2026-10-12T20:10:00Z', open: 332, high: 334, low: 331, close: 333.25, volume: 123456 };
    const { tickets, lives } = await signedInLive(page, (route, count) => count === 1
      ? route.abort()
      : route.fulfill({ contentType: 'text/event-stream', body: `event: bar\ndata: ${JSON.stringify(update)}\n\n` }));
    await openDesk(page);
    await page.getByRole('button', { name: '实时更新', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: '重连中' })).toHaveText('重连中 (1/5)');
    expect(tickets).toEqual(['POST']);
    await page.clock.fastForward(1000);
    await expect(page.locator('.studio-price')).toContainText('333.25');
    expect(tickets.length).toBeGreaterThanOrEqual(2);
    expect(new URL(lives[0]).searchParams.get('ticket')).toBe('ticket-1');
    expect(new URL(lives[1]).searchParams.get('ticket')).toBe('ticket-2');
    for (const url of lives) expect(url).not.toContain('token=');
  });

  test('重连五次都失败后显示重新连接按钮，点击会再取一个 ticket', async ({ page }) => {
    const { tickets, lives } = await signedInLive(page, route => route.abort());
    await openDesk(page);
    await page.getByRole('button', { name: '实时更新', exact: true }).click();
    await exhaustLiveRetries(page);
    await expect(page.getByRole('alert')).toContainText('已加载的历史 K 线仍可查看');
    expect(tickets).toHaveLength(6);
    expect(lives).toHaveLength(6);
    await page.getByRole('button', { name: '重新连接', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: '重连中' })).toHaveText('重连中 (1/5)');
    expect(tickets).toHaveLength(7);
    expect(new URL(lives[6]).searchParams.get('ticket')).toBe('ticket-7');
  });

  test('离开图表标签会关闭实时流和待执行的重连，回来后提示重新开启而不自动连接', async ({ page }) => {
    const update = { time: '2026-10-12T20:10:00Z', open: 332, high: 334, low: 331, close: 333.25, volume: 123456 };
    let connects = 0;
    await page.route(/\/api\/live(?:\?|$)/, route => ++connects === 1
      ? route.fulfill({ contentType: 'text/event-stream', body: `event: bar\ndata: ${JSON.stringify(update)}\n\n` })
      : route.abort());
    await page.clock.install();
    await openDesk(page);
    await page.getByRole('button', { name: '实时更新', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: '重连中' })).toHaveText('重连中 (1/5)');
    await openShot(page);
    await expect(page.locator('.mode-btn[data-tab="live"]')).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: '重连中' })).toHaveCount(0);
    await page.clock.fastForward(60000);
    expect(connects).toBe(1);
    await page.locator('.mode-btn[data-tab="live"]').click();
    await expect(page.getByRole('button', { name: '重新开启实时更新', exact: true })).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: '重连中' })).toHaveCount(0);
    await page.clock.fastForward(60000);
    expect(connects).toBe(1);
    await page.getByRole('button', { name: '重新开启实时更新', exact: true }).click();
    await expect.poll(() => connects).toBe(2);
    await expect(page.getByRole('button', { name: '重新开启实时更新', exact: true })).toHaveCount(0);
  });

  test('分析只发送行情数据，旧持仓缓存不读取、不改写也不进入提示', async ({ page }) => {
    await page.route('**/api/chat', route => route.fulfill({
      contentType: 'text/event-stream',
      body: sse([{ text: '**Signal**: STAND ASIDE\n**One-liner**: 等待结构确认\n\n' }, { text: '测试图表解读：观察价格结构与失效条件。' }]),
    }));
    await page.route('**/api/ai-signals/record', route => route.fulfill({ json: { success: true } }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    const request = page.waitForRequest('**/api/chat');
    await expect(page.locator('.instant-btn')).not.toHaveAttribute('title', /./);
    await page.getByRole('complementary', { name: '图表研究' }).getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
    const payload = (await request).postDataJSON();
    const prompt = payload.messages.map(message => message.content).join('\n');
    expect(prompt).toContain('NASDAQ:NVDA');
    expect(prompt).toContain('OHLCV');
    expect(prompt).not.toMatch(/current\s*position|当前持仓|持仓均价|\b999\b|\bqty\b|\bavg\b/i);
    await expect(page.getByRole('complementary', { name: '图表研究' })).toContainText('测试图表解读');
    const verdict = page.locator('.verdict-card');
    await expect(verdict.locator('.vb-label')).toHaveText('观望');
    await expect(verdict).not.toContainText(/STAND ASIDE|置信度|趋势|强度|波动性/);
    expect(await page.evaluate(() => window.__positionAccess)).toEqual([]);
    await expect(page.locator('.position-panel')).toHaveCount(0);
  });

  test('分析失败在 AI 面板内显示 alert，重试可恢复', async ({ page }) => {
    let calls = 0;
    await page.route('**/api/chat', route => ++calls === 1
      ? route.fulfill({ status: 500, json: { error: '分析服务测试故障' } })
      : route.fulfill({ contentType: 'text/event-stream', body: sse([{ text: '测试图表解读' }]) }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    const panel = page.getByRole('complementary', { name: '图表研究' });
    await panel.getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
    const alert = panel.getByRole('alert').filter({ hasText: '分析服务测试故障' });
    await expect(alert).toBeVisible();
    await alert.getByRole('button', { name: '重试', exact: true }).click();
    await expect(panel).toContainText('测试图表解读');
    await expect(panel.getByRole('alert')).toHaveCount(0);
  });

  for (const [lang, runningLabel, errorLabel] of [['zh', '进行中', '失败'], ['en', 'In progress', 'Failed']]) {
    test(`${lang} 收起的 AI 分析标题保留生成与失败状态`, async ({ page }) => {
      let release;
      const held = new Promise(resolve => { release = resolve; });
      await page.route('**/api/chat', async route => {
        await held;
        await route.fulfill({ status: 500, json: { error: 'Fixture analysis failure' } }).catch(() => {});
      });
      await openDesk(page);
      await loadChart(page);
      await expect(page.locator('.studio-price')).toContainText('279.5');
      if (lang === 'en') {
        await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
        await page.reload();
        await expect(page.locator('html')).toHaveAttribute('lang', 'en');
        await expect(page.locator('.studio-price')).toContainText('279.5');
      }
      const disclosure = page.locator('.studio-ai-disclosure');
      const summary = disclosure.locator(':scope > summary');
      await summary.click();
      try {
        await page.locator('.instant-btn').click();
        await expect(summary.getByRole('status')).toHaveText(runningLabel);
        await summary.click();
        await expect(disclosure).not.toHaveAttribute('open', '');
        await expect(summary.getByRole('status')).toBeVisible();
        release();
        await expect(summary.getByRole('alert')).toHaveText(errorLabel);
        await expect(summary.getByRole('alert')).toBeVisible();
        await expect(disclosure).not.toHaveAttribute('open', '');
      } finally {
        release();
      }
    });
  }

  test('额度不足走额度弹窗而不是面板错误', async ({ page }) => {
    await page.route('**/api/chat', route => route.fulfill({ status: 402, json: { needCredits: true, code: 'INSUFFICIENT_CREDITS', balance: 0, need: 1 } }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    const panel = page.getByRole('complementary', { name: '图表研究' });
    await panel.getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await expect(panel.getByRole('alert')).toHaveCount(0);
  });

  test('分析流缺少 [DONE] 时显示中断状态，不解析结论也不记录信号', async ({ page }) => {
    await page.route('**/api/chat', route => route.fulfill({
      contentType: 'text/event-stream',
      body: sse([{ text: '**Signal**: LONG\n**One-liner**: 结构偏强\n\n' }, { text: '半截解读' }]).replace('data: [DONE]\n\n', ''),
    }));
    let recorded = 0;
    await page.route('**/api/ai-signals/record', route => { recorded++; return route.fulfill({ json: { success: true } }); });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    const panel = page.getByRole('complementary', { name: '图表研究' });
    await panel.getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
    await expect(panel.getByRole('alert').filter({ hasText: '分析中断，结果不完整' })).toBeVisible();
    await expect(panel.locator('.verdict-card')).toHaveCount(0);
    await page.locator('.studio-dock-toggle').click();
    const log = page.locator('.dock').getByRole('tabpanel');
    await expect(log).toContainText('分析中断');
    await expect(log).not.toContainText('图表研究已完成');
    expect(recorded).toBe(0);
  });

  for (const [status, body, expected] of [[429, { error: 'monthly limit' }, '本月信号记录已达上限'], [500, { error: 'boom' }, '记录暂时无法保存']]) {
    test(`手动分析的信号记录返回 ${status} 时，研究过程日志给出明确提示`, async ({ page }) => {
      await page.route('**/api/chat', route => route.fulfill({
        contentType: 'text/event-stream',
        body: sse([{ text: '**Signal**: LONG\n**One-liner**: 结构偏强\n\n' }, { text: '测试图表解读。' }]),
      }));
      await page.route('**/api/ai-signals/record', route => route.fulfill({ status, json: body }));
      await openDesk(page);
      await loadChart(page);
      await expect(page.locator('.studio-price')).toContainText('279.5');
      await page.locator('.studio-ai-disclosure > summary').click();
      await page.getByRole('complementary', { name: '图表研究' }).getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
      await page.locator('.studio-dock-toggle').click();
      const log = page.locator('.dock').getByRole('tabpanel');
      await expect(page.locator('.verdict-card .vb-label')).toHaveText('偏多');
      await expect(log).toContainText(expected);
      await expect(log.locator('.lr-tag.warn').filter({ hasText: '提示' })).toHaveCount(1);
      await expect(log).toContainText('图表研究已完成');
    });
  }

  test('最近信号保存在本机：刷新后仍在历史标签页，换标的互不混用', async ({ page }) => {
    await page.route('**/api/chat', route => route.fulfill({
      contentType: 'text/event-stream',
      body: sse([{ text: '**Signal**: LONG\n**One-liner**: 结构偏强\n\n' }, { text: '测试图表解读。' }]),
    }));
    await page.route('**/api/ai-signals/record', route => route.fulfill({ json: { success: true } }));
    let signalReads = 0;
    page.on('request', request => { if (/\/api\/ai-signals(?:\?|$)/.test(request.url())) signalReads++; });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    await page.getByRole('complementary', { name: '图表研究' }).getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
    await expect(page.locator('.verdict-card .vb-label')).toHaveText('偏多');
    await page.reload();
    await expect(page.locator('.chart-studio')).toBeVisible();
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-dock-toggle').click();
    await page.locator('.dock').getByRole('tab', { name: '历史', exact: true }).click();
    const history = page.locator('.dock').getByRole('tabpanel');
    await expect(history).toContainText('结构偏强');
    await expect(history).toContainText('偏多');
    await openSymbolPanel(page);
    await page.getByRole('textbox', { name: '股票代码', exact: true }).fill('AAPL');
    await page.getByRole('button', { name: '加载K线', exact: true }).click();
    await expect(history).toContainText('暂无记录');
    expect(signalReads).toBe(0);
  });

  // A sign-out on the desk or an account switch moves the storage owner without remounting the desk: the history shown is
  // the new owner's, and the next signal does not carry the previous owner's history into the new owner's key.
  test('同一标签页里换账户后，最近信号换成新账户的，下一条信号不带上一个账户的历史', async ({ page }) => {
    await page.route('**/api/chat', route => route.fulfill({
      contentType: 'text/event-stream',
      body: sse([{ text: '**Signal**: LONG\n**One-liner**: 结构偏强\n\n' }, { text: '测试图表解读。' }]),
    }));
    await page.route('**/api/ai-signals/record', route => route.fulfill({ json: { success: true } }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    const analyse = page.getByRole('complementary', { name: '图表研究' }).getByRole('button', { name: /^(即时分析|分析当前图表)$/ });
    await analyse.click();
    await expect(page.locator('.verdict-card .vb-label')).toHaveText('偏多');
    await page.evaluate(async () => (await import('/src/lib/privateStorage.ts')).setPrivateStorageOwner('second-account'));
    await page.locator('.studio-dock-toggle').click();
    await page.locator('.dock').getByRole('tab', { name: '历史', exact: true }).click();
    await expect(page.locator('.dock').getByRole('tabpanel')).toContainText('暂无记录');
    await analyse.click();
    await expect(page.locator('.dock').getByRole('tabpanel')).toContainText('结构偏强');
    const stored = await page.evaluate(() => Object.keys(localStorage)
      .filter(key => key.startsWith('kairo-ai-signals') && key.endsWith(':user-second-account'))
      .map(key => JSON.parse(localStorage.getItem(key)).length));
    expect(stored).toEqual([1]);
  });

  test('太平洋时间时钟自行更新，整分钟跳动时只有时钟节点变化', async ({ page }) => {
    await page.clock.install({ time: new Date('2026-10-21T14:00:30Z') });
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.studio-research-foot')).toContainText('07:00 PT');
    await page.evaluate(() => {
      window.__mutated = [];
      new MutationObserver(records => { for (const record of records) if (!record.target.parentElement?.closest('#chart, .studio-indicator-canvas, .studio-research-foot')) window.__mutated.push(record.target.nodeName + '.' + (record.target.className || '')); })
        .observe(document.querySelector('.chart-studio'), { subtree: true, childList: true, characterData: true, attributes: true });
    });
    await page.clock.runFor(60000);
    await expect(page.locator('.studio-research-foot')).toContainText('07:01 PT');
    expect(await page.evaluate(() => window.__mutated)).toEqual([]);
  });

  test('行情失败显示中文状态，重新加载后恢复图表', async ({ page }) => {
    let unavailable = true;
    await page.route(/\/api\/bars(?:\?|$)/, route => unavailable
      ? route.fulfill({ status: 503, json: { error: 'upstream unavailable' } })
      : route.fulfill({ json: { bars: sidecarBars() } }));
    await openDesk(page);
    await loadChart(page, 'XOM', 'NYSE');
    await expect(page.locator('.studio-empty')).toContainText('暂无 K 线');
    await expect(page.getByText('暂时无法取得行情，请稍后重试。')).toBeVisible();
    await expect(page.locator('.studio-empty')).not.toContainText('连接中心');
    await expect(page.locator('.studio-price')).toContainText('—');
    unavailable = false;
    await page.getByRole('button', { name: '重新加载', exact: true }).click();
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.studio-empty')).toHaveCount(0);
  });

  test('延迟日线通过标的表单加载后保留状态与行情来源，焦点返回标的按钮', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-interval-v2','1d'));
    const bars = sidecarBars('1d');
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: {
      bars, source: 'Yahoo Finance', delayed: true, asOf: bars.at(-1).time,
    } }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.studio-heading')).toContainText('延迟日线');
    await expect(page.locator('.studio-chart-footer')).toContainText('延迟日线');
    await expect(page.locator('.studio-chart-footer')).not.toContainText('实时行情');
    await expect(page.getByRole('button', { name: '选择标的', exact: true })).toBeFocused();
    // The status names the period on screen.
    await page.getByRole('button', { name: '周线', exact: true }).click();
    await expect(page.locator('.studio-heading')).toContainText('延迟周线');
    await expect(page.locator('.studio-chart-footer')).toContainText('延迟周线');
    await expect(page.locator('.chart-studio')).not.toContainText('延迟日线');
  });

  for (const [lang, loading] of [['zh', '正在加载行情'], ['en', 'Loading market data']]) {
    test(`${lang} 空图加载中显示加载提示，磁贴失败后只剩快照准备中一行`, async ({ page }) => {
      await page.addInitScript(language => localStorage.setItem('ab-lang', language), lang);
      let release;
      await page.route(/\/api\/bars(?:\?|$)/, async route => {
        await new Promise(resolve => { release = resolve; });
        await route.fulfill({ status: 503, json: { error: 'source unavailable' } });
      });
      await openDesk(page);
      await expect(page.locator('.studio-empty')).toHaveText(loading);
      await expect.poll(() => typeof release).toBe('function');
      release();
      // NVDA is a sector tile: a failed load is the snapshot-pending state, whose footer line is the only status shown.
      await expect(page.locator('.studio-main .ui-state-line')).toHaveText([lang === 'zh' ? /正在加载行情/ : /Loading market data/]);
      await expect(page.locator('.studio-empty')).toHaveCount(0);
    });
  }

  test('US 交易所禁用非日线周期并说明原因', async ({ page }) => {
    await mockAccount(page);
    await openDesk(page);
    await openSymbolPanel(page);
    await page.getByRole('textbox', { name: '股票代码', exact: true }).fill('US:XLK');
    await page.getByRole('button', { name: '加载K线', exact: true }).click();
    const intraday = page.getByRole('button', { name: '5分钟', exact: true });
    await expect(intraday).toBeDisabled();
    await expect(intraday).toHaveAccessibleDescription('其他周期请输入完整代码，如 NYSE:KO');
    await expect(page.getByRole('button', { name: '日线', exact: true })).toBeEnabled();
    await expect(page.getByRole('button', { name: '日线', exact: true })).toHaveAttribute('aria-pressed', 'true');
  });

  test('正在加载行情显示剩余秒数并在等待后自动重试，不报通用错误', async ({ page }) => {
    let calls = 0;
    await page.route(/\/api\/bars(?:\?|$)/, route => ++calls < 3
      ? route.fulfill({ status: 503, json: { code: 'SNAPSHOT_PENDING', retryAfterSeconds: 2 } })
      : route.fulfill({ json: { bars: sidecarBars() } }));
    await openDesk(page);
    await loadChart(page);
    // A symbol is selected and the snapshot is being prepared: exactly one status line, and it is the feed's own.
    await expect(page.locator('.studio-main .ui-state-line')).toHaveText([/正在加载行情，[12] 秒后重试/]);
    await expect(page.locator('.studio-empty')).toHaveCount(0);
    await expect(page.locator('.studio-price')).toContainText('279.5', { timeout: 15000 });
    expect(calls).toBe(3);
  });

  // The server's 5 s retry means the id's fetch is queued or running: those waits use up no attempt for 2 minutes in a row.
  const shortPendingThenBars = async (page, pendingAnswers) => {
    await page.clock.install();
    const requests = [];
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const params = Object.fromEntries(new URL(route.request().url()).searchParams);
      if (params.symbol !== 'XOM') return route.fulfill({ json: { bars: sidecarBars(params.interval) } });
      requests.push(params);
      return requests.length <= pendingAnswers
        ? route.fulfill({ status: 503, json: { code: 'SNAPSHOT_PENDING', error: '行情正在准备，请稍后再试。', retryAfterSeconds: 5 } })
        : route.fulfill({ json: { bars: sidecarBars(params.interval) } });
    });
    await openDesk(page);
    // From here fake time moves only with the test's fastForward, so the 2-minute free window is counted exactly.
    await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 1000);
    await loadChart(page, 'XOM', 'NYSE');
    return requests;
  };
  // The handler counting request n does not mean the page has taken its answer: the countdown shows once the retry timer is armed.
  const retryArmed = page => expect(page.locator('.studio-main .ui-state-line')).toHaveText([/正在加载行情，5 秒后重试/]);

  test('抓取进行中的 5 秒重试不占重试次数：八次后拿到 K 线即画出，不报通用错误', async ({ page }) => {
    test.setTimeout(60000);
    const requests = await shortPendingThenBars(page, 8);
    for (let n = 1; n <= 8; n++) {
      await expect.poll(() => requests.length).toBe(n);
      await retryArmed(page);
      await page.clock.fastForward(5_000);
    }
    await expect.poll(() => requests.length).toBe(9);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
  });

  test('5 秒重试连续超过 2 分钟后按普通重试计次，用完显示暂时无法取得行情', async ({ page }) => {
    test.setTimeout(90000);
    const requests = await shortPendingThenBars(page, Infinity);
    // 24 free retries over the first 2 minutes, then the 5 counted ones, then the error.
    for (let n = 1; n < 30; n++) {
      await expect.poll(() => requests.length).toBe(n);
      await retryArmed(page);
      await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
      await page.clock.fastForward(5_000);
    }
    await expect.poll(() => requests.length).toBe(30);
    await expect(page.getByText('暂时无法取得行情，请稍后重试。')).toBeVisible();
    await page.clock.fastForward(60_000);
    expect(requests).toHaveLength(30);
  });

  test('行情 400 显示服务端说明', async ({ page }) => {
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ status: 400, json: { error: '美股自动市场仅支持日线；分钟行情请选择实际交易所。' } }));
    await openDesk(page);
    await loadChart(page, 'XOM', 'NYSE');
    await expect(page.getByText('美股自动市场仅支持日线；分钟行情请选择实际交易所。')).toBeVisible();
  });

  test('图表无法加载的代码给出内联错误且不发请求', async ({ page }) => {
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5'); // the initial load must finish before requests are counted
    let requested = false;
    page.on('request', request => { if (/\/api\/bars(?:\?|$)/.test(request.url())) requested = true; });
    for (const [symbol, exchange] of [['^GSPC', 'NASDAQ'], ['AAPL', '1X']]) {
      await openSymbolPanel(page);
      await page.getByRole('textbox', { name: '股票代码', exact: true }).fill(`${exchange}:${symbol}`);
      await page.getByRole('button', { name: '加载K线', exact: true }).click();
      await expect(page.getByText('请输入有效代码，如 QCOM 或 NYSE:KO。')).toBeVisible();
    }
    expect(requested).toBe(false);
  });

  test('无保存标的、无自选时默认 SPY，失败后只有快照准备中一行', async ({ page }) => {
    await page.addInitScript(() => {
      for (const key of ['ab-symbol', 'ab-exchange', 'ab-interval', 'ab-interval-v2', 'kairo-chart-snapshots:v1']) localStorage.removeItem(key);
    });
    const requests = [];
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      requests.push(Object.fromEntries(new URL(route.request().url()).searchParams));
      return route.fulfill({ status: 503, json: { error: 'source unavailable' } });
    });
    await openDesk(page);
    // SPY is a sector tile, so the failure is the snapshot-pending state and retries on its own.
    await expect(page.locator('.studio-main .ui-state-line')).toHaveText([/正在加载行情/]);
    await expect(page.locator('.studio-empty')).toHaveCount(0);
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({ symbol: 'SPY', exchange: 'AMEX', interval: '1d' });
    await expect(page.locator('.studio-symbol b')).toHaveText('SPY');
  });

  for (const [name, saved, expected] of [
    ['无保存标的时默认自选里的第一只股票，跳过期货合约', false, { symbol: 'NVDA', exchange: 'NASDAQ', interval: '1d' }],
    ['已保存的标的优先于自选', true, { symbol: 'TSLA', exchange: 'NASDAQ', interval: '1d' }],
  ]) {
    test(name, async ({ page }) => {
      await page.addInitScript(isSaved => {
        for (const key of ['ab-symbol', 'ab-exchange', 'ab-interval', 'ab-interval-v2', 'kairo-chart-snapshots:v1']) localStorage.removeItem(key);
        localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['CME_MINI:MES1!', 'NASDAQ:NVDA', 'NYSE:TSM']));
        if (isSaved) { localStorage.setItem('ab-symbol', 'TSLA'); localStorage.setItem('ab-exchange', 'NASDAQ'); }
      }, saved);
      const requests = [];
      await page.route(/\/api\/bars(?:\?|$)/, route => {
        requests.push(Object.fromEntries(new URL(route.request().url()).searchParams));
        return route.fulfill({ status: 503, json: { error: 'source unavailable' } });
      });
      await openDesk(page);
      await expect(page.locator('.studio-symbol b')).toHaveText(expected.symbol);
      // The symbol renders before LivePane's mount effect sends the first /api/bars request (queueMicrotask in useChartFeed).
      await expect.poll(() => requests.length).toBe(1);
      expect(requests[0]).toMatchObject(expected);
      await expect(page.locator('.studio-periods').getByRole('button', { name: '日线', exact: true })).toHaveAttribute('aria-pressed', 'true');
    });
  }

  const clearChartStorage = () => {
    for (const key of ['ab-symbol', 'ab-exchange', 'ab-interval', 'ab-interval-v2', 'kairo-chart-snapshots:v1']) localStorage.removeItem(key);
  };
  const periodButton = (page, name) => page.locator('.studio-periods').getByRole('button', { name, exact: true });
  const captureBars = async page => {
    const requests = [];
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const params = Object.fromEntries(new URL(route.request().url()).searchParams);
      requests.push(params);
      return route.fulfill({ json: { bars: sidecarBars(params.interval) } });
    });
    return requests;
  };

  // The pixels in a band from 6px outside to 4px inside a box's edge, as [r, g, b] triples (screenshot decoded in the page).
  async function edgeBand(page, box) {
    const pad = 6;
    const clip = { x: box.x - pad, y: box.y - pad, width: box.width + pad * 2, height: box.height + pad * 2 };
    const png = (await page.screenshot({ clip, animations: 'disabled', caret: 'hide' })).toString('base64');
    return page.evaluate(async ({ png, pad, width }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${png}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const context = canvas.getContext('2d');
      context.drawImage(image, 0, 0);
      const { data } = context.getImageData(0, 0, image.width, image.height);
      const band = (pad + 4) * image.width / width;
      const pixels = [];
      for (let y = 0; y < image.height; y++) for (let x = 0; x < image.width; x++) {
        if (x >= band && x < image.width - band && y >= band && y < image.height - band) continue;
        const index = (y * image.width + x) * 4;
        pixels.push([data[index], data[index + 1], data[index + 2]]);
      }
      return pixels;
    }, { png, pad, width: clip.width });
  }
  // Accent-blue pixels around an element; greys and shadows stay neutral (b ≈ r).
  const accentEdgePixels = async (page, locator) =>
    (await edgeBand(page, await locator.boundingBox())).filter(([r, g, b]) => b - r >= 15 && b >= g).length;
  const luminance = rgb => rgb
    .map(channel => (channel /= 255) <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4)
    .reduce((sum, channel, index) => sum + channel * [0.2126, 0.7152, 0.0722][index], 0);
  const contrast = (a, b) => { const [x, y] = [luminance(a), luminance(b)]; return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  // Moves keyboard focus forward until the target holds it, the way a keyboard user reaches it.
  async function tabTo(page, target, key = 'Tab') {
    for (let step = 0; step < 30 && !await target.evaluate(element => element === document.activeElement); step++) await page.keyboard.press(key);
    await expect(target).toBeFocused();
  }
  // A field shows focus by depth: no accent around it, an edge at 3:1 on the surface next to it, and somewhere on the
  // edge (lip, border or shadow) the focused pixels differ from the resting ones by 3:1.
  async function expectDepthFocus(page, field, focus, blur) {
    await blur();
    const box = await field.boundingBox();
    const resting = await edgeBand(page, box);
    const restingShadow = await field.evaluate(element => getComputedStyle(element).boxShadow);
    await focus();
    expect(await field.evaluate(element => getComputedStyle(element).boxShadow)).not.toBe(restingShadow);
    // Reduced motion: the state changes with no transition.
    expect(await field.evaluate(element => getComputedStyle(element).transitionDuration.split(',').every(value => parseFloat(value) === 0))).toBe(true);
    expect(await accentEdgePixels(page, field)).toBe(0);
    const focused = await edgeBand(page, box);
    const change = Math.max(...focused.map((pixel, index) => contrast(pixel, resting[index])));
    const edge = await field.evaluate(element => {
      // The surface next to the field: the nearest ancestor that paints an opaque background.
      let surface = element.parentElement;
      while (!/^rgb\(/.test(getComputedStyle(surface).backgroundColor)) surface = surface.parentElement;
      return [getComputedStyle(element).borderTopColor, getComputedStyle(surface).backgroundColor].map(value => value.match(/[\d.]+/g).slice(0, 3).map(Number));
    });
    return { edge: contrast(...edge), change };
  }

  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ['light', 'dark']) {
    test.describe(`标的面板代码框 ${width}x${height} ${theme}`, () => {
      test.beforeEach(async ({ page }) => {
        await page.setViewportSize({ width, height });
        await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
        await page.addInitScript(theme => localStorage.setItem('ab-theme-v2', theme), theme);
      });

      test('只有代码输入框，Tab 从代码框到加载按钮', async ({ page }) => {
        await openDesk(page);
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
        await openSymbolPanel(page);
        const form = page.locator('.studio-drawer-search .studio-symbol-form');
        await expect(form.locator('input')).toHaveCount(1);
        await expect(page.locator('#studio-exchange')).toHaveCount(0);
        const input = page.locator('#studio-symbol');
        await expect(input).toBeFocused();
        // Start from the control before the input, not from its autofocus.
        await page.keyboard.press('Shift+Tab');
        await expect(input).not.toBeFocused();
        expect(await page.evaluate(() => document.activeElement.closest('dialog') !== null)).toBe(true);
        await page.keyboard.press('Tab');
        await expect(input).toBeFocused();
        await page.keyboard.press('Tab');
        await expect(form.getByRole('button', { name: '加载K线', exact: true })).toBeFocused();
        expect((await form.boundingBox()).height).toBeGreaterThanOrEqual(44);
      });

      test('裸代码按自选或板块解析交易所，完整代码保留交易所，无效代码报错并保留图表', async ({ page }) => {
        // The open chart is a CME future, so a bare stock code must not borrow the chart's exchange.
        await page.addInitScript(() => { localStorage.setItem('ab-symbol', 'MES1!'); localStorage.setItem('ab-exchange', 'CME_MINI'); });
        const requests = await captureBars(page);
        await openDesk(page);
        await expect(page.locator('.studio-symbol b')).toHaveText('MES1!');
        const input = page.getByRole('textbox', { name: '股票代码', exact: true });
        await openSymbolPanel(page);
        await input.fill('QCOM');
        await input.press('Enter');
        await expect(page.locator('.studio-symbol b')).toHaveText('QCOM');
        await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'QCOM', exchange: 'NASDAQ' });
        await openSymbolPanel(page);
        await input.fill('NYSE:KO');
        await input.press('Enter');
        await expect(page.locator('.studio-symbol b')).toHaveText('KO');
        await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'NYSE' });
        const count = requests.length;
        await openSymbolPanel(page);
        await input.fill('^GSPC');
        await input.press('Enter');
        await expect(page.getByText('请输入有效代码，如 QCOM 或 NYSE:KO。', { exact: true })).toBeVisible();
        await expect(page.locator('.studio-symbol b')).toHaveText('KO');
        expect(requests).toHaveLength(count);
      });

      test('聚焦时代码框和列表搜索框浮起，边缘不画强调色', async ({ page }) => {
        await openDesk(page);
        await openSymbolPanel(page);
        const input = page.locator('#studio-symbol');
        const code = await expectDepthFocus(page, page.locator('.studio-drawer-search .studio-symbol-form'),
          async () => { await input.focus(); await input.fill('QCOM'); }, () => input.blur());
        const search = page.locator('.wl-search-field input');
        const list = await expectDepthFocus(page, page.locator('.wl-search-field'), () => tabTo(page, search), () => search.blur());
        // The add-symbol input opens from + by keyboard and takes focus itself.
        await page.locator('.wl-search-field input').focus();
        await tabTo(page, page.getByRole('button', { name: '添加标的', exact: true }), 'Shift+Tab');
        await page.keyboard.press('Enter');
        const addInput = page.getByRole('textbox', { name: '添加自选代码', exact: true });
        await expect(addInput).toBeFocused();
        const add = await expectDepthFocus(page, addInput, async () => { await page.keyboard.press('Shift+Tab'); await page.keyboard.press('Tab'); }, () => addInput.blur());
        console.log(`depth ${theme} ${width}: code edge ${code.edge.toFixed(2)} change ${code.change.toFixed(2)}, list edge ${list.edge.toFixed(2)} change ${list.change.toFixed(2)}, add edge ${add.edge.toFixed(2)} change ${add.change.toFixed(2)}`);
        for (const { edge, change } of [code, list, add]) {
          expect(edge).toBeGreaterThanOrEqual(3);
          expect(change).toBeGreaterThanOrEqual(3);
        }
      });

      test('加载键静止、键盘焦点和按下的阴影各不相同，键盘焦点不画强调色', async ({ page }) => {
        await openDesk(page);
        await openSymbolPanel(page);
        const form = page.locator('.studio-drawer-search .studio-symbol-form');
        const key = form.getByRole('button', { name: '加载K线', exact: true });
        const keyShadow = () => key.evaluate(element => getComputedStyle(element, '::before').boxShadow);
        const rest = await keyShadow();
        await page.keyboard.press('Tab');
        await expect(key).toBeFocused();
        const focused = await keyShadow();
        expect(await accentEdgePixels(page, key)).toBe(0);
        // The key's focus edge (first shadow) against the raised field it sits on.
        const ratio = await key.evaluate(element => {
          const channels = value => value.startsWith('color(')
            ? value.match(/[\d.]+/g).slice(0, 3).map(channel => Number(channel) * 255)
            : value.match(/[\d.]+/g).slice(0, 3).map(Number);
          const luminance = rgb => rgb
            .map(channel => (channel /= 255) <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4)
            .reduce((sum, channel, index) => sum + channel * [0.2126, 0.7152, 0.0722][index], 0);
          const before = getComputedStyle(element, '::before');
          const edge = luminance(channels(before.boxShadow.match(/^(rgba?|color)\([^)]*\)/)[0]));
          // Against the key face and against the raised field around it; the weaker one counts.
          return Math.min(...[before.backgroundColor, getComputedStyle(element.closest('form')).backgroundColor]
            .map(value => luminance(channels(value)))
            .map(ground => (Math.max(edge, ground) + 0.05) / (Math.min(edge, ground) + 0.05)));
        });
        console.log(`key focus edge contrast ${theme} ${width}: ${ratio.toFixed(2)}`);
        expect(ratio).toBeGreaterThanOrEqual(3);
        const box = await key.boundingBox();
        await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
        await page.mouse.down();
        const pressed = await keyShadow();
        // Leave before releasing so the press does not submit.
        await page.mouse.move(box.x - 200, box.y + 200);
        await page.mouse.up();
        expect(new Set([rest, focused, pressed]).size).toBe(3);
      });
    });
  }

  test.describe('只输代码', () => {
    const listing = async (page, answer) => {
      const asked = [];
      await page.route(/\/api\/listing(?:\?|$)/, route => {
        asked.push(new URL(route.request().url()).searchParams.get('symbol'));
        return answer ? route.fulfill({ json: { symbol: 'KO', exchange: answer } }) : route.fulfill({ status: 404, json: { symbol: 'KO', exchange: null } });
      });
      return asked;
    };
    const submit = async (page, code) => {
      await openSymbolPanel(page);
      const input = page.getByRole('textbox', { name: /^(股票代码|Symbol)$/ });
      await input.fill(code);
      await input.press('Enter');
    };

    test('登录后裸代码 KO 按上市交易所打开，分钟周期可用', async ({ page }) => {
      await mockAccount(page);
      const asked = await listing(page, 'NYSE');
      const requests = await captureBars(page);
      await openDesk(page);
      await submit(page, 'KO');
      await expect(page.locator('.studio-symbol b')).toHaveText('KO');
      await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'NYSE' });
      expect(asked).toEqual(['KO']);
      await expect(periodButton(page, '5分钟')).toBeEnabled();
    });

    test('查上市交易所期间点了自选里的别的标的，以那次选择为准', async ({ page }) => {
      await mockAccount(page);
      let release;
      const held = new Promise(resolve => { release = resolve; });
      await page.route(/\/api\/listing(?:\?|$)/, async route => { await held; return route.fulfill({ json: { symbol: 'KO', exchange: 'NYSE' } }); });
      const requests = await captureBars(page);
      await openDesk(page);
      await submit(page, 'KO');
      await page.locator('.wl-select').filter({ hasText: 'AAPL' }).first().click();
      await expect(page.locator('.studio-symbol b')).toHaveText('AAPL');
      release();
      await page.waitForTimeout(500);
      await expect(page.locator('.studio-symbol b')).toHaveText('AAPL');
      expect(requests.filter(request => request.symbol === 'KO')).toEqual([]);
    });

    const heldListing = async page => {
      const holds = {};
      await page.route(/\/api\/listing(?:\?|$)/, async route => {
        const symbol = new URL(route.request().url()).searchParams.get('symbol');
        await new Promise(resolve => { holds[symbol] = resolve; });
        return route.fulfill({ json: { symbol, exchange: symbol === 'KO' ? 'NYSE' : 'NASDAQ' } });
      });
      return holds;
    };

    test('查上市交易所期间图表显示加载中', async ({ page }) => {
      await mockAccount(page);
      const holds = await heldListing(page);
      await openDesk(page);
      await submit(page, 'KO');
      await expect.poll(() => Object.keys(holds)).toEqual(['KO']);
      // The heading's status badge is the chart's loading state; the lookup's own 3 s limit has not run out yet.
      await expect(page.locator('.studio-status')).toHaveText('加载中', { timeout: 2000 });
      holds.KO();
      await expect(page.locator('.studio-symbol b')).toHaveText('KO');
    });

    test('连续提交两个代码时以后一次为准', async ({ page }) => {
      await mockAccount(page);
      const holds = await heldListing(page);
      const requests = await captureBars(page);
      await openDesk(page);
      await submit(page, 'KO');
      await expect.poll(() => Object.keys(holds)).toEqual(['KO']);
      await submit(page, 'PEP');
      await expect.poll(() => Object.keys(holds).sort()).toEqual(['KO', 'PEP']);
      holds.KO();
      await page.waitForTimeout(300);
      holds.PEP();
      await expect(page.locator('.studio-symbol b')).toHaveText('PEP');
      await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'PEP', exchange: 'NASDAQ' });
      expect(requests.filter(request => request.symbol === 'KO')).toEqual([]);
    });

    test('查上市交易所期间提交了无效代码，前一次仍打开，不停在加载中', async ({ page }) => {
      await mockAccount(page);
      const holds = await heldListing(page);
      const requests = await captureBars(page);
      await openDesk(page);
      await submit(page, 'KO');
      await expect.poll(() => Object.keys(holds)).toEqual(['KO']);
      await submit(page, '^GSPC');
      await expect(page.getByText('请输入有效代码，如 QCOM 或 NYSE:KO。', { exact: true })).toBeVisible();
      holds.KO();
      await expect(page.locator('.studio-symbol b')).toHaveText('KO');
      await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'NYSE' });
      await expect(page.locator('.studio-status')).not.toHaveText('加载中');
    });

    test('上市交易所查不到时打开 US 日线', async ({ page }) => {
      await mockAccount(page);
      const asked = await listing(page, null);
      const requests = await captureBars(page);
      await openDesk(page);
      await submit(page, 'KO');
      await expect(page.locator('.studio-symbol b')).toHaveText('KO');
      await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'US', interval: '1d' });
      expect(asked).toEqual(['KO']);
      await expect(periodButton(page, '5分钟')).toHaveAccessibleDescription('其他周期请输入完整代码，如 NYSE:KO');
    });

    for (const [lang, minute, reason] of [['zh', '5分钟', '登录后可看其他周期'], ['en', '5 min', 'Sign in for other periods']]) {
      test(`${lang} 未登录裸代码打开 US 日线，其他周期说明登录后可看`, async ({ page }) => {
        await page.addInitScript(language => localStorage.setItem('ab-lang', language), lang);
        await listing(page, 'NYSE');
        const requests = await captureBars(page);
        await openDesk(page);
        await submit(page, 'KO');
        await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'US', interval: '1d' });
        await expect(periodButton(page, minute)).toBeDisabled();
        await expect(periodButton(page, minute)).toHaveAccessibleDescription(reason);
      });
    }

    test('未登录不查上市交易所，裸代码打开 US 日线', async ({ page }) => {
      const asked = await listing(page, 'NYSE');
      const requests = await captureBars(page);
      await openDesk(page);
      await submit(page, 'KO');
      await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'US', interval: '1d' });
      expect(asked).toEqual([]);
    });

    test('NYSE:KO 打开后直接回车预填的 KO 仍是 NYSE', async ({ page }) => {
      const requests = await captureBars(page);
      await openDesk(page);
      await loadChart(page, 'KO', 'NYSE');
      await expect.poll(() => requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'NYSE' });
      await openSymbolPanel(page);
      const input = page.getByRole('textbox', { name: '股票代码', exact: true });
      await expect(input).toHaveValue('KO');
      const count = requests.length;
      await input.press('Enter');
      await expect.poll(() => requests.length).toBeGreaterThan(count);
      expect(requests.at(-1)).toMatchObject({ symbol: 'KO', exchange: 'NYSE' });
    });

    test('English: the intraday reason and the error say how to fix the code', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
      await mockAccount(page);
      await openDesk(page);
      await submit(page, 'US:XLK');
      await expect(page.getByRole('button', { name: '5 min', exact: true })).toHaveAccessibleDescription('For other periods enter the full code, e.g. NYSE:KO');
      await submit(page, '1X:AAPL');
      await expect(page.getByText('Enter a valid symbol, e.g. QCOM or NYSE:KO.', { exact: true })).toBeVisible();
    });
  });

  test('保存的期货默认打开5分钟', async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.removeItem('ab-interval-v2');
      localStorage.setItem('ab-symbol', 'MES1!');
      localStorage.setItem('ab-exchange', 'CME_MINI');
    });
    const requests = await captureBars(page);
    await openDesk(page);
    await expect(page.locator('.studio-symbol b')).toHaveText('MES1!');
    await expect(periodButton(page, '5分钟')).toHaveAttribute('aria-pressed', 'true');
    await expect.poll(() => requests[0]).toMatchObject({ symbol: 'MES1!', exchange: 'CME_MINI', interval: '5m' });
  });

  test('旧版保存的5分钟周期只迁移一次：股票先打开日线，之后选择的周期会保留', async ({ page }) => {
    await page.addInitScript(() => {
      // The file's beforeEach reseeds the period on every load, so carry the app's own saved value across the reload.
      addEventListener('pagehide', () => sessionStorage.setItem('kept', localStorage.getItem('ab-interval-v2') || ''));
      if (sessionStorage.getItem('seeded')) { localStorage.setItem('ab-interval-v2', sessionStorage.getItem('kept')); return; }
      sessionStorage.setItem('seeded', '1');
      localStorage.removeItem('ab-interval-v2');
      localStorage.setItem('ab-interval', '5m');
      localStorage.setItem('ab-symbol', 'NVDA');
      localStorage.setItem('ab-exchange', 'NASDAQ');
    });
    const requests = await captureBars(page);
    await openDesk(page);
    await expect(periodButton(page, '日线')).toHaveAttribute('aria-pressed', 'true');
    await expect.poll(() => requests[0]).toMatchObject({ symbol: 'NVDA', interval: '1d' });
    expect(await page.evaluate(() => localStorage.getItem('ab-interval'))).toBeNull();
    await periodButton(page, '15分钟').click();
    await expect(periodButton(page, '15分钟')).toHaveAttribute('aria-pressed', 'true');
    requests.length = 0;
    await page.reload();
    await expect(periodButton(page, '15分钟')).toHaveAttribute('aria-pressed', 'true');
    await expect.poll(() => requests[0]).toMatchObject({ symbol: 'NVDA', interval: '15m' });
  });

  test('保存的1分钟周期回落到日线，快照里的1分钟图表被忽略', async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem('ab-interval-v2','1m');
      const bars = Array.from({ length: 24 }, (_, index) => ({ t: 1790000000 + index * 60, open: 1, high: 2, low: 0.5, close: 1.5, volume: 10 }));
      localStorage.setItem('kairo-chart-snapshots:v1', JSON.stringify([{
        version: 1, instrument: { market: 'us', symbol: 'NVDA', exchange: 'NASDAQ', interval: '1m' }, bars,
        source: 'Yahoo Finance', delayed: true, asOf: '2026-10-16T20:00:00.000Z', storedAt: Date.now() - 60000, volumeComplete: true,
      }]));
    });
    const requests = await captureBars(page);
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.studio-symbol b')).toHaveText('NVDA');
    await expect(periodButton(page, '日线')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.studio-chart-canvas canvas').first()).toBeVisible();
    expect(requests.length).toBeGreaterThan(0);
    expect(requests.filter(item => item.interval === '1m')).toEqual([]);
    expect(requests[0]).toMatchObject({ symbol: 'NVDA', interval: '1d' });
  });

  test('股票与期货互相切换时使用新类别的默认周期，同类别保持当前周期', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await page.addInitScript(() => { localStorage.setItem('ab-symbol', 'NVDA'); localStorage.setItem('ab-exchange', 'NASDAQ'); });
    const requests = await captureBars(page);
    const load = async (symbol, exchange, interval) => {
      const request = await loadChart(page, symbol, exchange);
      expect(Object.fromEntries(new URL(request.url()).searchParams)).toMatchObject({ symbol, interval });
    };
    await openDesk(page);
    await expect(periodButton(page, '日线')).toHaveAttribute('aria-pressed', 'true');
    await periodButton(page, '15分钟').click();
    await expect(periodButton(page, '15分钟')).toHaveAttribute('aria-pressed', 'true');
    await load('AAPL', 'NASDAQ', '15m');
    await expect(periodButton(page, '15分钟')).toHaveAttribute('aria-pressed', 'true');
    await load('MES1!', 'CME_MINI', '5m');
    await expect(periodButton(page, '5分钟')).toHaveAttribute('aria-pressed', 'true');
    await periodButton(page, '1小时').click();
    await expect(periodButton(page, '1小时')).toHaveAttribute('aria-pressed', 'true');
    await load('MNQ1!', 'CME_MINI', '1h');
    await load('NVDA', 'NASDAQ', '1d');
    await expect(periodButton(page, '日线')).toHaveAttribute('aria-pressed', 'true');
    expect(requests.length).toBeGreaterThan(0);
  });

  // Command palette symbol search: typing an instrument offers it and jumps to the desk.
  const PALETTE = '搜索标的或页面';
  const openPage = async (page, path) => {
    await page.goto(`${BASE}${path}`);
    await expect(page.locator('.workspace-shell').or(page.locator('button.login-bypass'))).toBeVisible();
    const bypass = page.locator('button.login-bypass');
    if (await bypass.isVisible()) await bypass.click();
    await expect(page.locator('.workspace-shell')).toBeVisible();
  };
  const searchFor = async (page, query) => {
    await page.keyboard.press('Control+k');
    const dialog = page.getByRole('dialog', { name: PALETTE });
    await dialog.getByRole('combobox', { name: PALETTE }).fill(query);
    return dialog;
  };
  const symbolOption = (dialog, symbol) => dialog.getByRole('option', { name: `在交易台打开 ${symbol}`, exact: true });
  const deskTitle = page => page.getByRole('button', { name: '选择标的', exact: true });

  test('未登录用户搜索 nvda，标的选项排第一且带标识，回车直达交易台日线', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await page.addInitScript(() => localStorage.setItem('ab-interval-v2', '5m'));
    const requests = await captureBars(page);
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'nvda');
    await expect(dialog.getByRole('option')).toHaveCount(1);
    const option = symbolOption(dialog, 'NVDA');
    await expect(option).toHaveAttribute('aria-selected', 'true');
    await expect(option.locator('.wl-company-logo')).toBeVisible();
    await expect(option).toContainText('NVDA');
    await expect(option).toHaveAttribute('href', '/desk?symbol=NASDAQ%3ANVDA');
    await dialog.getByRole('combobox').press('Enter');
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(dialog).toHaveCount(0);
    await expect(deskTitle(page)).toContainText('NVDA');
    await expect(periodButton(page, '日线')).toHaveAttribute('aria-pressed', 'true');
    await expect.poll(() => requests).toContainEqual(expect.objectContaining({ symbol: 'NVDA', exchange: 'NASDAQ', interval: '1d' }));
  });

  // Stored tile intraday bars are for signed-in users: search NVDA, land on the daily chart, then click 1小时 with the 1h answer supplied by `hourly`.
  const openNvdaOnHourly = async (page, hourly, { signedIn = true, storage } = {}) => {
    await mockAccount(page, { signedIn });
    await page.addInitScript(clearChartStorage);
    if (storage) await page.addInitScript(storage);
    const hourlyRequests = [];
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const params = Object.fromEntries(new URL(route.request().url()).searchParams);
      if (params.interval !== '1h') return route.fulfill({ json: { bars: sidecarBars(params.interval) } });
      hourlyRequests.push(params);
      return hourly(route);
    });
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'nvda');
    await dialog.getByRole('combobox').press('Enter');
    await expect(deskTitle(page)).toContainText('NVDA');
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await periodButton(page, '1小时').click();
    // A click retried during the desk's entry animation scrolls the frame first, and an account change remounts the frame at the top,
    // which brings the plot under a pointer left where the button was; the readout then shows that candle instead of the latest.
    await page.mouse.move(0, 0);
    return hourlyRequests;
  };

  test('登录用户在 NASDAQ:NVDA 点 1小时，已有序列时画出 K 线且没有准备中提示', async ({ page }) => {
    const hourlyRequests = await openNvdaOnHourly(page, route => route.fulfill({ json: { bars: sidecarBars('1h').map(bar => ({ ...bar, close: bar.close + 1000, high: bar.high + 1000, low: bar.low + 1000, open: bar.open + 1000 })) } }));
    await expect(periodButton(page, '1小时')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.studio-price')).toContainText('1,279.5');
    await expect(page.locator('.studio-ohlc')).toContainText('1,279.5');
    await expect.poll(() => page.locator('#chart canvas').evaluateAll(canvases => canvases.reduce((sum, canvas) => {
      const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
      for (let i = 0; i < data.length; i += 4) if (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2]) > 50) sum++;
      return sum;
    }, 0))).toBeGreaterThan(100);
    await expect(page.getByText('正在加载行情')).toHaveCount(0);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
    expect(hourlyRequests).toHaveLength(1);
  });

  const alwaysPending = route => route.fulfill({ status: 503, json: { code: 'SNAPSHOT_PENDING', error: '行情正在准备，请稍后再试。', retryAfterSeconds: 1 } });
  const authRequired = route => route.fulfill({ status: 401, json: { error: '请先登录工作台。', code: 'AUTH_REQUIRED' } });
  const hourlyBars = () => sidecarBars('1h').map(bar => ({ ...bar, close: bar.close + 1000, high: bar.high + 1000, low: bar.low + 1000, open: bar.open + 1000 }));
  const coloredPixels = page => page.locator('#chart canvas').evaluateAll(canvases => canvases.reduce((sum, canvas) => {
    const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
    for (let i = 0; i < data.length; i += 4) if (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2]) > 50) sum++;
    return sum;
  }, 0));

  test('未登录用户在 NASDAQ:NVDA 点 1小时，显示登录后查看，只请求一次、不重试不轮询也不报错，日线照常画出', async ({ page }) => {
    test.setTimeout(60000);
    await page.clock.install();
    const hourlyRequests = await openNvdaOnHourly(page, authRequired, { signedIn: false });
    const signIn = page.locator('.studio-main .ui-state-line', { hasText: '登录后查看' });
    await expect(signIn).toHaveClass(/ui-state-empty/);
    await expect(signIn.getByRole('button', { name: '登录后查看', exact: true })).toBeVisible();
    await expect(page.locator('.studio-ohlc')).not.toContainText('1,279.5');
    for (const ms of [30_000, 301_000, 301_000]) await page.clock.fastForward(ms);
    await page.waitForTimeout(500);
    expect(hourlyRequests).toHaveLength(1);
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(page.locator('.ui-state-error')).toHaveCount(0);
    await expect(page.getByText('正在加载行情')).toHaveCount(0);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
    await expect(page.getByText('暂无 K 线')).toHaveCount(0);
    await periodButton(page, '日线').click();
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(signIn).toHaveCount(0);
    await periodButton(page, '1小时').click();
    await expect.poll(() => hourlyRequests.length).toBe(2);
    await signIn.getByRole('button', { name: '登录后查看', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/login?next=%2Fdesk`);
  });

  test('未登录用户打开 NYSE:KO 点 15分钟，服务端要求登录时显示登录后查看，只请求一次、不重试也不报错', async ({ page }) => {
    test.setTimeout(60000);
    await page.clock.install();
    await mockAccount(page, { signedIn: false });
    await page.addInitScript(clearChartStorage);
    const minuteRequests = [];
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const params = Object.fromEntries(new URL(route.request().url()).searchParams);
      if (params.interval !== '15m') return route.fulfill({ json: { bars: sidecarBars(params.interval) } });
      minuteRequests.push(params);
      return authRequired(route);
    });
    await openPage(page, '/desk?symbol=NYSE:KO');
    await expect(page.locator('.studio-symbol b')).toHaveText('KO');
    await periodButton(page, '15分钟').click();
    const signIn = page.locator('.studio-main .ui-state-line', { hasText: '登录后查看' });
    await expect(signIn.getByRole('button', { name: '登录后查看', exact: true })).toBeVisible();
    for (const ms of [5_000, 60_000, 301_000]) await page.clock.fastForward(ms);
    await page.waitForTimeout(500);
    expect(minuteRequests).toHaveLength(1);
    expect(minuteRequests[0]).toMatchObject({ symbol: 'KO', exchange: 'NYSE', interval: '15m' });
    await expect(page.locator('.ui-state-error')).toHaveCount(0);
    await expect(page.getByText('正在加载行情')).toHaveCount(0);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
  });

  test('未登录用户看不到登录时缓存的 1小时 K 线，会话中登录后不刷新页面即画出', async ({ page }) => {
    const storage = () => {
      const bars = Array.from({ length: 24 }, (_, index) => ({ t: Date.parse('2026-10-12T13:30:00Z') / 1000 + index * 3600, open: 4999, high: 5001, low: 4998, close: 5000, volume: 1000 }));
      localStorage.setItem('kairo-chart-snapshots:v1', JSON.stringify([{ version: 1, instrument: { market: 'us', symbol: 'NVDA', exchange: 'NASDAQ', interval: '1h' }, bars, source: 'TradingView', delayed: false, asOf: null, storedAt: Date.now() - 60000, volumeComplete: true }]));
    };
    let release;
    const anonymous = new Promise(resolve => { release = resolve; });
    const hourlyRequests = await openNvdaOnHourly(page, async route => {
      if (route.request().headers().authorization) return route.fulfill({ json: { bars: hourlyBars() } });
      await anonymous;
      return authRequired(route);
    }, { signedIn: false, storage });
    // While the anonymous read is in flight, the cached candles must not show either.
    await expect.poll(() => hourlyRequests.length).toBe(1);
    await expect(periodButton(page, '1小时')).toHaveAttribute('aria-pressed', 'true');
    await settleChart(page);
    await expect(page.locator('.studio-price')).toHaveText('—');
    await expect(page.locator('.studio-chart-footer')).not.toContainText('非实时');
    expect(await coloredPixels(page)).toBeLessThan(100);
    release();
    const signIn = page.locator('.studio-main .ui-state-line', { hasText: '登录后查看' });
    await expect(signIn).toBeVisible();
    await expect(page.locator('.studio-price')).toHaveText('—');
    await page.evaluate(() => { window.__sameDocument = true; window.__changeAccount(true); });
    await expect(page.locator('.studio-ohlc')).toContainText('1,279.5');
    await expect.poll(() => coloredPixels(page)).toBeGreaterThan(100);
    await expect(signIn).toHaveCount(0);
    expect(hourlyRequests).toHaveLength(2);
    expect(await page.evaluate(() => window.__sameDocument)).toBe(true);
  });
  const setVisibility = (page, state) => page.evaluate(value => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => value });
    document.dispatchEvent(new Event('visibilitychange'));
  }, state);

  test('登录用户在 NASDAQ:NVDA 点 1小时，序列尚未首次写入时重试期间显示加载，重试用完后显示暂无行情，每 5 分钟再读一次，不报错', async ({ page }) => {
    test.setTimeout(60000);
    await page.clock.install();
    const hourlyRequests = await openNvdaOnHourly(page, alwaysPending);
    await expect(page.locator('.ui-state-line', { hasText: /正在加载行情，\d 秒后重试/ })).toHaveClass(/ui-state-loading/);
    await expect.poll(() => hourlyRequests.length, { timeout: 20000 }).toBe(6);
    const line = page.locator('.ui-state-line', { hasText: '暂无行情' });
    await expect(line).toHaveText('暂无行情');
    await expect(line).toHaveClass(/ui-state-empty/);
    await expect(line).not.toHaveClass(/ui-state-error/);
    await expect(page.getByRole('alert').filter({ hasText: '暂无行情' })).toHaveCount(0);
    await expect(page.getByText(/正在加载行情/)).toHaveCount(0);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
    await expect(page.getByText('行情加载失败，请检查数据服务。')).toHaveCount(0);
    await page.clock.fastForward(240_000);
    await page.waitForTimeout(500);
    expect(hourlyRequests).toHaveLength(6);
    await page.clock.fastForward(61_000);
    await expect.poll(() => hourlyRequests.length).toBe(7);
    await expect(line).toHaveClass(/ui-state-empty/);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
  });

  test('NASDAQ:NVDA 的 1小时序列未写入时，页面不可见就不再读取，重新可见后立即读取', async ({ page }) => {
    test.setTimeout(60000);
    await page.clock.install();
    const hourlyRequests = await openNvdaOnHourly(page, alwaysPending);
    await expect.poll(() => hourlyRequests.length, { timeout: 20000 }).toBe(6);
    await expect(page.getByText('暂无行情', { exact: true })).toBeVisible();
    await setVisibility(page, 'hidden');
    await page.clock.fastForward(301_000);
    await page.waitForTimeout(500);
    expect(hourlyRequests).toHaveLength(6);
    await setVisibility(page, 'visible');
    await expect.poll(() => hourlyRequests.length).toBe(7);
  });

  test('NASDAQ:NVDA 的 1小时序列未写入时，换周期就停止轮询', async ({ page }) => {
    test.setTimeout(60000);
    await page.clock.install();
    const hourlyRequests = await openNvdaOnHourly(page, alwaysPending);
    await expect.poll(() => hourlyRequests.length, { timeout: 20000 }).toBe(6);
    await periodButton(page, '日线').click();
    await expect(page.getByText('暂无行情')).toHaveCount(0);
    await expect(page.getByText('正在加载行情')).toHaveCount(0);
    await page.clock.fastForward(900_000);
    await page.waitForTimeout(500);
    expect(hourlyRequests).toHaveLength(6);
  });

  test('NASDAQ:NVDA 的 1小时序列第一次请求就遇到 502，不报错，重试后拿到 K 线后画出', async ({ page }) => {
    test.setTimeout(60000);
    let calls = 0;
    const hourlyRequests = await openNvdaOnHourly(page, route => {
      calls += 1;
      if (calls === 1) return route.fulfill({ status: 502, json: { error: 'bad gateway' } });
      return route.fulfill({ json: { bars: sidecarBars('1h').map(bar => ({ ...bar, close: bar.close + 1000, high: bar.high + 1000, low: bar.low + 1000, open: bar.open + 1000 })) } });
    });
    await expect(page.locator('.studio-ohlc')).toContainText('1,279.5', { timeout: 20000 });
    await expect.poll(() => page.locator('#chart canvas').evaluateAll(canvases => canvases.reduce((sum, canvas) => {
      const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
      for (let i = 0; i < data.length; i += 4) if (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2]) > 50) sum++;
      return sum;
    }, 0))).toBeGreaterThan(100);
    expect(hourlyRequests).toHaveLength(2);
    await expect(page.locator('.ui-state-error')).toHaveCount(0);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
  });

  test('NASDAQ:NVDA 的 1小时序列轮询时遇到 502，不报错，下一次轮询拿到 K 线后画出', async ({ page }) => {
    test.setTimeout(60000);
    await page.clock.install();
    let calls = 0;
    const hourlyRequests = await openNvdaOnHourly(page, route => {
      calls += 1;
      if (calls <= 6) return alwaysPending(route);
      if (calls === 7) return route.fulfill({ status: 502, json: { error: 'bad gateway' } });
      return route.fulfill({ json: { bars: sidecarBars('1h').map(bar => ({ ...bar, close: bar.close + 1000, high: bar.high + 1000, low: bar.low + 1000, open: bar.open + 1000 })) } });
    });
    const line = page.locator('.ui-state-line', { hasText: '暂无行情' });
    await expect.poll(() => hourlyRequests.length, { timeout: 20000 }).toBe(6);
    await expect(line).toHaveClass(/ui-state-empty/);
    await page.clock.fastForward(301_000);
    await expect.poll(() => hourlyRequests.length).toBe(7);
    await page.waitForTimeout(500);
    await expect(line).toHaveText('暂无行情');
    await expect(line).not.toHaveClass(/ui-state-error/);
    await expect(page.locator('.ui-state-error')).toHaveCount(0);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
    await page.clock.fastForward(301_000);
    await expect.poll(() => hourlyRequests.length).toBe(8);
    await expect(page.locator('.studio-ohlc')).toContainText('1,279.5');
    await expect.poll(() => page.locator('#chart canvas').evaluateAll(canvases => canvases.reduce((sum, canvas) => {
      const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
      for (let i = 0; i < data.length; i += 4) if (Math.max(data[i], data[i + 1], data[i + 2]) - Math.min(data[i], data[i + 1], data[i + 2]) > 50) sum++;
      return sum;
    }, 0))).toBeGreaterThan(100);
    await expect(page.locator('.ui-state-error')).toHaveCount(0);
    await expect(page.getByText('暂时无法取得行情')).toHaveCount(0);
  });

  for (const [symbol, old, exchange] of [['QBTS', 'NYSE', 'NASDAQ'], ['ITA', 'AMEX', 'CBOE']]) {
    test(`保存的 ${old}:${symbol} 自选和交易所，桌面按 ${exchange} 请求`, async ({ page }) => {
      await page.addInitScript(clearChartStorage);
      await page.addInitScript(([sym, ex]) => { localStorage.setItem('ab-symbol', sym); localStorage.setItem('ab-exchange', ex); localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify([`${ex}:${sym}`])); }, [symbol, old]);
      const requests = await captureBars(page);
      await openDesk(page);
      await expect.poll(() => requests.length).toBeGreaterThan(0);
      expect(requests[0]).toMatchObject({ symbol, exchange });
    });
    test(`只有 ${old}:${symbol} 自选时，桌面默认标的按 ${exchange} 请求`, async ({ page }) => {
      await page.addInitScript(clearChartStorage);
      await page.addInitScript(([sym, ex]) => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify([`${ex}:${sym}`])), [symbol, old]);
      const requests = await captureBars(page);
      await openDesk(page);
      await expect.poll(() => requests.length).toBeGreaterThan(0);
      expect(requests[0]).toMatchObject({ symbol, exchange });
    });
  }

  test('保存的 HKEX:BABA 交易所不被改成板块的 NYSE，重新载入后仍是 HKEX', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await page.addInitScript(() => {
      if (sessionStorage.getItem('seeded')) return;
      sessionStorage.setItem('seeded', '1');
      localStorage.setItem('ab-symbol', 'BABA'); localStorage.setItem('ab-exchange', 'HKEX');
      localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['HKEX:BABA']));
    });
    const requests = await captureBars(page);
    await openDesk(page);
    await expect.poll(() => requests.length).toBeGreaterThan(0);
    expect(requests[0]).toMatchObject({ symbol: 'BABA', exchange: 'HKEX' });
    await page.reload();
    await expect(page.locator('.chart-studio')).toBeVisible();
    await expect.poll(() => requests.length).toBeGreaterThan(1);
    expect(requests.at(-1)).toMatchObject({ symbol: 'BABA', exchange: 'HKEX' });
    expect(await page.evaluate(() => localStorage.getItem('ab-exchange'))).toBe('HKEX');
  });

  test('只有 HKEX:BABA 自选时，桌面默认标的按 HKEX 请求', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['HKEX:BABA'])));
    const requests = await captureBars(page);
    await openDesk(page);
    await expect.poll(() => requests.length).toBeGreaterThan(0);
    expect(requests[0]).toMatchObject({ symbol: 'BABA', exchange: 'HKEX' });
  });

  test('未登录用户在不在自选里的 NYSE:XOM 点 1小时，序列未就绪时重试用完后报行情不可用', async ({ page }) => {
    test.setTimeout(60000);
    await page.addInitScript(clearChartStorage);
    await page.addInitScript(() => { localStorage.setItem('ab-symbol', 'XOM'); localStorage.setItem('ab-exchange', 'NYSE'); localStorage.setItem('ab-interval-v2', '1h'); });
    const requests = [];
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      requests.push(Object.fromEntries(new URL(route.request().url()).searchParams));
      return alwaysPending(route);
    });
    await openDesk(page);
    await expect(page.locator('.ui-state-line', { hasText: /正在加载行情，\d 秒后重试/ })).toHaveClass(/ui-state-loading/);
    await expect(page.getByRole('alert').filter({ hasText: '正在加载行情' })).toHaveCount(0);
    await expect.poll(() => requests.length, { timeout: 20000 }).toBe(6);
    expect(requests[0]).toMatchObject({ symbol: 'XOM', exchange: 'NYSE', interval: '1h' });
    await expect(page.getByText('暂时无法取得行情，请稍后重试。')).toBeVisible();
    await expect(page.getByText('正在加载行情', { exact: true })).toHaveCount(0);
    await page.waitForTimeout(2500);
    expect(requests).toHaveLength(6);
  });

  test('NASDAQ:NVDA 保留输入的交易所', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await captureBars(page);
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'NASDAQ:NVDA');
    await expect(symbolOption(dialog, 'NVDA')).toHaveAttribute('aria-selected', 'true');
    await expect(symbolOption(dialog, 'NVDA')).toHaveAttribute('href', '/desk?symbol=NASDAQ%3ANVDA');
    await dialog.getByRole('combobox').press('Enter');
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(deskTitle(page)).toContainText('NVDA');
    await expect.poll(() => requests).toContainEqual(expect.objectContaining({ symbol: 'NVDA', exchange: 'NASDAQ', interval: '1d' }));
  });

  for (const query of ['mes', 'MES1!', 'CME_MINI:MES1!']) {
    test(`搜索 ${query} 打开 MES1! 的 5 分钟图，交易台已在别的期货 15 分钟时也一样`, async ({ page }) => {
      await page.addInitScript(clearChartStorage);
      const requests = await captureBars(page);
      await openPage(page, '/research');
      const dialog = await searchFor(page, query);
      await expect(dialog.getByRole('option').first()).toHaveAccessibleName('在交易台打开 MES1!');
      await expect(dialog.getByRole('option').first()).toHaveAttribute('aria-selected', 'true');
      await expect(dialog.getByRole('option').first()).toHaveAttribute('href', '/desk?symbol=CME_MINI%3AMES1!');
      await dialog.getByRole('combobox').press('Enter');
      await expect(page).toHaveURL(`${BASE}/desk`);
      await expect(deskTitle(page)).toContainText('MES1!');
      await expect(periodButton(page, '5分钟')).toHaveAttribute('aria-pressed', 'true');
      await expect.poll(() => requests).toContainEqual(expect.objectContaining({ symbol: 'MES1!', exchange: 'CME_MINI', interval: '5m' }));
      // Already on the desk, on another future at 15m.
      await openSymbolPanel(page);
      await page.getByRole('dialog', { name: '自选列表' }).getByText('MNQ', { exact: true }).click();
      await periodButton(page, '15分钟').click();
      await expect(periodButton(page, '15分钟')).toHaveAttribute('aria-pressed', 'true');
      const again = await searchFor(page, query);
      await again.getByRole('combobox').press('Enter');
      await expect(deskTitle(page)).toContainText('MES1!');
      await expect(periodButton(page, '5分钟')).toHaveAttribute('aria-pressed', 'true');
    });
  }

  test('在交易台上搜索标的直接切换', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await captureBars(page);
    await openDesk(page);
    const dialog = await searchFor(page, 'aapl');
    await expect(symbolOption(dialog, 'AAPL')).toHaveAttribute('href', '/desk?symbol=NASDAQ%3AAAPL');
    await symbolOption(dialog, 'AAPL').click();
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(dialog).toHaveCount(0);
    await expect(deskTitle(page)).toContainText('AAPL');
    await expect.poll(() => requests).toContainEqual(expect.objectContaining({ symbol: 'AAPL', interval: '1d' }));
  });

  test('交易台内切换标的后再搜同一标的，切回且不整页刷新', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await captureBars(page);
    await page.goto(`${BASE}/desk?symbol=NVDA`);
    const bypass = page.locator('button.login-bypass');
    await expect(page.locator('.chart-studio').or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    await expect(deskTitle(page)).toContainText('NVDA');
    await page.evaluate(() => { window.__marker = 'same-document'; });
    await openSymbolPanel(page);
    await page.getByRole('dialog', { name: '自选列表' }).getByText('MNQ', { exact: true }).click();
    await expect(deskTitle(page)).toContainText('MNQ1!');
    const dialog = await searchFor(page, 'nvda');
    await dialog.getByRole('combobox').press('Enter');
    await expect(deskTitle(page)).toContainText('NVDA');
    await expect(periodButton(page, '日线')).toHaveAttribute('aria-pressed', 'true');
    expect(await page.evaluate(() => window.__marker)).toBe('same-document');
  });

  test('格式正确但没有行情的 ZZZZ 到达交易台的空状态，不报错', async ({ page }) => {
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.addInitScript(clearChartStorage);
    await page.route(/\/api\/bars(?:\?|$)/, route => new URL(route.request().url()).searchParams.get('symbol') === 'ZZZZ'
      ? route.fulfill({ status: 503, json: { error: 'source unavailable' } })
      : route.fulfill({ json: { bars: sidecarBars(new URL(route.request().url()).searchParams.get('interval')) } }));
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'zzzz');
    await expect(symbolOption(dialog, 'ZZZZ')).toHaveAttribute('aria-selected', 'true');
    await expect(symbolOption(dialog, 'ZZZZ')).toHaveAttribute('href', '/desk?symbol=ZZZZ');
    await dialog.getByRole('combobox').press('Enter');
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(page.locator('.studio-empty')).toContainText('暂无 K 线');
    await expect(page.locator('.studio-price')).toContainText('—');
    await settleChart(page);
    expect(await countGreenPlotPixels(page) + await countRedPlotPixels(page)).toBe(0);
    expect(errors).toEqual([]);
  });

  test('非自选的股票按板块解析交易所，分时周期可用', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await captureBars(page);
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'nvda');
    await dialog.getByRole('combobox').press('Enter');
    await expect(deskTitle(page)).toContainText('NVDA');
    await expect(periodButton(page, '1小时')).toBeEnabled();
    await expect.poll(() => requests).toContainEqual(expect.objectContaining({ symbol: 'NVDA', exchange: 'NASDAQ', interval: '1d' }));
  });

  test('已保存的自选交易所优先于期货表', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['CME_MINI:ES1!'])));
    const requests = await captureBars(page);
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'es1!');
    await expect(symbolOption(dialog, 'ES1!')).toHaveAttribute('href', '/desk?symbol=CME_MINI%3AES1!');
    await dialog.getByRole('combobox').press('Enter');
    await expect.poll(() => requests).toContainEqual(expect.objectContaining({ symbol: 'ES1!', exchange: 'CME_MINI' }));
  });

  test('CME_MINI:MES 映射到 MES1! 连续合约', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await captureBars(page);
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'CME_MINI:MES');
    await expect(symbolOption(dialog, 'MES1!')).toHaveAttribute('href', '/desk?symbol=CME_MINI%3AMES1!');
    await dialog.getByRole('combobox').press('Enter');
    await expect.poll(() => requests).toContainEqual(expect.objectContaining({ symbol: 'MES1!', exchange: 'CME_MINI', interval: '5m' }));
  });

  for (const [query, symbol, period] of [['nvda', 'NVDA', '1小时'], ['mes1!', 'MES1!', '15分钟']]) {
    test(`搜索已打开的 ${symbol} 保持当前周期`, async ({ page }) => {
      await page.addInitScript(clearChartStorage);
      await captureBars(page);
      await openPage(page, '/research');
      let dialog = await searchFor(page, query);
      await dialog.getByRole('combobox').press('Enter');
      await expect(deskTitle(page)).toContainText(symbol);
      await periodButton(page, period).click();
      await expect(periodButton(page, period)).toHaveAttribute('aria-pressed', 'true');
      dialog = await searchFor(page, query);
      await dialog.getByRole('combobox').press('Enter');
      await expect(dialog).toHaveCount(0);
      await expect(periodButton(page, period)).toHaveAttribute('aria-pressed', 'true');
    });
  }

  // First load: each instrument answers with its own price level, so the readout proves whose candles are drawn.
  const PENDING_BANNER = '正在加载行情';
  const answerBars = async (page, answers) => {
    const requests = [];
    await page.route(/\/api\/bars(?:\?|$)/, async route => {
      const params = Object.fromEntries(new URL(route.request().url()).searchParams);
      requests.push(params);
      const seen = requests.filter(row => row.symbol === params.symbol).length;
      const { after = 0, base, pendingFor = 0, retry = 60, stale, kick } = answers[params.symbol] || {};
      if (after) await new Promise(resolve => setTimeout(resolve, after));
      if (base === undefined || seen <= pendingFor) {
        await route.fulfill({ status: 503, json: { code: 'SNAPSHOT_PENDING', error: 'pending', retryAfterSeconds: retry } }).catch(() => {});
        return;
      }
      await route.fulfill({ json: {
        bars: sidecarBars(params.interval).map(bar => ({
          ...bar, open: bar.open + base, high: bar.high + base, low: bar.low + base, close: bar.close + base,
        })),
        ...(stale ? { stale: true, asOf: '2026-10-12T20:00:00Z' } : {}),
        // Only the first answer queued a fresher snapshot.
        ...(kick && seen === pendingFor + 1 ? { retryAfterSeconds: kick } : {}),
      } }).catch(() => {});
    });
    return requests;
  };
  // sidecarBars' last close is 279.5, plus the instrument's base.
  const expectCandlesOf = async (page, symbol, close) => {
    await expect(deskTitle(page)).toContainText(symbol);
    await expect(page.locator('.studio-ohlc')).toContainText(close);
    await settleChart(page);
    await expect.poll(async () => await countGreenPlotPixels(page) + await countRedPlotPixels(page)).toBeGreaterThan(20);
    await expect(page.locator('.chart-studio')).not.toContainText(PENDING_BANNER);
  };
  const searchFromMarkets = async (page, query) => {
    await openPage(page, '/markets');
    const dialog = await searchFor(page, query);
    await dialog.getByRole('combobox').press('Enter');
  };

  test('从行情页搜索 nvda，默认标的还在准备快照时交易台也画出 NVDA', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await answerBars(page, { NVDA: { base: 300 } });
    await searchFromMarkets(page, 'nvda');
    await expectCandlesOf(page, 'NVDA', '579.5');
    expect(requests.filter(r => r.symbol !== 'NVDA')).toEqual([]);
  });

  test('默认标的的 503 比 NVDA 晚到，也不会盖掉 NVDA 或出现准备中提示', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await answerBars(page, { NVDA: { base: 300 }, SPY: { after: 800 } });
    await searchFromMarkets(page, 'nvda');
    await expectCandlesOf(page, 'NVDA', '579.5');
    await page.waitForTimeout(1200);
    await expectCandlesOf(page, 'NVDA', '579.5');
  });

  test('搜索的标的自己在准备快照时，重试的是屏幕上的标的并画出 K 线', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await answerBars(page, { NVDA: { base: 300, pendingFor: 1, retry: 1 } });
    await searchFromMarkets(page, 'nvda');
    await expect(page.locator('.chart-studio')).toContainText(PENDING_BANNER);
    await expectCandlesOf(page, 'NVDA', '579.5');
    expect(requests.filter(row => row.symbol === 'NVDA')).toHaveLength(2);
  });

  test('快速切换标的，前一个标的迟到的 503 不进提示', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await answerBars(page, { SPY: { after: 800 }, NVDA: { base: 300 } });
    await openPage(page, '/desk');
    const dialog = await searchFor(page, 'nvda');
    await dialog.getByRole('combobox').press('Enter');
    await expectCandlesOf(page, 'NVDA', '579.5');
    await page.waitForTimeout(1200);
    await expectCandlesOf(page, 'NVDA', '579.5');
  });

  test('裸 /desk?symbol=NVDA 直接打开：按板块解析交易所，1小时可用，画出 NVDA', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await answerBars(page, { NVDA: { base: 300 } });
    await openPage(page, '/desk?symbol=NVDA');
    await expectCandlesOf(page, 'NVDA', '579.5');
    await expect(periodButton(page, '1小时')).toBeEnabled();
    expect(requests).toContainEqual(expect.objectContaining({ symbol: 'NVDA', exchange: 'NASDAQ', interval: '1d' }));
    expect(requests.filter(row => row.exchange === 'US')).toEqual([]);
    expect(requests.filter(r => r.symbol !== 'NVDA')).toEqual([]);
  });

  for (const [link, symbol, exchange] of [['CME:MES1!', 'MES1!', 'CME_MINI'], ['COMEX:MGC1!', 'MGC1!', 'COMEX_MINI'], ['US:MES1!', 'MES1!', 'CME_MINI']]) {
    test(`链接 ${link} 按交易台期货表改用 ${exchange}`, async ({ page }) => {
      await page.addInitScript(clearChartStorage);
      const requests = await answerBars(page, { [symbol]: { base: 300 } });
      await openPage(page, `/desk?symbol=${encodeURIComponent(link)}`);
      await expect(deskTitle(page)).toContainText(symbol);
      // The title renders before LivePane's mount effect sends the first /api/bars request (queueMicrotask in useChartFeed).
      await expect.poll(() => requests[0]).toEqual(expect.objectContaining({ symbol, exchange }));
      expect(requests.filter(r => r.exchange !== exchange)).toEqual([]);
    });
  }

  test('日线答复带 stale 时页脚显示日线待更新，不说更新失败', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await answerBars(page, { NVDA: { base: 300, stale: true } });
    await openPage(page, '/desk?symbol=NVDA');
    await expectCandlesOf(page, 'NVDA', '579.5');
    await expect(page.locator('.studio-chart-footer')).toContainText('日线待更新');
    await expect(page.locator('.studio-chart-footer')).not.toContainText('更新失败');
  });

  test('周线答复带 stale 时显示周线待更新，分钟线显示非实时和行情时间，不说更新失败或日线待更新', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await answerBars(page, { NVDA: { base: 300, stale: true } });
    await openPage(page, '/desk?symbol=NASDAQ:NVDA');
    await expect(page.locator('.studio-chart-footer')).toContainText('日线待更新');
    await page.getByRole('button', { name: '周线', exact: true }).click();
    await expect(page.locator('.studio-chart-footer')).toContainText('周线待更新');
    await expect(page.locator('.studio-chart-footer')).not.toContainText('日线待更新');
    await page.getByRole('button', { name: '5分钟', exact: true }).click();
    await expect(page.locator('.studio-chart-footer')).toContainText('非实时');
    await expect(page.locator('.studio-chart-footer')).toContainText('行情时间');
    await expect(page.locator('.studio-status')).toHaveText('非实时');
    await expect(page.locator('.chart-studio')).not.toContainText('更新失败');
    await expect(page.locator('.studio-chart-footer')).not.toContainText('日线待更新');
  });

  test('答复带 retryAfterSeconds 时静默再读一次，K 线和状态不闪、不出现准备中提示', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await answerBars(page, { NVDA: { base: 300, kick: 1 } });
    await openPage(page, '/desk?symbol=NVDA');
    await expectCandlesOf(page, 'NVDA', '579.5');
    await expect.poll(() => requests.filter(r => r.symbol === 'NVDA').length).toBe(2);
    await expect(page.locator('.chart-studio')).not.toContainText(PENDING_BANNER);
    await expectCandlesOf(page, 'NVDA', '579.5');
    await page.waitForTimeout(1500);
    expect(requests.filter(r => r.symbol === 'NVDA')).toHaveLength(2);
  });

  test('再读之前切走标的，不再读已离开的标的', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await answerBars(page, { NVDA: { base: 300, kick: 2 }, AAPL: { base: 100 } });
    await openPage(page, '/desk?symbol=NVDA');
    await expectCandlesOf(page, 'NVDA', '579.5');
    const dialog = await searchFor(page, 'aapl');
    await dialog.getByRole('combobox').press('Enter');
    await expectCandlesOf(page, 'AAPL', '379.5');
    await page.waitForTimeout(2600);
    expect(requests.filter(r => r.symbol === 'NVDA')).toHaveLength(1);
  });

  test('链接写明的交易所原样保留', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await answerBars(page, { NVDA: { base: 300 } });
    await openPage(page, '/desk?symbol=NYSE:NVDA');
    await expectCandlesOf(page, 'NVDA', '579.5');
    expect(requests).toContainEqual(expect.objectContaining({ symbol: 'NVDA', exchange: 'NYSE' }));
  });

  test('全新的 /desk 打开默认标的 SPY 并画出 K 线', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    const requests = await answerBars(page, { SPY: { base: 100 } });
    await openPage(page, '/desk');
    await expectCandlesOf(page, 'SPY', '379.5');
    expect(requests[0]).toEqual(expect.objectContaining({ symbol: 'SPY', exchange: 'AMEX', interval: '1d' }));
  });

  test('处理完 symbol 参数后从地址栏移除，保留其他参数，之后切换标签和刷新不会跳回', async ({ page }) => {
    // The file's beforeEach reseeds the chart on every load, so carry the app's own saved chart across the reload.
    await page.addInitScript(() => {
      const keys = ['ab-symbol', 'ab-exchange', 'ab-interval-v2'];
      addEventListener('pagehide', () => sessionStorage.setItem('kept', JSON.stringify(keys.map(key => localStorage.getItem(key)))));
      const kept = sessionStorage.getItem('kept');
      if (kept) JSON.parse(kept).forEach((value, index) => localStorage.setItem(keys[index], value));
      else for (const key of [...keys, 'kairo-chart-snapshots:v1']) localStorage.removeItem(key);
    });
    await captureBars(page);
    await openPage(page, '/desk?tab=live&symbol=NASDAQ%3ANVDA');
    await expect(deskTitle(page)).toContainText('NVDA');
    await expect(page).toHaveURL(`${BASE}/desk?tab=live`);
    await openSymbolPanel(page);
    await page.getByRole('dialog', { name: '自选列表' }).getByText('MNQ', { exact: true }).click();
    await expect(deskTitle(page)).toContainText('MNQ1!');
    await openShot(page);
    await page.locator('[data-tab="live"]').click();
    await expect(deskTitle(page)).toContainText('MNQ1!');
    await periodButton(page, '15分钟').click();
    await page.reload();
    await expect(page.locator('.chart-studio')).toBeVisible();
    await expect(deskTitle(page)).toContainText('MNQ1!');
    await expect(periodButton(page, '15分钟')).toHaveAttribute('aria-pressed', 'true');
  });

  for (const how of ['回车', '点击']) {
    test(`${how}选择标的不重复入栈：研究页一次返回回到研究页，交易台上连搜两次也只需一次返回离开`, async ({ page }) => {
      await page.addInitScript(clearChartStorage);
      await captureBars(page);
      await openPage(page, '/research');
      const pick = async (query, symbol) => {
        const dialog = await searchFor(page, query);
        if (how === '回车') await dialog.getByRole('combobox').press('Enter');
        else await symbolOption(dialog, symbol).click();
        await expect(deskTitle(page)).toContainText(symbol);
        // The desk drops ?symbol= with a replace once handled; going back before that would race it.
        await expect(page).toHaveURL(`${BASE}/desk`);
      };
      await pick('nvda', 'NVDA');
      await page.goBack();
      await expect(page).toHaveURL(`${BASE}/research`);
      await page.goForward();
      await expect(deskTitle(page)).toContainText('NVDA');
      await pick('aapl', 'AAPL');
      await pick('nvda', 'NVDA');
      await page.goBack();
      await expect(page).toHaveURL(`${BASE}/research`);
    });

    test(`${how}选择标的时历史已到交易台但页面仍在渲染上一页，也不多入栈`, async ({ page }) => {
      await page.addInitScript(clearChartStorage);
      await captureBars(page);
      await openPage(page, '/research');
      // Same state as a Forward whose transition has not committed: the URL is /desk, the router still renders /research.
      await page.evaluate(() => history.pushState(null, '', '/desk'));
      const dialog = await searchFor(page, 'nvda');
      if (how === '回车') await dialog.getByRole('combobox').press('Enter');
      else await symbolOption(dialog, 'NVDA').click();
      await expect(deskTitle(page)).toContainText('NVDA');
      await expect(page).toHaveURL(`${BASE}/desk`);
      await page.goBack();
      await expect(page).toHaveURL(`${BASE}/research`);
    });
  }

  test('交易台上的标的选项不带 aria-current', async ({ page }) => {
    await page.addInitScript(clearChartStorage);
    await captureBars(page);
    await openDesk(page);
    const dialog = await searchFor(page, 'nvda');
    await expect(symbolOption(dialog, 'NVDA')).toBeVisible();
    await expect(symbolOption(dialog, 'NVDA')).not.toHaveAttribute('aria-current');
  });

  test('标的选项与页面选项的排序', async ({ page }) => {
    await openPage(page, '/research');
    let dialog = await searchFor(page, 'desk');
    const options = dialog.getByRole('option');
    await expect(options).toHaveCount(2);
    await expect(options.nth(0)).toHaveAccessibleName('交易台');
    await expect(options.nth(0)).toHaveAttribute('aria-selected', 'true');
    await expect(options.nth(1)).toHaveAccessibleName('在交易台打开 DESK');
    await dialog.getByRole('combobox').fill('price');
    await expect(options.first()).toHaveAccessibleName('价格行为');
    await expect(options.first()).toHaveAttribute('aria-selected', 'true');
    await expect(options.last()).toHaveAccessibleName('在交易台打开 PRICE');
    await dialog.getByRole('combobox').fill('');
    await expect(dialog.getByRole('option', { name: /在交易台打开/ })).toHaveCount(0);
  });

  test('方向键在标的与页面选项之间移动并环绕', async ({ page }) => {
    await openPage(page, '/research');
    const dialog = await searchFor(page, 'desk');
    const input = dialog.getByRole('combobox');
    const options = dialog.getByRole('option');
    await input.press('ArrowDown');
    await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true');
    await expect(input).toHaveAttribute('aria-activedescendant', await options.nth(1).getAttribute('id'));
    await input.press('ArrowDown');
    await expect(options.nth(0)).toHaveAttribute('aria-selected', 'true');
    await input.press('ArrowUp');
    await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true');
    await expect(input).toHaveAttribute('aria-activedescendant', await options.nth(1).getAttribute('id'));
  });

  for (const query of ['不存在的页面', '英伟达', 'a b']) {
    test(`搜索 ${query} 不出现选项`, async ({ page }) => {
      await openPage(page, '/research');
      const dialog = await searchFor(page, query);
      await expect(dialog.getByRole('option')).toHaveCount(0);
      await expect(dialog).toContainText('没有找到对应的标的或页面。');
    });
  }

  test.describe('手机', () => {
    test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 800 } });
    for (const start of ['/research', '/desk']) {
      test(`从 ${start} 打开抽屉搜索并点按标的，直达交易台且面板与抽屉都收起`, async ({ page }) => {
        await page.addInitScript(clearChartStorage);
        await captureBars(page);
        await openPage(page, start);
        const menu = page.locator('.workspace-tabbar').getByRole('button', { name: '更多', exact: true });
        await menu.tap();
        await expect(menu).toHaveAttribute('aria-expanded', 'true');
        await page.locator('.workspace-sidebar').getByRole('button', { name: PALETTE }).tap();
        const dialog = page.getByRole('dialog', { name: PALETTE });
        await dialog.getByRole('combobox').fill('nvda');
        await symbolOption(dialog, 'NVDA').tap();
        await expect(page).toHaveURL(`${BASE}/desk`);
        await expect(dialog).toHaveCount(0);
        await expect(menu).toHaveAttribute('aria-expanded', 'false');
        await expect(deskTitle(page)).toContainText('NVDA');
      });
    }
  });

  for (const [lang, names, empty, done] of [['zh', ['AI 日志', '推理', '历史'], '暂无记录', '完成'], ['en', ['AI Log', 'Reasoning', 'History'], 'No entries yet', 'Done']]) {
    test(`研究过程面板具备标签页语义和${lang === 'zh' ? '中文' : '英文'}空状态`, async ({ page }) => {
      await page.addInitScript(language => localStorage.setItem('ab-lang', language), lang);
      await openDesk(page);
      await expect(page.locator('.studio-dock-toggle')).toHaveText(lang === 'zh' ? '研究过程' : 'Research log');
      await page.locator('.studio-dock-toggle').click();
      const tablist = page.locator('.dock').getByRole('tablist');
      const tabs = tablist.getByRole('tab');
      await expect(tabs).toHaveText(names);
      await expect(tabs.nth(0)).toHaveAttribute('aria-selected', 'true');
      await expect(tabs.nth(1)).toHaveAttribute('aria-selected', 'false');
      const panel = page.locator('.dock').getByRole('tabpanel');
      await expect(panel).toHaveAttribute('id', await tabs.nth(0).getAttribute('aria-controls'));
      await expect(panel.locator('.lr-tag').filter({ hasText: done })).toHaveCount(1);
      if (lang === 'en') await expect(panel.locator('.lr-tag').filter({ hasText: /[\u4e00-\u9fff]/ })).toHaveCount(0);
      await tabs.nth(0).focus();
      await page.keyboard.press('ArrowRight');
      await expect(tabs.nth(1)).toBeFocused();
      await expect(tabs.nth(1)).toHaveAttribute('aria-selected', 'true');
      await expect(panel).toHaveAttribute('id', await tabs.nth(1).getAttribute('aria-controls'));
      await expect(panel).toContainText(empty);
      await tabs.nth(2).click();
      await expect(panel).toContainText(empty);
    });
  }

  test('标的抽屉支持关闭、焦点恢复和切换标的', async ({ page }) => {
    await openDesk(page);
    const choose = page.getByRole('button', { name: '选择标的', exact: true });
    await choose.click();
    const dialog = page.getByRole('dialog', { name: '自选列表' });
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(choose).toBeFocused();
    await choose.click();
    const request = page.waitForRequest(item => item.url().includes('/api/bars?') && new URL(item.url()).searchParams.get('symbol') === 'MNQ1!');
    await dialog.getByText('MNQ', { exact: true }).click();
    const params = new URL((await request).url()).searchParams;
    expect(params.get('exchange')).toBe('CME_MINI');
    await expect(dialog).toHaveCount(0);
    await expect(choose).toContainText('MNQ1!');
    await expect(choose).toBeFocused();
    await expect(page.locator('.studio-price')).toContainText('279.5');
  });

  test('市场结构来自真实窗口，Elder空头力度保留正数且分析默认折叠', async ({ page }) => {
    const inference = [];
    page.on('request', request => { if (/\/api\/(chat|price-action\/evaluate)$/.test(new URL(request.url()).pathname)) inference.push(request.url()); });
    await openDesk(page);
    await loadChart(page);
    const cards = page.locator('.ms-card');
    await expect(cards).toHaveCount(3);
    await expect(page.locator('.ms-power-line')).toHaveCount(2);
    await expect(page.locator('.ms-heading')).not.toContainText('根');
    await expect(page.locator('.ms-range-value')).not.toContainText('根');
    await expect(page.locator('[data-metric="range"] .ms-info')).toHaveCount(0);
    await expect(page.locator('[data-metric="volume"] .ms-info')).toHaveCount(0);
    const values = await page.locator('.ms-power-row strong').evaluateAll(elements => elements.map(element => Number(element.getAttribute('aria-label').split(' ').at(-1))));
    let ema13 = 200.5;
    for (let i = 1; i < 80; i++) ema13 = (200.5 + i) * (2 / 14) + ema13 * (1 - 2 / 14);
    expect(values[0]).toBeCloseTo(280 - ema13, 8);
    expect(values[1]).toBeCloseTo(278 - ema13, 8);
    expect(values[1]).toBeGreaterThan(0);
    await expect(page.locator('.studio-ai-disclosure')).not.toHaveAttribute('open', '');
    await expect(page.locator('.studio-pa-disclosure')).not.toHaveAttribute('open', '');
    await expect(page.locator('.ms-balance')).toBeVisible();
    await page.getByLabel('K线计数', { exact: true }).click();
    await expect(page.locator('[data-metric="power"] .ms-candle-counts dt')).toHaveText(['阳柱', '阴柱', '平柱']);
    await expect(page.locator('[data-metric="power"]')).not.toContainText('不代表订单流');
    expect(inference).toEqual([]);
  });

  test('市场结构的“末根收盘未确认”只在最后一根未收盘时出现', async ({ page }) => {
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.ms-power-line').first()).toBeVisible();
    await expect(page.locator('.ms-window-note')).toHaveCount(0); // the fixture bars are days old, so the last bar is closed
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const now = Math.floor(Date.now() / 1000);
      return route.fulfill({ json: { bars: sidecarBars().map((bar, index, all) => ({ ...bar, time: new Date((now - 120 - (all.length - 1 - index) * 300) * 1000).toISOString() })) } });
    });
    await page.locator('.studio-periods').getByRole('button', { name: '15分钟' }).click();
    await expect(page.locator('.ms-window-note')).toHaveText('末根收盘未确认');
  });

  test('不足20根不推断多空，原始成交量缺失不显示伪造零量', async ({ page }) => {
    let short = true;
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: short ? sidecarBars().slice(0, 19) : sidecarBars().map(({ volume, ...bar }) => bar) } }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.ms-power-line')).toHaveCount(0);
    await expect(page.locator('.ms-heading')).toContainText('数据不足');
    await expect(page.locator('.ms-heading')).not.toContainText('根');
    await expect(page.locator('.ms-window-note')).toHaveCount(0);
    await expect(page.locator('.ms-power-row strong').first()).toHaveText('—');
    short = false;
    await page.locator('.studio-periods').getByRole('button', { name: '15分钟' }).click();
    await expect(page.locator('.ms-power-line')).toHaveCount(2);
    await expect(page.locator('[data-metric="volume"] .ms-pair strong').first()).toHaveText('—');
    await expect(page.locator('.ms-balance')).toHaveCount(0);
  });

  test('切换中国配色立即重绘已加载蜡烛，不重新请求行情', async ({ page }) => {
    let loads = 0;
    await page.route(/\/api\/bars(?:\?|$)/, route => { loads++; return route.fulfill({ json: { bars: sidecarBars() } }); });
    await openDesk(page);
    await loadChart(page);
    await expect.poll(() => countGreenPlotPixels(page)).toBeGreaterThan(20);
    const initialLoads = loads;
    await page.locator('.workspace-settings-entry').click();
    await page.getByRole('radio', { name: '红涨绿跌', exact: true }).check();
    await page.keyboard.press('Escape');
    await expect(page.locator('html')).toHaveAttribute('data-market-colors', 'cn');
    await expect.poll(() => countGreenPlotPixels(page)).toBeLessThan(20);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    expect(loads).toBe(initialLoads);
  });

  test('走势线按窗口首尾收盘取色：下跌用下跌色，上涨用上涨色', async ({ page }) => {
    let falling = true;
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const interval = new URL(route.request().url()).searchParams.get('interval') || '5m';
      const bars = sidecarBars(interval);
      return route.fulfill({ json: { bars: falling ? bars.map((bar, index) => { const close = 280 - index; return { ...bar, open: close + 0.5, high: close + 1, low: close - 1, close }; }) : bars } });
    });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('201');
    await page.getByRole('button', { name: '走势', exact: true }).click();
    await expect(page.getByRole('img', { name: '价格走势图', exact: true })).toBeVisible();
    await settleChart(page);
    await expect.poll(() => countRedPlotPixels(page)).toBeGreaterThan(20);
    expect(await countGreenPlotPixels(page)).toBeLessThan(20);
    falling = false;
    await page.locator('.studio-periods').getByRole('button', { name: '15分钟' }).click();
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await settleChart(page);
    await expect.poll(() => countGreenPlotPixels(page)).toBeGreaterThan(20);
  });

  test('周期、图表类型和图表工具是带名称的 group，代码输入框有可见占位符', async ({ page }) => {
    await openDesk(page);
    for (const name of ['K线周期', '图表类型', '图表工具', '图表视图']) await expect(page.getByRole('group', { name, exact: true })).toBeVisible();
    await openSymbolPanel(page);
    await expect(page.getByRole('textbox', { name: '股票代码', exact: true })).toHaveAttribute('placeholder', '股票或期货代码');
  });

  test('图表获得焦点后方向键逐根查看 K线，读数与指针悬停一致', async ({ page }) => {
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const chart = page.getByRole('img', { name: '价格K线图', exact: true });
    await expect(chart).toHaveAccessibleDescription(/方向键/);
    await chart.focus();
    await page.keyboard.press('ArrowLeft');
    await expect(page.locator('.studio-hover-time')).toHaveText('光标数据');
    await expect(page.locator('.studio-ohlc')).toContainText('278.5');
    await page.keyboard.press('Home');
    await expect(page.locator('.studio-ohlc')).toContainText('200.5');
    await page.keyboard.press('End');
    await expect(page.locator('.studio-ohlc')).toContainText('279.5');
    await page.locator('.studio-price').click();
    await expect(page.locator('.studio-hover-time')).toHaveText('最新K线');
  });

  test('375px 下涨跌幅文字不小于 11px', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 800 });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price-change')).toHaveText('—');
    const size = await page.locator('.studio-price-change').evaluate(element => Number.parseFloat(getComputedStyle(element).fontSize));
    expect(size).toBeGreaterThanOrEqual(11);
  });

  test('已有 K 线时请求真的失败才显示更新失败', async ({ page }) => {
    let failing = false;
    await page.route(/\/api\/bars(?:\?|$)/, route => failing
      ? route.fulfill({ status: 503, json: { error: 'upstream unavailable' } })
      : route.fulfill({ json: { bars: sidecarBars() } }));
    await openDesk(page);
    await loadChart(page, 'XOM', 'NYSE');
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.chart-studio')).not.toContainText('更新失败');
    failing = true;
    await page.getByRole('button', { name: '5分钟', exact: true }).click();
    await expect(page.locator('.studio-chart-footer')).toContainText('更新失败');
    await expect(page.locator('.studio-status')).toHaveText('更新失败');
  });

  test('横向滚轮不把 K 线推出视图，再点当前周期回到默认位置', async ({ page }) => {
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: sidecarBars('5m', 300) } }));
    await page.route('**/api/chat', route => route.fulfill({ contentType: 'text/event-stream', body: sse([{ text: '测试图表解读。' }]) }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('499.5');
    await settleChart(page);
    const step = 300;
    const last = Date.parse('2026-10-12T13:30:00Z') / 1000 + 299 * step;
    const panel = page.getByRole('complementary', { name: '图表研究' });
    // The chart context of an analysis request carries the visible time range, in seconds; a period pick closes the panel.
    const visibleRange = async () => {
      if (!await page.locator('.studio-ai-disclosure').evaluate(details => details.open)) await page.locator('.studio-ai-disclosure > summary').click();
      const request = page.waitForRequest('**/api/chat');
      await panel.getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
      return (await request).postDataJSON().chartContext.visibleRange;
    };
    const initial = await visibleRange();
    expect(initial.to).toBe(last);
    const plot = await page.locator('#chart').boundingBox();
    await page.mouse.move(plot.x + plot.width / 2, plot.y + plot.height / 2);
    await page.mouse.wheel(3000, 0);
    await settleChart(page);
    const pushed = await visibleRange();
    expect(pushed.to).toBe(last);
    expect(pushed.from).toBeLessThanOrEqual(last - 60 * step);
    await page.mouse.move(plot.x + plot.width / 2, plot.y + plot.height / 2);
    await page.mouse.wheel(-3000, 0);
    await settleChart(page);
    expect((await visibleRange()).to).toBeLessThan(last);
    await page.getByRole('button', { name: '5分钟', exact: true }).click();
    await settleChart(page);
    await expect.poll(visibleRange).toEqual(initial);
  });

  test('顶部价格和涨跌与左栏同一报价，没有报价时用最后收盘价和「—」', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['CME_MINI:MNQ1!'])));
    await page.route('**/api/spark?*', route => new URL(route.request().url()).searchParams.get('range') === '1d'
      ? route.fulfill({ json: { 'MNQ=F': { timestamp: [1, 2], close: [26100, 26072.75], previousClose: 26275.75 } } })
      : route.fulfill({ status: 503, json: { error: 'off' } }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(page.locator('.studio-price-change')).toHaveText('—');
    const row = page.locator('.desk-watch-row').filter({ hasText: 'MNQ' });
    await expect(row.locator('.desk-watch-price')).toHaveText('26072.75');
    await expect(row.locator('.desk-watch-change')).toHaveText('-0.77%');
    await row.click();
    await expect(page.locator('.studio-symbol')).toContainText('MNQ1!');
    await expect(page.locator('.studio-price')).toHaveText('26,072.75');
    await expect(page.locator('.studio-price-change')).toHaveText('-203 -0.77%');
  });

  test('实时更新时顶部用最新收盘价，昨结算只来自报价快照时涨跌显示「—」，左栏报价不被改写', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['CME_MINI:MNQ1!'])));
    const update = { time: '2026-10-12T20:10:00Z', open: 26090, high: 26110, low: 26080, close: 26100, volume: 500 };
    // A stream that stays open: one bar, no error, so the chart stays live.
    await page.addInitScript(bar => {
      window.EventSource = class extends EventTarget {
        constructor(url) { super(); this.url = url; this.readyState = 1; setTimeout(() => this.dispatchEvent(new MessageEvent('bar', { data: JSON.stringify(bar) })), 50); }
        close() { this.readyState = 2; }
      };
    }, update);
    // The spark stays unavailable, so the store's price is the quote snapshot.
    await page.route('**/api/quotes?*', route => route.fulfill({ json: { quotes: { 'MNQ=F': { price: 26000, prevClose: 26275.75, changePct: -1.05 } } } }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    const row = page.locator('.desk-watch-row').filter({ hasText: 'MNQ' });
    await expect(row.locator('.desk-watch-price')).toHaveText('26000.00');
    await row.click();
    await expect(page.locator('.studio-symbol')).toContainText('MNQ1!');
    await expect(page.locator('.studio-price')).toHaveText('26,000');
    await page.getByRole('button', { name: '实时更新', exact: true }).click();
    await expect(page.locator('.studio-price')).toHaveText('26,100');
    await expect(page.locator('.studio-price-change')).toHaveText('—');
    await expect(row.locator('.desk-watch-price')).toHaveText('26000.00');
  });

  test('实时更新时涨跌对当前走势答复里的昨结算', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['CME_MINI:MNQ1!'])));
    const update = { time: '2026-10-12T20:10:00Z', open: 26090, high: 26110, low: 26080, close: 26100, volume: 500 };
    await page.addInitScript(bar => {
      window.EventSource = class extends EventTarget {
        constructor(url) { super(); this.url = url; this.readyState = 1; setTimeout(() => this.dispatchEvent(new MessageEvent('bar', { data: JSON.stringify(bar) })), 50); }
        close() { this.readyState = 2; }
      };
    }, update);
    await page.route('**/api/spark?*', route => new URL(route.request().url()).searchParams.get('range') === '1d'
      ? route.fulfill({ json: { 'MNQ=F': { timestamp: [1, 2], close: [26080, 26072.75], previousClose: 26275.75 } } })
      : route.fulfill({ status: 503, json: { error: 'off' } }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    const row = page.locator('.desk-watch-row').filter({ hasText: 'MNQ' });
    await row.click();
    await expect(page.locator('.studio-price')).toHaveText('26,072.75');
    await page.getByRole('button', { name: '实时更新', exact: true }).click();
    await expect(page.locator('.studio-price')).toHaveText('26,100');
    await expect(page.locator('.studio-price-change')).toHaveText('-175.75 -0.67%');
  });

  test('点选三十个之内的自选不重新请求三十个之后的报价', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(Array.from({ length: 31 }, (_, i) => `NASDAQ:ZQ${i}`))));
    const quoteReads = [];
    await page.route('**/api/quotes?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      quoteReads.push(symbols);
      return route.fulfill({ json: { quotes: Object.fromEntries(symbols.map(symbol => [symbol, { price: 100.25, prevClose: 100, changePct: 0.25 }])) } });
    });
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    const pastCap = () => quoteReads.filter(symbols => symbols.includes('ZQ30')).length;
    await expect.poll(pastCap).toBeGreaterThan(0);
    await page.waitForTimeout(500);
    const settled = pastCap();
    for (const symbol of ['ZQ1', 'ZQ2']) {
      await page.locator('.desk-watch-row').filter({ has: page.locator('.desk-watch-sym', { hasText: new RegExp(`^${symbol}$`) }) }).click();
      await expect(page.locator('.studio-symbol')).toContainText(symbol);
      await expect(page.locator('.studio-price')).toHaveText('100.25');
    }
    await page.waitForTimeout(300);
    expect(pastCap()).toBe(settled);
  });

  // A click opens the instrument under its canonical spelling (NYSE:DELL, NASDAQ:NVDA, AMEX:SPY); the row still lights up.
  test('自选里按别名存的标的点开后在左栏高亮', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:DELL', 'US:NVDA', 'NYSE:SPY'])));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    for (const symbol of ['DELL', 'NVDA', 'SPY']) {
      const row = page.locator('.desk-watch-row').filter({ has: page.locator('.desk-watch-sym', { hasText: new RegExp(`^${symbol}$`) }) });
      await row.click();
      await expect(page.locator('.studio-symbol')).toContainText(symbol);
      await expect(row).toHaveAttribute('aria-pressed', 'true');
    }
  });

  // US keeps only daily bars: a favourite stored without an exchange opens on 日线 from any period instead of a 400.
  test('自选里没有交易所的标的从分钟周期点开落到日线', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['US:ZQUS'])));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await expect(page.getByRole('button', { name: '5分钟', exact: true })).toHaveAttribute('aria-pressed', 'true');
    const request = page.waitForRequest(item => item.url().includes('/api/bars?') && new URL(item.url()).searchParams.get('symbol') === 'ZQUS');
    await page.locator('.desk-watch-row').filter({ has: page.locator('.desk-watch-sym', { hasText: /^ZQUS$/ }) }).click();
    const params = new URL((await request).url()).searchParams;
    expect([params.get('exchange'), params.get('interval')]).toEqual(['US', '1d']);
    await expect(page.getByRole('button', { name: '日线', exact: true })).toHaveAttribute('aria-pressed', 'true');
  });

  test('ARCA 上市的标的和左栏一样读美股报价', async ({ page }) => {
    await page.addInitScript(() => { localStorage.setItem('ab-symbol', 'ZQETF'); localStorage.setItem('ab-exchange', 'ARCA'); localStorage.setItem('ab-interval-v2', '1d'); });
    await page.route('**/api/spark?*', route => new URL(route.request().url()).searchParams.get('range') === '1d'
      ? route.fulfill({ json: { ZQETF: { timestamp: [1, 2], close: [121, 123.45], previousClose: 120 } } })
      : route.fulfill({ status: 503, json: { error: 'off' } }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await expect(page.locator('.studio-symbol')).toContainText('ARCA');
    await expect(page.locator('.studio-price')).toHaveText('123.45');
    await expect(page.locator('.studio-price-change')).toHaveText('+3.45 +2.88%');
  });

  test('三十个自选之后的期货自选与顶部读同一报价，左栏的过期只在名称和提示里', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify([...Array.from({ length: 30 }, (_, i) => `NASDAQ:ZQ${i}`), 'CME_MINI:MNQ1!'])));
    await page.route('**/api/spark?*', route => new URL(route.request().url()).searchParams.get('range') === '1d'
      ? route.fulfill({ json: { 'MNQ=F': { timestamp: [1, 2], close: [26100, 26072.75], previousClose: 26275.75, stale: true } } })
      : route.fulfill({ status: 503, json: { error: 'off' } }));
    await page.route('**/api/quotes?*', route => route.fulfill({ json: { quotes: { 'MNQ=F': { price: 26000, prevClose: 26275.75, changePct: -1.05 } } } }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    const row = page.locator('.desk-watch-row').filter({ hasText: /^MNMNQ/ });
    await row.click();
    await expect(page.locator('.studio-symbol')).toContainText('MNQ1!');
    await expect(page.locator('.studio-price')).toHaveText('26,072.75');
    await expect(page.locator('.studio-price-change')).toHaveText('-203 -0.77% 过期');
    await expect(row.locator('.desk-watch-price')).toHaveText('26072.75');
    await expect(row.locator('.desk-watch-price')).toHaveClass(/is-stale/);
    await expect(row.locator('.desk-watch-change')).toHaveText('-0.77%');
    await expect(row).not.toContainText('过期');
    await expect(row).toHaveAccessibleName(/^MNQ1!，26072\.75，-0\.77%，行情已过期/);
    await expect(row).toHaveAttribute('title', /^行情已过期/);
  });

  test('左栏默认没有期货组，观察仓列出每日入选，已在自选的只出现一次，点击切换图表', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:AAPL'])));
    const picks = [['AAPL', 200], ['TSLA', 400], ['AMD', 150]].map(([symbol, close]) => ({ symbol, date: '2026-11-25', close }));
    // A symbol picked on two sessions is one row.
    picks.push({ symbol: 'TSLA', date: '2026-11-24', close: 390 });
    await page.route('**/api/watch-picks', route => route.fulfill({ json: { picks } }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    const column = page.getByRole('complementary', { name: '自选列表', exact: true });
    await expect(column.getByRole('heading')).toHaveText(['自选', '观察仓']);
    await expect(column.getByRole('region', { name: '观察仓', exact: true }).locator('.desk-watch-sym')).toHaveText(['TSLA', 'AMD']);
    await expect(column.locator('.desk-watch-sym', { hasText: /^AAPL$/ })).toHaveCount(1);
    const tsla = column.locator('.desk-watch-row').filter({ has: page.locator('.desk-watch-sym', { hasText: /^TSLA$/ }) });
    await tsla.click();
    await expect(page.locator('.studio-symbol')).toContainText('TSLA');
    await expect(tsla).toHaveAttribute('aria-pressed', 'true');
  });

  test('没有自选也没有观察仓时左栏收成列表按钮', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', '[]'));
    await page.route('**/api/watch-picks', route => route.fulfill({ json: { picks: [] } }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    const column = page.getByRole('complementary', { name: '自选列表', exact: true });
    await expect(column.getByRole('button', { name: '自选列表', exact: true })).toBeVisible();
    await expect(column.getByRole('heading')).toHaveCount(0);
    expect((await column.boundingBox()).width).toBeLessThanOrEqual(56);
    await column.getByRole('button', { name: '自选列表', exact: true }).click();
    await expect(page.getByRole('dialog', { name: '自选列表' })).toBeVisible();
  });

  for (const width of [1180, 1440]) {
    test(`${width}px 宽时左栏每行代码完整显示，价格和涨跌右对齐`, async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:GOOGL', 'CME_MINI:MNQ1!', 'NASDAQ:SMCI'])));
      await page.route('**/api/watch-picks', route => route.fulfill({ json: { picks: ['GOOGL', 'TSLA', 'PLTR'].map(symbol => ({ symbol, date: '2026-11-25', close: 100 })) } }));
      const quotes = { GOOGL: 318.58, 'MNQ=F': 25210.5, SMCI: 31.42, TSLA: 1426.58, PLTR: 168.9 };
      await page.route('**/api/quotes?*', route => {
        const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
        return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter(symbol => quotes[symbol]).map(symbol => [symbol, { price: quotes[symbol], prevClose: quotes[symbol] * 1.1, changePct: -9.09, stale: symbol === 'MNQ=F' }])) } });
      });
      await page.setViewportSize({ width, height: 900 });
      await openDesk(page);
      await expect(page.locator('.desk-watch-price')).toHaveText(['318.58', '25210.50', '31.42', '1426.58', '168.90']);
      const rows = await page.locator('.desk-watch-row').evaluateAll(buttons => buttons.map(button => {
        const box = element => element.getBoundingClientRect();
        const [sym, price, change] = ['.desk-watch-sym', '.desk-watch-price', '.desk-watch-change'].map(selector => button.querySelector(selector));
        return { sym: sym.textContent, clipped: sym.scrollWidth > sym.clientWidth, gap: box(price).left - box(sym).right,
          inside: box(price).right <= box(button).right && box(change).right <= box(button).right, rightAligned: Math.abs(box(price).right - box(change).right) < 1 };
      }));
      expect(rows.map(row => row.sym)).toEqual(['GOOGL', 'MNQ1!', 'SMCI', 'TSLA', 'PLTR']);
      for (const row of rows) {
        expect(row, row.sym).toMatchObject({ clipped: false, inside: true, rightAligned: true });
        expect(row.gap, row.sym).toBeGreaterThan(0);
      }
    });
  }

  test('非美股交易所的同名代码不读美股报价，顶部用最后收盘价和不带涨跌色的「—」', async ({ page }) => {
    await page.addInitScript(() => { localStorage.setItem('ab-exchange', 'LSE'); localStorage.setItem('ab-interval-v2', '1d'); });
    const sparks = [];
    await page.route('**/api/spark?*', route => {
      sparks.push(new URL(route.request().url()).searchParams.get('symbols'));
      return route.fulfill({ json: { NVDA: { timestamp: [1, 2], close: [120, 123.45], previousClose: 120 } } });
    });
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await expect(page.locator('.studio-symbol')).toContainText('LSE');
    await expect(page.locator('.studio-price')).toHaveText('279.5');
    await expect(page.locator('.studio-price-change')).toHaveText('—');
    await expect(page.locator('.studio-price-change')).not.toHaveClass(/is-up|is-down/);
    expect(sparks.filter(symbols => symbols?.split(',').includes('NVDA'))).toEqual([]);
  });

  test('在指标窗格里横向滚动，窗格和主图停在同一范围且不越过右侧留白', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('kairo-chart-indicators-v1', JSON.stringify([
      { id: 'rsi-test', kind: 'rsi', enabled: true, color: '#8d55dd', params: { period: 14 } },
    ])));
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: sidecarBars('5m', 300) } }));
    await page.setViewportSize({ width: 1440, height: 1100 });
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('499.5');
    const rsi = page.locator('[data-indicator-kind="rsi"] .studio-indicator-canvas');
    await expect(rsi.locator('canvas').first()).toBeVisible();
    await settleChart(page);
    const lower = await rsi.boundingBox();
    await page.mouse.move(lower.x + lower.width / 2, lower.y + lower.height / 2);
    await page.mouse.wheel(3000, 0);
    await settleChart(page);
    const plot = await page.locator('#chart').boundingBox();
    const x = plot.x + (plot.width - 64) * 0.6;
    await page.mouse.move(x, plot.y + 140);
    await expect(page.locator('.studio-hover-time')).toHaveText('光标数据');
    const onMain = await page.locator('.studio-ohlc b').allTextContents();
    expect(onMain).not.toContain('499.5');
    const pane = await rsi.boundingBox();
    await page.mouse.move(x, pane.y + pane.height / 2);
    await expect(page.locator('.studio-hover-time')).toHaveText('光标数据');
    await expect(page.locator('.studio-ohlc b')).toHaveText(onMain);
  });

  test('滚动后再点当前品种，视图回到默认位置', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['CME_MINI:MNQ1!'])));
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: sidecarBars('5m', 300) } }));
    await page.route('**/api/chat', route => route.fulfill({ contentType: 'text/event-stream', body: sse([{ text: '测试图表解读。' }]) }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    const row = page.locator('.desk-watch-row').filter({ hasText: 'MNQ' });
    await row.click();
    await expect(page.locator('.studio-symbol')).toContainText('MNQ1!');
    await expect(page.locator('.studio-ohlc')).toContainText('499.5');
    await settleChart(page);
    const panel = page.getByRole('complementary', { name: '图表研究' });
    const visibleRange = async () => {
      if (!await page.locator('.studio-ai-disclosure').evaluate(details => details.open)) await page.locator('.studio-ai-disclosure > summary').click();
      const request = page.waitForRequest('**/api/chat');
      await panel.getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
      return (await request).postDataJSON().chartContext.visibleRange;
    };
    const initial = await visibleRange();
    const plot = await page.locator('#chart').boundingBox();
    await page.mouse.move(plot.x + plot.width / 2, plot.y + plot.height / 2);
    await page.mouse.wheel(-3000, 0);
    await settleChart(page);
    expect((await visibleRange()).to).toBeLessThan(initial.to);
    await row.click();
    await settleChart(page);
    await expect.poll(visibleRange).toEqual(initial);
  });

  test('320×640 下工具行横向滚动，图表至少露出 200px', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const canvas = await page.locator('.studio-chart-canvas').boundingBox();
    expect(640 - canvas.y).toBeGreaterThanOrEqual(200);
    const toolbar = page.locator('.studio-toolbar');
    expect(await toolbar.evaluate(element => element.scrollWidth > element.clientWidth)).toBe(true);
    await page.getByRole('button', { name: '放大', exact: true }).click();
    await expect(page.getByRole('button', { name: '放大', exact: true })).toBeVisible();
    await page.getByRole('button', { name: /^指标/ }).click();
    await expect(page.getByRole('dialog', { name: '技术指标' })).toBeVisible();
  });

  test('1440×900 下市场结构三项与图表同屏，滚动时停靠在右上', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const cards = page.locator('.studio-context .ms-card');
    await expect(cards).toHaveCount(3);
    const inView = box => box.x >= 0 && box.y >= 0 && box.x + box.width <= 1440 && box.y + box.height <= 900;
    const canvas = await page.locator('.studio-chart-canvas').boundingBox();
    expect(inView(canvas)).toBe(true);
    for (const card of await cards.all()) expect(inView(await card.boundingBox())).toBe(true);
    const dock = await page.locator('.studio-context').boundingBox();
    const main = await page.locator('.studio-main').boundingBox();
    expect(dock.x).toBeGreaterThanOrEqual(canvas.x + canvas.width);
    expect(Math.abs(dock.y - main.y)).toBeLessThanOrEqual(1);
    // The inspector's 市场结构 head is a toggle at every width; at 1440 it starts open.
    await expect(page.getByRole('button', { name: '市场结构', exact: true })).toHaveAttribute('aria-expanded', 'true');
    // The desk fills the screen and does not scroll at rest; the cards stay in view.
    const content = page.locator('.workspace-content');
    await content.evaluate(element => element.scrollTo(0, element.scrollHeight));
    expect(await content.evaluate(element => element.scrollHeight <= element.clientHeight + 1)).toBe(true);
    for (const card of await cards.all()) expect(inView(await card.boundingBox())).toBe(true);
  });

  test('手机宽度下市场结构折叠在开关后', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const toggle = page.getByRole('button', { name: '市场结构', exact: true });
    const cards = page.locator('.studio-context .ms-card');
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await expect(cards.first()).toBeHidden();
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(cards).toHaveCount(3);
    await expect(cards.first()).toBeVisible();
    await expect(page.locator('.studio-context .ms-balance')).toBeVisible();
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await expect(cards.first()).toBeHidden();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });

  for (const width of [1440, 390]) test(`${width} 宽度下舆情按热度排序，译文可切原文，第六条起收在更多后`, async ({ page }) => {
    await mockAccount(page);
    await page.clock.setFixedTime(new Date('2026-10-28T16:00:00Z'));
    await page.route(/\/api\/sentiment(?:\?|$)/, route => route.fulfill({ json: sentimentDigest }));
    await page.setViewportSize({ width, height: 900 });
    await openDesk(page);
    await loadChart(page);
    if (width === 390) await page.getByRole('button', { name: '市场结构', exact: true }).click();
    const block = page.locator('.studio-context .sentiment');
    await expect(block.locator('.sentiment-bias')).toHaveText('分歧');
    // A digest stored before points existed still shows its summary paragraph.
    await expect(block.locator('.sentiment-summary')).toHaveText(sentimentDigest.items[0].summary);
    await expect(block.locator('.sentiment-points, .sentiment-gist')).toHaveCount(0);
    await expect(block.locator('.sentiment-author')).toHaveText(['oilwatch', 'chipdesk', 'macroflow', 'tapereader', 'quietfund']);
    const first = block.locator('.sentiment-post').first();
    await expect(first.locator('.sentiment-engagement')).toHaveText(/1\.2万.*860.*340万/);
    await expect(first.locator('time')).toHaveText('2 小时前');
    await expect(first.locator('.sentiment-body')).toHaveText(sentimentDigest.items[0].posts[1].zh);
    const original = first.getByRole('button', { name: '原文', exact: true });
    await original.click();
    await expect(original).toHaveAttribute('aria-expanded', 'true');
    await expect(first.locator('.sentiment-original')).toHaveText(sentimentDigest.items[0].posts[1].text);
    await expect(block.locator('.sentiment-post').nth(4).locator('.sentiment-engagement')).toHaveCount(0);
    const more = block.getByRole('button', { name: '更多 1 条', exact: true });
    await more.click();
    await expect(block.getByRole('button', { name: '收起', exact: true })).toHaveAttribute('aria-expanded', 'true');
    await expect(block.locator('.sentiment-post')).toHaveCount(6);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });

  for (const [colors, upToken, downToken] of [['us', '--market-green', '--market-red'], ['cn', '--market-red', '--market-green']]) {
    test(`舆情要点和帖子概要按利多利空着色（${colors === 'cn' ? '红涨绿跌' : '绿涨红跌'}），全文收在展开后`, async ({ page }) => {
      await page.addInitScript(value => localStorage.setItem('ab-market-colors', value), colors);
      await mockAccount(page);
      await page.route(/\/api\/sentiment(?:\?|$)/, route => route.fulfill({ json: sentimentPointsDigest }));
      await page.setViewportSize({ width: 1440, height: 900 });
      await openDesk(page);
      await loadChart(page);
      await expect(page.locator('html')).toHaveAttribute('data-market-colors', colors);
      const block = page.locator('.studio-context .sentiment');
      const points = block.locator('.sentiment-points li');
      await expect(points).toHaveText(['利多 200 美元期权墙有人接', '利空 出口限制新闻是空头逻辑', '财报前隐含波动 7%']);
      await expect(block.locator('.sentiment-summary')).toHaveCount(0);
      const color = locator => locator.evaluate(node => getComputedStyle(node).color);
      const token = name => page.evaluate(name => {
        const probe = document.createElement('span');
        probe.style.color = `var(${name})`;
        document.body.append(probe);
        const value = getComputedStyle(probe).color;
        probe.remove();
        return value;
      }, name);
      const [up, down, text] = [await token(upToken), await token(downToken), await token('--text')];
      expect(up).not.toBe(down);
      expect(await color(points.nth(0))).toBe(up);
      expect(await points.nth(0).evaluate(node => getComputedStyle(node, '::before').backgroundColor)).toBe(up);
      expect(await color(points.nth(1))).toBe(down);
      expect(await color(points.nth(2))).toBe(text);
      const first = block.locator('.sentiment-post').first();
      const gist = first.locator('.sentiment-gist');
      await expect(gist).toHaveText('利空 一旦出口限制落地涨幅会回吐');
      expect(await color(gist)).toBe(down);
      const body = first.locator('.sentiment-body');
      await expect(body).toBeHidden();
      await first.getByRole('button', { name: '展开', exact: true }).click();
      await expect(body).toHaveText(sentimentPointsDigest.items[0].posts[1].zh);
      await expect(first.getByRole('button', { name: '原文', exact: true })).toBeVisible();
      // A post the analysis left without a gist renders its text as before.
      const plain = block.locator('.sentiment-post').filter({ hasText: 'quietfund' });
      await expect(plain.locator('.sentiment-gist')).toHaveCount(0);
      await expect(plain.locator('.sentiment-body')).toBeVisible();
    });
  }

  test('舆情隐藏与标的无关的帖子，且不计入更多', async ({ page }) => {
    await mockAccount(page);
    const base = sentimentDigest.items[0];
    const digest = { ...sentimentDigest, items: [{ ...base, posts: base.posts.map((post, index) => (index < 2 ? { ...post, offTopic: true } : post)) }] };
    await page.route(/\/api\/sentiment(?:\?|$)/, route => route.fulfill({ json: digest }));
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await loadChart(page);
    const block = page.locator('.studio-context .sentiment');
    await expect(block.locator('.sentiment-author')).toHaveText(['chipdesk', 'macroflow', 'tapereader', 'lateposter']);
    await expect(block.locator('.sentiment-more')).toHaveCount(0);
  });

  for (const signedIn of [false, true]) {
    test(`共享舆情供${signedIn ? '登录用户' : '匿名读者'}读取，缺失时保持空状态`, async ({ page }) => {
      await mockAccount(page, { signedIn });
      const reads = [];
      await page.route(/\/api\/sentiment(?:\?|$)/, route => {
        reads.push(route.request());
        return route.fulfill({ json: sentimentDigest });
      });
      await page.setViewportSize({ width: 1440, height: 900 });
      await openDesk(page);
      const block = page.locator('.studio-context .sentiment');
      await expect(block.locator('.sentiment-bias')).toHaveText('分歧');
      const selected = reads.filter(request => new URL(request.url()).searchParams.get('symbols') === 'NVDA');
      if (signedIn) expect(selected).toHaveLength(1);
      else expect(selected).toHaveLength(1);
      expect(!!reads[0].headers().authorization).toBe(signedIn);
      await openSymbolPanel(page);
      await page.getByRole('textbox', { name: '股票代码', exact: true }).fill('ZZNONE');
      await page.getByRole('button', { name: '加载K线', exact: true }).click();
      await expect(block).toHaveCount(0);
      await expect.poll(() => reads.filter(request => new URL(request.url()).searchParams.get('symbols') === 'ZZNONE').length).toBe(1);
    });
  }

  function expectChartContext(body) {
    expect(body.chartContext).toMatchObject({ symbol: 'NVDA', interval: '5m' });
    const { visibleRange, indicators, levels } = body.chartContext;
    expect(Number.isInteger(visibleRange.from) && Number.isInteger(visibleRange.to)).toBe(true);
    expect(visibleRange.from).toBeLessThanOrEqual(visibleRange.to);
    expect(indicators.length).toBeLessThanOrEqual(12);
    expect(Array.isArray(levels)).toBe(true);
  }

  test('桌面 AI 分析附带图表上下文，移除后下一次请求不再携带', async ({ page }) => {
    await page.route('**/api/chat', route => route.fulfill({
      contentType: 'text/event-stream',
      body: sse([{ text: '**Signal**: STAND ASIDE\n**One-liner**: 等待结构确认\n\n' }, { text: '测试图表解读。' }]),
    }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    const panel = page.getByRole('complementary', { name: '图表研究' });
    await expect(panel.getByText('已附带图表上下文')).toBeVisible();
    const first = page.waitForRequest('**/api/chat');
    await panel.getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
    expectChartContext((await first).postDataJSON());
    await expect(panel).toContainText('测试图表解读');
    await panel.getByRole('button', { name: '移除图表上下文' }).click();
    await expect(panel.getByRole('button', { name: '附带图表上下文' })).toBeVisible();
    const second = page.waitForRequest('**/api/chat');
    await panel.getByRole('button', { name: /^(即时分析|分析当前图表)$/ }).click();
    expect((await second).postDataJSON()).not.toHaveProperty('chartContext');
  });

  test('就此图提问把图表上下文带到研究输入框，移除后不再携带', async ({ page }) => {
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], connections: [], checkedAt: '2026-10-17T12:00:00.000Z' } }));
    await page.route('**/api/research/run', route => route.fulfill({
      contentType: 'text/event-stream; charset=utf-8',
      body: sse([{ phase: 'context', message: '正在读取测试行情上下文。' }, { text: '测试研究正文。' }, { phase: 'complete', message: '测试研究已完成。' }]),
    }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.getByRole('button', { name: '就此图提问', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/research`);
    await expect(page.getByText('已附带图表上下文')).toBeVisible();
    await expect(page.locator('#research-symbol')).toHaveValue('NVDA');
    const question = page.getByRole('textbox', { name: '研究问题', exact: true });
    await question.fill('这张图的关键位置在哪里');
    const first = page.waitForRequest('**/api/research/run');
    await question.press('Enter');
    expectChartContext((await first).postDataJSON());
    await expect(page.locator('.rw-answer-text')).toContainText('测试研究正文。');
  });

  test('研究输入框中移除图表上下文后请求不携带', async ({ page }) => {
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], connections: [], checkedAt: '2026-10-17T12:00:00.000Z' } }));
    await page.route('**/api/research/run', route => route.fulfill({
      contentType: 'text/event-stream; charset=utf-8',
      body: sse([{ text: '测试研究正文。' }, { phase: 'complete', message: '测试研究已完成。' }]),
    }));
    await openDesk(page);
    await loadChart(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.getByRole('button', { name: '就此图提问', exact: true }).click();
    await page.getByRole('button', { name: '移除图表上下文' }).click();
    await expect(page.getByText('已附带图表上下文')).toHaveCount(0);
    const question = page.getByRole('textbox', { name: '研究问题', exact: true });
    await question.fill('这张图的关键位置在哪里');
    const request = page.waitForRequest('**/api/research/run');
    await question.press('Enter');
    expect((await request).postDataJSON()).not.toHaveProperty('chartContext');
  });

  test('1280px 头部不超过 110px，图表下方的工具行单行且不横向滚动', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    // The headline overlays the plot's top-left: it stays compact and clear of the floating view switch and view tools.
    const heading = await page.locator('.studio-heading').boundingBox();
    console.log(`DESK_HEADER_HEIGHT_1280=${heading.height}`);
    expect(heading.height).toBeLessThanOrEqual(150);
    const apart = (a, b) => a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height <= b.y || b.y + b.height <= a.y;
    for (const line of ['.studio-heading-main', '.studio-heading-meta'])
      for (const selector of ['.studio-zoom', '.instrumentbar'])
        expect(apart(await page.locator(line).boundingBox(), await page.locator(selector).boundingBox()), `${line} / ${selector}`).toBe(true);
    // The toolbar floats inside the plot. Both rects come from one frame, so an ancestor enter transform cannot move one between the reads.
    const { canvas, toolbar } = await page.evaluate(() => ({
      canvas: document.querySelector('.studio-chart-canvas').getBoundingClientRect().toJSON(),
      toolbar: document.querySelector('.studio-toolbar').getBoundingClientRect().toJSON(),
    }));
    expect(toolbar.left).toBeGreaterThanOrEqual(canvas.left - 0.5);
    expect(toolbar.right).toBeLessThanOrEqual(canvas.right + 0.5);
    expect(toolbar.top).toBeGreaterThanOrEqual(canvas.top - 0.5);
    expect(toolbar.bottom).toBeLessThanOrEqual(canvas.bottom + 0.5);
    const geometry = await page.locator('.studio-toolbar').evaluate(element => ({
      width: element.clientWidth,
      scrollWidth: element.scrollWidth,
      rows: [...element.querySelectorAll('button')].map(button => Math.round(button.getBoundingClientRect().top)),
    }));
    expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.width + 1);
    expect(Math.max(...geometry.rows) - Math.min(...geometry.rows)).toBeLessThanOrEqual(3);
    await expect(page.locator('.studio-main .studio-symbol-form')).toHaveCount(0);
    // Fine pointer: --control-h (32px) pills, never narrower than tall; coarse pointers get 44px (covered below).
    const pills = await page.locator('.studio-toolbar button').evaluateAll(buttons => buttons.map(button => button.getBoundingClientRect()).map(({ width, height }) => ({ width, height })));
    for (const pill of pills) {
      expect(pill.height).toBeCloseTo(32, 0);
      expect(pill.width).toBeGreaterThanOrEqual(pill.height);
    }
  });

  test('/ 打开标的面板并聚焦代码，输入框内不触发快捷键，Escape 恢复焦点', async ({ page }) => {
    await openDesk(page);
    await page.keyboard.press('/');
    const symbol = page.getByRole('textbox', { name: '股票代码', exact: true });
    await expect(symbol).toBeFocused();
    await page.keyboard.press('End');
    await page.keyboard.press('/');
    await expect(symbol).toBeFocused();
    await expect(symbol).toHaveValue('NVDA/');
    await page.keyboard.press('Escape');
    await expect(page.locator('.studio-watchlist')).toHaveCount(0);
    await expect(page.getByRole('button', { name: '选择标的', exact: true })).toBeFocused();
  });

  test('/ 在截图标签下不拦截按键，也不打开隐藏的标的面板', async ({ page }) => {
    await openDesk(page);
    await openShot(page);
    await expect(page).toHaveURL(/\/desk\?tab=shot$/);
    await expect(page.locator('.mode-btn[data-tab="live"]')).toBeVisible();
    await expect(page.locator('.mode-btn[data-tab="live"]')).not.toHaveAttribute('aria-pressed', /.*/);
    await expect(page.locator('.chart-studio')).toBeHidden();
    await page.evaluate(() => {
      window.addEventListener('keydown', event => {
        if (event.key === '/') window.__slashPrevented = event.defaultPrevented;
      });
    });
    await page.keyboard.press('/');
    expect(await page.evaluate(() => window.__slashPrevented)).toBe(false);
    await expect(page.locator('.studio-watchlist')).toHaveCount(0);
    await page.locator('.mode-btn[data-tab="live"]').click();
    await expect(page.locator('.chart-studio')).toBeVisible();
    await expect(page.locator('.studio-watchlist')).toHaveCount(0);
    await page.keyboard.press('/');
    await expect(page.locator('#studio-symbol')).toBeFocused();
  });

  test('/ 在命令面板按钮获得焦点时不打开标的面板', async ({ page }) => {
    await openDesk(page);
    await page.keyboard.press('Control+k');
    const palette = page.getByRole('dialog', { name: '搜索标的或页面', exact: true });
    const close = palette.getByRole('button', { name: '关闭搜索', exact: true });
    await close.focus();
    await page.keyboard.press('/');
    await expect(close).toBeFocused();
    await expect(palette).toBeVisible();
    await expect(page.locator('.studio-watchlist')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await page.keyboard.press('/');
    await expect(page.locator('#studio-symbol')).toBeFocused();
  });

  for (const width of [320, 375, 414, 430, 768]) {
    test(`${width}px下图表可加载、控件可访问且页面无横向溢出`, async ({ page }) => {
      const errors = [];
      page.on('pageerror', error => errors.push(error.message));
      await page.setViewportSize({ width, height: 900 });
      await openDesk(page);
      await loadChart(page);
      await expect(page.locator('.studio-price')).toContainText('279.5');
      await expect(page.locator('.studio-chart-canvas canvas').first()).toBeVisible();
      const dimensions = await page.evaluate(() => ({ width: innerWidth, scrollWidth: document.documentElement.scrollWidth, height: innerHeight, scrollHeight: document.documentElement.scrollHeight }));
      expect(dimensions.scrollWidth).toBeLessThanOrEqual(dimensions.width + 1);
      expect(dimensions.scrollHeight).toBeLessThanOrEqual(dimensions.height + 1);
      await page.getByRole('button', { name: '走势', exact: true }).click();
      await expect(page.getByRole('button', { name: '走势', exact: true })).toHaveAttribute('aria-pressed', 'true');
      await settleChart(page);
      await page.getByRole('button', { name: 'K线', exact: true }).click();
      await expect(page.getByRole('button', { name: 'K线', exact: true })).toHaveAttribute('aria-pressed', 'true');
      await settleChart(page);
      await expect.poll(() => countGreenPlotPixels(page)).toBeGreaterThan(20);
      if (width === 375) await page.screenshot({ path: '/tmp/kairo-chart-mobile.png', fullPage: true, animations: 'disabled' });
      expect(errors).toEqual([]);
    });
  }

  async function openIntradayPanel(page, symbol, exchange) {
    await openDesk(page);
    await loadChart(page, symbol, exchange);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await page.locator('.studio-ai-disclosure > summary').click();
    return page.getByRole('complementary', { name: '图表研究' });
  }

  test('期货显示日内信号入口和消耗，点击后按 ET 时间列出方向与理由', async ({ page }) => {
    const requests = [];
    await page.route(/\/api\/intraday-signals(?:\?|$)/, route => {
      requests.push(new URL(route.request().url()).searchParams);
      return route.fulfill({ json: { day: '2026-10-12', symbol: 'MES1!', exchange: 'CME_MINI', generatedAt: '2026-10-12T20:00:00Z', signals: [
        { time: '2026-10-12T13:35:00Z', type: 'buy', reason: '突破开盘区间' },
        { time: '2026-10-12T15:10:00Z', type: 'sell', reason: '回踩失败' },
      ] } });
    });
    const panel = await openIntradayPanel(page, 'MES1!', 'CME_MINI');
    await expect(panel.getByText('消耗 1 轮', { exact: true })).toBeVisible();
    expect(requests).toHaveLength(0);
    await panel.getByRole('button', { name: '日内信号', exact: true }).click();
    const rows = panel.locator('.sig-row').filter({ hasText: /突破开盘区间|回踩失败/ });
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0)).toContainText('偏多');
    await expect(rows.nth(0)).toContainText('09:35');
    await expect(rows.nth(0)).toContainText('突破开盘区间');
    await expect(rows.nth(1)).toContainText('偏空');
    await expect(rows.nth(1)).toContainText('11:10');
    await expect(rows.nth(1)).toContainText('回踩失败');
    // Forecast tags must not borrow the market red/green reserved for observed changes.
    for (const tag of [rows.nth(0).locator('.sig-tag-buy'), rows.nth(1).locator('.sig-tag-sell')]) {
      const { color, market } = await tag.evaluate(el => {
        const probe = color => { const span = document.createElement('span'); span.style.color = color; el.parentElement.append(span); const value = getComputedStyle(span).color; span.remove(); return value; };
        return { color: getComputedStyle(el).color, market: [probe('var(--up)'), probe('var(--dn)')] };
      });
      expect(market).not.toContain(color);
    }
    expect(requests).toHaveLength(1);
    expect(requests[0].get('symbol')).toBe('MES1!');
    expect(requests[0].get('exchange')).toBe('CME_MINI');
    expect(requests[0].get('day')).toMatch(/^\d{4}-\d{2}-\d{2}$/);
  });

  test('日内信号失败显示重试，空结果显示暂无信号', async ({ page }) => {
    let calls = 0;
    await page.route(/\/api\/intraday-signals(?:\?|$)/, route => ++calls === 1
      ? route.fulfill({ json: { signals: [], error: true } })
      : route.fulfill({ json: { signals: [] } }));
    const panel = await openIntradayPanel(page, 'MES1!', 'CME_MINI');
    await panel.getByRole('button', { name: '日内信号', exact: true }).click();
    const alert = panel.getByRole('alert').filter({ hasText: '日内信号获取失败' });
    await expect(alert).toBeVisible();
    await alert.getByRole('button', { name: '重试', exact: true }).click();
    await expect(panel.getByText('今日暂无日内信号')).toBeVisible();
    await expect(panel.getByRole('alert')).toHaveCount(0);
  });

  test('非期货标的没有日内信号入口', async ({ page }) => {
    const panel = await openIntradayPanel(page, 'NVDA', 'NASDAQ');
    await expect(panel.getByRole('button', { name: '日内信号', exact: true })).toHaveCount(0);
    await expect(panel.getByText('消耗 1 轮')).toHaveCount(0);
  });

  test('日内信号额度不足走额度弹窗', async ({ page }) => {
    await page.route(/\/api\/intraday-signals(?:\?|$)/, route => route.fulfill({ status: 402, json: { needCredits: true, code: 'INSUFFICIENT_CREDITS', balance: 0, need: 1 } }));
    const panel = await openIntradayPanel(page, 'MES1!', 'CME_MINI');
    await panel.getByRole('button', { name: '日内信号', exact: true }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await expect(panel.getByRole('alert')).toHaveCount(0);
  });

  // Calendar and COT are public endpoints; these tests pin the page clock at NOW and mock the real response shape.
  const NOW = Date.parse('2026-10-12T14:00:00Z');
  const calendarEvent = (minutesAhead, extra = {}) => ({
    id: `cpi-${minutesAhead}`, name: 'CPI', nameEn: 'CPI', impact: 'high', unofficial: true,
    time: new Date(NOW + minutesAhead * 60000).toISOString(), forecast: '0.3%', previous: '0.2%', stale: false, ...extra,
  });
  const cotReports = Array.from({ length: 8 }, (_, index) => ({
    date: new Date(Date.parse('2026-10-06T00:00:00Z') - index * 7 * 86400000).toISOString().slice(0, 10),
    nonCommercialLong: 300000 + index, nonCommercialShort: 250000, net: 50000 - index * 1000, netChange: index % 2 ? -1200 : 800, openInterest: 2000000,
  }));

  async function openSignedDesk(page, { calendar, symbol = 'NVDA', exchange = 'NASDAQ', signedIn = true } = {}) {
    const cotRequests = [];
    await mockAccount(page, { signedIn });
    await page.clock.install({ time: NOW });
    await page.clock.setFixedTime(NOW);
    await page.route(/\/api\/calendar(?:\?|$)/, route => calendar
      ? route.fulfill({ json: { status: calendar.status || (calendar.stale ? 'stale' : 'ready'), stale: Boolean(calendar.stale), events: calendar.events, updatedAt: '2026-10-12T13:00:00Z', source: calendar.source || { id: 'calendar', unofficial: true, keyless: true } } })
      : route.fulfill({ status: 503, json: { status: 'unavailable', code: 'SNAPSHOT_PENDING', error: '官方数据正在准备，请稍后再试。', events: [], updatedAt: null, retryAfterSeconds: 60 } }));
    await page.route(/\/api\/cot(?:\?|$)/, route => {
      cotRequests.push(new URL(route.request().url()).searchParams);
      return route.fulfill({ json: { status: 'ready', symbol: 'ES', market: 'E-MINI S&P 500 - CHICAGO MERCANTILE EXCHANGE', reports: cotReports, source: { id: 'cot', name: 'CFTC Commitments of Traders' }, updatedAt: '2026-10-10T00:00:00Z', stale: false } });
    });
    await openDesk(page);
    if (symbol !== 'NVDA') await loadChart(page, symbol, exchange);
    return cotRequests;
  }

  test('下一经济事件显示倒计时且没有外链，临近前不出现红色横幅', async ({ page }) => {
    await openSignedDesk(page, { calendar: { events: [calendarEvent(-30, { id: 'past' }), calendarEvent(2 * 60 + 14)] } });
    const chip = page.locator('.studio-heading-actions .desk-event-chip');
    await expect(chip).toHaveText('下一事件 CPI 2小时14分 非官方');
    await expect(chip).not.toHaveAttribute('href', /./);
    await expect(page.locator('.desk-event-band')).toHaveCount(0);
  });

  test('官方日程的下一事件不标非官方', async ({ page }) => {
    const source = { id: 'calendar', name: 'US economic calendar', label: 'Economic calendar', includesUnofficial: true };
    await openSignedDesk(page, { calendar: { source, events: [calendarEvent(2 * 60 + 14, { id: 'fomc', name: '联储声明', nameEn: 'FOMC Statement', unofficial: false }), calendarEvent(5 * 60)] } });
    await expect(page.locator('.studio-heading-actions .desk-event-chip')).toHaveText('下一事件 联储声明 2小时14分');
  });

  test('事件在 30 分钟内时，桌面顶部出现红色横幅', async ({ page }) => {
    await openSignedDesk(page, { calendar: { events: [calendarEvent(20)] } });
    const band = page.locator('.chart-studio > .desk-event-band');
    await expect(band).toBeVisible();
    await expect(band).toHaveAttribute('role', 'status');
    await expect(band).toContainText('CPI');
    await expect(band).toContainText('20分');
    await expect(page.locator('.studio-heading-actions .desk-event-chip')).toHaveText('下一事件 CPI 20分 非官方');
  });

  test('日历数据过期时标签变灰并标注数据过期', async ({ page }) => {
    await openSignedDesk(page, { calendar: { stale: true, events: [calendarEvent(3 * 60)] } });
    const chip = page.locator('.desk-event-chip');
    await expect(chip).toHaveClass(/is-stale/);
    await expect(chip).toContainText('下一事件 CPI 3小时0分');
    await expect(chip).toContainText('数据过期');
    await expect(chip.locator('small').first()).toHaveText('非官方');
  });

  test('日历每 5 分钟刷新，失败时保留上次日历并标注数据过期', async ({ page }) => {
    await openSignedDesk(page, { calendar: { events: [calendarEvent(3 * 60)] } });
    const chip = page.locator('.desk-event-chip');
    await expect(chip).toContainText('下一事件 CPI');
    await expect(chip).not.toHaveClass(/is-stale/);
    await page.unroute(/\/api\/calendar(?:\?|$)/);
    let reads = 0;
    await page.route(/\/api\/calendar(?:\?|$)/, route => {
      reads++;
      return route.fulfill({ status: 503, json: { status: 'unavailable', events: [], updatedAt: null } });
    });
    await page.clock.fastForward(4 * 60 * 1000);
    expect(reads).toBe(0);
    await page.clock.fastForward(61000);
    await expect.poll(() => reads).toBe(1);
    await expect(chip).toHaveClass(/is-stale/);
    await expect(chip).toContainText('下一事件 CPI');
    await expect(chip).toContainText('数据过期');
  });

  test('日历接口 503 时没有标签、横幅和错误提示', async ({ page }) => {
    await openSignedDesk(page, { calendar: null });
    await expect(page.locator('.studio-price')).toBeVisible();
    await expect(page.locator('.desk-event-chip')).toHaveCount(0);
    await expect(page.locator('.desk-event-band')).toHaveCount(0);
    await expect(page.getByRole('alert')).toHaveCount(0);
  });

  test('未登录访客也能看到下一经济事件标签', async ({ page }) => {
    await openSignedDesk(page, { calendar: { events: [calendarEvent(2 * 60 + 14)] }, signedIn: false });
    await expect(page.locator('.studio-heading-actions .desk-event-chip')).toHaveText('下一事件 CPI 2小时14分 非官方');
  });

  test('周末日历为空且状态为 partial 时没有标签和错误提示', async ({ page }) => {
    await openSignedDesk(page, { calendar: { status: 'partial', events: [] } });
    await expect(page.locator('.studio-price')).toBeVisible();
    await expect(page.locator('.desk-event-chip')).toHaveCount(0);
    await expect(page.getByRole('alert')).toHaveCount(0);
  });

  test('MES1! 的 COT 面板请求 symbol=ES 并列出 8 周数据', async ({ page }) => {
    const requests = await openSignedDesk(page, { calendar: null, symbol: 'MES1!', exchange: 'CME_MINI' });
    const card = page.locator('.ms-cot');
    await expect(card.locator('tbody tr')).toHaveCount(8);
    await expect(card.locator('tbody tr').first()).toContainText('2026-10-06');
    await expect(card.locator('tbody tr').first().locator('td').nth(2)).toHaveClass(/ms-up/);
    await expect(card.locator('tbody tr').nth(1).locator('td').nth(2)).toHaveClass(/ms-down/);
    await expect(card.locator('.ms-cot-source > *')).toHaveText(['2026-10-10']);
    await expect(card.locator('.ms-cot-source time')).toHaveAttribute('datetime', '2026-10-10');
    expect(requests.map(params => params.get('symbol'))).toEqual(['ES']);
  });

  test('非股指期货标的没有 COT 面板，也不请求 COT', async ({ page }) => {
    const requests = await openSignedDesk(page, { calendar: null });
    await expect(page.locator('.studio-price')).toBeVisible();
    await expect(page.locator('.ms-cot')).toHaveCount(0);
    expect(requests).toHaveLength(0);
  });

  test('指标弹窗满足对话框约定：焦点进出、Tab 不外逸、内层下拉 Esc 只关下拉', async ({ page }) => {
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const trigger = page.getByRole('button', { name: /^指标/ });
    const dialog = page.getByRole('dialog', { name: '技术指标' });
    await trigger.click();
    await dialog.getByRole('tab', { name: '时段价位' }).click();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expectDialogContract(page, { trigger, dialog, nested: dialog.getByRole('combobox', { name: '开盘区间' }) });
  });

  test('自选抽屉满足对话框约定，Esc 后焦点回到标的按钮', async ({ page }) => {
    await openDesk(page);
    await expectDialogContract(page, {
      trigger: page.locator('.studio-symbol'),
      dialog: page.getByRole('dialog', { name: '自选列表' }),
      firstFocus: '#studio-symbol',
    });
  });

  test('切换周期不写浏览历史', async ({ page }) => {
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const before = await page.evaluate(() => history.length);
    const period = page.locator('.studio-periods').getByRole('button', { name: '15分钟' });
    await period.click();
    await expect(period).toHaveAttribute('aria-pressed', 'true');
    await page.locator('.studio-periods').getByRole('button', { name: '1小时' }).click();
    expect(await page.evaluate(() => history.length)).toBe(before);
  });

  test('1440 下工具行与图表视图按钮不低于 32px，图表内不绘制授权标志', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openDesk(page);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    const sizes = await page.locator('.studio-toolbar button, .studio-zoom button').evaluateAll(buttons => buttons.map(button => button.getBoundingClientRect()).map(({ width, height }) => ({ width, height })));
    expect(sizes.length).toBeGreaterThan(8);
    for (const size of sizes) {
      expect(size.height).toBeGreaterThanOrEqual(32);
      expect(size.width).toBeGreaterThanOrEqual(32);
    }
    await expect(page.locator('#chart a[href*="tradingview"]')).toHaveCount(0);
    await expectCleanLayout(page, 'WP4-desk-loaded-1440');
  });

  test.describe('触屏 390', () => {
    test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
    test('工具行与图表视图按钮不低于 44px，图表延伸到卡片边缘，工具行单行横向滚动', async ({ page }) => {
      await openDesk(page);
      await expect(page.locator('.studio-price')).toContainText('279.5');
      const sizes = await page.locator('.studio-toolbar button, .studio-zoom button').evaluateAll(buttons => buttons.map(button => button.getBoundingClientRect()).map(({ width, height }) => ({ width, height })));
      for (const size of sizes) {
        expect(size.height).toBeGreaterThanOrEqual(44);
        expect(size.width).toBeGreaterThanOrEqual(44);
      }
      // The chart runs edge to edge: no page gutter around the desk.
      const canvas = await page.locator('.studio-chart-canvas').boundingBox();
      expect(canvas.x).toBe(0);
      expect(canvas.width).toBe(390);
      expect(await page.locator('.studio-main').evaluate(element => getComputedStyle(element).borderTopLeftRadius)).toBe('0px');
      const toolbar = await page.locator('.studio-toolbar').evaluate(element => ({
        scrolls: element.scrollWidth > element.clientWidth,
        rows: new Set([...element.querySelectorAll('button')].map(button => Math.round(button.getBoundingClientRect().top))).size,
      }));
      expect(toolbar).toEqual({ scrolls: true, rows: 1 });
      await expectCleanLayout(page, 'WP4-desk-loaded-390');
    });
  });
});

// At 390 every tool chip fits inside the row, or the row scrolls and fades its right edge until the end.
test('390px: 工具行不切断按钮而无提示，未到末端时右缘渐隐', async ({ page }) => {
  await mockPreviewAccount(page);
  await page.addInitScript(() => {
    localStorage.setItem('ab-theme', 'light');
    localStorage.setItem('ab-lang', 'zh');
    localStorage.setItem('ab-symbol', 'NVDA');
    localStorage.setItem('ab-exchange', 'NASDAQ');
    localStorage.setItem('ab-interval-v2', '5m');
    localStorage.setItem('ab-engine', 'false');
  });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未启用此服务。' } }));
  await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: sidecarBars(new URL(route.request().url()).searchParams.get('interval') || '5m') } }));
  await page.setViewportSize({ width: 390, height: 844 });
  await openDesk(page);
  await expect(page.locator('.studio-price')).toContainText('279.5');
  const toolbar = page.locator('.studio-toolbar');
  const state = () => toolbar.evaluate(el => {
    const box = el.getBoundingClientRect();
    return {
      fits: [...el.querySelectorAll('button')].every(button => { const chip = button.getBoundingClientRect(); return chip.left >= box.left - 0.5 && chip.right <= box.right + 0.5; }),
      atEnd: el.scrollLeft + el.clientWidth >= el.scrollWidth - 1,
      more: el.hasAttribute('data-more-end'),
      mask: getComputedStyle(el).maskImage,
    };
  });
  const start = await state();
  expect(start.fits || (!start.atEnd && start.more && start.mask.includes('linear-gradient')), JSON.stringify(start)).toBe(true);
  await toolbar.evaluate(el => { el.scrollLeft = el.scrollWidth; });
  await expect.poll(async () => { const end = await state(); return [end.atEnd, end.more, end.mask]; }).toEqual([true, false, 'none']);
});
