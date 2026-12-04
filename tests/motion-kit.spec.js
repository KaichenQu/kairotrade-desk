const { test, expect } = require('@playwright/test');

for (const mode of [{ name: 'reduced', reducedMotion: 'reduce' }, { name: 'touch', hasTouch: true, isMobile: true }]) {
  test(`${mode.name} disables pointer following`, async ({ browser }) => {
    const context = await browser.newContext(mode);
    const page = await context.newPage();
    await page.goto('/');
    await page.evaluate(() => {
      const card = document.createElement('div');
      card.dataset.mk = 'tilt spotlight magnetic cursor trail';
      card.id = 'pointer-effects-probe';
      card.style.cssText = 'position:fixed;inset:0 auto auto 0;width:80px;height:60px';
      card.innerHTML = '<div data-mk-spot></div>';
      document.body.append(card);
      window.MotionKit.init(document.body);
      card.dispatchEvent(new PointerEvent('pointermove', { clientX: 20, clientY: 20, bubbles: true }));
    });
    const state = await page.evaluate(async () => {
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const card = document.getElementById('pointer-effects-probe');
      return { x: card.firstElementChild.style.getPropertyValue('--mk-x'), tilt: card.style.getPropertyValue('--mk-rx'),
        magnetic: card.style.translate, pointerLayers: card.querySelectorAll('.mk-cursor-dot, .mk-trail').length,
        durations: [1, 2, 3, 4].map(n => getComputedStyle(document.documentElement).getPropertyValue(`--mk-dur-${n}`).trim()) };
    });
    expect(state.x).toBe('');
    expect(state.tilt).toBe('');
    expect(state.magnetic).toBe('');
    expect(state.pointerLayers).toBe(0);
    if (mode.name === 'reduced') expect(state.durations).toEqual(['1ms', '1ms', '1ms', '1ms']);
    await context.close();
  });
}

test('kit assets are local and number holds its width', async ({ page }) => {
  const css = await page.request.get('/kit/0.1.0/motion.css');
  const js = await page.request.get('/kit/0.1.0/motion.js');
  expect(css.ok()).toBeTruthy();
  expect(js.ok()).toBeTruthy();
  await page.goto('/');
  const widths = await page.evaluate(() => {
    const number = document.createElement('span');
    number.dataset.mk = 'number';
    number.style.minWidth = '8ch';
    number.style.fontVariantNumeric = 'tabular-nums';
    document.body.append(number);
    window.MotionKit.number(number, '123.45');
    const before = number.getBoundingClientRect().width;
    window.MotionKit.number(number, '987.65');
    return [before, number.getBoundingClientRect().width];
  });
  expect(widths[1]).toBe(widths[0]);
});

test('late body portal receives kit initialization once', async ({ page }) => {
  await preview(page);
  const count = await page.evaluate(async () => {
    const button = document.createElement('button');
    button.dataset.mk = 'ripple';
    document.body.append(button);
    await new Promise(resolve => setTimeout(resolve, 0));
    button.dispatchEvent(new PointerEvent('pointerdown', { clientX: 4, clientY: 4, bubbles: true }));
    return button.querySelectorAll('.mk-ripple').length;
  });
  expect(count).toBe(1);
});

const { mockPreviewAccount } = require('./helpers/preview-account');
const { mockAccount } = require('./helpers/account');
const { DETAILS, mockStrategies } = require('./helpers/strategy-fixture');

async function observeRouteSnapshots(page, fallback) {
  await page.addInitScript(mode => {
    window.routeSnapshots = [];
    window.routeSnapshotAttempts = 0;
    window.routeSkips = 0;
    if (mode === 'missing') {
      Object.defineProperty(document, 'startViewTransition', { value: undefined });
      return;
    }
    const start = document.startViewTransition.bind(document);
    document.startViewTransition = update => {
      window.routeSnapshotAttempts++;
      const source = document.querySelector('[style*="route-shared"]');
      const transition = start(update);
      const skip = transition.skipTransition.bind(transition);
      transition.skipTransition = () => { window.routeSkips++; skip(); };
      transition.ready.then(() => {
        window.routeSnapshots.push({
          mode: document.documentElement.dataset.routeMotion,
          pathname: location.pathname,
          before: source?.textContent,
          after: document.querySelector('[style*="route-shared"]')?.textContent,
          animations: document.getAnimations().map(animation => animation.animationName).filter(Boolean),
        });
      }, () => {});
      return transition;
    };
  }, fallback);
}

// The app releases a route transition without a snapshot when one of its timers fires first: the loading
// reveal (300 ms), the strategy window (80 ms) or the deadline (1 s). A loaded runner can spend longer than
// that on the chunk, the fixture response or the render, so the paired-path tests hold page timers from the
// navigation until the snapshot is recorded. React keeps the native timers it captured at load.
async function holdPageTimers(page) {
  if (!heldClocks.has(page)) {
    heldClocks.add(page);
    await page.clock.install();
  }
  await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 1000);
  return () => page.clock.resume();
}
const heldClocks = new WeakSet();

async function recordSnapshot(page, navigate) {
  const count = await page.evaluate(() => window.routeSnapshots.length);
  const resume = await holdPageTimers(page);
  try {
    await navigate();
    await expect.poll(() => page.evaluate(n => window.routeSnapshots.length > n, count)).toBe(true);
  } finally {
    await resume();
  }
}

// Held timers run to just short of routeMotion's 1 s snapshot deadline: a release the app schedules earlier
// (the loading reveal, the strategy window) fires, and the deadline cannot.
const beforeDeadline = page => page.clock.runFor(999);
const routeSkips = page => page.evaluate(() => window.routeSkips);
// One posted-message round trip; React's scheduler posts its render and effects on the same task source first.
const flushPage = page => page.evaluate(() => new Promise(resolve => {
  const channel = new MessageChannel();
  channel.port1.onmessage = () => resolve();
  channel.port2.postMessage(null);
}));

async function preview(page, path = '/') {
  await mockPreviewAccount(page);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.goto(path);
  const bypass = page.locator('.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
}

async function pointerPaint(card) {
  return card.evaluate(el => {
    const { transform } = getComputedStyle(el);
    return {
      transform,
      glare: getComputedStyle(el, '::after').opacity,
      vars: ['rx', 'ry', 'x', 'y', 'on'].map(name => el.style.getPropertyValue(`--mk-${name}`)),
    };
  });
}

async function capturePointerChange(card) {
  await card.evaluate(el => {
    const media = matchMedia('(hover: hover) and (pointer: fine) and (prefers-reduced-motion: no-preference)');
    window.pointerChange = new Promise(resolve => {
      media.addEventListener('change', () => {
        // Read before paint, after every MediaQueryList has delivered its change event.
        requestAnimationFrame(() => resolve({
          transform: getComputedStyle(el).transform,
          glare: getComputedStyle(el, '::after').opacity,
          edge: getComputedStyle(el, '::before').opacity,
        }));
      }, { once: true });
    });
  });
}

for (const theme of ['light', 'dark']) {
  test(`the real SPY card stops and resumes live pointer tilt and glare in ${theme}`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
    await preview(page);
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    const card = page.locator('.ui-stat[data-depth-symbol="SPY"]');
    const backplate = card.locator('[data-mk-backplate]');
    await expect(card).toBeVisible();
    await card.scrollIntoViewIfNeeded();
    const box = await card.boundingBox();
    const move = (x, y) => page.mouse.move(box.x + box.width * x, box.y + box.height * y);
    const flat = await pointerPaint(backplate);
    expect(flat).toEqual({ transform: expect.any(String), glare: '0', vars: ['', '', '', '', ''] });
    await move(.25, .25);
    await move(.35, .35);
    expect(await pointerPaint(backplate)).toEqual(flat);

    await capturePointerChange(backplate);
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await page.evaluate(() => window.pointerChange);
    await move(.7, .7);
    await expect.poll(async () => (await pointerPaint(backplate)).transform).not.toBe(flat.transform);
    await expect.poll(async () => (await pointerPaint(backplate)).glare).toBe('1');
    await page.mouse.move(1, 1);
    await expect.poll(async () => (await pointerPaint(backplate)).transform).toBe(flat.transform);
    await expect.poll(async () => (await pointerPaint(backplate)).glare).toBe('0');

    await move(.7, .7);
    await expect.poll(async () => (await pointerPaint(backplate)).glare).toBe('1');
    await capturePointerChange(backplate);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    expect(await page.evaluate(() => window.pointerChange)).toMatchObject({ transform: flat.transform, glare: '0' });
    await move(.25, .3);
    expect(await pointerPaint(backplate)).toEqual(flat);

    await capturePointerChange(backplate);
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await page.evaluate(() => window.pointerChange);
    await move(.65, .65);
    await expect.poll(async () => (await pointerPaint(backplate)).transform).not.toBe(flat.transform);
    await expect.poll(async () => (await pointerPaint(backplate)).glare).toBe('1');
    const writes = await backplate.evaluate(el => {
      const hitTarget = el.closest('[data-mk-spot]');
      let count = 0;
      const set = el.style.setProperty;
      el.style.setProperty = function (name, ...args) {
        if (name === '--mk-x') count++;
        return set.call(this, name, ...args);
      };
      try {
        const { left, top, width, height } = hitTarget.getBoundingClientRect();
        hitTarget.dispatchEvent(new PointerEvent('pointermove', { clientX: left + width / 4, clientY: top + height / 4, pointerType: 'mouse' }));
      } finally {
        el.style.setProperty = set;
      }
      return count;
    });
    expect(writes).toBe(1);
    await card.press('Enter');
    await expect(page.locator('.studio-symbol')).toContainText('SPY');
  });
}

async function holdTiltFrame(card) {
  return card.evaluate(el => {
    const request = window.requestAnimationFrame;
    const cancel = window.cancelAnimationFrame;
    const pending = window.heldTiltFrames = new Map();
    let id = 0;
    window.requestAnimationFrame = callback => {
      pending.set(--id, callback);
      return id;
    };
    window.cancelAnimationFrame = handle => {
      if (handle >= 0) return cancel.call(window, handle);
      pending.delete(handle);
      if (!pending.size) window.cancelAnimationFrame = cancel;
    };
    try {
      const { left, top, width, height } = el.getBoundingClientRect();
      const event = { clientX: left + width / 4, clientY: top + height / 4, pointerType: 'mouse' };
      el.closest('[data-mk~="spotlight"]').dispatchEvent(new PointerEvent('pointerenter', event));
      el.dispatchEvent(new PointerEvent('pointerenter', event));
      el.dispatchEvent(new PointerEvent('pointermove', { ...event, bubbles: true }));
      const [first, follow] = pending.entries().next().value;
      pending.delete(first);
      follow(performance.now() + 100);
      return pending.size;
    } finally {
      window.requestAnimationFrame = request;
    }
  });
}

test('strategy tilt and spotlight reset on live touch and unmount, then bind new cards', async ({ page }) => {
  // Linux headless Chromium restores a pointer-less device when touch emulation ends.
  // Use a reversible media override to drive real MediaQueryList change events in both directions.
  await page.addInitScript(() => {
    const match = window.matchMedia.bind(window);
    window.matchMedia = query => match(query
      .replace('(hover: hover) and (pointer: fine)', '(prefers-contrast: no-preference)')
      .replace('(hover: none) and (pointer: coarse)', '(prefers-contrast: more)'));
  });
  await page.emulateMedia({ contrast: 'no-preference' });
  await page.setViewportSize({ width: 1440, height: 900 });
  await mockAccount(page);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockStrategies(page);
  await page.goto('/strategies');
  const card = page.locator('.strategy-lead[data-depth-strategy="c41-core-v2"]');
  const neighbor = page.locator('.strategy-lead[href="/strategies/scan"]');
  await expect(card).toBeVisible();
  const flat = await pointerPaint(card);
  const flatNeighbor = await pointerPaint(neighbor);
  const edge = () => neighbor.evaluate(el => getComputedStyle(el, '::before').opacity);
  const held = () => page.evaluate(() => window.heldTiltFrames.size);
  expect(await holdTiltFrame(card)).toBe(1);
  expect((await pointerPaint(card)).transform).not.toBe(flat.transform);
  expect((await pointerPaint(neighbor)).vars[2]).not.toBe('');
  await expect.poll(edge).toBe('1');
  await expect.poll(async () => (await pointerPaint(card)).glare).toBe('1');
  await capturePointerChange(neighbor);
  await page.emulateMedia({ contrast: 'more' });
  expect(await page.evaluate(() => matchMedia('(hover: none) and (pointer: coarse)').matches)).toBe(true);
  expect(await page.evaluate(() => window.pointerChange)).toEqual({ transform: flatNeighbor.transform, glare: '0', edge: '0' });
  expect(await held()).toBe(0);
  expect(await pointerPaint(card)).toEqual(flat);
  expect(await pointerPaint(neighbor)).toEqual(flatNeighbor);

  await capturePointerChange(neighbor);
  await page.emulateMedia({ contrast: 'no-preference' });
  await page.evaluate(() => window.pointerChange);
  expect(await page.evaluate(() => matchMedia('(hover: hover) and (pointer: fine)').matches)).toBe(true);
  expect(await holdTiltFrame(card)).toBe(1);
  await expect.poll(edge).toBe('1');
  const oldCard = await card.elementHandle();
  const oldNeighbor = await neighbor.elementHandle();
  await card.press('Enter');
  await expect(page.getByRole('heading', { name: 'C41 Core Strategy v2' })).toBeVisible();
  await expect(card).toHaveCount(0);
  expect(await held()).toBe(0);
  for (const old of [oldCard, oldNeighbor]) {
    expect(await old.evaluate(el => {
      el.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'mouse' }));
      el.dispatchEvent(new PointerEvent('pointermove', { clientX: 10, clientY: 10, pointerType: 'mouse', bubbles: true }));
      return ['rx', 'ry', 'x', 'y', 'on'].map(name => el.style.getPropertyValue(`--mk-${name}`));
    })).toEqual(['', '', '', '', '']);
  }
  await page.goBack();
  await expect(card).toBeFocused();
  await card.hover({ position: { x: 20, y: 20 } });
  await expect.poll(async () => (await pointerPaint(card)).transform).not.toBe(flat.transform);
  await expect.poll(edge).toBe('1');
});

test('the lazy desk and Back capture real index and header snapshots and restore focus', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await observeRouteSnapshots(page);
  let loadedDesk = false;
  await page.route('**/src/components/LivePane.tsx', async route => {
    await new Promise(resolve => setTimeout(resolve, 160));
    loadedDesk = true;
    await route.continue();
  });
  await preview(page);
  expect(loadedDesk).toBe(false);
  const tile = page.locator('.ui-stat[data-depth-symbol="SPY"]');
  await recordSnapshot(page, () => tile.click());
  await expect(page.locator('.studio-symbol')).toContainText('SPY');
  expect(loadedDesk).toBe(true);
  await expect.poll(() => page.evaluate(() => window.routeSnapshots)).toEqual([
    expect.objectContaining({
      mode: 'shared', pathname: '/desk', before: expect.stringContaining('SPY'), after: expect.stringContaining('SPY'),
      animations: expect.arrayContaining(['route-exit', 'route-enter', '-ua-view-transition-fade-out', '-ua-view-transition-fade-in']),
    }),
  ]);
  await expect(page.locator('.route-view')).toBeFocused();
  await recordSnapshot(page, () => page.goBack());
  await expect(tile).toBeFocused();
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1))).toEqual(expect.objectContaining({
    mode: 'shared', pathname: '/', before: expect.stringContaining('SPY'), after: expect.stringContaining('SPY'),
  }));
});

test('modified index clicks open a tab without animating the originating page', async ({ page, context }) => {
  await observeRouteSnapshots(page);
  await preview(page);
  const [tab] = await Promise.all([
    context.waitForEvent('page'),
    page.locator('.ui-stat[data-depth-symbol="SPY"]').click({ modifiers: ['ControlOrMeta'] }),
  ]);
  await expect(tab).toHaveURL(/\/desk(?:\?|$)/);
  await expect(page).toHaveURL('/');
  expect(await page.evaluate(() => window.routeSnapshotAttempts)).toBe(0);
  await tab.close();
});

for (const mode of ['reduced', 'missing']) {
  test(`route changes without animation when motion is ${mode}`, async ({ page }) => {
    if (mode === 'reduced') await page.emulateMedia({ reducedMotion: 'reduce' });
    await observeRouteSnapshots(page, mode);
    await preview(page);
    await page.locator('.ui-stat[data-depth-symbol="SPY"]').click();
    await expect(page.locator('.studio-symbol')).toContainText('SPY');
    await expect(page.locator('.route-view')).toBeFocused();
    expect(await page.evaluate(() => window.routeSnapshotAttempts)).toBe(0);
    await expect(page.locator('html')).not.toHaveAttribute('data-route-motion');
  });
}

for (const source of [
  { name: 'table', link: 'C41 Core Strategy v2', before: 'C41 Core Strategy v2' },
  { name: 'lead card', link: 'C41 Core Strategy v2 30m', before: 'C41 Core Strategy v230m' },
]) test(`the strategy ${source.name} pairs with a fast detail heading`, async ({ page }) => {
  await observeRouteSnapshots(page);
  await mockAccount(page);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockStrategies(page);
  await page.goto('/strategies');
  const link = page.getByRole('link', { name: source.link, exact: true });
  await recordSnapshot(page, () => link.click());
  await expect(page).toHaveURL(/\/strategies\/c41-core-v2$/);
  await expect(page.getByRole('heading', { name: 'C41 Core Strategy v2' })).toBeVisible();
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1))).toEqual(expect.objectContaining({
    mode: 'shared', pathname: '/strategies/c41-core-v2',
    before: source.before, after: 'C41 Core Strategy v2',
  }));
  await expect(page.locator('.route-view')).toBeFocused();
  const forward = await page.evaluate(() => window.routeSnapshots.length);
  await recordSnapshot(page, () => page.goBack());
  // A slow runner can focus the link before Back's transition reports; read the snapshot Back produced.
  await expect(page).toHaveURL(/\/strategies$/);
  await expect(link).toBeFocused();
  await expect.poll(() => page.evaluate(count => window.routeSnapshots.length > count && window.routeSnapshots.at(-1), forward)).toEqual(expect.objectContaining({
    mode: 'shared', pathname: '/strategies', before: 'C41 Core Strategy v2', after: source.before,
  }));
});

test('strategy detail and browser Back paint loading while their requests are held', async ({ page }) => {
  await observeRouteSnapshots(page);
  await mockAccount(page);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockStrategies(page);
  const detailUrl = '**/api/strategies/c41-core-v2';
  let releaseDetail;
  const holdDetail = new Promise(resolve => { releaseDetail = resolve; });
  await page.route(detailUrl, async route => {
    await holdDetail;
    await route.fulfill({ json: DETAILS['c41-core-v2'] });
  });
  await page.goto('/strategies');
  const card = page.getByRole('link', { name: 'C41 Core Strategy v2 30m', exact: true });
  const request = page.waitForRequest(detailUrl);
  const resumeDetail = await holdPageTimers(page);
  try {
    await card.click();
    await request;
    const loading = page.getByText('正在加载策略', { exact: true });
    await expect(loading).toBeAttached();
    // routeMotion's 80 ms strategy window releases the held snapshot, not a millisecond earlier.
    await page.clock.runFor(79);
    expect(await routeSkips(page)).toBe(0);
    await page.clock.runFor(1);
    expect(await routeSkips(page)).toBe(1);
    // The DOM can commit while the browser is still holding the old snapshot on screen.
    await expect(page.locator('html')).not.toHaveAttribute('data-route-motion', { timeout: 600 });
    await expect(loading).toBeVisible();
    await expect(page.locator('.route-view')).toBeFocused();
    expect(await page.evaluate(() => window.routeSnapshotAttempts)).toBe(1);
    expect(await page.evaluate(() => window.routeSnapshots)).toEqual([]);
  } finally {
    releaseDetail();
    await resumeDetail();
  }
  await expect(page.getByRole('heading', { name: 'C41 Core Strategy v2' })).toBeVisible();
  await recordSnapshot(page, () => page.goBack());
  await expect(card).toBeFocused();
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1))).toEqual(expect.objectContaining({
    mode: 'shared', pathname: '/strategies', before: 'C41 Core Strategy v2', after: 'C41 Core Strategy v230m',
  }));

  await recordSnapshot(page, () => card.press('Enter'));
  await expect(page.getByRole('heading', { name: 'C41 Core Strategy v2' })).toBeVisible();
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1)?.pathname)).toBe('/strategies/c41-core-v2');
  const beforeBack = await page.evaluate(() => ({ attempts: window.routeSnapshotAttempts, snapshots: window.routeSnapshots.length }));
  const listUrl = '**/api/strategies';
  let releaseList;
  const holdList = new Promise(resolve => { releaseList = resolve; });
  await page.route(listUrl, async route => {
    await holdList;
    await route.fallback();
  });
  const listRequest = page.waitForRequest(listUrl);
  const resumeList = await holdPageTimers(page);
  try {
    await page.goBack();
    await listRequest;
    await expect(page).toHaveURL('/strategies');
    const loading = page.getByText('正在加载策略', { exact: true });
    await expect(loading).toBeAttached();
    await beforeDeadline(page);
    await expect(page.locator('html')).not.toHaveAttribute('data-route-motion', { timeout: 600 });
    await expect(loading).toBeVisible();
    await expect(page.locator('.route-view')).toBeFocused();
    expect(await page.evaluate(() => window.routeSnapshotAttempts)).toBe(beforeBack.attempts + 1);
    expect(await page.evaluate(() => window.routeSnapshots)).toHaveLength(beforeBack.snapshots);
  } finally {
    releaseList();
    await resumeList();
  }
  await expect(card).toBeFocused();
});

test('plain navigation animates in both directions and Back restores the original scroll', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 550 });
  await observeRouteSnapshots(page);
  await preview(page);
  await expect(page.locator('.market-home')).toBeVisible();
  const frame = page.locator('.workspace-content');
  await frame.evaluate(el => { el.scrollTop = 160; });
  const scroll = await frame.evaluate(el => el.scrollTop);
  expect(scroll).toBeGreaterThan(0);
  const link = page.locator('.workspace-nav a[href="/watch"]');
  await recordSnapshot(page, () => link.click());
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1))).toEqual(expect.objectContaining({
    mode: 'forward', pathname: '/watch', animations: expect.arrayContaining(['route-exit', 'route-enter']),
  }));
  await expect(link).toBeFocused();
  await recordSnapshot(page, () => page.goBack());
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1))).toEqual(expect.objectContaining({
    mode: 'back', pathname: '/', animations: expect.arrayContaining(['route-exit', 'route-enter']),
  }));
  await expect.poll(() => frame.evaluate(el => el.scrollTop)).toBe(scroll);
  await recordSnapshot(page, () => page.goForward());
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1))).toEqual(expect.objectContaining({
    mode: 'forward', pathname: '/watch',
  }));
});

test('Back restores the opener only when returning from its card destination', async ({ page }) => {
  await observeRouteSnapshots(page);
  await preview(page);
  // Two bars are enough for the chart, and so for its right-click menu.
  await page.route('**/api/bars?*', route => route.fulfill({ json: { bars: [
    { time: '2026-10-15T00:00:00Z', open: 100, high: 103, low: 99, close: 102, volume: 1000 },
    { time: '2026-10-16T00:00:00Z', open: 102, high: 104, low: 101, close: 103, volume: 1200 },
  ] } }));
  const tile = page.locator('.ui-stat[data-depth-symbol="SPY"]');
  await tile.press('Enter');
  await expect(page.locator('.studio-symbol')).toContainText('SPY');
  // Desk replaces its entry to remove the handled symbol parameter.
  await expect(page).toHaveURL('/desk');
  await page.locator('#chart').click({ button: 'right' });
  await page.getByRole('menuitem', { name: '截图分析', exact: true }).click();
  await expect(page).toHaveURL('/desk?tab=shot');
  await expect(page.locator('.mode-btn[data-tab="live"]')).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL('/desk');
  await expect(page.locator('#pane-live-wrap')).toBeVisible();
  await page.goBack();
  await expect(tile).toBeFocused();
  await page.goForward();
  await expect(page.locator('.studio-symbol')).toContainText('SPY');
  await page.goBack();
  await expect(tile).toBeFocused();

  await page.locator('.workspace-nav a[href="/watch"]').click();
  const tab = page.locator('#watch-tab-agent');
  await expect(tab).toBeVisible();
  await tab.focus();
  await expect(tab).toBeFocused();
  await recordSnapshot(page, () => page.goBack());
  await expect(page.locator('.market-home')).toBeVisible();
  await expect(page.locator('.route-view')).toBeFocused();
  await expect.poll(() => page.evaluate(() => window.routeSnapshots.at(-1))).toEqual(expect.objectContaining({
    mode: 'back', pathname: '/',
  }));
});

for (const target of [
  {
    name: 'Desk', module: 'LivePane', link: '.ui-stat[data-depth-symbol="SPY"]',
    loading: /^正在加载(?:视图|工作台)…$/, ready: '.studio-symbol',
  },
  {
    name: 'Watch', module: 'ResearchWatchPage', link: '.workspace-nav a[href="/watch"]',
    loading: /^正在加载工作台…$/, ready: '#watch-tab-agent',
  },
]) test(`a cold ${target.name} route paints its fallback while the chunk is held`, async ({ page }) => {
  await observeRouteSnapshots(page);
  const chunk = `**/src/components/${target.module}.tsx`;
  let releaseChunk;
  const holdChunk = new Promise(resolve => { releaseChunk = resolve; });
  await page.route(chunk, async route => {
    await holdChunk;
    await route.continue();
  });
  await preview(page);
  await expect(page.locator('.market-home')).toBeVisible();
  const request = page.waitForRequest(chunk);
  const resume = await holdPageTimers(page);
  try {
    await page.locator(target.link).click();
    await request;
    await expect(page.locator('#workspace-content [data-route-loading]')).toBeAttached();
    // The 300 ms loading reveal (--dur-loading-delay) releases the held snapshot, not a millisecond earlier.
    await flushPage(page);
    await page.clock.runFor(299);
    await flushPage(page);
    expect(await routeSkips(page)).toBe(0);
    await page.clock.runFor(1);
    await expect.poll(() => routeSkips(page)).toBe(1);
    // A committed fallback can still be covered by the browser's old snapshot.
    const loading = page.locator('html:not([data-route-motion]) #workspace-content')
      .getByText(target.loading).filter({ visible: true });
    await expect(loading).toBeVisible({ timeout: 700 });
    expect(await page.evaluate(() => window.routeSnapshotAttempts)).toBe(1);
    expect(await page.evaluate(() => window.routeSnapshots)).toEqual([]);
  } finally {
    releaseChunk();
    await resume();
  }
  await expect(page.locator(target.ready)).toBeVisible();
});

test('the snapshot deadline releases a route that has not committed after one second', async ({ page }) => {
  await observeRouteSnapshots(page);
  const chunk = '**/src/components/ResearchWatchPage.tsx';
  let releaseChunk;
  const holdChunk = new Promise(resolve => { releaseChunk = resolve; });
  await page.route(chunk, async route => {
    await holdChunk;
    await route.continue();
  });
  await preview(page);
  await expect(page.locator('.market-home')).toBeVisible();
  // A fallback that never reveals leaves the deadline as the only release.
  await page.addStyleTag({ content: ':root:root { --dur-loading-delay: 60000ms; }' });
  const request = page.waitForRequest(chunk);
  const resume = await holdPageTimers(page);
  try {
    await page.locator('.workspace-nav a[href="/watch"]').click();
    await request;
    await expect(page.locator('#workspace-content [data-route-loading]')).toBeAttached();
    await page.clock.runFor(999);
    expect(await routeSkips(page)).toBe(0);
    await expect(page.locator('html')).toHaveAttribute('data-route-motion');
    await page.clock.runFor(1);
    expect(await routeSkips(page)).toBe(1);
    await expect(page.locator('html')).not.toHaveAttribute('data-route-motion');
    expect(await page.evaluate(() => window.routeSnapshotAttempts)).toBe(1);
    expect(await page.evaluate(() => window.routeSnapshots)).toEqual([]);
  } finally {
    releaseChunk();
    await resume();
  }
  await expect(page.locator('#watch-tab-agent')).toBeVisible();
});

test('the futures tab adds only the four index tiles to the market feed', async ({ page }) => {
  const symbols = new Set();
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.route('**/api/{quotes,spark}?*', route => {
    for (const symbol of new URL(route.request().url()).searchParams.get('symbols').split(',')) symbols.add(symbol);
    return route.fulfill({ json: {} });
  });
  await mockPreviewAccount(page);
  await page.goto('/?market=futures');
  await expect(page.locator('.rw-market-table tr').filter({ hasText: 'Micro Gold' })).toBeVisible();
  await expect.poll(() => [...symbols]).toEqual(expect.arrayContaining(['MGC=F', 'MCL=F']));
  await expect.poll(() => symbols.has('IWM')).toBe(true);
  for (const symbol of ['VTI', 'RSP']) expect(symbols.has(symbol)).toBe(false);
});

test('a new click can interrupt a transition waiting on a lazy route', async ({ page }) => {
  await observeRouteSnapshots(page);
  let releaseDesk;
  const holdDesk = new Promise(resolve => { releaseDesk = resolve; });
  await page.route('**/src/components/LivePane.tsx', async route => {
    await holdDesk;
    await route.continue();
  });
  await preview(page);
  const request = page.waitForRequest('**/src/components/LivePane.tsx');
  await page.locator('.ui-stat[data-depth-symbol="SPY"]').click();
  await request;
  try {
    await page.locator('.workspace-nav a[href="/watch"]').click();
    await expect(page.locator('.workspace-title')).toHaveText('研究观察');
  } finally {
    releaseDesk();
  }
  await expect(page).toHaveURL('/watch');
  expect(await page.evaluate(() => window.routeSnapshots.some(snapshot => snapshot.pathname === '/desk'))).toBe(false);
});

async function trackMagneticListener(page) {
  await page.addInitScript(() => {
    const add = window.addEventListener;
    const remove = window.removeEventListener;
    window.magneticListeners = new Set();
    window.addEventListener = function (type, listener, options) {
      if (type === 'pointermove' && new Error().stack.includes('/useMagnetic.ts')) window.magneticListeners.add(listener);
      return add.call(this, type, listener, options);
    };
    window.removeEventListener = function (type, listener, options) {
      if (type === 'pointermove') window.magneticListeners.delete(listener);
      return remove.call(this, type, listener, options);
    };
  });
}

test('the desktop New research action follows a fine pointer and cleans up when the shell unmounts', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await trackMagneticListener(page);
  await preview(page);
  const glyph = page.locator('.workspace-new svg');
  const box = await glyph.boundingBox();
  expect(await page.evaluate(() => matchMedia('(hover: hover) and (pointer: fine)').matches)).toBe(true);
  await expect.poll(() => page.evaluate(() => window.magneticListeners.size)).toBe(1);
  await page.mouse.move(box.x + box.width, box.y + box.height / 2);
  await expect.poll(() => glyph.evaluate(el => parseFloat(el.style.translate))).toBeGreaterThan(1);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect.poll(() => page.evaluate(() => window.magneticListeners.size)).toBe(0);
  await expect.poll(() => glyph.evaluate(el => el.style.translate)).toBe('');
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await expect.poll(() => page.evaluate(() => window.magneticListeners.size)).toBe(1);
  const oldGlyph = await glyph.elementHandle();
  await page.evaluate(() => {
    history.pushState(history.state, '', '/login');
    dispatchEvent(new PopStateEvent('popstate', { state: history.state }));
  });
  await expect(glyph).toHaveCount(0);
  await expect.poll(() => page.evaluate(() => window.magneticListeners.size)).toBe(0);
  await page.mouse.move(box.x, box.y);
  expect(await oldGlyph.evaluate(el => el.style.translate)).toBe('');
});

test.describe('touch navigation', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 1440, height: 900 } });
  test('the actual SPY card stays flat and its glare stays hidden on initial touch', async ({ page }) => {
    await preview(page);
    const card = page.locator('.ui-stat[data-depth-symbol="SPY"]');
    const backplate = card.locator('[data-mk-backplate]');
    await expect(card).toBeVisible();
    expect(await page.evaluate(() => matchMedia('(hover: none) and (pointer: coarse)').matches)).toBe(true);
    const flat = await pointerPaint(backplate);
    expect(flat).toEqual({ transform: expect.any(String), glare: '0', vars: ['', '', '', '', ''] });
    await card.dispatchEvent('pointerenter', { pointerType: 'mouse' });
    await card.dispatchEvent('pointermove', { pointerType: 'mouse', clientX: 10, clientY: 10 });
    expect(await pointerPaint(backplate)).toEqual(flat);
    await card.tap();
    await expect(page.locator('.studio-symbol')).toContainText('SPY');
  });

  test('the actual New research action stays still under touch', async ({ page }) => {
    await trackMagneticListener(page);
    await preview(page);
    const glyph = page.locator('.workspace-new svg');
    await expect(glyph).toBeVisible();
    const box = await glyph.boundingBox();
    expect(await page.evaluate(() => matchMedia('(hover: none) and (pointer: coarse)').matches)).toBe(true);
    await page.touchscreen.tap(box.x + box.width / 2, box.y + box.height / 2);
    await expect(page).toHaveURL('/research');
    expect(await page.evaluate(() => window.magneticListeners.size)).toBe(0);
    expect(await glyph.evaluate(el => el.style.translate)).toBe('');
  });
});

test('route links keep native navigation and move the shared pill', async ({ page }) => {
  await mockAccount(page);
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockStrategies(page);
  await page.goto('/strategies');
  const links = page.locator('nav.ui-tabs');
  const marker = links.locator('.ui-segmented');
  const current = links.locator('a[aria-current="page"]');
  await expect(current).toHaveAttribute('href', '/strategies');
  await expect(marker).toHaveAttribute('data-pill-ready', '');
  const before = await marker.evaluate(el => el.style.getPropertyValue('--ui-pill-x'));
  await links.getByRole('link', { name: 'Scan', exact: true }).press('Enter');
  await expect(current).toHaveAttribute('href', '/strategies/scan');
  await expect(marker).toHaveAttribute('data-pill-ready', '');
  expect(await marker.evaluate(el => el.style.getPropertyValue('--ui-pill-x'))).not.toBe(before);
});

test('accordion restores focus on close and numbers render when the kit script is unavailable', async ({ page }) => {
  await page.route('**/kit/0.1.0/motion.js', route => route.abort());
  await preview(page);
  await page.evaluate(async () => {
    const { createElement: h } = await import('/node_modules/.vite/deps/react.js').then(mod => mod.default);
    const { createRoot } = await import('/node_modules/.vite/deps/react-dom_client.js').then(mod => mod.default);
    const { Accordion } = await import('/src/components/ui/Motion.tsx');
    const { Number } = await import('/src/components/ui/Number.tsx');
    const { Button } = await import('/src/components/ui/button.tsx');
    const host = document.createElement('div');
    host.id = 'motion-harness';
    host.style.cssText = 'position:fixed;inset:20px;z-index:2000;background:var(--panel)';
    document.body.append(host);
    createRoot(host).render(h('div', null,
      h(Accordion, { title: 'Initially open', open: true }, h('a', { href: '#' }, 'Panel link')),
      h(Accordion, { title: 'Initially closed' }, h('a', { href: '#' }, 'Hidden link')),
      h(Number, { value: '123.45', digits: 8 }),
      h(Button, { 'aria-label': 'Source', 'data-mk': 'tooltip ripple', 'data-mk-tip': 'Source' }, 'Source')
    ));
  });
  const host = page.locator('#motion-harness');
  const trigger = host.getByRole('button', { name: 'Initially open' });
  const closed = host.getByRole('button', { name: 'Initially closed' });
  await expect(trigger).toHaveAttribute('aria-expanded', 'true');
  await expect(closed).toHaveAttribute('aria-expanded', 'false');
  await expect(host.getByRole('link', { name: 'Hidden link' })).toHaveCount(0);
  await closed.focus();
  await host.getByText('Hidden link', { exact: true }).evaluate(el => el.focus());
  await expect(closed).toBeFocused();
  await expect(host.locator('.ui-motion-number')).toHaveText('123.45');
  await expect(host.getByRole('button', { name: 'Source' })).toHaveAttribute('data-mk', 'tooltip');
  await host.getByRole('link', { name: 'Panel link' }).focus();
  await trigger.evaluate(el => el.click());
  await expect(trigger).toBeFocused();
  await expect(trigger).toHaveAttribute('aria-expanded', 'false');
  await expect(host.getByRole('link', { name: 'Panel link' })).toHaveCount(0);
  await closed.press('Enter');
  await closed.press('Tab');
  await expect(host.getByRole('link', { name: 'Hidden link' })).toBeFocused();
});
