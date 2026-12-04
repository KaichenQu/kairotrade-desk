const { test, expect } = require('@playwright/test');
const fs = require('node:fs/promises');
const path = require('node:path');
const { mockAccount } = require('./helpers/account');
const { mockScan } = require('./helpers/scan-fixture');
const { mockStrategies } = require('./helpers/strategy-fixture');
const { mockPageData, PLAN } = require('./helpers/page-data');

// Proportion sweep: every page and overlay across the window sizes between the phone and the full desktop layouts,
// short windows included (864x534 is half a laptop screen). Each surface loads once and is resized through the sweep.
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const SHOTS = process.env.SCALE_SHOTS || 'test-results/scale';
// Widths sit on both sides of the app's breakpoints (760/768, 1000/1024, 1180, 1280, 1440). The short height, where
// proportions break first, gets every width; the taller two get a subset to keep the spec near two minutes on 4 workers.
const SIZES = [
  ...[700, 760, 768, 820, 864, 960, 1000, 1024, 1100, 1180, 1280, 1440, 1728].map(width => ({ width, height: 534 })),
  ...[700, 768, 864, 1000, 1180, 1440].map(width => ({ width, height: 700 })),
  ...[768, 1024, 1280, 1728].map(width => ({ width, height: 900 })),
  // Large and extra-large windows, where pages fill the main area (up to --page-cap) instead of a 1424 px column.
  { width: 1920, height: 1080 }, { width: 2560, height: 1440 },
];
// Browser zoom lays the page out in window / zoom CSS pixels: 80%, 110% and 125% of a half-screen, a 1280 and a 1440 window.
const ZOOMED = [[864, 534], [1280, 800], [1440, 900]].flatMap(([w, h]) => [0.8, 1.1, 1.25].map(z => ({ width: Math.round(w / z), height: Math.round(h / z) })));

// Daily bars between 124 and 243, the range the production desk showed.
const bars = Array.from({ length: 160 }, (_, i) => {
  const close = 128 + (110 * i) / 159 + Math.sin(i / 3) * 2;
  return { time: new Date(Date.parse('2026-04-01T00:00:00Z') + i * 86400000).toISOString(), open: close - 1.5, high: close + 3, low: close - 3, close, volume: 1e6 + (i % 17) * 5e4 };
});
const credits = { enabled: true, balance: 0, balanceUnits: 0, reservedUnits: 0, currency: 'CNY', unitsPerYuan: 100000000, freeModelRemaining: 0, freeQuestionsRemaining: 10, dailyFreeQuestionsLimit: 10, model: 'kairo-low' };
const billing = { packs: [{ id: 'wallet_cny_1000', label: '1000 Kits', amount: 1000, currency: 'CNY', pips: 100 }], payments: { configured: false, methods: [], adaptivePricing: false }, basic: { id: 'free', label: 'Basic', priceCny: 0, dailyFlash: 10 }, model: 'kairo-low', plans: [{ id: 'pro', label: 'Pro', priceCny: 50, period: 'month', dailyFlash: 100 }, { id: 'max', label: 'Max', priceCny: 200, period: 'month', dailyFlash: 200, dailyStrong: 20 }] };

async function setup(page, signedIn) {
  // Read the settled layout, not a drawer or sheet mid-slide.
  await page.emulateMedia({ reducedMotion: 'reduce' });
  page.on('pageerror', error => (page.errors ||= []).push(error.message));
  await page.addInitScript(() => {
    localStorage.setItem('ab-theme-v2', 'light');
    localStorage.setItem('ab-lang', 'zh');
    localStorage.setItem('ab-engine', 'false');
    localStorage.setItem('ab-symbol', 'NVDA');
    localStorage.setItem('ab-exchange', 'NASDAQ');
    localStorage.setItem('ab-interval-v2', '1d');
  });
  await page.context().route('**/*', route => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
  await mockAccount(page, { signedIn });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'No live API in the scale sweep' } }));
  await page.route(/\/api\/bars(?:\?|$)/, route => route.fulfill({ json: { bars } }));
  await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { configured: true, provider: 'kairo-low', model: 'kairo-low', agents: [], connections: [], checkedAt: '2026-10-17T12:00:00Z' } }));
  if (signedIn) {
    await page.route('**/api/credits', route => route.fulfill({ json: credits }));
    await page.route('**/api/packs', route => route.fulfill({ json: billing }));
    await mockScan(page);
    await mockStrategies(page);
  }
}

async function open(page, url) {
  await page.goto(BASE + url);
  const bypass = page.locator('.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.workspace-shell')).toBeVisible();
  await page.waitForLoadState('networkidle');
  await page.evaluate(() => document.fonts.ready);
}

// Runs in the page against the rendered CSS. Every check reads the page at scroll top.
function inspect({ chart, fold = false, float = false }) {
  const vw = innerWidth, vh = innerHeight;
  const problems = [];
  const hiddenText = el => { for (let p = el; p && p !== document.body; p = p.parentElement) if (getComputedStyle(p).clipPath === 'inset(50%)') return true; return false; };
  const shown = el => el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }) && !el.closest('[inert],[aria-hidden="true"],.ui-visually-hidden') && !hiddenText(el);
  const label = el => {
    const text = (el.getAttribute('aria-label') || el.textContent || el.getAttribute('placeholder') || '').trim().replace(/\s+/g, ' ').slice(0, 30);
    return el.tagName.toLowerCase() + [...el.classList].slice(0, 2).map(c => '.' + c).join('') + (text ? ' (' + text + ')' : '');
  };
  const scrollsY = (el, style) => /auto|scroll/.test(style.overflowY) && el.scrollHeight > el.clientHeight + 1;
  const scrollsX = (el, style) => /auto|scroll/.test(style.overflowX) && el.scrollWidth > el.clientWidth + 1;
  // A wide, short window (a landscape laptop half, browser zoom): the chart and the rail take the room a phone gives chrome.
  const short = vw >= 681 && vh <= 660;
  // The foldables sweep (fold) also visits /login, which has no shell and so no rail.
  if (short && (!fold || document.querySelector('.workspace-shell'))) {
    const tabbar = document.querySelector('.workspace-tabbar');
    if (tabbar && tabbar.checkVisibility()) problems.push('floating tab bar in a short window');
    const rail = document.querySelector('.workspace-sidebar');
    if (!rail || !rail.checkVisibility() || rail.getBoundingClientRect().width < 40) problems.push('no navigation rail in a short window');
  }
  const root = document.scrollingElement;
  // With a modal open the page behind it is inert to the user, so only the top modal is read.
  const modals = [...document.querySelectorAll('dialog:modal,[aria-modal="true"]')].filter(el => el.checkVisibility());
  const scope = modals.at(-1) || document.body;
  if (root.scrollWidth > vw + 1) problems.push('page scrolls sideways: ' + root.scrollWidth + ' > ' + vw);

  // A control or heading is cut when part of it sits past an edge that its clipping ancestors cannot scroll to.
  const cut = el => {
    const r = el.getBoundingClientRect();
    if (r.width < 1 || r.height < 1) return null;
    // v is the part of el still on screen; an inner scroller trims it, so an outer clip only cuts what the scroller shows.
    const v = { left: r.left, top: r.top, right: r.right, bottom: r.bottom };
    let canDown = root.scrollHeight > root.clientHeight + 1 && getComputedStyle(root).overflowY !== 'hidden', canRight = false;
    // Top-layer elements escape every ancestor clip; a fixed element escapes all but a containing block's.
    let fixed = getComputedStyle(el).position === 'fixed';
    for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) {
      if (el.matches(':modal,:popover-open')) break;
      const s = getComputedStyle(p);
      const paint = /\b(paint|strict|content)\b/.test(s.contain);
      if (p.matches(':modal,:popover-open')) fixed = false;
      const block = paint || s.transform !== 'none' || s.filter !== 'none' || /transform/.test(s.willChange);
      if (fixed && !block) { if (s.position === 'fixed') fixed = true; continue; }
      if (fixed && block) fixed = false;
      if (s.position === 'fixed') fixed = true;
      const x = paint || s.overflowX !== 'visible', y = paint || s.overflowY !== 'visible';
      if (!x && !y) continue;
      const b = p.getBoundingClientRect();
      const box = { left: b.left + p.clientLeft, top: b.top + p.clientTop, right: b.left + p.clientLeft + p.clientWidth, bottom: b.top + p.clientTop + p.clientHeight };
      // Wholly outside a clip is hidden on purpose (collapsed panels, carousels, content scrolled out); partly outside is a cut.
      if (v.right <= box.left || v.left >= box.right || v.bottom <= box.top || v.top >= box.bottom) return null;
      const sy = scrollsY(p, s), sx = scrollsX(p, s) || p.getAttribute('data-clip-ok') === 'x';
      if (y && v.top < box.top - 1) return 'top cut by ' + label(p);
      if (y && !sy && v.bottom > box.bottom + 1) return 'bottom cut by ' + label(p);
      if (x && v.left < box.left - 1) return 'left cut by ' + label(p);
      if (x && !sx && v.right > box.right + 1) return 'right cut by ' + label(p);
      if (y) { v.top = Math.max(v.top, box.top); v.bottom = Math.min(v.bottom, box.bottom); }
      if (x) { v.left = Math.max(v.left, box.left); v.right = Math.min(v.right, box.right); }
      canDown ||= sy; canRight ||= sx;
    }
    if (v.top < -1) return 'above the viewport';
    if (v.left < -1) return 'left of the viewport';
    if (v.right > vw + 1 && !canRight) return 'right of the viewport';
    if (v.bottom > vh + 1 && !canDown && v.top < vh) return 'below the viewport with nothing to scroll';
    return null;
  };
  // Covered: the centre of a control or heading lies under a floating bar that no scroller can move it out from under.
  const covered = el => {
    const r = el.getBoundingClientRect();
    const x = (r.left + r.right) / 2, y = (r.top + r.bottom) / 2;
    if (x < 0 || y < 0 || x > vw || y > vh) return null;
    const top = document.elementFromPoint(x, y);
    if (!top || el.contains(top) || top.contains(el)) return null;
    const bar = top.closest('[data-overlay-ok],.workspace-tabbar');
    if (!bar || bar.contains(el) || getComputedStyle(bar).position !== 'fixed') return null;
    const need = y - bar.getBoundingClientRect().top;
    for (let p = el.parentElement; p; p = p.parentElement) {
      const s = getComputedStyle(p);
      if (p === document.scrollingElement || /auto|scroll/.test(s.overflowY)) if (p.scrollHeight - p.clientHeight - p.scrollTop >= need) return null;
    }
    return 'covered by ' + label(bar);
  };
  for (const el of scope.querySelectorAll('h1,h2,h3,h4,h5,h6,[role="heading"],button,input,select,textarea,[role="tab"],a.ui-button')) {
    if (!shown(el)) continue;
    const why = cut(el) || covered(el);
    if (why) problems.push(label(el) + ' ' + why);
  }

  for (const dialog of document.querySelectorAll('dialog[open],[role="dialog"],[role="alertdialog"]')) {
    if (!shown(dialog)) continue;
    const r = dialog.getBoundingClientRect();
    if (r.top < -1 || r.left < -1 || r.bottom > vh + 1 || r.right > vw + 1)
      problems.push('dialog ' + label(dialog) + ' exceeds the viewport: ' + [r.left, r.top, r.right, r.bottom].map(Math.round).join(','));
    const id = dialog.getAttribute('aria-labelledby');
    const heading = (id && document.getElementById(id)) || dialog.querySelector('h1,h2,h3,[role="heading"]');
    if (heading && shown(heading)) {
      const h = heading.getBoundingClientRect();
      if (h.top < Math.max(0, r.top) - 1 || h.bottom > Math.min(vh, r.bottom) + 1) problems.push('dialog header ' + label(heading) + ' not visible');
    }
  }

  // Sibling panels: in-flow children of one parent that overlap each other.
  for (const parent of scope.querySelectorAll('*')) {
    const kids = [...parent.children].filter(c => {
      if (c.hasAttribute('data-overlay-ok')) return false;
      const s = getComputedStyle(c);
      if (/absolute|fixed/.test(s.position) || s.display === 'contents' || s.display.startsWith('inline') || !shown(c)) return false;
      // In the foldables sweep (fold) /plan's colgroup columns are boxes that span the table's rows, not panels.
      if (fold && s.display.startsWith('table-column')) return false;
      const r = c.getBoundingClientRect();
      return r.width >= 40 && r.height >= 24;
    });
    if (kids.length < 2 || kids.length > 40) continue;
    const rects = kids.map(c => c.getBoundingClientRect());
    for (let i = 0; i < kids.length; i++) for (let j = i + 1; j < kids.length; j++) {
      const w = Math.min(rects[i].right, rects[j].right) - Math.max(rects[i].left, rects[j].left);
      const h = Math.min(rects[i].bottom, rects[j].bottom) - Math.max(rects[i].top, rects[j].top);
      if (w > 2 && h > 2) problems.push('panels overlap ' + Math.round(w) + 'x' + Math.round(h) + ': ' + label(kids[i]) + ' / ' + label(kids[j]));
    }
  }

  // A text run cut down to under three visible characters.
  for (const el of scope.querySelectorAll('*')) {
    const text = [...el.childNodes].filter(n => n.nodeType === Node.TEXT_NODE).map(n => n.textContent).join('').trim();
    if ([...text].length < 3 || !shown(el) || el.scrollWidth <= el.clientWidth + 1 || el.clientWidth === 0) continue;
    const s = getComputedStyle(el);
    if (s.textOverflow !== 'ellipsis' && s.overflowX === 'visible') continue;
    const visible = [...text].length * el.clientWidth / el.scrollWidth;
    if (visible < 3) problems.push('text cut to ' + visible.toFixed(1) + ' characters: ' + label(el));
  }

  if (chart) {
    const frame = document.querySelector('.studio-chart-canvas');
    const canvas = frame && [...frame.querySelectorAll('canvas')].reduce((a, c) => (c.getBoundingClientRect().height > (a?.getBoundingClientRect().height || 0) ? c : a), null);
    const studio = document.querySelector('.chart-studio');
    if (!canvas) problems.push('chart plot missing');
    else {
      const p = canvas.getBoundingClientRect(), f = studio.getBoundingClientRect();
      chart.plot = { width: Math.round(p.width), height: Math.round(p.height), frameWidth: Math.round(f.width), frameHeight: Math.round(f.height) };
      if (p.height < 0.45 * f.height || p.width < 0.5 * f.width || p.height < 180)
        problems.push('chart plot ' + Math.round(p.width) + 'x' + Math.round(p.height) + ' in a ' + Math.round(f.width) + 'x' + Math.round(f.height) + ' frame');
      // Candles drawn under the floating headline, view tools or view switch are hidden from the trader. Candle pixels are
      // saturated red or green; the volume bars are grey and the EMA (#ab8900) fails both ratios.
      const ctx = canvas.getContext('2d');
      const k = canvas.width / p.width;
      for (const over of document.querySelectorAll('.studio-overlay-head .studio-heading > *, .studio-zoom, .instrumentbar')) {
        const o = over.getBoundingClientRect();
        const left = Math.max(o.left, p.left), right = Math.min(o.right, p.right), top = Math.max(o.top, p.top), bottom = Math.min(o.bottom, p.bottom);
        if (right - left < 2 || bottom - top < 2 || !over.checkVisibility()) continue;
        const data = ctx.getImageData(Math.round((left - p.left) * k), Math.round((top - p.top) * k), Math.round((right - left) * k), Math.round((bottom - top) * k)).data;
        let hits = 0;
        for (let i = 0; i < data.length; i += 4) {
          const [r, g, b, a] = [data[i], data[i + 1], data[i + 2], data[i + 3]];
          if (a > 100 && ((r > g * 1.6 && r > b * 1.6) || (g > r * 1.2 && g > b * 1.1))) hits++;
        }
        if (hits > 20 * k * k) problems.push('candles under ' + label(over) + ' (' + Math.round(hits / k / k) + ' px)');
      }
      // Squeezed candles: the fixture's last 90 bars trend through their whole range, so their pixels should span a
      // sane share of the price pane (the plot above the time axis).
      const all = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
      let first = -1, last = -1;
      for (let row = 0; row < canvas.height; row++) for (let col = 0; col < canvas.width; col += 2) {
        const i = (row * canvas.width + col) * 4, [r, g, b, a] = [all[i], all[i + 1], all[i + 2], all[i + 3]];
        if (a > 100 && ((r > g * 1.6 && r > b * 1.6) || (g > r * 1.2 && g > b * 1.1))) { if (first < 0) first = row; last = row; break; }
      }
      const span = first < 0 ? 0 : (last - first) / canvas.height;
      chart.span = +span.toFixed(2);
      if (span < (short ? 0.5 : 0.35)) problems.push('candles squeezed into ' + Math.round(span * 100) + '% of the pane');
      if (short && p.height < 0.5 * vh) problems.push('plot ' + Math.round(p.height) + ' px is under half the ' + vh + ' px window');
      // The volume bars (#c7c7cc grey) stay readable: the tallest at least 16 px.
      let vTop = -1, vBottom = -1;
      for (let row = 0; row < canvas.height; row++) for (let col = 0; col < canvas.width; col += 2) {
        const i = (row * canvas.width + col) * 4, [r, g, b, a] = [all[i], all[i + 1], all[i + 2], all[i + 3]];
        if (a > 100 && Math.abs(r - g) < 12 && Math.abs(g - b) < 12 && r > 150 && r < 235) { if (vTop < 0) vTop = row; vBottom = row; break; }
      }
      chart.volume = vTop < 0 ? 0 : Math.round((vBottom - vTop) / k);
      // Volume on and no grey bars found is a failure too, not a pass.
      if (document.querySelector('.studio-volume-button')?.getAttribute('aria-pressed') === 'true' && vTop < 0) problems.push('no volume bars drawn');
      else if (vTop >= 0 && chart.volume < 15.5) problems.push('volume bars ' + chart.volume + ' px tall');
      // In a short window nothing floats across the series: count candle and volume (#c7c7cc grey) pixels under each bar.
      // float: the same rule where a half-folded layout promises it (a book posture's chart segment).
      if (short || float) for (const over of document.querySelectorAll('.studio-toolbar, .studio-zoom, .studio-draw, .instrumentbar, .studio-chart-footer')) {
        const o = over.getBoundingClientRect();
        const left = Math.max(o.left, p.left), right = Math.min(o.right, p.right), top = Math.max(o.top, p.top), bottom = Math.min(o.bottom, p.bottom);
        if (right - left < 2 || bottom - top < 2 || !over.checkVisibility()) continue;
        const data = ctx.getImageData(Math.round((left - p.left) * k), Math.round((top - p.top) * k), Math.round((right - left) * k), Math.round((bottom - top) * k)).data;
        let hits = 0;
        for (let i = 0; i < data.length; i += 4) {
          const [r, g, b, a] = [data[i], data[i + 1], data[i + 2], data[i + 3]];
          const candle = (r > g * 1.6 && r > b * 1.6) || (g > r * 1.2 && g > b * 1.1);
          const volume = Math.abs(r - g) < 12 && Math.abs(g - b) < 12 && r > 150 && r < 235;
          if (a > 100 && (candle || volume)) hits++;
        }
        if (hits > 20 * k * k) problems.push(label(over) + ' floats over ' + Math.round(hits / k / k) + ' px of candles or volume');
      }
      // The drawing strip: every tool inside the plot frame and not clipped by the strip, or folded behind one button.
      const strip = document.querySelector('.studio-draw-tools');
      const frameBox = frame.getBoundingClientRect();
      if (strip && strip.checkVisibility()) {
        const sb = strip.getBoundingClientRect();
        for (const tool of strip.querySelectorAll('button')) {
          const t = tool.getBoundingClientRect();
          if (t.top < frameBox.top - 1 || t.bottom > frameBox.bottom + 1 || t.top < sb.top - 1 || t.bottom > sb.bottom + 1) { problems.push('drawing tool ' + label(tool) + ' cut'); break; }
        }
      }
    }
  }
  return problems;
}

async function settle(page) {
  await page.evaluate(async () => {
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    for (const el of document.querySelectorAll('*')) { if (el.scrollTop) el.scrollTop = 0; if (el.scrollLeft) el.scrollLeft = 0; }
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });
}

async function sweep(page, name, { reopen, chart = false, sizes = SIZES } = {}, failures = []) {
  // Only errors thrown while resizing count; a load-time error (Vite re-optimising deps on a cold start) is not layout.
  page.errors = [];
  for (const size of sizes) {
    await page.setViewportSize(size);
    await settle(page);
    if (reopen) await reopen(page);
    await settle(page);
    const problems = await page.evaluate(inspect, { chart: chart ? {} : null });
    if (process.env.SCALE_DUMP) { await fs.mkdir(SHOTS, { recursive: true }); await page.screenshot({ path: path.join(SHOTS, 'dump-' + name + '-' + size.width + 'x' + size.height + '.png') }); }
    if (!problems.length) continue;
    const key = name + '-' + size.width + 'x' + size.height;
    failures.push(key + ': ' + [...new Set(problems)].join(' | '));
    await fs.mkdir(SHOTS, { recursive: true });
    await fs.appendFile(path.join(SHOTS, 'findings.jsonl'), JSON.stringify({ surface: name, size: size.width + 'x' + size.height, problems: [...new Set(problems)] }) + '\n');
    await fs.mkdir(SHOTS, { recursive: true });
    await page.screenshot({ path: path.join(SHOTS, key.replace(/[\/\\:*?"<>| ]+/g, '_') + '.png'), animations: 'disabled' });
  }
  if (page.errors?.length) failures.push(name + ': page errors: ' + page.errors.join(' | '));
  return failures;
}

const pages = [['市场', '/'], ['交易台', '/desk'], ['研究观察', '/watch'], ['策略', '/strategies'], ['研究', '/research'], ['交易计划', '/plan'], ['交易复盘', '/journal'], ['连接中心', '/connections']];
const SECTIONS = ['外观', '语言', '账户', '模型', '数据源', '数据', '关于'];

// Every finite animation and transition has finished, then two frames have painted.
async function settledMotion(page) {
  await page.evaluate(async () => {
    await Promise.all(document.getAnimations().filter(a => a.effect?.getComputedTiming().iterations !== Infinity).map(a => a.finished.catch(() => {})));
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });
}

async function openSettings(page) {
  const dialog = page.getByRole('dialog', { name: '设置', exact: true });
  if (await dialog.isVisible()) return dialog;
  const trigger = page.getByRole('button', { name: '设置', exact: true });
  if (!(await trigger.isVisible())) await page.locator('.workspace-tabbar').getByRole('button', { name: '更多' }).click();
  await trigger.click();
  await expect(dialog).toBeVisible();
  return dialog;
}

for (const signedIn of [false, true]) test.describe('page scale ' + (signedIn ? 'signed in' : 'guest'), () => {
  test.describe.configure({ timeout: 180000 });
  const who = signedIn ? 'in' : 'out';
  test.beforeEach(async ({ page }) => setup(page, signedIn));
  for (const [title, url] of pages) test(title + ' ' + url, async ({ page }) => {
    await open(page, url);
    const failures = url === '/' || url === '/desk' ? await sweep(page, who + '-' + title + '-zoom', { chart: url === '/desk', sizes: ZOOMED }) : [];
    await sweep(page, who + '-' + title, { chart: url === '/desk' }, failures);
    if (url === '/desk') {
      // A style change (volume off and on, theme) re-applies the price axis margins; the short-window clearance must survive it.
      // The window stays at 864x534 throughout, so no resize re-fits the axis behind the check's back.
      await page.setViewportSize({ width: 864, height: 534 });
      await settle(page);
      const volume = page.getByRole('button', { name: '成交量', exact: true });
      for (let i = 0; i < 2; i++) await volume.click();
      await page.getByRole('button', { name: '走势', exact: true }).click();
      await page.getByRole('button', { name: 'K线', exact: true }).click();
      await sweep(page, who + '-' + title + '-restyled', { chart: true, sizes: [{ width: 864, height: 534 }] }, failures);
    }
    expect(failures).toEqual([]);
  });
  test('设置', async ({ page }) => {
    await open(page, '/research');
    const dialog = await openSettings(page);
    const sections = await dialog.locator('.settings-navigation').getByRole('button').allInnerTexts();
    expect(sections.map(s => s.trim())).toEqual(expect.arrayContaining(['外观', '账户']));
    const failures = [];
    for (const section of sections.map(s => s.trim())) {
      await sweep(page, who + '-设置-' + section, { reopen: async () => {
        const d = await openSettings(page);
        const nav = d.locator('.settings-navigation').getByRole('button', { name: section, exact: true });
        if (await nav.isVisible()) await nav.click();
      } }, failures);
    }
    expect(failures).toEqual([]);
  });
  test('自选列表', async ({ page }) => {
    await open(page, '/desk');
    expect(await sweep(page, who + '-自选列表', { reopen: async () => {
      const drawer = page.getByRole('dialog', { name: '自选列表', exact: true }).and(page.locator('dialog[open]:not([inert])'));
      if (!(await drawer.isVisible())) await page.getByRole('button', { name: '选择标的', exact: true }).click();
      await expect(drawer).toBeVisible();
    } })).toEqual([]);
  });
  test('命令面板', async ({ page }) => {
    await open(page, '/research');
    expect(await sweep(page, who + '-命令面板', { reopen: async () => {
      const palette = page.getByRole('dialog').filter({ has: page.getByRole('combobox') });
      if (!(await palette.isVisible())) await page.keyboard.press('ControlOrMeta+k');
      await expect(palette).toBeVisible();
    } })).toEqual([]);
  });
  // In a short window the drawing strip either fits its pane or folds behind one button; every tool stays reachable.
  test('画线工具 short window', async ({ page }) => {
    await open(page, '/desk');
    // The strip mounts with the chart, after the shell; the fold check below reads it, so wait until it exists.
    await expect(page.locator('.studio-draw')).toBeVisible();
    for (const [width, height] of [[864, 534], [700, 534], [1024, 534], [1280, 534], [785, 485], [691, 427], [1024, 640]]) {
      await page.setViewportSize({ width, height });
      await settle(page);
      const toggle = page.locator('.studio-draw-toggle');
      if (await toggle.isVisible()) {
        if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
      }
      const tools = page.getByRole('group', { name: '画线工具', exact: true }).getByRole('button');
      await expect(tools).toHaveCount(10);
      const pane = await page.locator('.studio-chart-canvas').boundingBox();
      for (const box of await tools.evaluateAll(els => els.map(el => { const r = el.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, hit: el.contains(document.elementFromPoint((r.left + r.right) / 2, (r.top + r.bottom) / 2)) }; })))
        expect({ size: width + 'x' + height, inside: box.top >= pane.y - 1 && box.bottom <= pane.y + pane.height + 1 && box.right <= pane.x + pane.width + 1, hit: box.hit }).toEqual({ size: width + 'x' + height, inside: true, hit: true });
      if (await toggle.isVisible()) await toggle.click();
    }
  });
  // In a short window the overlay legend shares its line with the source line; five overlays stop before it.
  for (const lang of ['zh', 'en']) test('五个主图指标 short window ' + lang, async ({ page }) => {
    await page.addInitScript(lang => { localStorage.setItem('ab-lang', lang); localStorage.setItem('kairo-chart-indicators-v1', '[]'); }, lang);
    await page.setViewportSize({ width: 864, height: 534 });
    await open(page, '/desk');
    await page.getByRole('button', { name: lang === 'zh' ? '指标' : 'Indicators', exact: true }).click();
    const dialog = page.getByRole('dialog');
    const names = lang === 'zh'
      ? ['添加 简单移动平均', '添加 指数移动平均', '添加 加权移动平均', '添加 布林带', '添加 简单移动平均']
      : ['Add Simple moving average', 'Add Exponential moving average', 'Add Weighted moving average', 'Add Bollinger bands', 'Add Simple moving average'];
    for (const name of names) {
      const tab = dialog.locator('#im-library-tab');
      if (await tab.count() && (await tab.getAttribute('aria-selected')) !== 'true') await tab.click();
      await dialog.getByRole('button', { name, exact: true }).click();
    }
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(page.locator('.studio-overlay-legend .studio-overlay-label')).toHaveCount(5);
    await settle(page);
    const [legend, footer] = await Promise.all(['.studio-overlay-legend', '.studio-chart-footer'].map(selector => page.locator(selector).boundingBox()));
    expect(legend.x + legend.width).toBeLessThanOrEqual(footer.x);
    // Bollinger bands widen the price range past the candles, so the candle-span floor does not apply to this set.
    const failures = await sweep(page, 'legend-' + lang, { chart: true, sizes: [{ width: 864, height: 534 }] });
    expect(failures.filter(failure => !failure.includes('candles squeezed'))).toEqual([]);
  });
  // 形态 on in a short window: its capsule floats over the plot beside the one-line legend and the tool row under it.
  for (const lang of ['zh', 'en']) test('形态 short window ' + lang, async ({ page }) => {
    await page.addInitScript(lang => localStorage.setItem('ab-lang', lang), lang);
    // A double bottom on the last 40 bars with a pending long plan just above the last close.
    const at = i => ({ time: Date.parse(bars[i].time) / 1000, price: bars[i].low });
    const structure = { kind: 'double_bottom', anchors: [{ ...at(120), side: 'low' }, { time: Date.parse(bars[135].time) / 1000, price: bars[135].high, side: 'high' }, { ...at(150), side: 'low' }], lines: [{ from: at(120), to: at(150) }] };
    const plans = [{ side: 'long', entry: 246, stop: 226, target: 266 }];
    await page.route(/\/api\/price-action\/structures/, route => route.fulfill({ json: { structures: [structure], plans, asOf: Date.parse(bars[bars.length - 1].time) / 1000, recheckAt: null } }));
    await page.setViewportSize({ width: 864, height: 534 });
    await open(page, '/desk');
    const toggle = page.getByRole('button', { name: lang === 'zh' ? '形态' : 'Patterns', exact: true });
    await toggle.click();
    await expect(page.locator('.studio-chart-canvas p[role=status]')).toContainText(lang === 'zh' ? '突破位' : 'Breakout');
    await settle(page);
    const pane = await page.locator('.studio-chart-frame').boundingBox();
    for (const button of [toggle, page.getByRole('button', { name: lang === 'zh' ? '空头' : 'Short side', exact: true })]) {
      const box = await button.boundingBox();
      expect(box.x, lang).toBeGreaterThanOrEqual(pane.x);
      expect(box.y, lang).toBeGreaterThanOrEqual(pane.y);
      expect(box.x + box.width, lang).toBeLessThanOrEqual(pane.x + pane.width);
      expect(box.y + box.height, lang).toBeLessThanOrEqual(pane.y + pane.height);
      // Hit-testable: the point a pointer lands on is the button itself, not a layer drawn over it.
      expect(await button.evaluate(el => { const r = el.getBoundingClientRect(); return el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)); }), lang).toBe(true);
    }
    const legend = page.locator('.studio-overlay-legend');
    await expect(legend).toBeVisible();
    const [legendBox, footer] = await Promise.all([legend.boundingBox(), page.locator('.studio-chart-footer').boundingBox()]);
    expect(legendBox.x + legendBox.width).toBeLessThanOrEqual(footer.x);
    // The plan levels' labels stay out of the band the headline, legend and source line float over: no red or green
    // canvas pixel under the source line, where the highest level's label would otherwise sit. The bottom 2 px are left
    // out: the highest dashed line itself sits at its price on the band's edge, as a candle's high may.
    const under = await page.locator('#chart canvas').evaluateAll((canvases, box) => canvases.reduce((count, canvas) => {
      const context = canvas.getContext('2d'), rect = canvas.getBoundingClientRect(), k = canvas.width / rect.width;
      const left = Math.max(box.x, rect.left), right = Math.min(box.x + box.width, rect.right), top = Math.max(box.y, rect.top), bottom = Math.min(box.y + box.height, rect.bottom);
      if (!context || rect.width < 100 || right - left < 1 || bottom - top < 1) return count;
      const data = context.getImageData(Math.round((left - rect.left) * k), Math.round((top - rect.top) * k), Math.round((right - left) * k), Math.round((bottom - top) * k)).data;
      for (let i = 0; i < data.length; i += 4) if (data[i + 3] > 100 && ((data[i] > data[i + 1] * 1.6 && data[i] > data[i + 2] * 1.6) || (data[i + 1] > data[i] * 1.2 && data[i + 1] > data[i + 2] * 1.1))) count++;
      return count;
    }, 0), { ...footer, height: footer.height - 2 });
    expect(under, lang + ': level label pixels under the source line').toBeLessThan(20);
    // The price axis takes in every plan level (the structure layer's autoscaleInfo), so a target well above the close
    // widens the range past the candles, as Bollinger bands do in the five-overlay test: the candle-span floor does not apply.
    const failures = await sweep(page, 'patterns-' + lang, { chart: true, sizes: [{ width: 864, height: 534 }] });
    expect(failures.filter(failure => !failure.includes('candles squeezed'))).toEqual([]);
  });
  // The collapsed rail is the short window's navigation; Tab reaches every one of its links.
  test('导航键盘 short window', async ({ page }) => {
    await page.setViewportSize({ width: 864, height: 534 });
    await open(page, '/research');
    const hrefs = await page.locator('.workspace-sidebar a[href]:visible').evaluateAll(els => els.map(el => el.getAttribute('href')));
    expect(hrefs.length).toBeGreaterThan(3);
    const reached = new Set();
    for (let i = 0; i < 80 && reached.size < hrefs.length; i++) {
      await page.keyboard.press('Tab');
      const href = await page.evaluate(() => document.activeElement?.closest('.workspace-sidebar a[href]')?.getAttribute('href'));
      if (href) reached.add(href);
    }
    expect([...reached].sort()).toEqual([...new Set(hrefs)].sort());
  });
  if (signedIn) test('订阅', async ({ page }) => {
    await open(page, '/research');
    expect(await sweep(page, who + '-订阅', { reopen: async () => {
      const dialog = page.getByRole('dialog', { name: '订阅', exact: true });
      if (!(await dialog.isVisible())) await page.locator('.credits-badge').click();
      await expect(dialog).toBeVisible();
    } })).toEqual([]);
  });
});

// Page width at large windows (1920x1080, 2560x1440). Workspace and collection pages use at least 90% of the main area;
// reading pages keep their measure and sit centred (left and right blank within 24 px). At every size from 768 no
// collection card is wider than 560 px.
const PAGE_CAP = 1920, TABLE_MAX = 1280, CARD_MAX = 560;
// Expanded sidebar first, then the two laptop sizes with it collapsed (the page reloads once in between).
const BOUND_SIZES = [
  { width: 768, height: 1024 }, { width: 1280, height: 800 }, { width: 1440, height: 900 }, { width: 1920, height: 1080 },
  { width: 2560, height: 1440 }, { width: 3440, height: 1440 },
  { width: 1512, height: 982, collapsed: true }, { width: 1728, height: 1117, collapsed: true },
];
// Reading pages name their text column and its measure; the rest fill the frame.
const PAGE_KINDS = [
  ['workspace', '/'], ['workspace', '/?tab=sectors'], ['workspace', '/?tab=screener'], ['workspace', '/watch'],
  ['workspace', '/watch?tab=disclosures'], ['workspace', '/strategies/c41-core-v2'], ['workspace', '/plan', { plan: true }],
  ['workspace', '/journal?tab=notes'], ['workspace', '/journal?tab=notes', { stats: false }],
  ['collection', '/connections'], ['collection', '/strategies'], ['collection', '/strategies/scan'],
  ['reading', '/research', { column: '.rw-home-solo', measure: 760 }], ['reading', '/methods/price-action', { column: '.pa-method-grid', measure: 760 }],
  ['reading', '/journal', { column: '.journal-workspace', measure: 912 }], ['reading', '/journal', { column: '.journal-workspace', measure: 912, stats: false }],
];
const CARDS = '.bc-card, .strategy-lead, .aw-card, .sector-map-tile, .rw-connection, .scan-page > .scan-list + .ui-section';
const ROWS = 'table, [role="table"], [role="grid"], li, [role="listitem"], .ui-list-row, .scan-row, .journal-record-list > *';

// The page body is everything under the route frame except the page header row (title, tabs, actions). Its span is the
// union of text glyph runs, controls and media, and boxed elements (background, border or shadow) narrower than the frame.
function measureBody({ column, cards, rows }) {
  const HEAD = '.ui-page-header, .ui-page-tabs, .ui-page-actions, .mh-actions';
  const main = document.querySelector('.workspace-content');
  const mainLeft = main.getBoundingClientRect().left + main.clientLeft, mainRight = mainLeft + main.clientWidth;
  const frame = document.querySelector('.route-view');
  const frameWidth = frame.getBoundingClientRect().width;
  const shown = el => !el.closest('dialog,[aria-hidden="true"],.ui-visually-hidden,' + HEAD) && el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true });
  let left = Infinity, right = -Infinity;
  const take = r => {
    if (r.width < 1 || r.height < 1) return;
    left = Math.min(left, Math.max(r.left, mainLeft));
    right = Math.max(right, Math.min(r.right, mainRight));
  };
  const range = document.createRange();
  for (const el of frame.querySelectorAll('*')) {
    if (!shown(el)) continue;
    const s = getComputedStyle(el);
    if (s.position === 'fixed') continue;
    for (const node of el.childNodes) if (node.nodeType === Node.TEXT_NODE && node.textContent.trim()) { range.selectNodeContents(node); take(range.getBoundingClientRect()); }
    const r = el.getBoundingClientRect();
    const boxed = s.backgroundColor !== 'rgba(0, 0, 0, 0)' || s.boxShadow !== 'none' || parseFloat(s.borderTopWidth) + parseFloat(s.borderBottomWidth) > 0;
    // An inspector is a column even when it holds one short line (statistics that failed to load).
    if (el.matches('img,svg,canvas,video,iframe,input,button,select,textarea,.ui-inspector') || (boxed && r.width < frameWidth - 1)) take(r);
  }
  const widest = (selector, keep = () => true) => [...frame.querySelectorAll(selector)].filter(el => shown(el) && keep(el))
    .map(el => ({ el: el.tagName.toLowerCase() + (el.classList[0] ? '.' + el.classList[0] : ''), width: Math.round(el.getBoundingClientRect().width) }))
    .sort((a, b) => b.width - a.width)[0] || null;
  // A broker card below 1024 is a row inside its group panel (no backplate shadow), not a card.
  const card = widest(cards, el => !el.matches('.bc-card') || getComputedStyle(el.querySelector('.ui-card-backplate') || el).boxShadow !== 'none');
  const col = column && document.querySelector(column);
  const colStyle = col && getComputedStyle(col);
  return {
    main: main.clientWidth, gutter: parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--space-gutter')),
    left: Math.round(left - mainLeft), right: Math.round(mainRight - right),
    table: widest(rows), card, stat: widest('.ui-stat'),
    column: col ? Math.round(col.clientWidth - parseFloat(colStyle.paddingLeft) - parseFloat(colStyle.paddingRight)) : null,
  };
}

async function preparePage(page, options) {
  await expect(page.locator('.route-view')).toBeVisible();
  await expect(page.locator('.route-view [aria-busy="true"]')).toHaveCount(0);
  if (!options.plan) return;
  const text = page.getByRole('textbox', { name: '计划文本' });
  if (!(await text.inputValue())) await text.fill(PLAN);
  await expect(page.locator('.tp-page .ui-stat').first()).toBeVisible();
  await expect(page.locator('.tp-details table').first()).toBeVisible();
}

test.describe('page width at large windows', () => {
  test.describe.configure({ timeout: 180000 });
  for (const [kind, url, options = {}] of PAGE_KINDS) test(kind + ' ' + url + (options.stats === false ? ' without stats' : ''), async ({ page }) => {
    await setup(page, true);
    await mockPageData(page, options);
    await open(page, url);
    await preparePage(page, options);
    const failures = [], widths = [];
    for (const size of BOUND_SIZES) {
      if (size.collapsed && !(await page.evaluate(() => localStorage.getItem('kairo:sidebar')))) {
        await page.evaluate(() => localStorage.setItem('kairo:sidebar', 'collapsed'));
        await page.setViewportSize(size);
        await page.reload();
        await expect(page.locator('.workspace-shell')).toBeVisible();
        await preparePage(page, options);
      }
      await page.setViewportSize({ width: size.width, height: size.height });
      await settle(page);
      const key = url + ' ' + size.width + 'x' + size.height + (size.collapsed ? ' collapsed' : '');
      if (process.env.SCALE_DUMP) await page.screenshot({ path: path.join(SHOTS, 'width-' + (url.replace(/[^a-z0-9]+/gi, '-').replace(/^-|-$/g, '') || 'home') + (options.stats === false ? '-nostats' : '') + '-' + size.width + 'x' + size.height + '.png') });
      const m = await page.evaluate(measureBody, { column: options.column, cards: CARDS, rows: ROWS });
      widths.push({ size: key, main: m.main, left: m.left, right: m.right, table: m.table, card: m.card, stat: m.stat, column: m.column });
      if (m.table && m.table.width > TABLE_MAX) failures.push(key + ' ' + m.table.el + ' is ' + m.table.width + ' wide (table or list row over ' + TABLE_MAX + ')');
      if (m.card && m.card.width > CARD_MAX) failures.push(key + ' ' + m.card.el + ' is ' + m.card.width + ' wide (card over ' + CARD_MAX + ')');
      if (m.stat && m.stat.width > CARD_MAX) failures.push(key + ' ' + m.stat.el + ' is ' + m.stat.width + ' wide (stat tile over ' + CARD_MAX + ')');
      // Beyond the cap the frame is centred, so each side may add half the excess.
      const slack = Math.max(0, (m.main - PAGE_CAP) / 2) + m.gutter + 8;
      if (kind === 'reading') {
        if (Math.abs(m.left - m.right) > 24) failures.push(key + ' body not centred: blank ' + m.left + ' left, ' + m.right + ' right');
        const room = Math.min(m.main, PAGE_CAP) - 2 * m.gutter;
        if (m.column > options.measure + 1 || (room >= options.measure && m.column < options.measure - 1)) failures.push(key + ' text column ' + m.column + ', measure ' + options.measure);
      } else {
        if (m.left > slack || m.right > slack) failures.push(key + ' body leaves ' + m.left + ' left and ' + m.right + ' right of a ' + m.main + ' main area (gutter ' + m.gutter + ')');
        if (m.main > PAGE_CAP && Math.abs(m.left - m.right) > 24) failures.push(key + ' body not centred: blank ' + m.left + ' left, ' + m.right + ' right');
      }
    }
    if (process.env.WIDTHS_OUT) await fs.appendFile(process.env.WIDTHS_OUT, JSON.stringify({ kind, url, stats: options.stats !== false, widths }) + '\n');
    expect(failures).toEqual([]);
  });

  // Scan without a run (an error here; loading and no data alike) has no exit rules: the list keeps the whole frame.
  test('collection /strategies/scan without a run', async ({ page }) => {
    await setup(page, true);
    await page.route('**/api/scan*', route => route.fulfill({ status: 503, json: { error: 'No scan in the width sweep' } }));
    await open(page, '/strategies/scan');
    await page.setViewportSize({ width: 1920, height: 1080 });
    await settle(page);
    const widths = await page.evaluate(() => ['.scan-page > .ui-page-header', '.scan-list'].map(s => Math.round(document.querySelector(s).getBoundingClientRect().width)));
    expect(widths[1]).toBe(widths[0]);
  });

  // With a run the exit rules sit beside the list only while the list keeps 960; otherwise they follow it.
  test('collection /strategies/scan exit rules beside the list', async ({ page }) => {
    await setup(page, true);
    await open(page, '/strategies/scan');
    const failures = [];
    for (const width of [1280, 1440, 1600, 1760, 1920, 2560]) {
      await page.setViewportSize({ width, height: 900 });
      await settle(page);
      const [list, rules] = await page.evaluate(() => ['.scan-list', '.scan-page > .scan-list + .ui-section'].map(s => document.querySelector(s).getBoundingClientRect().toJSON()));
      if (rules.top < list.bottom - 1 && list.width < 960) failures.push(width + ': rules beside a ' + Math.round(list.width) + ' px list');
    }
    expect(failures).toEqual([]);
  });

  // Agent 观察: crossing a layout threshold never takes a card out of a row of sources.
  test('agent watch sources never lose a card per row as the window widens', async ({ page }) => {
    await setup(page, true);
    await mockPageData(page);
    await open(page, '/watch');
    await expect(page.locator('.aw-card').first()).toBeVisible();
    let before = null;
    const failures = [];
    for (let width = 600; width <= 2560; width += 20) {
      await page.setViewportSize({ width, height: 1000 });
      await settle(page);
      const perRow = await page.evaluate(() => { const tops = [...document.querySelectorAll('.aw-cards > .aw-card')].map(el => Math.round(el.getBoundingClientRect().top)); return tops.filter(top => top === tops[0]).length; });
      if (before && perRow < before.perRow) failures.push(before.width + ' → ' + width + ': ' + before.perRow + ' → ' + perRow + ' per row');
      before = { width, perRow };
    }
    expect(failures).toEqual([]);
  });

  // 价格行为 cases: wherever the case list sits beside them, the title and the cases share one left edge.
  test('price-action title and cases share a left edge beside the case list', async ({ page }) => {
    await setup(page, true);
    await open(page, '/methods/price-action');
    await expect(page.locator('.pa-method-grid > article').first()).toBeVisible();
    const failures = [];
    for (let width = 1180; width <= 2560; width += 20) {
      await page.setViewportSize({ width, height: 900 });
      await settle(page);
      const m = await page.evaluate(() => {
        const toc = document.querySelector('.pa-toc');
        if (getComputedStyle(toc).display === 'none') return null;
        const title = document.querySelector('.pa-methods > .ui-page-header :is(h1, h2)') || document.querySelector('.pa-methods > .ui-page-header');
        return { title: Math.round(title.getBoundingClientRect().left), cases: Math.round(document.querySelector('.pa-method-grid').getBoundingClientRect().left) };
      });
      if (m && Math.abs(m.title - m.cases) > 1) failures.push(width + ': title ' + m.title + ', cases ' + m.cases);
    }
    expect(failures).toEqual([]);
  });

  // 市场 at the split: the quotes and the macro column start on one line.
  test('home columns align at the split', async ({ page }) => {
    await setup(page, true);
    await mockPageData(page);
    await open(page, '/');
    await page.setViewportSize({ width: 2560, height: 1440 });
    await settle(page);
    const [markets, macroBox] = await page.evaluate(() => ['.mh-markets', '.mh-macro'].map(s => document.querySelector(s).getBoundingClientRect().toJSON()));
    expect(macroBox.left).toBeGreaterThan(markets.right);
    expect(Math.round(macroBox.top)).toBe(Math.round(markets.top));
  });

  // 日志 and 交易笔记 share one header position, so switching tabs leaves the tabs under the pointer.
  test('journal header keeps its place across tabs', async ({ page }) => {
    await setup(page, true);
    await mockPageData(page);
    const lefts = [];
    for (const width of [1440, 1920, 2560]) for (const url of ['/journal', '/journal?tab=notes']) {
      await page.setViewportSize({ width, height: 1000 });
      await open(page, url);
      await settle(page);
      lefts.push(width + ' ' + url + ' ' + (await page.evaluate(() => Math.round(document.querySelector('.journal-page > .ui-page-header .ui-page-tabs, .journal-page .ui-page-tabs').getBoundingClientRect().left))));
    }
    const byWidth = Object.groupBy(lefts, line => line.split(' ')[0]);
    for (const lines of Object.values(byWidth)) expect(lines[0].split(' ').at(-1), lines.join(' | ')).toBe(lines[1].split(' ').at(-1));
  });
});

// ── Foldables ──
// Cover screens (folded, portrait), short screens (a cover or flip phone in landscape) and inner screens (unfolded, near
// square, both orientations). Only the Galaxy Z Fold 5/6, Pixel 9 Pro Fold, Surface Duo and Zenbook Fold sizes are
// DevTools presets; the rest are estimates, so the list is an envelope, not a device list. All run with a touch screen.
const COVER = [[280, 653], [323, 792], [344, 882], [360, 880], [412, 968]];
const SHORT_FOLD = [[882, 344], [968, 412], [880, 360]];
const INNER = [[690, 829], [744, 860], [802, 802], [836, 842], [984, 1092], [853, 1280]];
const FOLD_SIZES = [
  ...COVER.map(([width, height]) => ({ width, height, kind: 'cover' })),
  ...SHORT_FOLD.map(([width, height]) => ({ width, height, kind: 'short' })),
  ...INNER.flatMap(([w, h]) => (w === h ? [[w, h]] : [[w, h], [h, w]]).map(([width, height]) => ({ width, height, kind: 'inner' }))),
  ...[[1024, 768], [1114, 720], [1080, 740]].map(([width, height]) => ({ width, height, kind: 'inner' })),
];
const FOLD_SHOT_SIZES = ['280x653', '344x882', '882x344', '690x829', '829x690', '984x1092'];
const FOLD_ROUTES = ['/', '/?tab=sectors', '/?tab=screener', '/desk', '/watch', '/watch?tab=disclosures', '/strategies', '/strategies/scan',
  '/strategies/c41-core-v2', '/plan', '/journal', '/journal?tab=notes', '/research', '/methods/price-action', '/connections', '/login'];
const slug = url => url.replace(/[^a-z0-9]+/gi, '-').replace(/^-|-$/g, '') || 'home';

// The rules the general sweep (inspect) does not hold: touch targets, the chrome's share of a short screen, and on an
// inner screen cards inside --card-max and a page that is not a phone column ending in the top third.
function inspectFold({ kind, cards }) {
  const vw = innerWidth, vh = innerHeight, problems = [];
  const shown = el => el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }) && !el.closest('[inert],[aria-hidden="true"],.ui-visually-hidden') && getComputedStyle(el).clipPath !== 'inset(50%)';
  const label = el => {
    const text = (el.getAttribute('aria-label') || el.textContent || el.getAttribute('placeholder') || '').trim().replace(/\s+/g, ' ').slice(0, 30);
    return el.tagName.toLowerCase() + [...el.classList].slice(0, 2).map(c => '.' + c).join('') + (text ? ' (' + text + ')' : '');
  };
  const modals = [...document.querySelectorAll('dialog:modal,[aria-modal="true"]')].filter(el => el.checkVisibility());
  const scope = modals.at(-1) || document.body;
  // 44 px on a touch screen (tokens.css: --hit-min under pointer: coarse). Only a link inside a sentence is exempt. A
  // control with a ::before or ::after hit area counts at the size hit testing finds, so what an overflow ancestor clips
  // or another element covers does not count, and no point it wins outside its own box lies on another control.
  const control = 'button,a[href],input:not([type=checkbox],[type=radio],[type=hidden],[type=range]),select,textarea,[role="tab"],[role="button"],summary';
  const controls = [...scope.querySelectorAll(control)].filter(el => shown(el) && el.getBoundingClientRect().width >= 1);
  const wins = (el, x, y) => { const t = document.elementFromPoint(x, y); return !!t && (t === el || el.contains(t)); };
  const inBox = (r, x, y) => x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
  const pseudoHit = el => ['::before', '::after'].some(p => { const s = getComputedStyle(el, p); return s.content !== 'none' && s.position === 'absolute'; });
  // Whether (x, y) is inside every box that clips el.
  const inside = (el, x, y) => {
    for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) {
      if (getComputedStyle(p).overflow === 'visible') continue;
      if (!inBox(p.getBoundingClientRect(), x, y)) return false;
    }
    return true;
  };
  // Scrolls el to the middle of its scrollers (instantly) and returns what puts every one of them back.
  const reveal = el => {
    const kept = [];
    for (let p = el.parentElement; p; p = p.parentElement) kept.push([p, p.scrollTop, p.scrollLeft]);
    el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
    return () => { for (const [p, top, left] of kept) p.scrollTo({ top, left, behavior: 'instant' }); };
  };
  const inSentence = el => el.matches('a') && getComputedStyle(el).display === 'inline' && [...el.parentElement.childNodes].some(n => n.nodeType === Node.TEXT_NODE && n.textContent.trim());
  for (const el of controls) {
    const r = el.getBoundingClientRect();
    if (r.height < 1 || inSentence(el)) continue;
    let w = r.width, h = r.height;
    // Hit testing sees only what is on screen and uncovered, so the control is brought to the middle of its scroller first.
    const restore = pseudoHit(el) ? reveal(el) : null;
    const box = restore ? el.getBoundingClientRect() : r;
    // A control under an open sheet or dialog is out of reach while it is open: nothing to measure.
    const cover = restore && document.elementFromPoint((box.left + box.right) / 2, (box.top + box.bottom) / 2);
    if (cover && !el.contains(cover) && cover.closest('.ui-inspector[data-open], dialog[open], [role="dialog"]') && !cover.closest('.ui-inspector[data-open], dialog[open], [role="dialog"]').contains(el)) { restore(); continue; }
    if (restore && wins(el, (box.left + box.right) / 2, (box.top + box.bottom) / 2)) {
      const r = box, cx = (r.left + r.right) / 2, cy = (r.top + r.bottom) / 2;
      let left = cx, right = cx, top = cy, bottom = cy;
      while (left > r.left - 30 && wins(el, left - 1, cy)) left--;
      while (right < r.right + 30 && wins(el, right + 1, cy)) right++;
      while (top > r.top - 30 && wins(el, cx, top - 1)) top--;
      while (bottom < r.bottom + 30 && wins(el, cx, bottom + 1)) bottom++;
      w = right - left + 1; h = bottom - top + 1;
      const reach = [];
      scan: for (let x = Math.min(left, r.left); x <= Math.max(right, r.right); x += 3) for (let y = Math.min(top, r.top); y <= Math.max(bottom, r.bottom); y += 3) {
        if (inBox(r, x, y) || !wins(el, x, y)) continue;
        reach.push([x, y]);
        const other = controls.find(o => o !== el && !o.contains(el) && !el.contains(o) && inBox(o.getBoundingClientRect(), x, y) && inside(o, x, y));
        if (other) { problems.push('hit area of ' + label(el) + ' reaches ' + label(other)); reach.length = 0; break scan; }
      }
      // With el out of hit testing, whatever takes those points instead: another control there (its box or its own
      // pseudo hit area) is a collision.
      if (reach.length) {
        const kept = el.style.pointerEvents;
        el.style.setProperty('pointer-events', 'none', 'important');
        const under = reach.map(([x, y]) => document.elementFromPoint(x, y)?.closest(control)).find(o => o && o !== el && !o.contains(el) && !el.contains(o));
        el.style.pointerEvents = kept;
        if (under) problems.push('hit area of ' + label(el) + ' reaches the hit area of ' + label(under));
      }
    }
    restore?.();
    if (Math.min(w, h) < 43.5) problems.push('touch target ' + Math.round(w) + 'x' + Math.round(h) + ': ' + label(el));
  }
  // Stat tiles in one row keep their values on one line, however their labels wrap (a phone, where labels wrap).
  if (kind === 'cover') for (const stats of scope.querySelectorAll('.ui-stats')) {
    const rows = new Map();
    for (const tile of stats.querySelectorAll(':scope > .ui-stat')) {
      const value = tile.querySelector('.ui-stat-value');
      if (!value || !shown(value)) continue;
      const key = Math.round(tile.getBoundingClientRect().top);
      rows.set(key, [...(rows.get(key) || []), value.getBoundingClientRect().top]);
    }
    for (const tops of rows.values()) if (Math.max(...tops) - Math.min(...tops) > 1) problems.push('stat values out of line: ' + label(stats));
  }
  // A label or a placeholder cut short on a cover screen.
  if (kind === 'cover') {
    for (const el of scope.querySelectorAll('label, th, .ui-stat-label, .ui-field-label')) if (shown(el) && el.clientWidth && el.scrollWidth > el.clientWidth + 1) problems.push('label cut: ' + label(el));
    for (const el of scope.querySelectorAll('input[placeholder]:placeholder-shown')) {
      if (!shown(el) || !el.clientWidth) continue;
      const s = getComputedStyle(el), probe = document.createElement('span');
      probe.style.cssText = 'position:absolute;visibility:hidden;white-space:pre;font:' + s.font + ';letter-spacing:' + s.letterSpacing;
      probe.textContent = el.placeholder;
      document.body.append(probe);
      const need = probe.getBoundingClientRect().width;
      probe.remove();
      if (need > el.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight) + 1) problems.push('placeholder cut: ' + label(el));
    }
  }
  // A heading or control whose centre another control covers: a row that ran out of room. Layers that content scrolls
  // under (the top bar, the tab bar, dialogs) belong to the general sweep's covered check. A heading under a card link
  // stretched over it (a whole-cell ::after) is the card's own label; a control under another's hit area is a collision.
  const target = 'h1,h2,h3,h4,h5,h6,[role="heading"],button,a[href],input,select,textarea,[role="tab"]';
  const layer = '[data-overlay-ok],.workspace-tabbar,.workspace-header,.workspace-sidebar,.ui-inspector,dialog,[role="dialog"]';
  for (const el of scope.querySelectorAll(target)) {
    if (!shown(el)) continue;
    const r = el.getBoundingClientRect();
    const x = (r.left + r.right) / 2, y = (r.top + r.bottom) / 2;
    if (r.width < 1 || r.height < 1 || x < 0 || y < 0 || x > vw || y > vh || !inside(el, x, y)) continue;
    const top = document.elementFromPoint(x, y);
    const other = top && !el.contains(top) && !top.contains(el) && top.closest(target);
    if (!other || other.contains(el) || el.contains(other) || other.closest(layer) !== el.closest(layer)) continue;
    if (!el.matches(control) && other.matches('a[href]') && !inBox(other.getBoundingClientRect(), x, y)) continue;
    problems.push(label(el) + ' under ' + label(other));
  }
  // The 更多 sheet makes the page behind it inert, as a modal does.
  if (modals.length || document.querySelector('.workspace-shell.is-menu-open')) return problems;
  if (kind === 'short') {
    let chrome = 0;
    for (const el of document.querySelectorAll('.workspace-header, .workspace-tabbar')) if (el.checkVisibility()) chrome += el.getBoundingClientRect().height;
    if (chrome > 0.4 * vh) problems.push('chrome takes ' + Math.round(chrome) + ' of ' + vh + ' px');
  }
  if (kind === 'inner') {
    for (const el of document.querySelectorAll(cards + ', .ui-stat')) {
      if (!shown(el)) continue;
      // A broker card below 1024 is a row inside its group panel (no backplate shadow), not a card.
      if (el.matches('.bc-card') && getComputedStyle(el.querySelector('.ui-card-backplate') || el).boxShadow === 'none') continue;
      const width = el.getBoundingClientRect().width;
      if (width > 561) problems.push('card ' + Math.round(width) + ' px wide: ' + label(el));
    }
    const frame = document.querySelector('.route-view');
    if (frame) {
      let bottom = 0;
      for (const el of frame.querySelectorAll('*')) if (shown(el) && getComputedStyle(el).position !== 'fixed') bottom = Math.max(bottom, el.getBoundingClientRect().bottom);
      if (bottom < vh / 3) problems.push('content ends at ' + Math.round(bottom) + ' of ' + vh + ' px');
    }
  }
  return problems;
}

async function openAny(page, url) {
  if (url !== '/login') return open(page, url);
  await page.goto(BASE + url);
  await expect(page.locator('.login-page, form').first()).toBeVisible();
  await page.waitForLoadState('networkidle');
  await page.evaluate(() => document.fonts.ready);
}

async function foldSweep(page, name, { reopen, chart = false, sizes = FOLD_SIZES } = {}, failures = []) {
  page.errors = [];
  for (const size of sizes) {
    await page.setViewportSize({ width: size.width, height: size.height });
    await settle(page);
    if (reopen) await reopen(page, size);
    await settle(page);
    let problems = [...await page.evaluate(inspect, { chart: chart ? {} : null, fold: true }), ...await page.evaluate(inspectFold, { kind: size.kind, cards: CARDS })];
    // A page that is short by design (/research before a question) ends as high on the desktop layout: not a phone rule.
    if (problems.some(p => p.startsWith('content ends'))) {
      await page.setViewportSize({ width: 1440, height: size.height });
      await settle(page);
      if ((await page.evaluate(inspectFold, { kind: 'inner', cards: CARDS })).some(p => p.startsWith('content ends'))) problems = problems.filter(p => !p.startsWith('content ends'));
      await page.setViewportSize({ width: size.width, height: size.height });
      await settle(page);
    }
    const key = name + '-' + size.width + 'x' + size.height;
    if (process.env.FOLD_SHOTS && FOLD_SHOT_SIZES.includes(size.width + 'x' + size.height)) {
      await fs.mkdir(process.env.FOLD_SHOTS, { recursive: true });
      await page.screenshot({ path: path.join(process.env.FOLD_SHOTS, key + '.png'), animations: 'disabled' });
    }
    if (!problems.length) continue;
    failures.push(key + ' (' + size.kind + '): ' + [...new Set(problems)].join(' | '));
    if (process.env.FOLD_SHOTS) await fs.appendFile(path.join(process.env.FOLD_SHOTS, 'findings.jsonl'), JSON.stringify({ surface: name, size: size.width + 'x' + size.height, kind: size.kind, problems: [...new Set(problems)] }) + '\n');
  }
  if (page.errors?.length) failures.push(name + ': page errors: ' + page.errors.join(' | '));
  return failures;
}

test.describe('foldables', () => {
  test.describe.configure({ timeout: 300000 });
  test.use({ hasTouch: true });
  test.beforeEach(async ({ page }) => { await setup(page, true); await mockPageData(page); });

  test('touch emulation gives a coarse pointer', async ({ page }) => {
    await open(page, '/research');
    expect(await page.evaluate(() => matchMedia('(pointer: coarse)').matches)).toBe(true);
  });

  for (const url of FOLD_ROUTES) test('cover, short and inner screens ' + url, async ({ page }) => {
    if (url === '/login') await mockAccount(page, { signedIn: false });
    await openAny(page, url);
    if (url === '/plan') await preparePage(page, { plan: true });
    expect(await foldSweep(page, slug(url), { chart: url === '/desk' })).toEqual([]);
  });

  // Horizontal scroll only, every 20 px from the narrowest cover screen to the desktop layout, at three heights. html and
  // body clip sideways overflow (workspace.css) and .workspace-content is the scroller, so the frame itself is read: its
  // own sideways scroll, and any element whose right edge passes the frame's (one inside a sideways scroller, clipped by
  // an ancestor first, fixed, or in the top layer is not past it).
  const sideways = () => {
    const frame = document.querySelector('.workspace-content');
    const root = frame || document.body;
    const out = [];
    if (frame && frame.scrollWidth > frame.clientWidth + 1) out.push('frame scrolls ' + (frame.scrollWidth - frame.clientWidth) + ' px');
    if (!frame && document.scrollingElement.scrollWidth > innerWidth + 1) out.push('page scrolls ' + (document.scrollingElement.scrollWidth - innerWidth) + ' px');
    const edge = frame ? frame.getBoundingClientRect().left + frame.clientLeft + frame.clientWidth : innerWidth;
    for (const el of root.querySelectorAll('*')) {
      const r = el.getBoundingClientRect();
      if (r.right <= edge + 1 || r.width < 1 || r.height < 1 || !el.checkVisibility({ checkVisibilityCSS: true })) continue;
      if (el.closest('dialog,[popover],.workspace-tabbar,.workspace-sidebar') || getComputedStyle(el).position === 'fixed') continue;
      let held = false;
      for (let p = el.parentElement; p && p !== root && !held; p = p.parentElement) {
        const s = getComputedStyle(p);
        held = s.position === 'fixed' || (s.overflowX !== 'visible' && p.getBoundingClientRect().right <= edge + 1);
      }
      if (held) continue;
      out.push((el.tagName.toLowerCase() + [...el.classList].slice(0, 2).map(c => '.' + c).join('')) + ' ends ' + Math.round(r.right - edge) + ' px past the frame');
      if (out.length > 2) break;
    }
    return out;
  };
  for (const url of FOLD_ROUTES) test('no sideways scroll 280 to 1180 ' + url, async ({ page }) => {
    if (url === '/login') await mockAccount(page, { signedIn: false });
    await openAny(page, url);
    const failures = [];
    for (const height of [344, 720, 860]) for (let width = 280; width <= 1180; width += 20) {
      await page.setViewportSize({ width, height });
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      const overflow = await page.evaluate(sideways);
      if (overflow.length) failures.push(width + 'x' + height + ': ' + overflow.join(' | '));
    }
    expect(failures).toEqual([]);
  });

  // The bottom tab bar (and its 更多 sheet) shows below 1024 except in a wide, short window; the home page's 研究 button
  // opens its composer sheet at 600 and narrower (MarketHome.tsx). An overlay is swept only where a user can open it, and
  // every size asserts it is open.
  const tabBar = size => size.width < 1024 && !(size.width >= 681 && size.height <= 660);
  const overlays = [
    ['command-palette', '/research', async page => {
      const palette = page.getByRole('dialog').filter({ has: page.getByRole('combobox') });
      if (!(await palette.isVisible())) await page.keyboard.press('ControlOrMeta+k');
      await expect(palette).toBeVisible();
    }],
    ['watchlist-drawer', '/desk', async page => {
      const drawer = page.getByRole('dialog', { name: '自选列表', exact: true }).and(page.locator('dialog[open]:not([inert])'));
      if (!(await drawer.isVisible())) await page.getByRole('button', { name: '选择标的', exact: true }).click();
      await expect(drawer).toBeVisible();
    }],
    ['settings', '/research', async page => { await expect(await openSettings(page)).toBeVisible(); }],
    ['top-up', '/research', async page => {
      const dialog = page.getByRole('dialog', { name: '订阅', exact: true });
      if (!(await dialog.isVisible())) await page.locator('.credits-badge').click();
      await expect(dialog).toBeVisible();
    }],
    ['more-sheet', '/research', async page => {
      if (!(await page.locator('.workspace-shell.is-menu-open').count())) await page.locator('.workspace-tabbar').getByRole('button', { name: '更多' }).click();
      await expect(page.locator('#workspace-drawer')).toBeVisible();
    }, FOLD_SIZES.filter(tabBar)],
    ['research-sheet', '/', async page => {
      const dialog = page.locator('dialog.rw-composer-sheet[open]');
      if (!(await dialog.isVisible())) await page.locator('.mh-ask').getByRole('button', { name: '研究', exact: true }).click();
      await expect(dialog).toBeVisible();
    }, FOLD_SIZES.filter(size => size.width <= 600)],
    ['journal-delete', '/journal', async page => {
      const dialog = page.getByRole('alertdialog');
      if (!(await dialog.isVisible())) await page.locator('.journal-delete').first().click();
      await expect(dialog).toBeVisible();
    }],
  ];
  for (const [name, url, reopen, sizes = FOLD_SIZES] of overlays) test('overlay ' + name, async ({ page }) => {
    expect(sizes.length).toBeGreaterThan(0);
    await open(page, url);
    expect(await foldSweep(page, 'overlay-' + name, { reopen, sizes })).toEqual([]);
  });

  // Short and landscape inner sizes: in every dialog, drawer and sheet the primary action scrolls fully into view and
  // takes a click.
  const LANDSCAPE = [...SHORT_FOLD, [829, 690], [860, 744], [1024, 768], [1080, 740], [1114, 720]].map(([width, height]) => ({ width, height }));
  const primaries = [
    // The plan buttons read 暂未开放 (disabled) until paid plans open, so the Max button is held to the view and hit checks
    // and the dialog's last action, which is enabled, to the click.
    ['top-up', '/research', page => page.getByRole('dialog', { name: '订阅', exact: true }).locator('.plans button').last()],
    ['top-up own key', '/research', page => page.getByRole('dialog', { name: '订阅', exact: true }).getByRole('button', { name: '自带 API 免费', exact: true })],
    // The drawer is for picking a symbol: the last one in the list.
    ['watchlist-drawer', '/desk', page => page.getByRole('dialog', { name: '自选列表', exact: true }).locator('.wl-select').last()],
    ['command-palette', '/research', page => page.getByRole('dialog').filter({ has: page.getByRole('combobox') }).getByRole('option').last()],
    // Settings opens on 外观: the last of its choices, the market colours under the themes.
    ['settings', '/research', page => page.getByRole('dialog', { name: '设置', exact: true }).locator('.settings-appearance button').last()],
    // /strategies: 导入策略 (an owner with import rights); /plan has no dialog and /journal's only one is the delete above.
    ['strategy-import', '/strategies', page => page.getByRole('dialog', { name: '导入策略', exact: true }).getByRole('button', { name: '导入', exact: true })],
    ['journal-delete', '/journal', page => page.getByRole('alertdialog').getByRole('button').last()],
    ['more-sheet', '/research', page => page.locator('#workspace-drawer').getByRole('link').last(), LANDSCAPE.filter(tabBar)],
    ['desk-sheet', '/desk', page => page.locator('.studio-inspector .ui-inspector-head, .studio-inspector summary, .studio-inspector button').last()],
  ];
  const opener = name => name === 'strategy-import' ? async page => {
    const dialog = page.getByRole('dialog', { name: '导入策略', exact: true });
    if (!(await dialog.isVisible())) await page.getByRole('button', { name: '导入策略', exact: true }).click();
    await expect(dialog).toBeVisible();
  } : name === 'desk-sheet' ? async page => {
    const sheet = page.locator('.studio-inspector');
    if ((await sheet.getAttribute('data-open')) === null) await page.locator('.studio-inspector > .ui-inspector-grabber').click();
    await expect(sheet).toHaveAttribute('data-open', /.*/);
  } : overlays.find(([n]) => n === name.split(' ')[0])[2];
  for (const [name, url, primary, sizes = LANDSCAPE] of primaries) test('primary action reachable ' + name, async ({ page }) => {
    expect(sizes.length).toBeGreaterThan(0);
    if (name === 'strategy-import') await mockStrategies(page, { canImport: true });
    await open(page, url);
    const failures = [];
    for (const size of sizes) {
      await page.setViewportSize(size);
      await settle(page);
      await opener(name)(page);
      const action = primary(page);
      const where = size.width + 'x' + size.height;
      if (!await action.scrollIntoViewIfNeeded({ timeout: 5000 }).then(() => true, error => failures.push(where + ' scroll: ' + error.message.split('\n')[0]) && false)) continue;
      const box = await action.evaluate(el => { const r = el.getBoundingClientRect(), x = (r.left + r.right) / 2, y = (r.top + r.bottom) / 2, top = document.elementFromPoint(x, y); return { left: r.left, top: r.top, right: r.right, bottom: r.bottom, hit: !!top && (top === el || el.contains(top) || top.contains(el) && top.matches('label')) }; });
      if (box.top < -1 || box.left < -1 || box.bottom > size.height + 1 || box.right > size.width + 1 || !box.hit) failures.push(where + ' ' + JSON.stringify(box));
      else if (await action.isEnabled()) await action.click({ trial: true, timeout: 5000 }).catch(error => failures.push(where + ' click: ' + (error.message.split('\n').filter(line => /intercepts|stable|enabled|visible|outside|viewport/.test(line)).at(-1) ?? error.message.split('\n')[0]).trim()));
    }
    expect(failures).toEqual([]);
  });

  // The desk's bottom sheet, opened, at a cover size and a short size.
  test('desk sheet open', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/desk');
    const failures = [];
    for (const size of [{ width: 344, height: 882, kind: 'cover' }, { width: 882, height: 344, kind: 'short' }]) {
      await page.setViewportSize(size);
      await settle(page);
      await opener('desk-sheet')(page);
      await settledMotion(page);
      if (process.env.FOLD_SHOTS) await page.screenshot({ path: path.join(process.env.FOLD_SHOTS, 'desk-sheet-open-' + size.width + 'x' + size.height + '.png'), animations: 'disabled' });
      const problems = [...await page.evaluate(inspect, { chart: null, fold: true }), ...await page.evaluate(inspectFold, { kind: size.kind, cards: CARDS })];
      // The sheet fits the window and scrolls inside itself, whatever the page's own scroll; the draw button is either
      // clear of it or under it whole.
      const sheet = await page.locator('.studio-inspector').evaluate(el => {
        const r = el.getBoundingClientRect(), d = document.querySelector('.studio-draw')?.getBoundingClientRect();
        const overlap = d && Math.max(0, Math.min(r.right, d.right) - Math.max(r.left, d.left)) * Math.max(0, Math.min(r.bottom, d.bottom) - Math.max(r.top, d.top));
        return { top: r.top, bottom: r.bottom, scrolls: /auto|scroll/.test(getComputedStyle(el).overflowY), draw: !d || overlap === 0 || overlap >= d.width * d.height - 1 };
      });
      if (sheet.top < 0 || sheet.bottom > size.height + 1 || !sheet.scrolls || !sheet.draw) problems.push('sheet ' + JSON.stringify(sheet));
      if (problems.length) failures.push(size.width + 'x' + size.height + ': ' + problems.join(' | '));
    }
    expect(failures).toEqual([]);
  });
  // An iPhone in landscape, home-screen app: the shell is padded by the notch and home-indicator areas, and so is the sheet.
  test('the desk sheet keeps clear of the iOS safe areas', async ({ page }) => {
    await page.setViewportSize({ width: 844, height: 390 });
    await open(page, '/desk');
    await page.evaluate(() => {
      const html = document.documentElement;
      html.setAttribute('data-ios-standalone', 'true');
      for (const [side, px] of [['top', 0], ['right', 47], ['bottom', 21], ['left', 47]]) html.style.setProperty('--safe-' + side, px + 'px');
    });
    await settle(page);
    await opener('desk-sheet')(page);
    await settledMotion(page);
    const box = await page.evaluate(() => {
      const r = document.querySelector('.studio-inspector').getBoundingClientRect();
      return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, rail: document.querySelector('.workspace-sidebar').getBoundingClientRect().right, header: document.querySelector('.workspace-header').getBoundingClientRect().bottom };
    });
    expect(box.left, 'clear of the rail').toBeGreaterThanOrEqual(box.rail);
    expect(box.right, 'clear of the right notch area').toBeLessThanOrEqual(844 - 47 + 0.5);
    expect(box.bottom, 'clear of the home indicator').toBeLessThanOrEqual(390 - 21 + 0.5);
    expect(box.top, 'under the top bar').toBeGreaterThanOrEqual(box.header - 0.5);
  });

  // Folding and unfolding: the same page through a cover, the inner screen in both orientations and the cover again, with
  // no reload. The route, what was typed, the desk's state, an open drawer and the scroll anchor survive; the chart canvas
  // is re-sized to its container each time.
  const FOLDING = [{ width: 690, height: 829 }, { width: 829, height: 690 }, { width: 344, height: 882 }];
  // The largest gap between the chart element and the union of its canvases, on any of the four edges.
  const chartGap = page => page.evaluate(() => {
    const box = document.querySelector('#chart').getBoundingClientRect();
    let left = Infinity, top = Infinity, right = 0, bottom = 0;
    for (const canvas of document.querySelectorAll('#chart canvas')) { const r = canvas.getBoundingClientRect(); left = Math.min(left, r.left); top = Math.min(top, r.top); right = Math.max(right, r.right); bottom = Math.max(bottom, r.bottom); }
    return Math.round(Math.max(Math.abs(box.left - left), Math.abs(box.top - top), Math.abs(box.right - right), Math.abs(box.bottom - bottom)));
  });
  // The 水平线 drawing on screen: a canvas row of the drawing colour (#0066cc) across most of the plot.
  const lineShown = page => page.evaluate(() => [...document.querySelectorAll('#chart canvas')].some(c => {
    const d = c.getContext('2d').getImageData(0, 0, c.width, c.height).data;
    for (let y = 0; y < c.height; y++) {
      let n = 0;
      for (let x = 0; x < c.width; x++) { const i = (y * c.width + x) * 4; if (d[i + 3] > 200 && d[i] < 40 && Math.abs(d[i + 1] - 102) < 30 && d[i + 2] > 170) n++; }
      if (n > c.width * 0.6) return true;
    }
    return false;
  }));
  const drawn = page => page.evaluate(() => Object.keys(localStorage).filter(key => key.startsWith('kairo-chart-drawings-v1:NASDAQ:NVDA:')).reduce((n, key) => n + JSON.parse(localStorage.getItem(key)).length, 0));

  test('folding keeps the desk: instrument, period, drawings, 形态, the drawer and its typed symbol', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/desk');
    await page.evaluate(() => { window.__unfolded = true; });
    await page.getByRole('group', { name: 'K线周期' }).getByRole('button', { name: '1小时', exact: true }).click();
    await page.getByRole('button', { name: '形态', exact: true }).click();
    const toggle = page.locator('.studio-draw-toggle');
    if (await toggle.isVisible() && (await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
    await page.getByRole('group', { name: '画线工具' }).getByRole('button', { name: '水平线', exact: true }).click();
    const plot = await page.locator('#chart').boundingBox();
    await page.mouse.click(plot.x + plot.width * 0.4, plot.y + plot.height * 0.5);
    await expect.poll(() => drawn(page)).toBe(1);
    await expect.poll(() => lineShown(page)).toBe(true);
    await page.getByRole('button', { name: '选择标的', exact: true }).click();
    const drawer = page.getByRole('dialog', { name: '自选列表', exact: true });
    await expect(drawer).toBeVisible();
    await drawer.getByPlaceholder('股票或期货代码').fill('AAPL');
    const state = () => page.evaluate(() => ({
      url: location.pathname + location.search, unfolded: window.__unfolded === true,
      symbol: document.querySelector('.studio-symbol b')?.textContent, period: document.querySelector('.studio-periods [aria-pressed="true"]')?.textContent,
      patterns: [...document.querySelectorAll('button')].find(b => b.textContent.trim() === '形态')?.getAttribute('aria-pressed'),
      drawer: !!document.querySelector('dialog[open].ui-drawer'), typed: document.querySelector('dialog[open] input[placeholder="股票或期货代码"]')?.value,
    }));
    const before = await state();
    expect(before).toEqual({ url: '/desk', unfolded: true, symbol: 'NVDA', period: '1小时', patterns: 'true', drawer: true, typed: 'AAPL' });
    for (const size of FOLDING) {
      await page.setViewportSize(size);
      await settle(page);
      expect(await state(), size.width + 'x' + size.height).toEqual(before);
      expect(await drawn(page)).toBe(1);
      await expect.poll(() => lineShown(page), { message: size.width + 'x' + size.height + ' the drawing is drawn' }).toBe(true);
      await expect.poll(() => chartGap(page), { message: size.width + 'x' + size.height + ' chart canvas fills its container' }).toBeLessThanOrEqual(1);
    }
  });

  test('folding keeps typed text: the research composer and a journal draft', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/research');
    await page.evaluate(() => { window.__unfolded = true; });
    await page.locator('#research-question').fill('NVDA 下周财报前的风险');
    for (const size of FOLDING) {
      await page.setViewportSize(size);
      await settle(page);
      expect(await page.evaluate(() => [location.pathname, window.__unfolded, document.querySelector('#research-question').value]), size.width + 'x' + size.height).toEqual(['/research', true, 'NVDA 下周财报前的风险']);
    }
    await page.goto(BASE + '/journal');
    await expect(page.locator('.journal-record-list > article').first()).toBeVisible();
    await page.evaluate(() => { window.__unfolded = true; });
    await page.getByRole('button', { name: '写日志' }).click();
    const draft = page.locator('#journal-editor textarea').first();
    await draft.fill('回踩确认后入场');
    for (const size of FOLDING) {
      await page.setViewportSize(size);
      await settle(page);
      expect(await page.evaluate(() => [location.pathname, window.__unfolded, !document.querySelector('#journal-editor')?.hidden]), size.width + 'x' + size.height).toEqual(['/journal', true, true]);
      await expect(draft).toHaveValue('回踩确认后入场');
    }
  });

  test('folding keeps an open dialog open with its content', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/research');
    await page.evaluate(() => { window.__unfolded = true; });
    const dialog = await openSettings(page);
    await dialog.getByRole('button', { name: '关于', exact: true }).click();
    const state = () => page.evaluate(() => {
      const d = document.querySelector('dialog[open].settings-dialog');
      const r = d?.getBoundingClientRect();
      return { unfolded: window.__unfolded === true, open: !!d, tab: d?.querySelector('[aria-selected="true"], [aria-current="true"], [aria-current="page"]')?.textContent.trim(), panel: (d?.textContent.length || 0) > 20, inside: !!r && r.top >= -1 && r.bottom <= innerHeight + 1 && r.left >= -1 && r.right <= innerWidth + 1 };
    });
    expect(await state()).toEqual({ unfolded: true, open: true, tab: '关于', panel: true, inside: true });
    for (const size of FOLDING) {
      await page.setViewportSize(size);
      await settle(page);
      expect(await state(), size.width + 'x' + size.height).toEqual({ unfolded: true, open: true, tab: '关于', panel: true, inside: true });
    }
  });

  const frames = page => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  const scrollTop = page => page.evaluate(() => document.querySelector('.workspace-content').scrollTop);
  // The element at the top of the scrolled page is still on screen after each fold (WorkspaceShell.tsx holds it), and a
  // trip with no scrolling in between comes back exactly: the full fold and unfold, then an unfold folded straight back.
  // /watch composes even per step (it passes on 02cb1376); it stays for the per-step check, at about a second.
  for (const url of ['/', '/?tab=sectors', '/watch', '/strategies', '/journal']) test('folding keeps the scroll position ' + url, async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, url);
    const anchored = await page.evaluate(async () => {
      const scroller = document.querySelector('.workspace-content');
      const ended = new Promise(resolve => scroller.addEventListener('scrollend', resolve, { once: true }));
      // Mid-page, so every fold size still has room to scroll to the anchor (a shorter page clamps scrollTop).
      scroller.scrollTop = Math.min(900, Math.round((scroller.scrollHeight - scroller.clientHeight) / 2));
      // A page too short to scroll fires no scrollend: fail at the assertion below instead of waiting for it.
      if (!scroller.scrollTop) return false;
      await ended;
      const top = (document.querySelector('.workspace-header')?.getBoundingClientRect().bottom || 0) + 24;
      const hit = document.elementFromPoint(innerWidth / 2, top);
      // The element and its ancestors: a page that swaps a block between layouts keeps the block's parent.
      let depth = 0;
      for (let el = hit; el && el !== scroller; el = el.parentElement) el.setAttribute('data-fold-anchor', String(depth++));
      return scroller.scrollTop > 0 && depth > 0;
    });
    expect(anchored).toBe(true);
    const start = await scrollTop(page), steps = ['344x882 ' + start];
    for (const size of [...FOLDING, { width: 690, height: 829 }, { width: 344, height: 882 }]) {
      await page.setViewportSize(size);
      await frames(page);
      const box = await page.evaluate(() => { const r = [...document.querySelectorAll('[data-fold-anchor]')].sort((a, b) => a.dataset.foldAnchor - b.dataset.foldAnchor)[0].getBoundingClientRect(); const top = document.querySelector('.workspace-header')?.getBoundingClientRect().bottom || 0; return { top: Math.round(r.top), bottom: Math.round(r.bottom), from: Math.round(top), to: innerHeight }; });
      expect(box.bottom > box.from && box.top < box.to, size.width + 'x' + size.height + ' anchor ' + JSON.stringify(box)).toBe(true);
      steps.push(size.width + 'x' + size.height + ' ' + await scrollTop(page));
      if (size.width === 344) expect(Math.abs((await scrollTop(page)) - start), 'back at 344x882: ' + steps.join(' → ')).toBeLessThanOrEqual(2);
    }
    test.info().annotations.push({ type: 'scrollTop', description: steps.join(' → ') });
  });
  // A scroll at an unfolded size makes the remembered position stale: the element at the top after it stays in view.
  test('folding after a scroll keeps what the scroll brought to the top', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/');
    const start = await markAnchor(page);
    await page.setViewportSize({ width: 690, height: 829 });
    await frames(page);
    // A wheel over a point only the frame scrolls (a news list scrolls itself and keeps its overscroll).
    const point = await page.evaluate(() => {
      const scroller = document.querySelector('.workspace-content'), r = scroller.getBoundingClientRect();
      for (let y = r.top + 120; y < r.bottom; y += 40) for (const x of [r.left + 12, r.left + r.width / 2]) {
        let el = document.elementFromPoint(x, y);
        while (el && el !== scroller && !/auto|scroll/.test(getComputedStyle(el).overflowY)) el = el.parentElement;
        if (el === scroller) return { x, y };
      }
    });
    await page.mouse.move(point.x, point.y);
    await page.mouse.wheel(0, -500);
    await expect.poll(async () => { const a = await scrollTop(page); await page.waitForTimeout(200); return a === await scrollTop(page); }).toBe(true);
    await page.evaluate(() => {
      const scroller = document.querySelector('.workspace-content');
      for (const el of document.querySelectorAll('[data-fold-anchor]')) el.removeAttribute('data-fold-anchor');
      let depth = 0;
      for (let el = document.elementFromPoint(innerWidth / 2, document.querySelector('.workspace-header').getBoundingClientRect().bottom + 24); el && el !== scroller; el = el.parentElement) el.setAttribute('data-fold-anchor', String(depth++));
    });
    const scrolled = await scrollTop(page);
    await page.setViewportSize({ width: 344, height: 882 });
    await frames(page);
    const shown = await page.evaluate(() => { const r = [...document.querySelectorAll('[data-fold-anchor]')].sort((a, b) => a.dataset.foldAnchor - b.dataset.foldAnchor)[0].getBoundingClientRect(); return { top: Math.round(r.top), bottom: Math.round(r.bottom), from: Math.round(document.querySelector('.workspace-header').getBoundingClientRect().bottom) }; });
    const back = await scrollTop(page);
    expect(shown.bottom > shown.from && shown.top < 882, 'start ' + start + ', scrolled to ' + scrolled + ' at 690, back ' + back + ' ' + JSON.stringify(shown)).toBe(true);
    expect(Math.abs(back - start), 'not the remembered position ' + JSON.stringify({ start, scrolled, back })).toBeGreaterThan(2);
  });

  // The element at the top of the view and its ancestors, with their tops; later, the first of them still shown and the
  // distance it moved in the view. A link swapped out by the layout change, or with no box of its own, is passed over.
  const markTop = page => page.evaluate(() => {
    const scroller = document.querySelector('.workspace-content'), c = scroller.getBoundingClientRect();
    for (const el of document.querySelectorAll('[data-fold-top]')) el.removeAttribute('data-fold-top');
    let depth = 0;
    for (let el = document.elementFromPoint(c.left + c.width / 2, document.querySelector('.workspace-header').getBoundingClientRect().bottom + 1); el && el !== scroller; el = el.parentElement) if (el.getClientRects().length) el.setAttribute('data-fold-top', depth++ + ':' + el.getBoundingClientRect().top);
    return depth;
  });
  const keptTop = page => page.evaluate(() => {
    const kept = [...document.querySelectorAll('[data-fold-top]')].filter(el => el.getClientRects().length).sort((a, b) => parseInt(a.dataset.foldTop) - parseInt(b.dataset.foldTop))[0];
    return { link: kept.className.split(' ')[0], before: Math.round(parseFloat(kept.dataset.foldTop.split(':')[1])), after: Math.round(kept.getBoundingClientRect().top) };
  });
  // A wheel over the news list (it scrolls itself) is input in the page, so the trip back anchors per step: what was at the
  // top of the view stays in place, where the layout change swaps the market table for its phone form and the section
  // around it has no box of its own at 690 (production on 11/27 went from 708 to 30).
  test('folding after a wheel over the news list keeps the top of the view', async ({ page }) => {
    await mockAccount(page, { signedIn: false });
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/');
    await page.evaluate(async () => { const s = document.querySelector('.workspace-content'); const ended = new Promise(resolve => s.addEventListener('scrollend', resolve, { once: true })); s.scrollTop = 600; await ended; });
    await page.setViewportSize({ width: 690, height: 829 });
    await frames(page);
    expect(await markTop(page)).toBeGreaterThan(0);
    const feed = await page.locator('.workspace-content .news-feed').boundingBox();
    await page.mouse.move(feed.x + feed.width / 2, feed.y + 40);
    for (let i = 0; i < 4; i++) await page.mouse.wheel(0, 100);
    await expect.poll(async () => { const read = () => page.evaluate(() => document.querySelector('.news-feed').scrollTop); const a = await read(); await page.waitForTimeout(200); return a > 0 && a === await read(); }).toBe(true);
    const at690 = await scrollTop(page);
    await page.setViewportSize({ width: 344, height: 882 });
    await frames(page);
    const kept = await keptTop(page), back = await scrollTop(page);
    test.info().annotations.push({ type: 'scrollTop', description: '344x882 600 → 690x829 ' + at690 + ' → 344x882 ' + back + ' ' + JSON.stringify(kept) });
    expect(Math.abs(kept.after - kept.before), 'the top of the view kept, back at ' + back + ' ' + JSON.stringify(kept)).toBeLessThanOrEqual(2);
  });
  // A scroller inside the page that the width change keeps (an injected box on /watch, the shape of the home news list):
  // scrolling it moves the elements in it with no scroll of the frame, so the anchor is the scroller, not what is in it.
  for (const how of ['wheel', 'script']) test('folding after a scroll inside a nested scroller keeps the scroller in place (' + how + ')', async ({ page }) => {
    await page.setViewportSize({ width: 690, height: 829 });
    await open(page, '/watch');
    const box = await page.evaluate(async () => {
      const scroller = document.querySelector('.workspace-content'), edge = document.querySelector('.workspace-header').getBoundingClientRect().bottom;
      const list = Object.assign(document.createElement('div'), { id: 'fold-nested' });
      list.style.cssText = 'height: 400px; overflow-y: auto; overscroll-behavior: contain';
      for (let i = 0; i < 20; i++) list.append(Object.assign(document.createElement('p'), { textContent: 'row ' + i, style: 'height: 100px; margin: 0' }));
      const route = document.querySelector('.route-view');
      route.insertBefore(list, route.children[1] ?? null);
      const spacer = document.createElement('div');
      spacer.style.height = '1500px';
      route.append(spacer);
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const ended = new Promise(resolve => scroller.addEventListener('scrollend', resolve, { once: true }));
      // The box's top just above the view's top, so the element at the top of the view is a row in it.
      scroller.scrollTop += Math.round(list.getBoundingClientRect().top - edge + 20);
      await ended;
      const r = list.getBoundingClientRect(), c = scroller.getBoundingClientRect();
      return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + 200), top: Math.round(r.top), inside: list.contains(document.elementFromPoint(c.left + c.width / 2, edge + 1)) };
    });
    expect(box.inside, 'a row of the box at the top of the view ' + JSON.stringify(box)).toBe(true);
    const before = await scrollTop(page);
    if (how === 'wheel') {
      await page.mouse.move(box.x, box.y);
      await page.mouse.wheel(0, 400);
    } else await page.evaluate(() => { document.querySelector('#fold-nested').scrollTop = 400; });
    await expect.poll(async () => { const read = () => page.evaluate(() => document.querySelector('#fold-nested').scrollTop); const a = await read(); await page.waitForTimeout(200); return a > 0 && a === await read(); }).toBe(true);
    expect(await scrollTop(page), 'the box took the scroll, not the frame').toBe(before);
    for (const size of [{ width: 344, height: 882 }, { width: 829, height: 690 }]) {
      await page.setViewportSize(size);
      await frames(page);
      const after = await page.evaluate(() => ({ scrollTop: document.querySelector('.workspace-content').scrollTop, list: document.querySelector('#fold-nested').scrollTop, top: Math.round(document.querySelector('#fold-nested').getBoundingClientRect().top) }));
      expect(Math.abs(after.top - box.top), size.width + 'x' + size.height + ' the box keeps its place ' + JSON.stringify({ before, box, after })).toBeLessThanOrEqual(2);
    }
  });

  // A tap that opens a news item at an unfolded size changes what the remembered scrollTop shows: the trip back anchors
  // per step. Per step composes on / and lands where the remembered scrollTop would, so a block added above the view
  // after the tap tells them apart: the anchor stays in view with it, the remembered scrollTop would not count it.
  test('folding after a tap that opens an item anchors per step', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/');
    const start = await markAnchor(page);
    await page.setViewportSize({ width: 690, height: 829 });
    await frames(page);
    // An item on screen, tapped where it is: no scroll brings it there.
    const item = await page.evaluate(() => {
      const top = document.querySelector('.workspace-header').getBoundingClientRect().bottom;
      const summary = [...document.querySelectorAll('.workspace-content details:not([open]) > summary')].find(e => { const r = e.getBoundingClientRect(); return r.top > top && r.bottom < innerHeight; });
      if (!summary) return null;
      summary.parentElement.setAttribute('data-fold-item', '');
      const r = summary.getBoundingClientRect();
      return { x: Math.round(r.left + Math.min(40, r.width / 2)), y: Math.round(r.top + r.height / 2), scrollTop: document.querySelector('.workspace-content').scrollTop };
    });
    expect(item, 'a closed news item on screen at 690x829').not.toBeNull();
    await page.touchscreen.tap(item.x, item.y);
    await expect(page.locator('[data-fold-item]')).toHaveAttribute('open', '');
    await frames(page);
    expect(await scrollTop(page), 'the tap scrolled nothing').toBe(item.scrollTop);
    await page.evaluate(async () => { const block = document.createElement('div'); block.style.height = '300px'; document.querySelector('.route-view').prepend(block); await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))); });
    await page.evaluate(() => {
      const scroller = document.querySelector('.workspace-content');
      for (const el of document.querySelectorAll('[data-fold-anchor]')) el.removeAttribute('data-fold-anchor');
      let depth = 0;
      for (let el = document.elementFromPoint(innerWidth / 2, document.querySelector('.workspace-header').getBoundingClientRect().bottom + 24); el && el !== scroller; el = el.parentElement) el.setAttribute('data-fold-anchor', String(depth++));
    });
    for (const size of [{ width: 829, height: 690 }, { width: 344, height: 882 }]) {
      await page.setViewportSize(size);
      await frames(page);
    }
    const shown = await page.evaluate(() => { const r = [...document.querySelectorAll('[data-fold-anchor]')].sort((a, b) => a.dataset.foldAnchor - b.dataset.foldAnchor)[0].getBoundingClientRect(); return { top: Math.round(r.top), bottom: Math.round(r.bottom), from: Math.round(document.querySelector('.workspace-header').getBoundingClientRect().bottom) }; });
    const back = await scrollTop(page);
    expect(shown.bottom > shown.from && shown.top < 882, 'start ' + start + ', back ' + back + ' ' + JSON.stringify(shown)).toBe(true);
    expect(Math.abs(back - start), 'not the remembered position ' + JSON.stringify({ start, back })).toBeGreaterThan(2);
  });
  // A page that got shorter while the view was unfolded: the return stops at the bottom, and once the re-render is over a
  // later height change below the view moves nothing.
  test('folding back onto a shorter page lets a later height change alone', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/watch');
    const start = await page.evaluate(async () => {
      const scroller = document.querySelector('.workspace-content');
      const spacer = Object.assign(document.createElement('div'), { id: 'fold-spacer' });
      spacer.style.height = '2000px';
      document.querySelector('.route-view').append(spacer);
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const ended = new Promise(resolve => scroller.addEventListener('scrollend', resolve, { once: true }));
      scroller.scrollTop = scroller.scrollHeight - scroller.clientHeight - 300;
      if (!scroller.scrollTop) return 0;
      await ended;
      return scroller.scrollTop;
    });
    expect(start).toBeGreaterThan(0);
    await page.setViewportSize({ width: 690, height: 829 });
    await frames(page);
    // Shrunk rather than removed: Chromium puts back the offset a removed node clamped once the page grows again, on main too.
    await page.evaluate(() => { document.querySelector('#fold-spacer').style.height = '0px'; });
    await frames(page);
    await page.setViewportSize({ width: 344, height: 882 });
    await frames(page);
    const back = await scrollTop(page);
    expect(back, 'the shorter page stops the return').toBeLessThan(start - 2);
    // Past the 250ms the shell gives a return (WorkspaceShell.tsx).
    await page.waitForTimeout(400);
    await page.evaluate(async () => {
      const block = document.createElement('div');
      block.style.height = '2000px';
      document.querySelector('.route-view').append(block);
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
    await frames(page);
    // Chromium itself puts back the offset its own re-render clamped (1503 to 1450 at 344x882, the same on 02cb1376), so the
    // check is that the view is not taken to the position remembered before the page got shorter.
    const after = await scrollTop(page);
    expect(after, 'start ' + start + ', back ' + back + ', after ' + after).toBeLessThan(start - 2);
  });
  // The shell's anchor (WorkspaceShell.tsx) beside the browser's own scroll anchoring.
  const anchorTop = page => page.evaluate(() => Math.round(document.querySelector('[data-fold-anchor]').getBoundingClientRect().top));
  const markAnchor = page => page.evaluate(async () => {
    const scroller = document.querySelector('.workspace-content');
    // The shell re-reads its anchor the frame after a box in the scroller resizes: a re-render still running from the last
    // width change would read it after a fling's first step, one stacked cell lower than the element marked here (39px on
    // /watch at 344). Wait for two frames with no resize, so the shell's last read is at the position marked.
    await new Promise(resolve => {
      let still = 0;
      const observer = new ResizeObserver(() => { still = 0; });
      for (const el of [scroller, ...scroller.children]) observer.observe(el);
      const tick = () => { if (++still > 2) { observer.disconnect(); resolve(); } else requestAnimationFrame(tick); };
      requestAnimationFrame(tick);
    });
    for (const el of document.querySelectorAll('[data-fold-anchor]')) el.removeAttribute('data-fold-anchor');
    const target = Math.round((scroller.scrollHeight - scroller.clientHeight) / 2);
    if (Math.abs(scroller.scrollTop - target) >= 1) {
      const ended = new Promise(resolve => scroller.addEventListener('scrollend', resolve, { once: true }));
      scroller.scrollTop = target;
      await ended;
    }
    // Use the shell's sample point just below the header. Responsive cards can put
    // the next table cell 24px below the header even when the anchor has stayed put.
    const rect = scroller.getBoundingClientRect();
    const top = document.querySelector('.workspace-header').getBoundingClientRect().bottom + 1;
    const anchor = document.elementsFromPoint(rect.left + rect.width / 2, top)
      .find(el => el !== scroller && scroller.contains(el));
    anchor.setAttribute('data-fold-anchor', '');
    return scroller.scrollTop;
  });
  test('the anchor holds when content above it grew without a scroll, then the width changes', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/watch');
    await markAnchor(page);
    // A card above finishes loading; the browser's anchoring keeps the view, the shell must not undo it later.
    await page.evaluate(async () => { const block = document.createElement('div'); block.style.height = '300px'; document.querySelector('.route-view').prepend(block); await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))); });
    const before = await anchorTop(page);
    await page.setViewportSize({ width: 690, height: 829 });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    expect(Math.abs((await anchorTop(page)) - before)).toBeLessThanOrEqual(2);
  });
  test('a width change during a fling writes nothing while it moves and is corrected once it ends', async ({ page }) => {
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/watch');
    // Without a fling the same width change is corrected: a correction is due.
    let start = await markAnchor(page), before = await anchorTop(page);
    await page.setViewportSize({ width: 690, height: 829 });
    await frames(page);
    expect(await scrollTop(page), 'a correction is due').not.toBe(start);
    expect(Math.abs((await anchorTop(page)) - before), 'corrected without a fling').toBeLessThanOrEqual(2);
    await page.setViewportSize({ width: 344, height: 882 });
    await frames(page);
    start = await markAnchor(page);
    before = await anchorTop(page);
    // The shape of a touch fling: scrollTop moves every frame, and no scrollend comes until it stops (the engine's
    // scrollend after each programmatic step is held back at the window).
    await page.evaluate(() => {
      const scroller = document.querySelector('.workspace-content');
      window.__fling = true;
      window.__flung = 0;
      window.addEventListener('scrollend', event => { if (window.__fling) event.stopImmediatePropagation(); }, { capture: true });
      const tick = () => { if (!window.__fling) return; scroller.scrollTop += 4; window.__flung += 4; requestAnimationFrame(tick); };
      tick();
    });
    await frames(page);
    await frames(page);
    await page.setViewportSize({ width: 690, height: 829 });
    await frames(page);
    const moved = await page.evaluate(() => ({ top: document.querySelector('.workspace-content').scrollTop, flung: window.__flung }));
    expect(moved.flung, 'the fling moved before the width change').toBeGreaterThan(8);
    expect(moved.top, 'nothing written while moving').toBe(start + moved.flung);
    const flung = await page.evaluate(() => { window.__fling = false; document.querySelector('.workspace-content').dispatchEvent(new Event('scrollend')); return window.__flung; });
    await frames(page);
    // The anchor moved by the distance flung and no more: the correction is the layout change alone.
    expect(Math.abs((await anchorTop(page)) - (before - flung)), 'corrected after the fling').toBeLessThanOrEqual(2);
  });
  // An engine without scrollend (Safari and WKWebView until recently): the anchor read after a scroll still holds.
  test('without scrollend the anchor is current when the width changes', async ({ page }) => {
    await page.addInitScript(() => {
      for (const target of [window, Window.prototype, Document.prototype, Element.prototype, HTMLElement.prototype]) delete target.onscrollend;
      const add = EventTarget.prototype.addEventListener;
      EventTarget.prototype.addEventListener = function (type, ...rest) { if (type !== 'scrollend') return add.call(this, type, ...rest); };
      add.call(window, 'scroll', () => { window.__lastScroll = performance.now(); }, { capture: true, passive: true });
    });
    await page.setViewportSize({ width: 344, height: 882 });
    await open(page, '/watch');
    expect(await page.evaluate(() => 'onscrollend' in window)).toBe(false);
    await page.evaluate(() => {
      const scroller = document.querySelector('.workspace-content');
      scroller.scrollTop = Math.round((scroller.scrollHeight - scroller.clientHeight) / 2);
    });
    // The shell's stand-in timer runs 150ms after the last scroll event: wait until the page has been quiet longer.
    await page.waitForFunction(() => window.__lastScroll && performance.now() - window.__lastScroll > 300);
    const start = await markAnchor(page);
    const before = await anchorTop(page);
    await page.setViewportSize({ width: 690, height: 829 });
    await frames(page);
    expect(await scrollTop(page), 'a correction is due').not.toBe(start);
    expect(Math.abs((await anchorTop(page)) - before)).toBeLessThanOrEqual(2);
  });
  // The volume band follows the pane's height even when both price margins stay clamped (968x412 to 882x344).
  test('the volume band is re-sized when a fold makes the pane shorter', async ({ page }) => {
    await page.setViewportSize({ width: 968, height: 412 });
    await open(page, '/desk');
    await page.setViewportSize({ width: 882, height: 344 });
    await settle(page);
    await settledMotion(page);
    const problems = await page.evaluate(inspect, { chart: {}, fold: true });
    expect(problems.filter(line => /volume/.test(line))).toEqual([]);
  });
  test('from 1180: the rail toggle keeps the top element in place, and a height change moves nothing', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await open(page, '/watch');
    await markAnchor(page);
    const before = await anchorTop(page);
    const width = await page.evaluate(() => document.querySelector('.workspace-content').clientWidth);
    await page.locator('.workspace-rail-toggle').click();
    await expect.poll(() => page.evaluate(() => document.querySelector('.workspace-content').clientWidth)).not.toBe(width);
    await settledMotion(page);
    expect(Math.abs((await anchorTop(page)) - before), 'rail toggle').toBeLessThanOrEqual(2);
    const held = await page.evaluate(() => document.querySelector('.workspace-content').scrollTop);
    await page.setViewportSize({ width: 1280, height: 700 });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    expect(await page.evaluate(() => document.querySelector('.workspace-content').scrollTop), 'height change').toBe(held);
  });

  // Half-folded, through Chromium's emulation (raw CDP; Playwright has no API for it). Chromium 149 applies a display
  // feature only through the device metrics override, so the feature goes there too; nothing may call setViewportSize after.
  async function halfFold(page, { width, height }, feature, posture) {
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Emulation.setDisplayFeaturesOverride', { features: [feature] });
    await cdp.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false, displayFeature: feature });
    if (posture) await cdp.send('Emulation.setDevicePostureOverride', { posture: { type: posture } });
    await expect.poll(() => page.evaluate(() => window.viewport?.segments?.length)).toBe(2);
    await settle(page);
    return cdp;
  }
  // Boxes of the desk's parts, and every visible control (clipped to its scrollers) that starts before the fold's far
  // edge and ends after its near edge. A scrim covers the whole window by design.
  const deskBoxes = page => page.evaluate(() => {
    const box = s => { const e = document.querySelector(s); const r = e?.getBoundingClientRect(); return r && r.width ? { left: Math.round(r.left), top: Math.round(r.top), right: Math.round(r.right), bottom: Math.round(r.bottom) } : null; };
    const segments = window.viewport?.segments?.map(s => ({ x: s.x, y: s.y, width: s.width, height: s.height })) || [];
    const across = [];
    if (segments.length === 2) {
      const vertical = segments[1].x > 0;
      const near = vertical ? segments[0].x + segments[0].width : segments[0].y + segments[0].height, far = vertical ? segments[1].x : segments[1].y;
      for (const el of document.querySelectorAll('button,a[href],input,select,textarea,[role="tab"],summary')) {
        if (!el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }) || el.closest('[inert],.workspace-scrim')) continue;
        const r = el.getBoundingClientRect(), v = { l: r.left, t: r.top, r: r.right, b: r.bottom };
        for (let p = el.parentElement; p; p = p.parentElement) {
          const s = getComputedStyle(p), b = p.getBoundingClientRect();
          if (s.overflowX !== 'visible') { v.l = Math.max(v.l, b.left); v.r = Math.min(v.r, b.right); }
          if (s.overflowY !== 'visible') { v.t = Math.max(v.t, b.top); v.b = Math.min(v.b, b.bottom); }
        }
        if (v.r - v.l < 1 || v.b - v.t < 1) continue;
        const [a, b] = vertical ? [v.l, v.r] : [v.t, v.b];
        if (a < far - 0.5 && b > near + 0.5) across.push((el.getAttribute('aria-label') || el.textContent).trim().slice(0, 20));
      }
    }
    return { segments, chart: box('#chart'), inspector: box('.studio-inspector'), toolbar: box('.studio-toolbar'), zoom: box('.studio-zoom'), dialog: box('dialog[open]:not(.ui-drawer)') || box('dialog[open]'), across };
  });
  const within = (inner, outer) => inner.left >= outer.x - 1 && inner.top >= outer.y - 1 && inner.right <= outer.x + outer.width + 1 && inner.bottom <= outer.y + outer.height + 1;

  // Every control of the tool row shown whole (none clipped or scrolled out of sight), and no group hairline drawn where
  // the row wraps, since a wrapped row would start or end on one.
  const toolRow = page => page.evaluate(() => {
    const bar = document.querySelector('.studio-toolbar'), b = bar.getBoundingClientRect(), out = [];
    for (const el of bar.querySelectorAll('button, a[href], [role="button"]')) {
      if (!el.checkVisibility()) continue;
      const r = el.getBoundingClientRect();
      if (r.left < b.left - 1 || r.right > b.right + 1 || r.top < b.top - 1 || r.bottom > b.bottom + 1) out.push('cut: ' + (el.getAttribute('aria-label') || el.title || el.textContent.trim()));
    }
    for (const group of bar.querySelectorAll(':scope > *')) for (const part of ['::before', '::after']) {
      const s = getComputedStyle(group, part);
      if (s.content !== 'none' && s.display !== 'none' && parseFloat(s.width) <= 2) out.push('hairline ' + part + ' on ' + group.className);
    }
    return out;
  });
  test('every rail item is reachable on a short screen', async ({ page }) => {
    await page.setViewportSize({ width: 882, height: 344 });
    await open(page, '/desk');
    const unreachable = await page.evaluate(() => {
      const rail = document.querySelector('.workspace-sidebar'), out = [];
      for (const el of rail.querySelectorAll('a[href], button')) {
        if (!el.checkVisibility()) continue;
        el.scrollIntoView({ block: 'nearest', behavior: 'instant' });
        const r = el.getBoundingClientRect(), hit = document.elementFromPoint((r.left + r.right) / 2, (r.top + r.bottom) / 2);
        if (r.top < -1 || r.bottom > innerHeight + 1 || !hit || !(hit === el || el.contains(hit))) out.push(el.getAttribute('aria-label') || el.textContent.trim());
      }
      return out;
    });
    expect(unreachable).toEqual([]);
  });
  test('tabletop: the chart fills the top segment, the controls and the inspector the bottom one, a dialog stays in one', async ({ page }) => {
    await page.setViewportSize({ width: 829, height: 690 });
    await open(page, '/desk');
    await halfFold(page, { width: 829, height: 690 }, { orientation: 'horizontal', offset: 345, maskLength: 0 }, 'folded');
    const m = await deskBoxes(page);
    const [top, bottom] = m.segments;
    expect(m.chart.bottom).toBeLessThanOrEqual(top.y + top.height + 1);
    expect(m.chart.bottom).toBeGreaterThanOrEqual(top.y + top.height - 4);
    for (const part of ['toolbar', 'zoom', 'inspector']) expect(m[part].top, part).toBeGreaterThanOrEqual(bottom.y);
    expect(m.inspector.bottom).toBeLessThanOrEqual(bottom.y + bottom.height);
    expect(m.across).toEqual([]);
    expect(await toolRow(page), 'tool row').toEqual([]);
    // The inspector panel scrolls inside its own box.
    expect(await page.locator('.studio-inspector').evaluate(el => /auto|scroll/.test(getComputedStyle(el).overflowY) && el.scrollHeight > el.clientHeight)).toBe(true);
    // The status line sits on the plot above the time axis, clear of the axis labels.
    const footer = await page.locator('.studio-chart-footer').boundingBox();
    expect(footer.y + footer.height, 'source line above the time axis').toBeLessThanOrEqual(m.chart.bottom - 20);
    await openSettings(page);
    const d = await deskBoxes(page);
    expect(within(d.dialog, d.segments[0]) || within(d.dialog, d.segments[1]), JSON.stringify(d.dialog)).toBe(true);
    expect(d.across).toEqual([]);
    await page.keyboard.press('Escape');
    if (await page.locator('.workspace-shell.is-menu-open').count()) await page.getByRole('button', { name: '收起导航' }).first().click({ position: { x: 8, y: 8 } });
    // The command palette in the top segment, the 更多 sheet in the bottom one.
    await page.keyboard.press('ControlOrMeta+k');
    const palette = await page.getByRole('dialog').filter({ has: page.getByRole('combobox') }).boundingBox();
    expect(within({ left: palette.x, top: palette.y, right: palette.x + palette.width, bottom: palette.y + palette.height }, top), 'palette ' + JSON.stringify(palette)).toBe(true);
    await page.keyboard.press('Escape');
    await page.locator('.workspace-tabbar').getByRole('button', { name: '更多' }).click();
    const sheet = await page.locator('#workspace-drawer').boundingBox();
    expect(within({ left: sheet.x, top: sheet.y, right: sheet.x + sheet.width, bottom: sheet.y + sheet.height }, bottom), 'more sheet ' + JSON.stringify(sheet)).toBe(true);
  });

  // Tool-row buttons clipped by a scroller or past the segment's right edge.
  const cutTools = (page, seg) => page.locator('.studio-toolbar button').evaluateAll((els, seg) => els.filter(el => el.checkVisibility()).filter(el => { const r = el.getBoundingClientRect(); let v = { l: r.left, r: r.right }; for (let p = el.parentElement; p; p = p.parentElement) if (getComputedStyle(p).overflowX !== 'visible') { const b = p.getBoundingClientRect(); v = { l: Math.max(v.l, b.left), r: Math.min(v.r, b.right) }; } return v.r - v.l < r.width - 1 || r.right > seg.x + seg.width + 1; }).map(el => el.textContent.trim() || el.getAttribute('aria-label')), seg);

  for (const [name, size, feature] of [
    ['Galaxy Z Fold 5', { width: 690, height: 829 }, { orientation: 'vertical', offset: 345, maskLength: 0 }],
    ['Surface Duo', { width: 1114, height: 720 }, { orientation: 'vertical', offset: 540, maskLength: 34 }],
  ]) test('book ' + name + ': the chart and the inspector split on the fold, a dialog and the drawer stay in one segment', async ({ page }) => {
    await page.setViewportSize(size);
    await open(page, '/desk');
    await halfFold(page, size, feature, 'folded');
    const m = await deskBoxes(page);
    const [left, right] = m.segments;
    expect(Math.abs(m.chart.right - (left.x + left.width)), 'chart ends at the fold ' + JSON.stringify(m.chart)).toBeLessThanOrEqual(1);
    expect(Math.abs(m.inspector.left - right.x), 'inspector starts at the fold ' + JSON.stringify(m.inspector)).toBeLessThanOrEqual(1);
    // No tab of the dock lies across the fold.
    const tabs = await page.locator('.workspace-tab').evaluateAll(els => els.filter(el => el.checkVisibility()).map(el => { const r = el.getBoundingClientRect(); return { left: r.left, right: r.right, label: el.textContent.trim() }; }));
    expect(tabs.filter(t => t.left < right.x - 0.5 && t.right > left.x + left.width + 0.5), 'tabs across the fold').toEqual([]);
    // A narrow chart segment (the Fold; the phone rules apply): no control floats over a candle or a volume bar, and every
    // tool-row button shows whole. The Duo's 540px segment keeps the tablet layout, tools on the plot.
    if (size.width <= 1040) expect((await page.evaluate(inspect, { chart: {}, fold: true, float: true })).filter(p => /floats over|candles under/.test(p))).toEqual([]);
    if (size.width <= 1040) expect(await cutTools(page, left), 'tool-row buttons cut').toEqual([]);
    if (size.width <= 1040) expect(await toolRow(page), 'tool row').toEqual([]);
    await openSettings(page);
    const d = await deskBoxes(page);
    expect(within(d.dialog, d.segments[0]) || within(d.dialog, d.segments[1]), 'settings ' + JSON.stringify(d.dialog)).toBe(true);
    await page.keyboard.press('Escape');
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    // Settings opened from the 更多 sheet on a tab-bar width; the sheet closes too.
    if (await page.locator('.workspace-shell.is-menu-open').count()) await page.getByRole('button', { name: '收起导航' }).first().click({ position: { x: 8, y: 8 } }); // the scrim's corner, outside the sheet
    await expect(page.locator('.workspace-shell.is-menu-open')).toHaveCount(0);
    await page.getByRole('button', { name: '选择标的', exact: true }).click();
    await expect(page.getByRole('dialog', { name: '自选列表', exact: true })).toBeVisible();
    const w = await deskBoxes(page);
    expect(within(w.dialog, w.segments[0]) || within(w.dialog, w.segments[1]), 'drawer ' + JSON.stringify(w.dialog)).toBe(true);
    // The 更多 sheet in the second segment (on a tab-bar width).
    await page.keyboard.press('Escape');
    const more = page.locator('.workspace-tabbar').getByRole('button', { name: '更多' });
    if (!tabBar(size)) await expect(more).toBeHidden();
    else {
      await expect(more).toBeVisible();
      await more.click();
      const sheet = await page.locator('#workspace-drawer').boundingBox();
      expect(within({ left: sheet.x, top: sheet.y, right: sheet.x + sheet.width, bottom: sheet.y + sheet.height }, right), 'more sheet ' + JSON.stringify(sheet)).toBe(true);
    }
  });

  // The English labels are the longer ones: the six periods and every other tool still show whole on the Fold's half.
  test('book Galaxy Z Fold 5 in English: every tool-row button shows whole', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    const size = { width: 690, height: 829 };
    await page.setViewportSize(size);
    await open(page, '/desk');
    await halfFold(page, size, { orientation: 'vertical', offset: 345, maskLength: 0 }, 'folded');
    await expect(page.getByRole('group', { name: 'Chart period' }).getByRole('button')).toHaveText(['5 min', '15 min', '1 hour', '4 hours', 'Daily', 'Weekly']);
    expect(await cutTools(page, (await deskBoxes(page)).segments[0]), 'tool-row buttons cut').toEqual([]);
    expect(await toolRow(page), 'tool row').toEqual([]);
  });

  // Without a reported posture or segments (every browser but Chrome and Edge, and those on a flat screen) nothing moves;
  // clearing the emulation puts every part back.
  test('without posture or segments the desk is unchanged', async ({ page }) => {
    for (const [size, feature] of [[{ width: 829, height: 690 }, { orientation: 'horizontal', offset: 345, maskLength: 0 }], [{ width: 690, height: 829 }, { orientation: 'vertical', offset: 345, maskLength: 0 }]]) {
      await page.setViewportSize(size);
      await open(page, '/desk');
      expect(await page.evaluate(() => [matchMedia('(device-posture: folded)').matches, matchMedia('(vertical-viewport-segments: 2)').matches, matchMedia('(horizontal-viewport-segments: 2)').matches])).toEqual([false, false, false]);
      const plain = await deskBoxes(page);
      const cdp = await halfFold(page, size, feature, 'folded');
      expect(await deskBoxes(page)).not.toEqual(plain);
      await cdp.send('Emulation.clearDevicePostureOverride');
      await cdp.send('Emulation.clearDisplayFeaturesOverride');
      await cdp.send('Emulation.setDeviceMetricsOverride', { ...size, deviceScaleFactor: 1, mobile: false });
      await expect.poll(() => page.evaluate(() => window.viewport?.segments?.length)).toBe(1);
      await settle(page);
      expect(await deskBoxes(page)).toEqual(plain);
    }
  });
});
