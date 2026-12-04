const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');
const { SCAN, mockScan } = require('./helpers/scan-fixture');

const [joby, ttek, riot, path, grab] = SCAN.candidates;
const intraday = [joby, ttek, riot, path];
const final = [riot, joby, grab, ttek];
const rows = page => page.locator('.scan-row-body');
const row = (page, ticker) => rows(page).filter({ has: page.getByRole('link', { name: ticker, exact: true }) });
const leave = (page, ticker) => page.locator(`[data-scan-leaving="${ticker}"]`);
const order = page => rows(page).evaluateAll(nodes => nodes.map(node => node.dataset.ticker));
const animations = page => page.evaluate(() => window.scanMotion.map(({ key, frames, timing, animation }) => ({
  key, frames, duration: timing.duration, state: animation.playState,
})));

async function openScan(page, { path = '/strategies/scan', width = 1440 } = {}) {
  await page.setViewportSize({ width, height: 900 });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockAccount(page);
  let answer = { ...SCAN, phase: 'intraday', candidates: intraday };
  await mockScan(page, () => ({ json: answer }));
  await page.addInitScript(() => {
    localStorage.setItem('ab-lang', 'en');
    window.scanMotion = [];
    const animate = Element.prototype.animate;
    Element.prototype.animate = function (frames, timing) {
      const animation = animate.call(this, frames, timing);
      const key = this.dataset.ticker || this.dataset.scanLeaving;
      if (key || this.matches('.scan-detail')) {
        // Keep each motion observable until the test advances or releases it.
        animation.pause();
        animation.currentTime = 0;
        window.scanMotion.push({ key: key || this.id, frames, timing, animation });
      }
      return animation;
    };
  });
  await page.goto(path);
  await expect.poll(() => order(page)).toEqual(intraday.map(candidate => candidate.ticker));
  return async candidates => {
    answer = { ...SCAN, candidates };
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await expect.poll(() => order(page)).toEqual(candidates.map(candidate => candidate.ticker));
  };
}

test('Scan background refresh moves existing rows, enters the new row and fades out an inert copy', async ({ page }) => {
  const refresh = await openScan(page);
  expect(await animations(page)).toEqual([]);
  const table = page.getByRole('table', { name: 'Swing scan' });
  const link = row(page, 'JOBY').getByRole('link');
  const details = row(page, 'JOBY').getByRole('button', { name: 'JOBY details' });
  const removed = row(page, 'PATH').getByRole('button', { name: 'PATH details' });
  const removedId = await removed.getAttribute('aria-controls');
  await removed.press('Enter');
  await expect(removed).toHaveAttribute('aria-expanded', 'true');
  await link.focus();
  await page.keyboard.press('Tab');
  await expect(details).toBeFocused();
  await page.keyboard.press('Space');
  await expect(details).toHaveAttribute('aria-expanded', 'true');
  const detailId = await details.getAttribute('aria-controls');
  await expect(page.locator(`[id="${detailId}"]`)).toBeVisible();
  await table.evaluate(node => { window.firstScanTable = node; });
  await link.evaluate(node => { window.firstJobyLink = node; });

  await refresh(final);
  expect(await table.evaluate(node => node === window.firstScanTable)).toBe(true);
  expect(await link.evaluate(node => node === window.firstJobyLink)).toBe(true);
  await expect(details).toBeFocused();
  await expect(details).toHaveAttribute('aria-controls', detailId);
  await expect(details).toHaveAttribute('aria-expanded', 'true');
  const motion = await animations(page);
  expect(motion.filter(item => item.frames[0].translate).map(item => item.key).sort()).toEqual([detailId, 'JOBY', 'RIOT', 'TTEK'].sort());
  expect(motion.filter(item => item.frames[0].translate).every(item => item.duration === 320 && item.frames[1].translate === '0 0')).toBe(true);
  expect(motion.find(item => item.key === 'GRAB')).toMatchObject({ duration: 320, frames: [{ opacity: 0, scale: .9 }, { opacity: 1, scale: 1 }] });
  expect(motion.find(item => item.key === 'PATH')).toMatchObject({ duration: 120, frames: [{ opacity: 1 }, { opacity: 0 }] });
  const exiting = leave(page, 'PATH');
  await expect(exiting).toContainText(path.comment);
  await expect(exiting).toHaveAttribute('inert', '');
  await expect(exiting).toHaveCSS('pointer-events', 'none');
  await expect(page.getByRole('link', { name: 'PATH', exact: true })).toHaveCount(0);
  await expect(page.locator(`[id="${removedId}"]`)).toHaveCount(0);

  await page.evaluate(() => { for (const { animation } of window.scanMotion) animation.play(); });
  await expect(exiting).toHaveCount(0);
  await expect.poll(async () => (await animations(page)).every(item => item.state === 'finished')).toBe(true);
  const ladder = await row(page, 'JOBY').locator('.c-lad').boundingBox();
  await page.mouse.click(ladder.x + ladder.width / 2, ladder.y + ladder.height / 2);
  await expect(details).toHaveAttribute('aria-expanded', 'false');
  await link.click();
  await expect(page).toHaveURL(/\/desk\?symbol=JOBY$/);
});

test('Scan reduced-motion changes cancel live motion and skip subsequent refreshes while enabled', async ({ page }) => {
  const refresh = await openScan(page, { path: '/', width: 390 });
  await refresh(final);
  const before = await animations(page);
  expect(before.map(item => item.key).sort()).toEqual(['GRAB', 'JOBY', 'PATH', 'RIOT', 'TTEK']);
  await expect(leave(page, 'PATH')).toBeAttached();

  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(leave(page, 'PATH')).toHaveCount(0);
  expect((await animations(page)).map(item => item.state)).toEqual(before.map(() => 'idle'));
  expect(await rows(page).evaluateAll(elements => elements.map(element => {
    const { translate, scale, opacity } = getComputedStyle(element);
    return [translate, scale, opacity];
  }))).toEqual(final.map(() => ['none', 'none', '1']));
  await refresh(intraday);
  expect(await animations(page)).toHaveLength(before.length);

  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await refresh(final);
  expect((await animations(page)).slice(before.length).map(item => item.key).sort()).toEqual(['GRAB', 'JOBY', 'PATH', 'RIOT', 'TTEK']);
});

test('Scan rapid refreshes retarget from the current positions and cancel all row motion on keyboard navigation', async ({ page }) => {
  const refresh = await openScan(page);
  await refresh(final);
  const first = await animations(page);
  await page.evaluate(() => {
    for (const { animation } of window.scanMotion) animation.currentTime = 65;
  });
  const readPaint = target => target.evaluate(element => {
    const rect = element.getBoundingClientRect();
    const style = getComputedStyle(element);
    return { y: rect.top - element.closest('.scan').getBoundingClientRect().top, opacity: Number(style.opacity), scale: Number(style.scale) };
  });
  const entering = row(page, 'GRAB');
  const painted = await readPaint(entering);
  expect(painted.opacity).toBeGreaterThan(0);
  expect(painted.opacity).toBeLessThan(1);
  const jobyLink = row(page, 'JOBY').getByRole('link');
  await jobyLink.focus();
  await jobyLink.evaluate(node => { window.firstJobyLink = node; });

  await refresh([grab, path, riot, { ...joby, setup: 'B', maxHoldDays: 15 }]);
  expect(await jobyLink.evaluate(node => node === window.firstJobyLink)).toBe(true);
  await expect(jobyLink).toBeFocused();
  await expect(leave(page, 'PATH')).toHaveCount(0);
  await expect(leave(page, 'TTEK')).toBeAttached();
  const retargeted = await readPaint(entering);
  expect(retargeted.y).toBeCloseTo(painted.y, 2);
  expect(retargeted.opacity).toBeCloseTo(painted.opacity, 3);
  expect(retargeted.scale).toBeCloseTo(painted.scale, 3);
  const current = await animations(page);
  expect(current.slice(0, first.length).every(item => item.state === 'idle')).toBe(true);
  expect(current.slice(first.length).filter(item => item.key === 'GRAB')).toHaveLength(1);

  const ticker = row(page, 'PATH').getByRole('link', { name: 'PATH', exact: true });
  await expect(ticker).toHaveAttribute('href', '/desk?symbol=PATH');
  await ticker.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/desk\?symbol=PATH$/);
  await expect(page.getByRole('table', { name: 'Swing scan' })).toHaveCount(0);
  await expect(leave(page, 'TTEK')).toHaveCount(0);
  expect((await animations(page)).every(item => item.state === 'idle')).toBe(true);
});
