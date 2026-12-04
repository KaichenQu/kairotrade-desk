const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');

const favorites = '.wl-group[aria-labelledby="wl-group-0"]';
const favoriteKey = symbol => `FAVORITES:NASDAQ:${symbol}`;
const sectorKey = 'SEMICONDUCTORS:NASDAQ:NVDA';
const tile = (page, key) => page.locator(`[data-wl-key="${key}"]`);
const bar = { time: '2026-10-12T13:30:00Z', open: 120, high: 122, low: 119, close: 121, volume: 1000 };

async function openDesk(page, { motion = 'normal', beforeBars } = {}) {
  await mockPreviewAccount(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  if (motion === 'reduced') await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.addInitScript(mode => {
    localStorage.setItem('ab-lang', 'en');
    localStorage.setItem('ab-symbol', 'NVDA');
    localStorage.setItem('ab-exchange', 'NASDAQ');
    localStorage.setItem('ab-interval-v2', '5m');
    localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:NVDA', 'NASDAQ:MSFT']));
    window.watchSnapshots = [];
    window.watchMotion = [];
    const animate = Element.prototype.animate;
    Element.prototype.animate = function (frames, timing) {
      const key = this.dataset.wlKey || this.dataset.wlLeaving;
      if (key) window.watchMotion.push({ key, frames, timing, leaving: this.inert });
      return animate.call(this, frames, timing);
    };
    if (mode === 'fallback') {
      Object.defineProperty(document, 'startViewTransition', { value: undefined });
      return;
    }
    const start = document.startViewTransition.bind(document);
    document.startViewTransition = update => {
      const shared = () => document.querySelector('[style*="route-shared"]');
      const source = shared();
      const log = { before: source?.className, from: source?.textContent, url: location.href };
      window.watchSnapshots.push(log);
      const transition = start(update);
      transition.ready.then(() => {
        log.after = shared()?.className;
        log.to = shared()?.textContent;
        log.animations = document.getAnimations().flatMap(animation => {
          if (!animation.effect?.pseudoElement?.includes('route-shared')) return [];
          return [{ pseudo: animation.effect.pseudoElement, duration: animation.effect.getTiming().duration }];
        });
      }, error => { log.error = String(error); });
      return transition;
    };
  }, motion);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.route('**/api/bars?*', async route => {
    await beforeBars?.(new URL(route.request().url()).searchParams);
    await route.fulfill({ json: { bars: [bar] } });
  });
  await page.route('**/api/quotes?*', route => {
    const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
    return route.fulfill({ json: { quotes: Object.fromEntries(symbols.map(symbol => [symbol, { exchange: 'NASDAQ', price: 121 }])) } });
  });
  await page.route('**/api/spark?*', route => route.fulfill({ json: {} }));
  await page.route('**/api/picks', route => route.fulfill({ json: { picks: [{ symbol: 'NASDAQ:NVDA' }] } }));
  await page.goto('/desk');
  const bypass = page.locator('.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  const trigger = page.getByRole('button', { name: 'Choose symbol', exact: true });
  await expect(trigger).toContainText('NVDA');
  return trigger;
}

async function openDrawer(trigger, page) {
  await trigger.click();
  const drawer = page.getByRole('dialog', { name: 'Watchlist', exact: true });
  await expect(drawer.locator('#studio-symbol')).toBeFocused();
  return drawer;
}

test('rail and native drawer capture the selected row and committed heading on the same URL', async ({ page }) => {
  const requests = [];
  let releaseBars;
  const gate = new Promise(resolve => { releaseBars = resolve; });
  const trigger = await openDesk(page, { beforeBars: async params => {
    requests.push([params.get('symbol'), params.get('exchange'), params.get('interval')]);
    if (params.get('symbol') === 'MSFT') await gate;
  } });
  const url = page.url();
  await expect.poll(() => requests).toEqual([['NVDA', 'NASDAQ', '5m']]);
  const rail = page.locator('.desk-watch-row').filter({ hasText: 'MSFT' });
  await rail.focus();
  await rail.press('Enter');
  const expectedSnapshot = (source, symbol) => expect.objectContaining({
    before: expect.stringContaining(source), from: expect.stringContaining(symbol),
    after: 'studio-symbol', to: expect.stringContaining(symbol), url,
    animations: expect.arrayContaining([
      { pseudo: '::view-transition-group(route-shared)', duration: 520 },
      expect.objectContaining({ pseudo: '::view-transition-old(route-shared)' }),
      expect.objectContaining({ pseudo: '::view-transition-new(route-shared)' }),
    ]),
  });
  try {
    await expect.poll(() => page.evaluate(() => window.watchSnapshots[0])).toEqual(expectedSnapshot('desk-watch-row', 'MSFT'));
    await expect(rail).toBeFocused();
    await expect(trigger).toContainText('MSFT');
    await expect.poll(() => requests).toEqual([['NVDA', 'NASDAQ', '5m'], ['MSFT', 'NASDAQ', '5m']]);
    await expect(page).toHaveURL(url);
  } finally { releaseBars(); }

  const drawer = await openDrawer(trigger, page);
  const source = drawer.locator(favorites).getByRole('button', { name: /^Select NVDA/ });
  await source.focus();
  await source.press('Enter');
  await expect.poll(() => page.evaluate(() => window.watchSnapshots[1])).toEqual(expectedSnapshot('wl-select', 'NVDA'));
  await expect(drawer).toHaveCount(0);
  await expect(trigger).toBeFocused();
  await expect(trigger).toContainText('NVDA');
  await expect(page).toHaveURL(url);
  await expect.poll(() => requests).toEqual([['NVDA', 'NASDAQ', '5m'], ['MSFT', 'NASDAQ', '5m'], ['NVDA', 'NASDAQ', '5m']]);
  await expect(page.locator('[style*="route-shared"]')).toHaveCount(0);
});

for (const motion of ['reduced', 'fallback']) {
  test(`rail and drawer select immediately with ${motion} motion`, async ({ page }) => {
    const trigger = await openDesk(page, { motion });
    const url = page.url();
    const rail = page.locator('.desk-watch-row').filter({ hasText: 'MSFT' });
    await rail.click();
    await expect(rail).toBeFocused();
    await expect(trigger).toContainText('MSFT');
    const drawer = await openDrawer(trigger, page);
    await drawer.locator(favorites).getByRole('button', { name: /^Select NVDA/ }).click();
    await expect(drawer).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await expect(trigger).toContainText('NVDA');
    await expect(page).toHaveURL(url);
    expect(await page.evaluate(() => window.watchSnapshots)).toEqual([]);
    if (motion === 'reduced') {
      await openDrawer(trigger, page);
      await tile(page, favoriteKey('NVDA')).getByRole('button', { name: 'Remove NVDA from favorites' }).click();
      await expect(tile(page, favoriteKey('NVDA'))).toHaveCount(0);
      await expect(tile(page, sectorKey)).toBeVisible();
      expect(await page.evaluate(() => window.watchMotion)).toEqual([]);
    }
  });
}

test('favorite removals, star, manual and picks adds keep the sector tile as a positional survivor', async ({ page }) => {
  const trigger = await openDesk(page);
  const drawer = await openDrawer(trigger, page);
  const favorite = tile(page, favoriteKey('NVDA'));
  const sector = tile(page, sectorKey);
  await expect(sector.locator('.wl-price')).toHaveText('121.00');
  const start = async () => {
    await drawer.evaluate(async dialog => {
      await Promise.all(dialog.getAnimations({ subtree: true }).map(animation => animation.finished.catch(() => {})));
      window.watchMotion.length = 0;
    });
    return (await sector.boundingBox()).y;
  };
  const enter = { key: favoriteKey('NVDA'), frames: [{ opacity: 0, scale: .9 }, { opacity: 1, scale: 1 }], timing: { duration: 320 }, leaving: false };
  const exit = { key: favoriteKey('NVDA'), frames: [{ opacity: 1 }, { opacity: 0 }], timing: { duration: 120 }, leaving: true };
  const assertChange = async (before, change) => {
    const animationLog = await page.evaluate(() => window.watchMotion);
    const favoriteAnimations = animationLog.filter(animation => animation.key === favoriteKey('NVDA'));
    expect(favoriteAnimations).toEqual([expect.objectContaining({ ...change, timing: expect.objectContaining(change.timing) })]);
    const after = await sector.evaluate(async element => {
      await Promise.all(element.getAnimations().map(animation => animation.finished));
      return element.getBoundingClientRect().top;
    });
    const moves = animationLog.filter(animation => animation.key === sectorKey);
    const dy = before - after;
    if (Math.abs(dy) < 1) expect(moves).toEqual([]);
    else {
      expect(moves).toHaveLength(1);
      const [x, y] = moves[0].frames[0].translate.split(' ').map(parseFloat);
      expect(x).toBeCloseTo(0, 0);
      expect(y).toBeCloseTo(dy, 0);
      expect(moves[0].timing.duration).toBe(320);
    }
    await expect(page.locator('[data-wl-leaving]')).toHaveCount(0);
  };

  for (const add of ['star', 'manual', 'picks']) {
    const beforeRemove = await start();
    await favorite.getByRole('button', { name: 'Remove NVDA from favorites' }).click();
    await expect(favorite).toHaveCount(0);
    await assertChange(beforeRemove, exit);

    if (add === 'manual') {
      await drawer.getByRole('button', { name: 'Add symbol', exact: true }).click();
      await drawer.getByRole('textbox', { name: 'Symbol to add to watchlist' }).fill('NASDAQ:NVDA');
    }
    const beforeAdd = await start();
    if (add === 'star') await sector.getByRole('button', { name: 'Favorite NVDA' }).click();
    if (add === 'manual') await drawer.getByRole('button', { name: 'Add', exact: true }).click();
    if (add === 'picks') await drawer.getByRole('button', { name: 'Top picks', exact: true }).click();
    await expect(favorite).toHaveCount(1);
    await assertChange(beforeAdd, enter);
  }
  await expect(drawer.getByRole('region', { name: 'Favorites' }).getByRole('button', { name: 'Remove NVDA from favorites' })).toBeVisible();
  await expect(tile(page, sectorKey)).toHaveCount(1);
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem('ab-watchlist-favs:preview')))).toEqual(['NASDAQ:MSFT', 'NASDAQ:NVDA']);
});
