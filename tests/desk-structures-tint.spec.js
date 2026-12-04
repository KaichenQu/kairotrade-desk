const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const T0 = Date.parse('2026-10-12T13:30:00Z') / 1000;
const at = index => T0 + index * 300;
// Bar i ranges 199 + i to 201 + i, so the area under the bars from bar 52 on is empty: the bodies sit there.
const bars = Array.from({ length: 80 }, (_, index) => ({
  time: new Date(at(index) * 1000).toISOString(),
  open: 200 + index, high: 201 + index, low: 199 + index, close: 200.5 + index, volume: 10000,
}));
const p = (index, price, side) => (side ? { time: at(index), price, side } : { time: at(index), price });
// Two-line kinds carry no fill: the overlay tints between their lines as drawn. Three pushes carry their polygon.
const SHAPES = {
  double_top: { kind: 'double_top', anchors: [p(52, 246, 'high'), p(63, 232, 'low'), p(74, 246, 'high')], lines: [{ from: p(52, 246), to: p(74, 246) }, { from: p(52, 232), to: p(74, 232) }] },
  symmetric_triangle: { kind: 'symmetric_triangle', anchors: [p(52, 248, 'high'), p(58, 230, 'low'), p(66, 244, 'high'), p(74, 234, 'low')], lines: [{ from: p(52, 248), to: p(66, 244) }, { from: p(58, 230), to: p(74, 234) }] },
  descending_channel: { kind: 'descending_channel', anchors: [p(52, 248, 'high'), p(60, 236, 'low'), p(74, 240, 'high')], lines: [{ from: p(52, 248), to: p(74, 240) }, { from: p(60, 236), to: p(74, 230) }] },
  three_push_up: { kind: 'three_push_up', anchors: [p(52, 238, 'high'), p(63, 243, 'high'), p(74, 247, 'high')], lines: [{ from: p(52, 238), to: p(63, 243) }, { from: p(63, 243), to: p(74, 247) }], fill: [p(52, 238), p(63, 243), p(74, 247), p(68, 234), p(57, 230)] },
};
// Three pushes with their legs: each push an arrow from the swing before it.
const ARROWS = {
  three_push_up: { ...SHAPES.three_push_up, legs: [{ from: p(46, 226), to: p(52, 238) }, { from: p(57, 230), to: p(63, 243) }, { from: p(68, 234), to: p(74, 247) }] },
  three_push_down: {
    kind: 'three_push_down', anchors: [p(52, 236, 'low'), p(63, 231, 'low'), p(74, 227, 'low')],
    lines: [{ from: p(52, 236), to: p(63, 231) }, { from: p(63, 231), to: p(74, 227) }],
    fill: [p(52, 236), p(63, 231), p(74, 227), p(68, 240), p(57, 244)],
    legs: [{ from: p(46, 250), to: p(52, 236) }, { from: p(57, 244), to: p(63, 231) }, { from: p(68, 240), to: p(74, 227) }],
  },
  four_pushes_down: {
    kind: 'three_push_down', anchors: [p(50, 238, 'low'), p(58, 234, 'low'), p(66, 230, 'low'), p(74, 227, 'low')],
    lines: [{ from: p(50, 238), to: p(58, 234) }, { from: p(58, 234), to: p(66, 230) }, { from: p(66, 230), to: p(74, 227) }],
    fill: [p(50, 238), p(58, 234), p(66, 230), p(74, 227), p(70, 239), p(62, 242), p(54, 246)],
    legs: [{ from: p(46, 250), to: p(50, 238) }, { from: p(54, 246), to: p(58, 234) }, { from: p(62, 242), to: p(66, 230) }, { from: p(70, 239), to: p(74, 227) }],
  },
};
const NAMES = { three_push_up: '三推上涨', three_push_down: '三推下跌', four_pushes_down: '四推下跌' };
const ended = { kind: 'double_bottom', ended: true, anchors: [p(52, 206, 'low'), p(63, 222, 'high'), p(72, 206, 'low')], lines: [{ from: p(52, 206), to: p(75, 206) }, { from: p(52, 222), to: p(75, 222) }] };

// Structure colours, newest first (Chart.tsx palette).
const COLORS = { light: [[0xa8, 0x48, 0x00], [0x89, 0x44, 0xab]], dark: [[0xff, 0x9f, 0x0a], [0xbf, 0x5a, 0xf2]] };

// Records, per chart canvas, the last path stroked (with its width) and filled in each colour (in canvas pixels), every
// candle's wick as the chart last painted it, and every text drawn with the rectangle its patch fills.
function record() {
  const proto = CanvasRenderingContext2D.prototype, { beginPath, moveTo, lineTo, stroke, fill, fillRect, clearRect, fillText } = proto;
  const pixel = (context, x, y) => { const m = context.getTransform(); return [m.a * x + m.c * y + m.e, m.b * x + m.d * y + m.f]; };
  proto.beginPath = function () { this.__path = []; return beginPath.call(this); };
  proto.moveTo = function (x, y) { this.__path?.push(pixel(this, x, y)); return moveTo.call(this, x, y); };
  proto.lineTo = function (x, y) { this.__path?.push(pixel(this, x, y)); return lineTo.call(this, x, y); };
  proto.stroke = function (...rest) {
    (this.canvas.__strokes ??= {})[String(this.strokeStyle)] = this.__path ?? [];
    (this.canvas.__lineWidths ??= {})[String(this.strokeStyle)] = this.lineWidth * this.getTransform().a;
    return stroke.apply(this, rest);
  };
  // A paint starts by clearing the whole canvas; a candle's wick is two thin rects in one column, from its high down to
  // its body and from below its body down to its low (lightweight-charts _drawWicks, the low rect ending a pixel past it).
  const whole = (context, x, y, w, h) => { const [left, top] = pixel(context, x, y), [right, bottom] = pixel(context, x + w, y + h); return left <= 0 && top <= 0 && right >= context.canvas.width && bottom >= context.canvas.height; };
  proto.clearRect = function (x, y, w, h) { if (whole(this, x, y, w, h)) this.canvas.__wicks = {}; return clearRect.call(this, x, y, w, h); };
  proto.fillRect = function (x, y, w, h) {
    if (whole(this, x, y, w, h)) this.canvas.__wicks = {};
    const [left, top] = pixel(this, x, y), [right, bottom] = pixel(this, x + w, y + h), last = this.__rect, style = String(this.fillStyle);
    if (last && last.left === left && last.right === right && last.style === style && right - left <= 4 && top > last.bottom) {
      (this.canvas.__wicks ??= {})[left] = { x: (left + right) / 2, high: last.top, low: bottom - 1 };
    }
    this.__rect = { left, right, top, bottom, style };
    return fillRect.call(this, x, y, w, h);
  };
  proto.fill = function (...rest) { (this.canvas.__fills ??= {})[String(this.fillStyle)] = this.__path ?? []; return fill.apply(this, rest); };
  window.__texts = [];
  proto.fillText = function (text, x, y, ...rest) {
    const m = this.getTransform(), wide = this.measureText(text).width;
    window.__texts.push({ text, left: m.a * (x - 2) + m.e, right: m.a * (x + wide + 2) + m.e, top: m.d * (y - 13) + m.f, bottom: m.d * y + m.f });
    return fillText.call(this, text, x, y, ...rest);
  };
}

// The structure lines stroked in colour c (any opacity): the size of the chart canvas they are on (lines and tint are
// drawn on two stacked canvases of one size) and their points, two per line.
const strokes = (page, c) => page.locator('#chart canvas').evaluateAll((canvases, c) => {
  for (const canvas of canvases) {
    for (const [style, points] of Object.entries(canvas.__strokes ?? {})) {
      const rgb = style.startsWith('#') ? [1, 3, 5].map(k => parseInt(style.slice(k, k + 2), 16)) : style.match(/\d+/g).slice(0, 3).map(Number);
      if (rgb.every((v, k) => v === c[k]) && points.length >= 4) return { width: canvas.width, height: canvas.height, points, lineWidth: canvas.__lineWidths[style] };
    }
  }
  return null;
}, c);

// One pass over the chart canvases for colour c. The canvas is transparent where nothing is drawn, so a tint is pixels
// of c at one opacity between 3 % and 40 % (a line's anti-aliased edge spreads over many): the most common such
// opacity, and how many pixels have it inside and outside polygon ({width, height, points}; null counts all as outside).
// exact: opaque pixels of c.
const scan = (page, c, polygon = null) => page.locator('#chart canvas').evaluateAll((canvases, [c, polygon]) => {
  const inside = (x, y) => {
    let odd = false;
    for (let j = 0, k = polygon.points.length - 1; j < polygon.points.length; k = j++) {
      const [xj, yj] = polygon.points[j], [xk, yk] = polygon.points[k];
      if ((yj > y) !== (yk > y) && x < (xk - xj) * (y - yj) / (yk - yj) + xj) odd = !odd;
    }
    return odd;
  };
  const tints = new Map();
  let exact = 0;
  for (const canvas of canvases) {
    const context = canvas.getContext('2d');
    if (!context || canvas.clientWidth < 100 || canvas.clientHeight < 100) continue;
    const data = context.getImageData(0, 0, canvas.width, canvas.height).data;
    for (let i = 0; i < data.length; i += 4) {
      const alpha = data[i + 3];
      if (!c.every((v, k) => Math.abs(data[i + k] - v) < 24)) continue;
      if (alpha > 200) exact++;
      if (alpha < 8 || alpha > 102) continue;
      const x = (i / 4) % canvas.width + 0.5, y = Math.floor(i / 4 / canvas.width) + 0.5;
      const count = tints.get(alpha) ?? { inside: 0, outside: 0 };
      if (polygon && polygon.width === canvas.width && polygon.height === canvas.height && inside(x, y)) count.inside++;
      else count.outside++;
      tints.set(alpha, count);
    }
  }
  const [alpha, { inside: within, outside }] = [...tints].sort((x, y) => y[1].inside + y[1].outside - x[1].inside - x[1].outside)[0] ?? [0, { inside: 0, outside: 0 }];
  return { inside: within, outside, count: within + outside, opacity: alpha / 255, exact };
}, [c, polygon]);

// The chart's own time and price scale on the canvas of size {width, height}, read from its candles' wicks: the
// rightmost wick is bar 79, the ones left of it the bars before, and bar i's wick runs from 201 + i down to 199 + i.
// Returns place, which maps a {time, price} to canvas pixels, from least-squares lines through every wick.
async function scaleOf(page, { width, height }) {
  const wicks = await page.locator('#chart canvas').evaluateAll((canvases, [width, height]) => {
    const canvas = canvases.find(item => item.width === width && item.height === height && Object.keys(item.__wicks ?? {}).length > 10);
    return canvas ? Object.values(canvas.__wicks).sort((a, b) => a.x - b.x) : [];
  }, [width, height]);
  if (wicks.length < 10) return null;
  const line = (xs, ys) => {
    const mx = xs.reduce((s, v) => s + v, 0) / xs.length, my = ys.reduce((s, v) => s + v, 0) / ys.length;
    const slope = xs.reduce((s, v, k) => s + (v - mx) * (ys[k] - my), 0) / xs.reduce((s, v) => s + (v - mx) ** 2, 0);
    return value => my + slope * (value - mx);
  };
  const index = wicks.map((_, k) => bars.length - wicks.length + k);
  const x = line(index, wicks.map(wick => wick.x));
  const y = line([...index.map(i => 201 + i), ...index.map(i => 199 + i)], [...wicks.map(wick => wick.high), ...wicks.map(wick => wick.low)]);
  return at => [x((at.time - T0) / 300), y(at.price)];
}

// The polygon a structure's tint must stay inside: between its two lines as stroked, or for three pushes its fill
// placed on the chart's own scale.
async function polygonOf(page, c, structure) {
  const drawn = await strokes(page, c);
  if (!drawn) return null;
  const size = { width: drawn.width, height: drawn.height };
  if (!structure.fill) { const [a, b, d, e] = drawn.points; return { ...size, points: [a, b, e, d] }; }
  const place = await scaleOf(page, size);
  return place && { ...size, points: structure.fill.map(place) };
}

// The arrowheads filled in colour c (a structure's ink, not its tint): the fill style and one triangle per head.
const heads = (page, c) => page.locator('#chart canvas').evaluateAll((canvases, c) => {
  for (const canvas of canvases) {
    for (const [style, points] of Object.entries(canvas.__fills ?? {})) {
      const rgba = style.startsWith('#') ? [...[1, 3, 5].map(k => parseInt(style.slice(k, k + 2), 16)), 1] : style.match(/[\d.]+/g).map(Number);
      if (rgba.slice(0, 3).every((v, k) => v === c[k]) && (rgba[3] ?? 1) >= 0.5) {
        return { alpha: rgba[3] ?? 1, triangles: Array.from({ length: points.length / 3 }, (_, k) => points.slice(3 * k, 3 * k + 3)) };
      }
    }
  }
  return null;
}, c);

const distance = (a, b) => Math.hypot(a[0] - b[0], a[1] - b[1]);
// The arrows of a three push as drawn in colour c: per leg, the shaft as stroked, the head's tip (its corner furthest
// from the shaft's start), the middle of its base and the base's width.
async function arrowsOf(page, c, structure) {
  const [drawn, filled] = await Promise.all([strokes(page, c), heads(page, c)]);
  if (!drawn || !filled || filled.triangles.length !== structure.legs.length) return null;
  const arrows = filled.triangles.map((corners, k) => {
    const start = drawn.points[2 * k], end = drawn.points[2 * k + 1];
    const tip = corners.reduce((best, at) => (distance(at, start) > distance(best, start) ? at : best));
    const [b1, b2] = corners.filter(at => at !== tip);
    return { start, end, tip, base: [(b1[0] + b2[0]) / 2, (b1[1] + b2[1]) / 2], wide: distance(b1, b2) };
  });
  return { ...drawn, alpha: filled.alpha, arrows };
}

async function openDesk(page, theme, [width, height], answer) {
  await mockPreviewAccount(page);
  await page.addInitScript(record);
  await page.addInitScript(theme => {
    localStorage.setItem('ab-theme-v2', theme);
    localStorage.setItem('ab-lang', 'zh');
    localStorage.setItem('ab-market-colors', 'us');
    localStorage.setItem('ab-symbol', 'NVDA');
    localStorage.setItem('ab-exchange', 'NASDAQ');
    localStorage.setItem('ab-interval-v2', '5m');
  }, theme);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未启用此服务。' } }));
  await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars } }));
  await page.route(/\/api\/price-action\/structures/, route => route.fulfill({ json: { plans: [], asOf: at(79), ...answer } }));
  await page.setViewportSize({ width, height });
  await page.goto(`${BASE}/desk`);
  await expect(page.locator('.workspace-shell').or(page.locator('button.login-bypass'))).toBeVisible();
  const bypass = page.locator('button.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.studio-price')).toContainText('279.5');
  await page.getByRole('button', { name: '形态', exact: true }).click();
}
const status = page => page.locator('.studio-chart-canvas p[role=status]');

for (const theme of ['light', 'dark']) {
  for (const size of [[1440, 900], [390, 844]]) {
    const where = `${theme} ${size.join('x')}`;
    test.describe(`交易台 形态 染色 ${where}`, () => {
      for (const [kind, shape] of Object.entries(SHAPES)) {
        test(`${kind} 的染色只在它的线之间`, async ({ page }) => {
          const [first] = COLORS[theme];
          await openDesk(page, theme, size, { structures: [shape] });
          await expect(status(page)).not.toHaveText('');
          await expect.poll(async () => (await scan(page, first, await polygonOf(page, first, shape))).inside).toBeGreaterThan(1000);
          const { inside, outside } = await scan(page, first, await polygonOf(page, first, shape));
          expect(outside).toBeLessThan(inside / 50);
        });
      }

      test('没有染色区的形态只画线，不染色', async ({ page }) => {
        const [first] = COLORS[theme];
        const { fill, ...bare } = SHAPES.three_push_up;
        await openDesk(page, theme, size, { structures: [bare] });
        await expect(status(page)).toHaveText('三推上涨');
        await expect.poll(async () => (await scan(page, first)).exact).toBeGreaterThan(40);
        expect((await scan(page, first)).count).toBeLessThan(1000);
      });

      for (const [kind, shape] of Object.entries(ARROWS)) {
        test(`${kind} 每推画一支箭头，箭头落在推上`, async ({ page }) => {
          const [first] = COLORS[theme];
          await openDesk(page, theme, size, { structures: [shape] });
          await expect(status(page)).toHaveText(NAMES[kind]);
          await expect.poll(async () => (await heads(page, first))?.triangles.length).toBe(shape.legs.length);
          const drawn = await arrowsOf(page, first, shape);
          const { arrows } = drawn;
          const place = await scaleOf(page, drawn);
          const ratio = await page.evaluate(() => devicePixelRatio);
          // One shaft 2 px wide per push and nothing else in its colour: no straight line from one push to the next.
          expect(drawn.points).toHaveLength(2 * shape.legs.length);
          expect(drawn.lineWidth / ratio).toBe(2);
          shape.legs.forEach((leg, k) => {
            const arrow = arrows[k];
            expect(distance(arrow.tip, place(leg.to)), `push ${k + 1}: tip on its anchor`).toBeLessThan(1.5 * ratio);
            expect(distance(arrow.start, place(leg.from)), `push ${k + 1}: shaft from the swing before`).toBeLessThan(1.5 * ratio);
            // The shaft stops at the head's base, and the head is the same size in CSS pixels at every width.
            expect(distance(arrow.end, arrow.base)).toBeLessThan(1);
            expect(distance(arrow.tip, arrow.base) / ratio).toBeCloseTo(12, 0);
            expect(arrow.wide / ratio).toBeCloseTo(10, 0);
          });
          for (let k = 0; k < drawn.points.length; k += 2) {
            const ends = [drawn.points[k], drawn.points[k + 1]].map(at => arrows.findIndex(arrow => distance(at, arrow.tip) < 3));
            expect(ends.every(at => at >= 0), 'a line from push to push').toBe(false);
          }
          const tint = await scan(page, first, await polygonOf(page, first, shape));
          expect(tint.inside).toBeGreaterThan(1000);
          expect(tint.outside).toBeLessThan(tint.inside / 50);
        });
      }

      test('已结束的三推，箭头更淡', async ({ page }) => {
        const [first] = COLORS[theme];
        await openDesk(page, theme, size, { structures: [{ ...ARROWS.three_push_down, ended: true }] });
        await expect(status(page)).toHaveText('三推下跌');
        await expect.poll(async () => (await heads(page, first))?.triangles.length).toBe(3);
        expect((await heads(page, first)).alpha).toBeCloseTo(0.55, 2);
        expect((await scan(page, first)).exact).toBe(0);
      });

      test('没有箭头字段的旧回答，三推仍画两条线', async ({ page }) => {
        const [first] = COLORS[theme];
        await openDesk(page, theme, size, { structures: [SHAPES.three_push_up] });
        await expect(status(page)).toHaveText('三推上涨');
        await expect.poll(async () => (await strokes(page, first))?.points.length).toBe(4);
        expect(await heads(page, first)).toBeNull();
      });

      test('一支箭头起点在已加载的K线之前，三推画两条线', async ({ page }) => {
        const [first] = COLORS[theme];
        const early = { ...ARROWS.three_push_up, legs: [{ from: p(-6, 226), to: p(52, 238) }, ...ARROWS.three_push_up.legs.slice(1)] };
        await openDesk(page, theme, size, { structures: [early] });
        await expect(status(page)).toHaveText('三推上涨');
        await expect.poll(async () => (await strokes(page, first))?.points.length).toBe(4);
        expect(await heads(page, first)).toBeNull();
      });

      test('两个形态的回答画两个，已结束的更淡', async ({ page }) => {
        const [first, second] = COLORS[theme];
        await openDesk(page, theme, size, { structures: [SHAPES.double_top, ended] });
        await expect(status(page)).toHaveText('双顶，双底');
        await expect.poll(async () => (await scan(page, second, await polygonOf(page, second, ended))).inside).toBeGreaterThan(1000);
        const alive = await scan(page, first, await polygonOf(page, first, SHAPES.double_top));
        const gone = await scan(page, second, await polygonOf(page, second, ended));
        expect(alive.inside).toBeGreaterThan(1000);
        expect(gone.opacity).toBeLessThan(alive.opacity);
        // The alive structure's lines and name are its full colour; the ended one's are lighter, so none is.
        expect(alive.exact).toBeGreaterThan(40);
        expect(gone.exact).toBe(0);
      });

      test('计划压在染色上，三个价位标签和形态名的底块不透色', async ({ page }) => {
        const [first] = COLORS[theme];
        // Lines from bar 60 to well past the right edge, so the tint reaches under the level labels; the last anchor
        // sits inside it, so the name is drawn over it too.
        const wide = { kind: 'double_top', anchors: [p(60, 262, 'high'), p(64, 230, 'low'), p(70, 252, 'high')], lines: [{ from: p(60, 262), to: p(160, 262) }, { from: p(60, 230), to: p(160, 230) }] };
        await openDesk(page, theme, size, { structures: [wide], plans: [{ side: 'long', entry: 246, stop: 236, target: 256 }] });
        await expect(status(page)).toContainText('目标位 256.00');
        const names = ['双顶', '突破位 246.00', '失效位 236.00', '目标位 256.00'];
        await expect.poll(() => page.evaluate(names => names.every(name => window.__texts.some(item => item.text === name)), names)).toBe(true);
        const boxes = await page.evaluate(names => names.map(name => window.__texts.findLast(item => item.text === name)), names);
        // Composite the chart canvases in page order, as they are seen, then look at each text box (1px in from its
        // edge) and a 6px ring around it.
        const seen = await page.locator('#chart canvas').evaluateAll((canvases, [boxes, c]) => {
          const shown = canvases.filter(canvas => canvas.clientWidth >= 100 && canvas.clientHeight >= 100);
          const width = shown[0].width, height = shown[0].height;
          const composite = document.createElement('canvas');
          Object.assign(composite, { width, height });
          const context = composite.getContext('2d');
          for (const canvas of shown) if (canvas.width === width && canvas.height === height) context.drawImage(canvas, 0, 0);
          const data = context.getImageData(0, 0, width, height).data;
          const probe = document.createElement('span');
          probe.style.color = 'var(--panel)';
          document.body.append(probe);
          const panel = getComputedStyle(probe).color.match(/\d+/g).slice(0, 3).map(Number);
          probe.remove();
          return boxes.map(box => {
            let translucent = 0, plain = 0, area = 0, ring = 0;
            for (let y = Math.max(0, Math.floor(box.top) - 6); y < Math.min(height, Math.ceil(box.bottom) + 6); y++) {
              for (let x = Math.max(0, Math.floor(box.left) - 6); x < Math.min(width, Math.ceil(box.right) + 6); x++) {
                const i = (y * width + x) * 4, alpha = data[i + 3];
                if (x >= box.left + 1 && x < box.right - 1 && y >= box.top + 1 && y < box.bottom - 1) {
                  area++;
                  if (alpha < 250) translucent++;
                  if ([0, 1, 2].every(k => Math.abs(data[i + k] - panel[k]) <= 3)) plain++;
                } else if ((x < box.left || x >= box.right || y < box.top || y >= box.bottom) && alpha >= 8 && alpha <= 102 && c.every((v, k) => Math.abs(data[i + k] - v) < 24)) ring++;
              }
            }
            return { text: box.text, translucent, plain: plain / area, ring };
          });
        }, [boxes, first]);
        for (const box of seen) {
          expect.soft(box.ring, `${box.text}: tint around it`).toBeGreaterThan(20);
          expect.soft(box.translucent, `${box.text}: translucent pixels in its patch`).toBe(0);
          expect.soft(box.plain, `${box.text}: share of its patch in the panel colour`).toBeGreaterThan(0.25);
        }
      });
    });
  }
}
