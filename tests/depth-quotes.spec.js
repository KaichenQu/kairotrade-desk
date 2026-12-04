const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');
const { mockPreviewAccount } = require('./helpers/preview-account');

const indices = { SPY: 512.34, QQQ: 432.19, DIA: 382.67, IWM: 218.47 };
const nextPrice = 1002.91;
const sector = { id: 'technology', ticker: 'XLK', label: '科技', labelEn: 'Technology', leaders: [], price: 230, previousClose: 228, changePct: 0.88, status: 'ready', provenance: { id: 'fixture', label: 'Fixture' } };

async function setup(page, theme, signedIn = false) {
  if (signedIn) await mockAccount(page);
  else await mockPreviewAccount(page);
  await page.addInitScript(theme => {
    localStorage.setItem('ab-lang', 'en');
    localStorage.setItem('ab-theme-v2', theme);
    localStorage.setItem('ab-market-colors', 'us');
    localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:AAPL']));
    localStorage.setItem('ab-symbol', 'NVDA');
    localStorage.setItem('ab-exchange', 'NASDAQ');
    localStorage.setItem('ab-interval-v2', '5m');
  }, theme);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.setViewportSize({ width: 1440, height: 900 });
}

function trackFirstPaint(page, selector) {
  return page.addInitScript(selector => {
    const paints = window.quotePaints = [];
    function sample() {
      const quote = document.querySelector(selector);
      if (!quote || !quote.hasAttribute('aria-label')) return;
      const figure = quote.firstElementChild;
      const style = getComputedStyle(figure);
      const color = style.color;
      const width = quote.getBoundingClientRect().width;
      const timing = figure.getAnimations().at(0)?.effect.getComputedTiming();
      const opacity = [quote.closest('.ui-stat-value'), quote, figure].filter(Boolean)
        .reduce((value, element) => value * Number(getComputedStyle(element).opacity), 1);
      paints.push({ text: quote.textContent, label: quote.getAttribute('aria-label'), width, textWidth: figure.getBoundingClientRect().width, color,
        opacity, duration: timing?.duration ?? 0, translate: style.translate });
    }
    // Mutation delivery catches the committed quote before its first paint. rAF samples the roll.
    new MutationObserver(sample).observe(document, { subtree: true, childList: true, attributes: true, attributeFilter: ['aria-label'] });
    function frame() {
      sample();
      requestAnimationFrame(frame);
    }
    requestAnimationFrame(frame);
  }, selector);
}

async function expectOnlyObservedQuotes(page, first, next, intrinsicWidth = false) {
  await expect.poll(() => page.evaluate(next => window.quotePaints.some(paint => paint.text === next && paint.translate === 'none'), next)).toBe(true);
  const paints = await page.evaluate(() => window.quotePaints);
  expect(paints[0]).toMatchObject({ text: first, label: first, opacity: 1, duration: 0 });
  expect(paints.filter(paint => paint.text === next && paint.duration === 520).length).toBeGreaterThan(1);
  for (const paint of paints) {
    expect([first, next]).toContain(paint.text);
    expect(paint.label).toBe(paint.text);
    expect(paint.opacity).toBe(1);
    expect(paint.color).not.toMatch(/transparent|rgba\(.*[, ]0\)$/);
    expect(paint.width).toBeCloseTo(intrinsicWidth ? paint.textWidth : paints[0].width, 2);
  }
}

async function geometry(card, foreground) {
  return card.evaluate((card, foreground) => {
    const elements = [card, ...foreground.map(selector => card.querySelector(selector))];
    return elements.map(element => {
      const style = getComputedStyle(element);
      const { x, y, width, height } = element.getBoundingClientRect();
      const hit = document.elementFromPoint(x + width / 2, y + height / 2);
      return { x, y, width, height, transform: style.transform, translate: style.translate, scale: style.scale, hit: element.contains(hit) };
    });
  }, foreground);
}

async function expectFlatDuringTilt(page, card, foreground) {
  const backplate = card.locator('[data-mk-backplate]');
  await card.scrollIntoViewIfNeeded();
  await expect(backplate).toHaveCSS('pointer-events', 'none');
  const flat = await backplate.evaluate(el => getComputedStyle(el).transform);
  const before = await geometry(card, foreground);
  expect(before.every(item => item.transform === 'none' && item.translate === 'none' && item.scale === 'none')).toBe(true);
  await card.hover({ position: { x: 12, y: 12 } });
  await expect.poll(() => backplate.evaluate(el => getComputedStyle(el).transform)).not.toBe(flat);
  await expect.poll(() => backplate.evaluate(el => getComputedStyle(el, '::after').opacity)).toBe('1');
  await expect.poll(() => card.evaluate(el => getComputedStyle(el, '::before').opacity)).toBe('1');
  expect(await geometry(card, foreground)).toEqual(before);
  await page.mouse.move(1, 1);
  await expect.poll(() => backplate.evaluate(el => getComputedStyle(el).transform)).toBe(flat);
}

for (const theme of ['light', 'dark']) {
  test(`the index strip registers its four symbols and reads real quotes in ${theme}`, async ({ page }) => {
    await setup(page, theme);
    await trackFirstPaint(page, '[data-depth-symbol="SPY"] .ui-motion-number');
    const initialTime = Date.now();
    await page.clock.setSystemTime(initialTime);
    await page.route('**/api/market-heatmap?*', route => route.fulfill({ json: { market: 'us', sectors: [sector] } }));
    const values = { ...indices, AAPL: 220, XLK: 230, 'MES=F': 5900, 'MNQ=F': 20500, 'MGC=F': 2643, 'MCL=F': 73 };
    const requests = [];
    await page.route('**/api/quotes?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      requests.push(symbols);
      return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter(symbol => values[symbol]).map(symbol => [symbol, { price: values[symbol], prevClose: values[symbol] - 1 }])) } });
    });
    const sparkRequests = [];
    await page.route('**/api/spark?*', route => {
      const params = new URL(route.request().url()).searchParams;
      const symbols = params.get('symbols').split(',');
      if (params.get('range') === '1d') sparkRequests.push(symbols);
      return route.fulfill({ json: Object.fromEntries(symbols.filter(symbol => values[symbol]).map(symbol => [symbol, {
        timestamp: [1795024800, 1795025100], close: [(indices[symbol] || values[symbol]) - 0.25, values[symbol]],
        previousClose: (indices[symbol] || values[symbol]) - 1,
      }])) });
    });
    await page.goto('/?market=favorites');
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    const strip = page.getByRole('group', { name: 'Major indices' });
    const card = strip.locator('[data-depth-symbol="SPY"]');
    const table = page.locator('.rw-market-table tbody');
    const prices = strip.locator('.ui-stat-value');
    await expect(table).toContainText('220.00');
    await expect(strip.locator('a[data-mk-spot]')).toHaveCount(4);
    const backplates = strip.locator('[data-mk-backplate]');
    const surfaces = await backplates.evaluateAll(elements => elements.map(element => {
      const { backgroundColor, boxShadow } = getComputedStyle(element);
      return `${backgroundColor} ${boxShadow}`;
    }));
    expect(surfaces).toHaveLength(4);
    expect(new Set(surfaces).size).toBe(1);
    // The cards register their own symbols, so IWM has a price on the watchlist tab too.
    await expect(prices).toHaveText(['512.34', '432.19', '382.67', '218.47']);
    expect(sparkRequests.flat()).toContain('IWM');
    await page.getByRole('button', { name: 'Indices', exact: true }).click();
    await expect(prices).toHaveText(['512.34', '432.19', '382.67', '218.47']);
    await expect(strip.locator('.ui-stat-spark svg')).toHaveCount(4);
    await expectFlatDuringTilt(page, card, ['.ui-stat-value', '.ui-stat-spark svg']);
    for (const [category, last] of [['Futures', '5,900.00'], ['Sectors', '230.00'], ['Watchlist', '220.00']]) {
      await page.getByRole('button', { name: category, exact: true }).click();
      await expect(table).toContainText(last);
      await expect(prices).toHaveText(['512.34', '432.19', '382.67', '218.47']);
      await expect(strip.locator('.ui-stat-spark svg')).toHaveCount(4);
    }

    const contrast = await strip.locator('[data-depth-symbol="QQQ"]').evaluate(tile => {
      const luminance = color => {
        const channels = color.match(/[\d.]+/g).slice(0, 3).map(Number).map(channel => channel / 255);
        const linear = channels.map(n => n <= .04045 ? n / 12.92 : ((n + .055) / 1.055) ** 2.4);
        return .2126 * linear[0] + .7152 * linear[1] + .0722 * linear[2];
      };
      const foreground = luminance(getComputedStyle(tile.querySelector('.ui-stat-change')).color);
      const background = luminance(getComputedStyle(tile.querySelector('[data-mk-backplate]')).backgroundColor);
      return (Math.max(foreground, background) + .05) / (Math.min(foreground, background) + .05);
    });
    await expect(strip.locator('[data-depth-symbol="QQQ"] .ui-stat-change')).toHaveText('+0.23%');
    expect(contrast).toBeGreaterThanOrEqual(4.5);

    const previousRequests = sparkRequests.length;
    values.SPY = nextPrice;
    await page.clock.setSystemTime(initialTime + 160000);
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await expect(card.getByRole('img', { name: '1,002.91', exact: true })).toBeVisible();
    expect(sparkRequests.slice(previousRequests).flat()).toContain('IWM');
    await expectOnlyObservedQuotes(page, '512.34', '1,002.91');

    for (const width of [1440, 1024, 681, 390]) {
      await page.setViewportSize({ width, height: 900 });
      expect(await prices.evaluateAll(values => values.flatMap(value => {
        const label = value.firstElementChild.firstElementChild;
        const { left, right } = label.getBoundingClientRect();
        const bounds = value.getBoundingClientRect();
        return left >= bounds.left && right <= bounds.right ? [] : [{ text: label.textContent, width: right - left, available: bounds.width }];
      })), `${width}px viewport`).toEqual([]);
    }
  });

  test(`the plans keep amounts, limits and their action flat during ${theme} tilt`, async ({ page }) => {
    await setup(page, theme, true);
    await page.route('**/api/credits', route => route.fulfill({ json: { enabled: true, plan: 'free', currency: 'CNY', balanceUnits: 0, unitsPerYuan: 100000000, dailyFreeQuestionsLimit: 10 } }));
    await page.route('**/api/packs', route => route.fulfill({ json: { packs: [], afdianUrl: 'https://afdian.example/', basic: { priceCny: 0, dailyFlash: 10 }, plans: [{ id: 'pro', priceCny: 50, dailyFlash: 100 }, { id: 'max', priceCny: 200, dailyFlash: 200 }] } }));
    await page.goto('/research');
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    await page.locator('.credits-badge').click();
    const dialog = page.getByRole('dialog', { name: 'Plans' });
    const pro = dialog.locator('#plan-pro');
    await expect(dialog.locator('.plan[data-mk-spot]')).toHaveCount(3);
    await expect(pro.locator('.plan-amount')).toHaveText('¥50');
    await expect(pro.locator('.plan-rows dd').first()).toHaveText('10x Basic');
    const action = pro.getByRole('link', { name: /Get Pro/ });
    await expect(action).toBeVisible();
    await action.scrollIntoViewIfNeeded();
    // The shared dialog can still be entering after the billing fixture resolves.
    await dialog.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished.catch(() => {}))));
    await expectFlatDuringTilt(page, pro, ['.plan-amount', '.plan-rows dd', '.ui-button']);
    expect((await geometry(pro, ['.ui-button'])).at(-1).hit).toBe(true);
  });
}

test('Desk paints only real complete closes and jumps immediately under reduced motion', async ({ page }) => {
  await setup(page, 'light');
  await trackFirstPaint(page, '.studio-price');
  const bars = close => Array.from({ length: 24 }, (_, index) => ({
    time: new Date(Date.UTC(2026, 9, index + 1)).toISOString(), open: close - 1, high: close + 1, low: close - 2, close, volume: 1000 + index,
  }));
  await page.route('**/api/bars?*', route => route.fulfill({ json: { bars: bars(279.5), source: 'Fixture', delayed: true } }));
  await page.addInitScript(() => {
    window.EventSource = class extends EventTarget {
      constructor(url) {
        super();
        if (new URL(url, location.href).searchParams.get('symbol') === 'NVDA') window.deskStream = this;
      }
      close() {}
    };
  });
  await page.goto('/desk');
  const price = page.locator('.studio-price');
  await expect(page.getByRole('img', { name: '279.5', exact: true })).toBeVisible();
  for (const width of [390, 681, 1024, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await expect.poll(() => page.evaluate(() => {
      const box = selector => document.querySelector(selector)?.getBoundingClientRect();
      const axis = box('#chart .tv-lightweight-charts tr:first-child td:last-child');
      if (!axis?.width) return null;
      return ['.instrumentbar', '.studio-zoom', '.studio-toolbar'].filter(selector => {
        const control = box(selector);
        return control.right > axis.left && control.top < axis.bottom && control.bottom > axis.top;
      });
    }), `${width}px price axis`).toEqual([]);
  }
  await page.getByRole('button', { name: 'Live updates', exact: true }).click();
  await expect.poll(() => page.evaluate(() => Boolean(window.deskStream))).toBe(true);
  const sendBar = close => page.evaluate(close => window.deskStream.dispatchEvent(new MessageEvent('bar', { data: JSON.stringify({
    time: '2026-10-24T00:05:00Z', open: close - 1, high: close + 1, low: close - 2, close, volume: 2000,
  }) })), close);
  await sendBar(1279.5432);
  await expect(price).toHaveAccessibleName('1,279.5432');
  await expectOnlyObservedQuotes(page, '279.5', '1,279.5432', true);
  const matchingWidth = (await price.boundingBox()).width;
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await sendBar(2179.4321);
  await expect(price).toHaveAccessibleName('2,179.4321');
  expect((await price.boundingBox()).width).toBeCloseTo(matchingWidth, 2);
  expect(await price.evaluate(el => el.firstElementChild.getAnimations().length)).toBe(0);
  const geometry = await price.evaluate(element => {
    const text = element.firstElementChild.getBoundingClientRect();
    const change = element.nextElementSibling.getBoundingClientRect();
    return { gap: change.left - text.right, rowGap: parseFloat(getComputedStyle(element.parentElement).columnGap) };
  });
  expect(geometry.gap).toBeCloseTo(geometry.rowGap, 2);
});
