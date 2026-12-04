const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { expectCleanLayout } = require('./helpers/layout-guard');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const T0 = Date.parse('2026-10-12T13:30:00Z') / 1000;

// Bar i opens at 200 + i, ranges 199 + i to 201 + i and closes at 200.5 + i, like the chart studio fixtures.
function sidecarBars(interval = '5m', length = 80) {
  const step = { '1h': 3600, '4h': 14400, '1d': 86400, '1w': 604800 }[interval] ?? Number.parseInt(interval, 10) * 60;
  return Array.from({ length }, (_, index) => ({
    time: new Date((T0 + index * step) * 1000).toISOString(),
    open: 200 + index, high: 201 + index, low: 199 + index, close: 200.5 + index, volume: 10000 + index * 100,
  }));
}

async function openDesk(page, path = '/desk') {
  await page.goto(`${BASE}${path}`);
  await expect(page.locator('.workspace-shell').or(page.locator('button.login-bypass'))).toBeVisible();
  const bypass = page.locator('button.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.studio-price')).toContainText('279.5');
  await settle(page);
}
const settle = page => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));

// Plot fractions to page coordinates: the price scale (about 70px) and the time axis (28px) are left out.
async function plot(page) {
  const box = await page.locator('#chart').boundingBox();
  return { x: f => box.x + (box.width - 70) * f, y: f => box.y + (box.height - 28) * f };
}
const stored = page => page.evaluate(() => {
  const key = Object.keys(localStorage).find(name => name.startsWith('kairo-chart-drawings-v1:NASDAQ:NVDA:'));
  return key ? JSON.parse(localStorage.getItem(key)) : [];
});
// Opaque pixels in the drawing colour (accent #0066cc in the light theme).
const drawingPixels = page => page.locator('#chart canvas').evaluateAll(canvases => canvases.reduce((count, canvas) => {
  const context = canvas.getContext('2d');
  if (!context || !canvas.width || !canvas.height) return count;
  const data = context.getImageData(0, 0, canvas.width, canvas.height).data;
  for (let i = 0; i < data.length; i += 4) if (data[i + 3] > 150 && data[i + 2] > 150 && data[i] < data[i + 2] * 0.4 && data[i + 1] < data[i + 2] * 0.65) count++;
  return count;
}, 0));
const tool = (page, name) => page.getByRole('group', { name: '画线工具' }).getByRole('button', { name, exact: true });
async function draw(page, name, points) {
  const at = await plot(page);
  await tool(page, name).click();
  await expect(tool(page, name)).toHaveAttribute('aria-pressed', 'true');
  for (const [fx, fy] of points) await page.mouse.click(at.x(fx), at.y(fy));
  await expect(tool(page, '选择')).toHaveAttribute('aria-pressed', 'true');
}
const barOf = t => Math.round((t - T0) / 300);
// Bounding box, in page pixels, of the drawing colour on the plot canvases (the axes are narrower or shorter than 100px).
const drawingBox = page => page.locator('#chart canvas').evaluateAll(canvases => {
  let box = null;
  for (const canvas of canvases) {
    if (canvas.clientWidth < 100 || canvas.clientHeight < 100) continue;
    const ratio = canvas.width / canvas.clientWidth, rect = canvas.getBoundingClientRect();
    const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
    for (let i = 0; i < data.length; i += 4) {
      if (!(data[i + 3] > 150 && data[i + 2] > 150 && data[i] < data[i + 2] * 0.4 && data[i + 1] < data[i + 2] * 0.65)) continue;
      const x = rect.left + ((i / 4) % canvas.width) / ratio, y = rect.top + Math.floor(i / 4 / canvas.width) / ratio;
      box = box ? { left: Math.min(box.left, x), right: Math.max(box.right, x), top: Math.min(box.top, y), bottom: Math.max(box.bottom, y) } : { left: x, right: x, top: y, bottom: y };
    }
  }
  return box;
});
// Centres of the first two up candles (green columns) on the plot, in page pixels.
const firstCandles = page => page.locator('#chart canvas').evaluateAll(canvases => {
  const canvas = canvases.find(item => item.clientWidth >= 100 && item.clientHeight >= 100);
  const ratio = canvas.width / canvas.clientWidth, rect = canvas.getBoundingClientRect();
  const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
  const green = new Set();
  for (let i = 0; i < data.length; i += 4) if (data[i + 3] > 100 && data[i + 1] > data[i] * 1.2 && data[i + 1] > data[i + 2] * 1.1) green.add((i / 4) % canvas.width);
  const columns = [...green].sort((a, b) => a - b), clusters = [];
  for (const column of columns) {
    const last = clusters[clusters.length - 1];
    if (last && column - last[last.length - 1] <= 1) last.push(column); else clusters.push([column]);
  }
  return clusters.slice(0, 2).map(cluster => rect.left + (cluster[0] + cluster[cluster.length - 1]) / 2 / ratio);
});
async function touch(page) {
  const cdp = await page.context().newCDPSession(page);
  return (type, points) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: points.map(([x, y, id = 0]) => ({ x, y, id })) });
}
// A short digest of the time axis canvases: equal digests mean the same bars are on screen.
const timeAxis = page => page.locator('#chart canvas').evaluateAll(canvases => canvases
  .filter(canvas => canvas.closest('tr') === canvas.closest('table').querySelector('tr:last-child'))
  .map(canvas => { let hash = 0; for (const char of canvas.toDataURL()) hash = (hash * 31 + char.charCodeAt(0)) | 0; return hash; }));

test.describe('交易台画线', () => {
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
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const interval = new URL(route.request().url()).searchParams.get('interval') || '5m';
      return route.fulfill({ json: { bars: sidecarBars(interval) } });
    });
  });

  const TOOLS = [
    ['趋势线', 'trend', [[0.4, 0.6], [0.7, 0.4]]],
    ['射线', 'ray', [[0.4, 0.6], [0.6, 0.5]]],
    ['水平线', 'hline', [[0.5, 0.5]]],
    ['平行通道', 'channel', [[0.4, 0.6], [0.7, 0.45], [0.55, 0.4]]],
    ['矩形', 'rect', [[0.4, 0.6], [0.7, 0.4]]],
    ['斐波那契回撤', 'fib', [[0.4, 0.65], [0.7, 0.35]]],
  ];
  for (const [name, kind, points] of TOOLS) {
    test(`${name}放点后画在图上，刷新后还在`, async ({ page }) => {
      const errors = [];
      page.on('pageerror', error => errors.push(error.message));
      await page.setViewportSize({ width: 1440, height: 1000 });
      await openDesk(page);
      const before = await drawingPixels(page);
      await draw(page, name, points);
      const saved = await stored(page);
      expect(saved).toHaveLength(1);
      expect(saved[0].tool).toBe(kind);
      expect(saved[0].points).toHaveLength(points.length);
      await expect.poll(() => drawingPixels(page)).toBeGreaterThan(before + 60);
      await page.reload();
      await openDesk(page);
      expect(await stored(page)).toEqual(saved);
      await expect.poll(() => drawingPixels(page)).toBeGreaterThan(before + 60);
      expect(errors).toEqual([]);
    });
  }

  test('切到日线再切回 5 分钟，趋势线端点画在原来的时间和价格上', async ({ page }) => {
    // Four sessions of 20 five-minute bars (13:30 to 15:05 UTC), so a line on 5m spans several daily bars.
    const day = 86400, sessions = Array.from({ length: 80 }, (_, index) => T0 + Math.floor(index / 20) * day + (index % 20) * 300);
    await page.route(/\/api\/bars(?:\?|$)/, route => {
      const interval = new URL(route.request().url()).searchParams.get('interval') || '5m';
      if (interval !== '5m') return route.fulfill({ json: { bars: sidecarBars(interval) } });
      return route.fulfill({ json: { bars: sessions.map((t, index) => ({ time: new Date(t * 1000).toISOString(), open: 200 + index, high: 201 + index, low: 199 + index, close: 200.5 + index, volume: 10000 })) } });
    });
    await page.setViewportSize({ width: 1440, height: 1000 });
    await openDesk(page);
    const at = await plot(page);
    await draw(page, '趋势线', [[0.35, 0.6], [0.7, 0.4]]);
    // Deselect and move the pointer off the plot, so neither handles nor the crosshair join the measured pixels.
    await page.mouse.click(at.x(0.9), at.y(0.75));
    await page.mouse.move(0, 0);
    await settle(page);
    const [drawn] = await stored(page);
    const before = await drawingBox(page);
    expect(before.right - before.left).toBeGreaterThan(100);
    const period = label => page.locator('.studio-periods button', { hasText: label });
    await period('日线').click();
    await expect(period('日线')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await settle(page);
    // Daily bar i starts at 12 Oct + i days (UTC midnight); bar centres come from the first two candles on screen.
    const [first, second] = await firstCandles(page), spacing = second - first;
    const logical = point => (point.t - T0 + 13.5 * 3600) / day;
    const daily = await drawingBox(page);
    expect(Math.abs(daily.left - (first + logical(drawn.points[0]) * spacing))).toBeLessThanOrEqual(2);
    expect(Math.abs(daily.right - (first + logical(drawn.points[1]) * spacing))).toBeLessThanOrEqual(2);
    await period('5').first().click();
    await expect(period('5').first()).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await settle(page);
    const after = await drawingBox(page);
    for (const side of ['left', 'right', 'top', 'bottom']) expect(Math.abs(after[side] - before[side])).toBeLessThanOrEqual(2);
    expect((await stored(page))[0]).toEqual(drawn);
  });

  test('拖手柄改端点，拖线身整体平移，Delete 删除', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await openDesk(page);
    const at = await plot(page);
    await draw(page, '趋势线', [[0.4, 0.6], [0.7, 0.4]]);
    const [first] = await stored(page);
    // The new line is selected: drag its second handle.
    await page.mouse.move(at.x(0.7), at.y(0.4));
    await page.mouse.down();
    await page.mouse.move(at.x(0.75), at.y(0.3), { steps: 4 });
    await page.mouse.up();
    const [moved] = await stored(page);
    expect(moved.points[0]).toEqual(first.points[0]);
    expect(moved.points[1].t).toBeGreaterThan(first.points[1].t);
    expect(moved.points[1].price).toBeGreaterThan(first.points[1].price);
    // Click off the line clears the selection; grabbing the middle moves both ends together.
    await page.mouse.click(at.x(0.3), at.y(0.8));
    const middle = [(0.4 + 0.75) / 2, (0.6 + 0.3) / 2];
    await page.mouse.move(at.x(middle[0]), at.y(middle[1]));
    await page.mouse.down();
    await page.mouse.move(at.x(middle[0] - 0.1), at.y(middle[1] + 0.1), { steps: 4 });
    await page.mouse.up();
    const [shifted] = await stored(page);
    const dt = shifted.points[0].t - moved.points[0].t, dp = shifted.points[0].price - moved.points[0].price;
    expect(dt).toBeLessThan(0);
    expect(dp).toBeLessThan(0);
    expect(shifted.points[1].t - moved.points[1].t).toBe(dt);
    expect(shifted.points[1].price - moved.points[1].price).toBeCloseTo(dp, 6);
    await expect(tool(page, '删除')).toBeEnabled();
    await page.keyboard.press('Delete');
    expect(await stored(page)).toEqual([]);
    await expect(tool(page, '删除')).toBeDisabled();
  });

  test('清除全部先确认，Esc 取消正在画的线', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await openDesk(page);
    const at = await plot(page);
    await tool(page, '趋势线').click();
    await page.mouse.click(at.x(0.4), at.y(0.6));
    await page.mouse.move(at.x(0.6), at.y(0.5));
    await page.keyboard.press('Escape');
    await expect(tool(page, '选择')).toHaveAttribute('aria-pressed', 'true');
    await page.mouse.click(at.x(0.65), at.y(0.45));
    expect(await stored(page)).toEqual([]);
    await draw(page, '水平线', [[0.5, 0.5]]);
    await draw(page, '矩形', [[0.4, 0.6], [0.6, 0.45]]);
    expect(await stored(page)).toHaveLength(2);
    await tool(page, '清除全部').click();
    const dialog = page.getByRole('alertdialog', { name: '清除 NVDA 的全部画线？' });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: '取消', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect(await stored(page)).toHaveLength(2);
    await tool(page, '清除全部').click();
    await dialog.getByRole('button', { name: '清除', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect(await stored(page)).toEqual([]);
    await expect(tool(page, '清除全部')).toBeDisabled();
  });

  test('拖动中窗口失焦：拖动取消，鼠标再移动线不动，图表恢复平移', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await openDesk(page);
    const at = await plot(page);
    await draw(page, '趋势线', [[0.4, 0.6], [0.7, 0.4]]);
    const [drawn] = await stored(page);
    await page.mouse.move(at.x(0.7), at.y(0.4));
    await page.mouse.down();
    await page.mouse.move(at.x(0.75), at.y(0.3), { steps: 3 });
    await page.evaluate(() => window.dispatchEvent(new Event('blur')));
    // The button comes up outside the window: here the release lands after the cancel and must not save.
    await page.mouse.up();
    await settle(page);
    const parked = await drawingBox(page);
    await page.mouse.move(at.x(0.6), at.y(0.2), { steps: 3 });
    await settle(page);
    expect(await drawingBox(page)).toEqual(parked);
    expect(await stored(page)).toEqual([drawn]);
    // The whole fixture fits the default view with its left edge fixed, so the wheel (zoom) shows the lock is off.
    const axis = await timeAxis(page);
    await page.mouse.move(at.x(0.6), at.y(0.75));
    await page.mouse.wheel(0, -400);
    await expect.poll(() => timeAxis(page)).not.toEqual(axis);
  });

  test('焦点在图表外的控件或输入框时，Delete 和 Backspace 不删除画线', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await openDesk(page);
    await draw(page, '水平线', [[0.5, 0.5]]);
    const period = page.locator('.studio-periods button').first();
    await period.focus();
    await expect(period).toBeFocused();
    await page.keyboard.press('Delete');
    await page.keyboard.press('Backspace');
    expect(await stored(page)).toHaveLength(1);
    await page.getByRole('button', { name: /^(选择标的|Choose symbol)$/ }).click();
    const input = page.getByRole('textbox', { name: '股票代码', exact: true });
    await input.focus();
    await expect(input).toBeFocused();
    await page.keyboard.press('Backspace');
    expect(await stored(page)).toHaveLength(1);
    await page.keyboard.press('Escape');
    await expect(tool(page, '删除')).toBeEnabled();
    await tool(page, '删除').focus();
    await page.keyboard.press('Backspace');
    expect(await stored(page)).toEqual([]);
  });

  test('吸附打开时放点的价格等于该 K 线的开高低收之一', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await openDesk(page);
    await tool(page, '吸附').click();
    await expect(tool(page, '吸附')).toHaveAttribute('aria-pressed', 'true');
    await draw(page, '趋势线', [[0.45, 0.55], [0.65, 0.42]]);
    const [line] = await stored(page);
    for (const point of line.points) {
      const index = barOf(point.t);
      expect([200 + index, 201 + index, 199 + index, 200.5 + index]).toContain(point.price);
    }
  });

  test.describe('右键菜单', () => {
    test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 1440, height: 1000 }); });
    const menu = page => page.getByRole('menu');
    const item = (page, name) => page.getByRole('menuitem', { name, exact: typeof name === 'string' });
    const rightClick = (page, x, y) => page.mouse.click(x, y, { button: 'right' });
    // The price a menu item prints after its prefix ("在 245.37 画水平线", "复制价格 245.37").
    const priceIn = async locator => (await locator.textContent()).match(/\d+\.\d+/)[0];
    // A bubbling listener on window runs after the chart's own: it records whether each contextmenu kept the browser menu away.
    const watchBrowserMenu = page => page.evaluate(() => { window.__prevented = []; window.addEventListener('contextmenu', event => window.__prevented.push(event.defaultPrevented)); });
    const prevented = page => page.evaluate(() => window.__prevented);

    test('空白处右键弹出菜单而不是浏览器菜单；在 P 画水平线存的价格按图表格式显示就是 P', async ({ page }) => {
      await openDesk(page);
      await watchBrowserMenu(page);
      const at = await plot(page);
      await rightClick(page, at.x(0.5), at.y(0.45));
      await expect(page.getByRole('menu', { name: '图表操作' })).toBeVisible();
      expect(await prevented(page)).toEqual([true]);
      const line = item(page, /^在 \S+ 画水平线$/);
      const text = await priceIn(line);
      await line.click();
      await expect(menu(page)).toHaveCount(0);
      const [saved] = await stored(page);
      expect(saved.tool).toBe('hline');
      expect(saved.points[0].price.toFixed(2)).toBe(text);
    });

    test('吸附打开时在 P 画水平线存 K 线最低价的原值，菜单按图表格式显示', async ({ page }) => {
      // Lows with three decimals: the axis prints two, the stored line keeps all three.
      const bars = sidecarBars().map(bar => ({ ...bar, low: bar.open - 0.877 }));
      await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars } }));
      await openDesk(page);
      const at = await plot(page);
      await tool(page, '吸附').click();
      // Far under the candles (and above the tool bar), the nearest of open, high, low and close is the low.
      await rightClick(page, at.x(0.5), at.y(0.8));
      const line = item(page, /^在 \S+ 画水平线$/), text = await priceIn(line);
      await line.click();
      const [saved] = await stored(page), bar = bars[barOf(saved.points[0].t)];
      expect(saved.points[0].price).toBe(bar.low);
      expect(text).toBe(bar.low.toFixed(2));
      expect(Number(text)).not.toBe(bar.low);
    });

    test('菜单开着时图表收到一根新 K 线，菜单不关', async ({ page }) => {
      // A stream that stays open; window.__bar pushes one bar through it.
      await page.addInitScript(() => {
        window.EventSource = class extends EventTarget {
          constructor(url) { super(); this.url = url; this.readyState = 1; window.__bar = bar => this.dispatchEvent(new MessageEvent('bar', { data: JSON.stringify(bar) })); }
          close() { this.readyState = 2; }
        };
      });
      await openDesk(page);
      await page.getByRole('button', { name: '实时更新', exact: true }).click();
      await expect.poll(() => page.evaluate(() => typeof window.__bar)).toBe('function');
      const at = await plot(page), axis = await timeAxis(page);
      await rightClick(page, at.x(0.5), at.y(0.5));
      await expect(menu(page)).toBeVisible();
      await page.evaluate(() => window.__bar({ time: '2026-10-12T20:10:00Z', open: 280, high: 282, low: 279, close: 281.25, volume: 20000 }));
      await expect(page.locator('.studio-price')).toContainText('281.25');
      // The new bar moved the view, and the menu stays.
      await expect.poll(() => timeAxis(page)).not.toEqual(axis);
      await settle(page);
      await expect(menu(page)).toBeVisible();
    });

    test('复制价格后剪贴板内容等于菜单上的价格', async ({ page, context }) => {
      await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(BASE).origin });
      await openDesk(page);
      const at = await plot(page);
      await rightClick(page, at.x(0.45), at.y(0.55));
      const copy = item(page, /^复制价格 /), text = await priceIn(copy);
      await copy.click();
      await expect(menu(page)).toHaveCount(0);
      await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(text);
    });

    test('隐藏画线后线的像素消失、工具条工具不可点，显示画线后恢复', async ({ page }) => {
      await openDesk(page);
      const at = await plot(page), before = await drawingPixels(page);
      await draw(page, '水平线', [[0.5, 0.5]]);
      await expect.poll(() => drawingPixels(page)).toBeGreaterThan(before + 60);
      await rightClick(page, at.x(0.3), at.y(0.75));
      await item(page, '隐藏画线').click();
      await expect.poll(() => drawingPixels(page)).toBeLessThanOrEqual(before + 10);
      for (const name of ['趋势线', '水平线', '选择']) await expect(tool(page, name)).toBeDisabled();
      // A hidden line is not hit: a right-click on it gets the chart menu, whose clear all is off like the strip's.
      await rightClick(page, at.x(0.3), at.y(0.5));
      await expect(page.getByRole('menu', { name: '图表操作' })).toBeVisible();
      await expect(item(page, '清除全部画线')).toHaveAttribute('aria-disabled', 'true');
      await item(page, '显示画线').click();
      await expect.poll(() => drawingPixels(page)).toBeGreaterThan(before + 60);
      await expect(tool(page, '趋势线')).toBeEnabled();
      expect(await stored(page)).toHaveLength(1);
    });

    test('清除全部画线先确认；没有画线时该项 aria-disabled', async ({ page }) => {
      await openDesk(page);
      const at = await plot(page);
      await rightClick(page, at.x(0.5), at.y(0.5));
      await expect(item(page, '清除全部画线')).toHaveAttribute('aria-disabled', 'true');
      await item(page, '清除全部画线').click({ force: true });
      await expect(page.getByRole('alertdialog')).toHaveCount(0);
      await page.keyboard.press('Escape');
      await draw(page, '水平线', [[0.5, 0.4]]);
      await rightClick(page, at.x(0.5), at.y(0.6));
      await expect(item(page, '清除全部画线')).not.toHaveAttribute('aria-disabled');
      await item(page, '清除全部画线').click();
      const dialog = page.getByRole('alertdialog', { name: '清除 NVDA 的全部画线？' });
      await expect(dialog).toBeVisible();
      expect(await stored(page)).toHaveLength(1);
      await dialog.getByRole('button', { name: '清除', exact: true }).click();
      await expect(dialog).toHaveCount(0);
      expect(await stored(page)).toEqual([]);
    });

    test('重置视图和就此图提问与缩放组里的按钮效果相同', async ({ page }) => {
      await openDesk(page);
      const at = await plot(page), zoom = name => page.getByRole('group', { name: '图表视图' }).getByRole('button', { name, exact: true });
      // The reset depends on the view before it, so each path starts from a fresh load zoomed in twice.
      const zoomIn = async () => {
        const fitted = await timeAxis(page);
        await zoom('放大').click();
        await zoom('放大').click();
        await expect.poll(() => timeAxis(page)).not.toEqual(fitted);
      };
      await zoomIn();
      await zoom('重置视图').click();
      await page.mouse.move(0, 0);
      await settle(page);
      const reset = await timeAxis(page);
      await page.reload();
      await openDesk(page);
      await zoomIn();
      await rightClick(page, at.x(0.5), at.y(0.5));
      await item(page, '重置视图').click();
      await page.mouse.move(0, 0);
      await expect.poll(() => timeAxis(page)).toEqual(reset);
      // The research page takes the chart context and symbol from route state, then clears the state, so the check
      // reads what the page shows. Each path starts from a fresh load: a research page kept from the first visit
      // would still show the first context.
      const asked = async () => {
        await expect(page).toHaveURL(/\/research/);
        await expect(page.locator('.rw-context-chip')).toHaveText('已附带图表上下文');
        await expect(page.locator('#research-symbol')).toHaveValue('NVDA');
      };
      await zoom('就此图提问').click();
      await asked();
      await openDesk(page);
      await rightClick(page, at.x(0.5), at.y(0.5));
      await item(page, '就此图提问').click();
      await asked();
    });

    test('画线上右键：先选中；复制一份多一条同形状的线并选中它，删除少一条；只有水平线有复制价格', async ({ page, context }) => {
      await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(BASE).origin });
      await openDesk(page);
      const at = await plot(page);
      await draw(page, '趋势线', [[0.4, 0.6], [0.7, 0.4]]);
      await draw(page, '水平线', [[0.5, 0.25]]);
      const [trend, level] = await stored(page);
      // Nothing selected before the right-click.
      await page.mouse.click(at.x(0.9), at.y(0.8));
      await expect(tool(page, '删除')).toBeDisabled();
      await rightClick(page, at.x(0.55), at.y(0.5));
      await expect(page.getByRole('menu', { name: '画线操作' })).toBeVisible();
      await expect(page.getByRole('menuitem')).toHaveText(['复制一份', '删除']);
      await expect(tool(page, '删除')).toBeEnabled();
      await item(page, '复制一份').click();
      const after = await stored(page);
      expect(after).toHaveLength(3);
      expect(after[2].id).not.toBe(trend.id);
      expect({ ...after[2], id: trend.id }).toEqual(trend);
      // The copy is the selected one: the strip's 删除 removes it and leaves the original.
      await tool(page, '删除').click();
      expect((await stored(page)).map(drawing => drawing.id)).toEqual([trend.id, level.id]);
      await rightClick(page, at.x(0.2), at.y(0.25));
      await expect(page.getByRole('menuitem')).toHaveCount(3);
      const copy = item(page, /^复制价格 /), text = await priceIn(copy);
      expect(text).toBe(level.points[0].price.toFixed(2));
      await copy.click();
      await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(text);
      await rightClick(page, at.x(0.2), at.y(0.25));
      await item(page, '删除').click();
      expect((await stored(page)).map(drawing => drawing.id)).toEqual([trend.id]);
    });

    test('Esc、点外面、滚轮关闭菜单；上下键移动、回车执行', async ({ page }) => {
      await openDesk(page);
      const at = await plot(page);
      await rightClick(page, at.x(0.6), at.y(0.5));
      await expect(item(page, /^在 \S+ 画水平线$/)).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(menu(page)).toHaveCount(0);
      await expect(page.locator('#chart')).toBeFocused();
      await rightClick(page, at.x(0.6), at.y(0.5));
      await page.mouse.click(at.x(0.2), at.y(0.2));
      await expect(menu(page)).toHaveCount(0);
      await rightClick(page, at.x(0.6), at.y(0.5));
      await page.mouse.move(at.x(0.3), at.y(0.7));
      await page.mouse.wheel(0, -300);
      await expect(menu(page)).toHaveCount(0);
      // No drawings, so 清除全部画线 is skipped: three steps down land on 重置视图.
      await rightClick(page, at.x(0.6), at.y(0.5));
      for (let step = 0; step < 3; step++) await page.keyboard.press('ArrowDown');
      await expect(item(page, '重置视图')).toBeFocused();
      await page.keyboard.press('ArrowUp');
      await expect(item(page, '隐藏画线')).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(menu(page)).toHaveCount(0);
      await rightClick(page, at.x(0.6), at.y(0.5));
      await expect(item(page, '显示画线')).toBeVisible();
    });

    test('放点中途或拖动中右键：只取消这次操作，不弹菜单', async ({ page }) => {
      await openDesk(page);
      await watchBrowserMenu(page);
      const at = await plot(page);
      await tool(page, '趋势线').click();
      await page.mouse.click(at.x(0.4), at.y(0.6));
      await page.mouse.move(at.x(0.6), at.y(0.5));
      await rightClick(page, at.x(0.6), at.y(0.5));
      await expect(tool(page, '选择')).toHaveAttribute('aria-pressed', 'true');
      await expect(menu(page)).toHaveCount(0);
      await page.mouse.click(at.x(0.65), at.y(0.45));
      expect(await stored(page)).toEqual([]);
      await draw(page, '趋势线', [[0.4, 0.6], [0.7, 0.4]]);
      const [drawn] = await stored(page);
      await page.mouse.move(at.x(0.7), at.y(0.4));
      await page.mouse.down();
      await page.mouse.move(at.x(0.75), at.y(0.3), { steps: 3 });
      await rightClick(page, at.x(0.75), at.y(0.3));
      await page.mouse.up();
      await expect(menu(page)).toHaveCount(0);
      expect(await stored(page)).toEqual([drawn]);
      expect(await prevented(page)).toEqual([true, true]);
    });

    test('拖动中指针移到价格轴上右键：取消拖动，也不弹浏览器菜单', async ({ page }) => {
      await openDesk(page);
      await watchBrowserMenu(page);
      const at = await plot(page);
      await draw(page, '趋势线', [[0.4, 0.6], [0.7, 0.4]]);
      const [drawn] = await stored(page);
      const box = await page.locator('#chart').boundingBox(), axis = box.x + box.width - 30;
      await page.mouse.move(at.x(0.7), at.y(0.4));
      await page.mouse.down();
      await page.mouse.move(axis, at.y(0.3), { steps: 4 });
      await rightClick(page, axis, at.y(0.3));
      await page.mouse.up();
      await expect(menu(page)).toHaveCount(0);
      expect(await stored(page)).toEqual([drawn]);
      expect(await prevented(page)).toEqual([true]);
    });

    test('Mac 上 ctrl+点按画线：不拖动，弹出画线菜单', async ({ page }) => {
      await openDesk(page);
      const at = await plot(page);
      await draw(page, '趋势线', [[0.4, 0.6], [0.7, 0.4]]);
      const [drawn] = await stored(page);
      // macOS sends a primary press with ctrlKey and then contextmenu. Chromium here already turns a ctrl+click into a
      // right press, so the macOS order is dispatched directly: press, contextmenu, a move and the release.
      await page.mouse.move(at.x(0.7), at.y(0.4));
      await page.locator('#chart').evaluate((chart, [x, y]) => {
        const init = { pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0, buttons: 1, ctrlKey: true, clientX: x, clientY: y, bubbles: true, cancelable: true };
        chart.dispatchEvent(new PointerEvent('pointerdown', init));
        chart.dispatchEvent(new MouseEvent('contextmenu', { ...init, button: 2 }));
        chart.dispatchEvent(new PointerEvent('pointermove', { ...init, clientX: x - 60, clientY: y - 60 }));
        chart.dispatchEvent(new PointerEvent('pointerup', { ...init, clientX: x - 60, clientY: y - 60, buttons: 0 }));
      }, [at.x(0.7), at.y(0.4)]);
      await expect(page.getByRole('menu', { name: '画线操作' })).toBeVisible();
      expect(await stored(page)).toEqual([drawn]);
    });

    test('指标窗格和价格轴上右键不弹菜单', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('kairo-chart-indicators-v1', JSON.stringify([
        { id: 'rsi-test', kind: 'rsi', enabled: true, color: '#8d55dd', params: { period: 14 } },
      ])));
      await openDesk(page);
      await watchBrowserMenu(page);
      const pane = await page.locator('[data-indicator-kind="rsi"] .studio-indicator-canvas').boundingBox();
      await rightClick(page, pane.x + pane.width * 0.4, pane.y + pane.height / 2);
      const box = await page.locator('#chart').boundingBox();
      await rightClick(page, box.x + box.width - 30, box.y + box.height * 0.4);
      await expect(menu(page)).toHaveCount(0);
      expect(await prevented(page)).toEqual([false, false]);
      // The main plot of the same chart still opens it.
      await rightClick(page, box.x + box.width * 0.4, box.y + box.height * 0.4);
      await expect(menu(page)).toBeVisible();
    });
  });

  test.describe('手机', () => {
    test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });
    test('点按放点画出平行通道，放点之间的滑动不平移图表', async ({ page }) => {
      await openDesk(page);
      // Zoomed in, the view has bars on both sides to pan to; the default view holds the whole fixture and cannot pan.
      await page.getByRole('button', { name: '放大', exact: true }).tap();
      await settle(page);
      const before = await timeAxis(page);
      expect(before.length).toBeGreaterThan(0);
      await page.getByRole('button', { name: '画线', exact: true }).tap();
      await tool(page, '平行通道').tap();
      const at = await plot(page), send = await touch(page);
      await page.touchscreen.tap(at.x(0.4), at.y(0.6));
      // A swipe across the plot while placing: it sets the second point and must not pan.
      await send('touchStart', [[at.x(0.75), at.y(0.5)]]);
      for (let step = 1; step <= 6; step++) await send('touchMove', [[at.x(0.75 - step * 0.05), at.y(0.5)]]);
      await send('touchEnd', []);
      await page.touchscreen.tap(at.x(0.55), at.y(0.35));
      const saved = await stored(page);
      expect(saved).toHaveLength(1);
      expect(saved[0].tool).toBe('channel');
      // The strip folds once the channel is placed, and the time axis shows the same bars as before.
      await expect(page.getByRole('group', { name: '画线工具' })).toHaveCount(0);
      await settle(page);
      expect(await timeAxis(page)).toEqual(before);
    });

    test('触屏长按不弹菜单，也不拦浏览器的默认行为', async ({ page }) => {
      await openDesk(page);
      const at = await plot(page), send = await touch(page);
      await send('touchStart', [[at.x(0.5), at.y(0.5)]]);
      await page.waitForTimeout(900);
      await send('touchEnd', []);
      // A long-press contextmenu comes after a touch pointerdown; dispatched here as the browser would.
      const kept = await page.locator('#chart').evaluate((chart, [clientX, clientY]) => {
        chart.dispatchEvent(new PointerEvent('pointerdown', { pointerId: 7, pointerType: 'touch', isPrimary: true, button: 0, clientX, clientY, bubbles: true }));
        chart.dispatchEvent(new PointerEvent('pointerup', { pointerId: 7, pointerType: 'touch', isPrimary: true, button: 0, clientX, clientY, bubbles: true }));
        return chart.dispatchEvent(new MouseEvent('contextmenu', { clientX, clientY, bubbles: true, cancelable: true }));
      }, [at.x(0.5), at.y(0.5)]);
      expect(kept).toBe(true);
      await expect(page.getByRole('menu')).toHaveCount(0);
    });

    test('第二根手指在拖动手柄时不接管拖动', async ({ page }) => {
      await openDesk(page);
      await page.getByRole('button', { name: '画线', exact: true }).tap();
      await tool(page, '趋势线').tap();
      const at = await plot(page), send = await touch(page);
      await page.touchscreen.tap(at.x(0.3), at.y(0.6));
      await page.touchscreen.tap(at.x(0.6), at.y(0.4));
      const [drawn] = await stored(page);
      // Finger 0 takes the second handle; finger 1 lands, moves and lifts elsewhere; finger 0 then lifts at its target.
      // Finger 0 (a real touch) takes the second handle; a second pointer id lands, moves and lifts elsewhere; finger 0 then lifts at its target.
      await send('touchStart', [[at.x(0.6), at.y(0.4), 0]]);
      await send('touchMove', [[at.x(0.62), at.y(0.38), 0]]);
      const second = [[at.x(0.2), at.y(0.8), 'pointerdown'], [at.x(0.15), at.y(0.85), 'pointermove'], [at.x(0.15), at.y(0.85), 'pointerup']];
      await page.locator('#chart').evaluate((chart, events) => { for (const [clientX, clientY, type] of events) chart.dispatchEvent(new PointerEvent(type, { pointerId: 99, pointerType: 'touch', isPrimary: false, button: 0, clientX, clientY, bubbles: true })); }, second);
      expect(await stored(page)).toEqual([drawn]);
      await send('touchMove', [[at.x(0.7), at.y(0.3), 0]]);
      await send('touchEnd', []);
      const [moved] = await stored(page);
      expect(moved.points[0]).toEqual(drawn.points[0]);
      expect(moved.points[1].t).toBeGreaterThan(drawn.points[1].t);
      expect(moved.points[1].price).toBeGreaterThan(drawn.points[1].price);
    });
  });

  for (const viewport of [{ width: 390, height: 844 }, { width: 375, height: 667 }]) {
    test.describe(`手机 ${viewport.width}×${viewport.height}`, () => {
      test.use({ hasTouch: true, isMobile: true, viewport });
      test('展开的画线工具条全部可见，不需要滚动', async ({ page }) => {
        await openDesk(page);
        await page.getByRole('button', { name: '画线', exact: true }).tap();
        const frame = await page.locator('.studio-chart-canvas').boundingBox();
        const buttons = page.locator('.studio-draw button');
        await expect(buttons).toHaveCount(11);
        for (const box of await buttons.evaluateAll(items => items.map(item => item.getBoundingClientRect().toJSON()))) {
          expect(box.width).toBeGreaterThan(0);
          expect(box.left).toBeGreaterThanOrEqual(Math.max(0, frame.x));
          expect(box.top).toBeGreaterThanOrEqual(Math.max(0, frame.y));
          expect(box.right).toBeLessThanOrEqual(Math.min(viewport.width, frame.x + frame.width));
          expect(box.bottom).toBeLessThanOrEqual(Math.min(viewport.height, frame.y + frame.height));
        }
        await expectCleanLayout(page, `drawing strip ${viewport.width}`);
      });
    });
  }
});

// Signed in: drawings live under the owner's key, and a second desk tab (or the installed app beside a tab) shares that key.
test.describe('交易台画线（已登录）', () => {
  const { mockAccount } = require('./helpers/account');
  async function signedIn(page) {
    await mockAccount(page);
    await page.addInitScript(() => {
      // Seeded once per tab, so a reload restores what the desk itself saved.
      if (sessionStorage.getItem('drawings-seeded')) return;
      sessionStorage.setItem('drawings-seeded', '1');
      localStorage.setItem('ab-theme-v2', 'light');
      localStorage.setItem('ab-lang', 'zh');
      localStorage.setItem('ab-market-colors', 'us');
      localStorage.setItem('ab-symbol', 'NVDA');
      localStorage.setItem('ab-exchange', 'NASDAQ');
      localStorage.setItem('ab-interval-v2', '5m');
    });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未启用此服务。' } }));
    await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars: sidecarBars('5m') } }));
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
  const OWNER_KEY = 'kairo-chart-drawings-v1:NASDAQ:NVDA:user-fixture-account';
  const ownerDrawings = page => page.evaluate(key => JSON.parse(localStorage.getItem(key) || '[]'), OWNER_KEY);

  test('画线存在账户名下，刷新后还在，再画一条两条都在', async ({ page }) => {
    await signedIn(page);
    await openDesk(page);
    await draw(page, '水平线', [[0.5, 0.5]]);
    const [first] = await ownerDrawings(page);
    expect(first.tool).toBe('hline');
    await page.reload();
    await openDesk(page);
    await expect.poll(() => drawingPixels(page)).toBeGreaterThan(60);
    await draw(page, '水平线', [[0.5, 0.3]]);
    const both = await ownerDrawings(page);
    expect(both).toHaveLength(2);
    expect(both[0]).toEqual(first);
  });

  // A sign-out on the desk or an account switch moves the storage owner without remounting the desk; both tabs must then
  // read and write the new owner's key, so the other tab's line survives this tab's next save.
  test('同一标签页里换账户后，另一个标签页画的线不会被这个标签页的下一笔覆盖', async ({ page, context }) => {
    const other = await context.newPage();
    await signedIn(page);
    await signedIn(other);
    await openDesk(page);
    await openDesk(other);
    const switchOwner = tab => tab.evaluate(async () => (await import('/src/lib/privateStorage.ts')).setPrivateStorageOwner('second-account'));
    await switchOwner(page);
    await switchOwner(other);
    await settle(page);
    await settle(other);
    const key = 'kairo-chart-drawings-v1:NASDAQ:NVDA:user-second-account';
    expect(await page.evaluate(() => sessionStorage.getItem('kairo-private-owner'))).toBe('user-second-account');
    const lines = tab => tab.evaluate(key => JSON.parse(localStorage.getItem(key) || '[]'), key);
    await draw(other, '水平线', [[0.5, 0.5]]);
    expect(await lines(other)).toHaveLength(1);
    await settle(page);
    await draw(page, '水平线', [[0.5, 0.3]]);
    expect(await lines(page)).toHaveLength(2);
  });

  test('另一个标签页画的线不会被这个标签页的下一笔覆盖，刷新后都在', async ({ page, context }) => {
    const other = await context.newPage();
    await signedIn(page);
    await signedIn(other);
    await openDesk(page);
    await openDesk(other);
    await draw(other, '水平线', [[0.5, 0.5]]);
    const [fromOther] = await ownerDrawings(other);
    // This tab was open before the other one drew: it shows that line without a reload.
    await expect.poll(() => drawingPixels(page)).toBeGreaterThan(60);
    await draw(page, '水平线', [[0.5, 0.3]]);
    const saved = await ownerDrawings(page);
    expect(saved).toHaveLength(2);
    expect(saved[0]).toEqual(fromOther);
    await other.reload();
    await openDesk(other);
    expect(await ownerDrawings(other)).toEqual(saved);
  });

  // One ticker reached by two paths must find the same lines under one key: the instrument the drawings store names it.
  async function viaHeader(page, symbol, exchange) {
    await page.getByRole('button', { name: '选择标的', exact: true }).click();
    await page.getByRole('textbox', { name: '股票代码', exact: true }).fill(exchange ? `${exchange}:${symbol}` : symbol);
    await page.getByRole('button', { name: '加载K线', exact: true }).click();
    await expect(page.locator('.studio-symbol')).toContainText(symbol);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await settle(page);
  }
  async function viaTile(page, symbol) {
    await page.getByRole('button', { name: '选择标的', exact: true }).click();
    await page.locator(`button.wl-select[aria-label*="${symbol}"]`).first().click();
    await expect(page.locator('.studio-symbol')).toContainText(symbol);
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await settle(page);
  }
  const reload = async page => { await page.reload(); await openDesk(page); };
  // `<exchange>:<symbol>` -> ids, for every drawings key of this owner.
  const drawingKeys = page => page.evaluate(() => Object.fromEntries(Object.keys(localStorage)
    .filter(key => key.startsWith('kairo-chart-drawings-v1:') && key.endsWith(':user-fixture-account'))
    .map(key => { const raw = localStorage.getItem(key); let ids = raw; try { ids = JSON.parse(raw).map(item => item?.id ?? null); } catch { /* Kept as text. */ } return [key.split(':').slice(1, 3).join(':'), ids]; })));
  const PATHS = [
    ['顶栏 NASDAQ:DELL', page => viaHeader(page, 'DELL', 'NASDAQ'), reload, '刷新', 'NYSE:DELL'],
    ['顶栏只输入代码 DELL', page => viaHeader(page, 'DELL'), reload, '刷新', 'NYSE:DELL'],
    ['链接 NASDAQ:DELL', page => openDesk(page, '/desk?symbol=NASDAQ:DELL'), reload, '刷新', 'NYSE:DELL'],
    ['链接 DELL', page => openDesk(page, '/desk?symbol=DELL'), page => viaHeader(page, 'DELL', 'NYSE'), '顶栏 NYSE:DELL', 'NYSE:DELL'],
    ['链接 F', page => openDesk(page, '/desk?symbol=F'), page => viaHeader(page, 'F', 'NYSE'), '顶栏 NYSE:F', 'US:F'],
    ['筛选器链接 NASDAQ:ACME', page => openDesk(page, '/desk?symbol=NASDAQ:ACME'), page => openDesk(page, '/desk?symbol=ACME'), '链接 ACME', 'US:ACME'],
    ['自选列表 DELL', page => viaTile(page, 'DELL'), reload, '刷新', 'NYSE:DELL'],
    ['顶栏 NASDAQ:MNQ1!', page => viaHeader(page, 'MNQ1!', 'NASDAQ'), page => openDesk(page, '/desk?symbol=MNQ'), '链接 MNQ', 'CME_MINI:MNQ1!'],
    ['链接 MNQ', page => openDesk(page, '/desk?symbol=MNQ'), page => viaHeader(page, 'MNQ', 'CME_MINI'), '顶栏 CME_MINI:MNQ', 'CME_MINI:MNQ1!'],
    ['顶栏 CME:MES1!', page => viaHeader(page, 'MES1!', 'CME'), page => openDesk(page, '/desk?symbol=MES'), '链接 MES', 'CME_MINI:MES1!'],
  ];
  for (const [first, reachA, reachB, second, canonical] of PATHS) {
    test(`${first}画的线，经${second}再打开还在`, async ({ page }) => {
      await signedIn(page);
      await openDesk(page);
      await reachA(page);
      await draw(page, '水平线', [[0.5, 0.5]]);
      await expect.poll(() => drawingPixels(page)).toBeGreaterThan(60);
      expect(Object.keys(await drawingKeys(page))).toEqual([canonical]);
      await reachB(page);
      await expect.poll(() => drawingPixels(page)).toBeGreaterThan(60);
      expect(Object.keys(await drawingKeys(page))).toEqual([canonical]);
    });
  }

  test('顶栏 NYSEARCA:MGC 是 ETF，画线不算进 MGC 期货', async ({ page }) => {
    await signedIn(page);
    await openDesk(page);
    await viaHeader(page, 'MGC', 'NYSEARCA');
    await draw(page, '水平线', [[0.5, 0.5]]);
    expect(Object.keys(await drawingKeys(page))).toEqual(['US:MGC']);
    await openDesk(page, '/desk?symbol=MGC');
    await expect(page.locator('.studio-symbol')).toContainText('MGC1!');
    await settle(page);
    expect(await drawingPixels(page)).toBe(0);
    expect(Object.keys(await drawingKeys(page))).toEqual(['US:MGC']);
  });

  // Seeded keys are `<exchange>:<symbol>` -> raw value (an array of drawings or text); checked after the open and two reloads.
  const line = (id, price = 230) => ({ id, tool: 'hline', points: [{ t: T0 + 3000, price }] });
  const BAD = { id: 'bad', tool: 'hline', points: [] };
  const MERGES = [
    ['只有旧写法 NASDAQ:DELL，经链接 DELL 打开', { 'NASDAQ:DELL': [line('x'), line('y', 240)] }, '/desk?symbol=DELL', { 'NYSE:DELL': ['x', 'y'] }],
    ['只有旧写法 NASDAQ:DELL，经链接 NASDAQ:DELL 打开', { 'NASDAQ:DELL': [line('x'), line('y', 240)] }, '/desk?symbol=NASDAQ:DELL', { 'NYSE:DELL': ['x', 'y'] }],
    ['只有归一后的 NYSE:DELL，经链接 NASDAQ:DELL 打开', { 'NYSE:DELL': [line('x')] }, '/desk?symbol=NASDAQ:DELL', { 'NYSE:DELL': ['x'] }],
    ['两处都有，且有同一个 id', { 'NYSE:DELL': [line('a'), line('s', 230)], 'NASDAQ:DELL': [line('b', 240), line('s', 260)] }, '/desk?symbol=DELL', { 'NYSE:DELL': ['a', 's', 'b'] }],
    ['归一后的 key 读不出', { 'NYSE:DELL': 'not json', 'NASDAQ:DELL': [line('x')] }, '/desk?symbol=DELL', { 'NYSE:DELL': 'not json', 'NASDAQ:DELL': ['x'] }],
    ['旧写法里有一条读不出', { 'NASDAQ:DELL': [line('x'), BAD] }, '/desk?symbol=DELL', { 'NYSE:DELL': ['x'], 'NASDAQ:DELL': ['bad'] }],
    ['旧写法 CME:MES1!，经链接 MES 打开', { 'CME:MES1!': [line('x')] }, '/desk?symbol=MES', { 'CME_MINI:MES1!': ['x'] }],
  ];
  for (const [name, seeded, path, expected] of MERGES) {
    test(`别的写法下存的线：${name}`, async ({ page }) => {
      await signedIn(page);
      await page.addInitScript(seeded => {
        if (sessionStorage.getItem('merge-seeded')) return;
        sessionStorage.setItem('merge-seeded', '1');
        for (const [instrument, value] of Object.entries(seeded))
          localStorage.setItem(`kairo-chart-drawings-v1:${instrument}:user-fixture-account`, typeof value === 'string' ? value : JSON.stringify(value));
      }, seeded);
      await openDesk(page, path);
      await reload(page);
      await reload(page);
      expect(await drawingKeys(page)).toEqual(expected);
      await expect.poll(() => drawingPixels(page)).toBeGreaterThan(60);
    });
  }

  test('同一个 id 两处都有时，以归一后 key 里的位置为准', async ({ page }) => {
    await signedIn(page);
    await page.addInitScript(({ nyse, nasdaq }) => {
      if (sessionStorage.getItem('merge-seeded')) return;
      sessionStorage.setItem('merge-seeded', '1');
      localStorage.setItem('kairo-chart-drawings-v1:NYSE:DELL:user-fixture-account', JSON.stringify(nyse));
      localStorage.setItem('kairo-chart-drawings-v1:NASDAQ:DELL:user-fixture-account', JSON.stringify(nasdaq));
    }, { nyse: [line('s', 230)], nasdaq: [line('s', 260)] });
    await openDesk(page, '/desk?symbol=DELL');
    await reload(page);
    const stored = await page.evaluate(() => JSON.parse(localStorage.getItem('kairo-chart-drawings-v1:NYSE:DELL:user-fixture-account')));
    expect(stored).toEqual([line('s', 230)]);
  });

  test('合并写入失败、之后保存成功：旧写法随之删除，清除的线刷新后不再回来', async ({ page }) => {
    await signedIn(page);
    await page.addInitScript(seed => {
      if (sessionStorage.getItem('merge-seeded')) return;
      sessionStorage.setItem('merge-seeded', '1');
      localStorage.setItem('kairo-chart-drawings-v1:NASDAQ:DELL:user-fixture-account', JSON.stringify(seed));
      let index = 0;
      for (const size of [256 * 1024, 16 * 1024, 1024, 64, 1]) {
        const chunk = 'x'.repeat(size);
        try { for (;;) localStorage.setItem(`fill-${index++}`, chunk); } catch { /* This size no longer fits. */ }
      }
    }, [line('x')]);
    await openDesk(page, '/desk?symbol=DELL');
    await expect.poll(() => drawingPixels(page)).toBeGreaterThan(60);
    expect(await drawingKeys(page)).toEqual({ 'NASDAQ:DELL': ['x'] });
    await page.evaluate(() => { for (const key of Object.keys(localStorage)) if (key.startsWith('fill-')) localStorage.removeItem(key); });
    await tool(page, '清除全部').click();
    await page.getByRole('alertdialog').getByRole('button', { name: '清除', exact: true }).click();
    await reload(page);
    await reload(page);
    expect(await drawingKeys(page)).toEqual({});
    expect(await drawingPixels(page)).toBe(0);
  });

  test('浏览器存储写满时画线显示未保存，腾出空间后下一笔保存并清除提示', async ({ page }) => {
    await signedIn(page);
    await openDesk(page);
    const filled = await page.evaluate(() => {
      // Large chunks first, then smaller ones, until not even one character fits.
      let index = 0;
      for (const size of [256 * 1024, 16 * 1024, 1024, 64, 1]) {
        const chunk = 'x'.repeat(size);
        try { for (;;) localStorage.setItem(`fill-${index++}`, chunk); } catch { /* This size no longer fits. */ }
      }
      return index;
    });
    expect(filled).toBeGreaterThan(1);
    const notice = page.getByRole('alert').filter({ hasText: '画线未保存，浏览器存储已满或已停用' });
    await draw(page, '水平线', [[0.5, 0.5]]);
    await expect(notice).toBeVisible();
    await expect.poll(() => drawingPixels(page)).toBeGreaterThan(60);
    expect(await ownerDrawings(page)).toEqual([]);
    await page.evaluate(() => { for (const key of Object.keys(localStorage)) if (key.startsWith('fill-')) localStorage.removeItem(key); });
    await draw(page, '水平线', [[0.5, 0.3]]);
    await expect(notice).toHaveCount(0);
    expect(await ownerDrawings(page)).toHaveLength(2);
  });

  const fill = page => page.evaluate(() => {
    let index = 0;
    for (const size of [256 * 1024, 16 * 1024, 1024, 64, 1]) {
      const chunk = 'x'.repeat(size);
      try { for (;;) localStorage.setItem(`fill-${index++}`, chunk); } catch { /* This size no longer fits. */ }
    }
  });
  test('换账户后不再显示上一个账户的未保存提示', async ({ page }) => {
    await signedIn(page);
    await openDesk(page);
    await fill(page);
    await draw(page, '水平线', [[0.5, 0.5]]);
    const notice = page.getByRole('alert').filter({ hasText: '画线未保存' });
    await expect(notice).toBeVisible();
    await page.evaluate(() => window.__switchAccount('B'));
    await expect(page.locator('.studio-price')).toContainText('279.5');
    await expect(notice).toHaveCount(0);
  });

  test('390px 英文界面：未保存提示不超出屏幕', async ({ page }) => {
    await signedIn(page);
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    await page.setViewportSize({ width: 390, height: 844 });
    await openDesk(page);
    await fill(page);
    const box = await page.locator('#chart').boundingBox();
    await page.getByRole('button', { name: 'Draw', exact: true }).click();
    await page.getByRole('group', { name: 'Drawing tools' }).getByRole('button', { name: 'Horizontal line', exact: true }).click();
    await page.mouse.click(box.x + (box.width - 70) * 0.6, box.y + (box.height - 28) * 0.5);
    const notice = page.getByRole('alert').filter({ hasText: 'not saved' });
    await expect(notice).toBeVisible();
    const shown = await notice.boundingBox();
    expect(shown.x).toBeGreaterThanOrEqual(0);
    expect(shown.x + shown.width).toBeLessThanOrEqual(390);
  });
});
