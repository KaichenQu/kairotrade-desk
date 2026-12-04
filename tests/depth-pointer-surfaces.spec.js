const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');

async function fixtures(page, signedIn) {
  await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockAccount(page, { signedIn });
}

async function openBroker(page) {
  await fixtures(page, true);
  await page.route('**/api/connections/mcp/*/status', route => {
    const broker = new URL(route.request().url()).pathname.split('/').at(-2);
    const tools = broker === 'robinhood' ? ['get_equity_quotes', 'get_equity_historicals'] : [];
    return route.fulfill({ json: { broker, status: tools.length ? 'connected' : 'disconnected', configured: true, tools, toolCount: tools.length } });
  });
  await page.goto('/connections');
  const card = page.locator('.bc-card').filter({ has: page.getByRole('heading', { name: 'Robinhood', exact: true }) });
  await expect(card.locator('.bc-tool-count')).toHaveText('2 allowed read tools');
  return card;
}

async function openLogin(page) {
  await fixtures(page, false);
  await page.goto('/login');
  const form = page.locator('.auth-modal');
  await expect(form.getByRole('textbox', { name: 'Email address' })).toBeVisible();
  return form;
}

async function expectDecorativeTilt(page, card, selectors) {
  const layer = card.locator('[data-mk-backplate]');
  await expect(layer).toHaveCSS('pointer-events', 'none');
  await expect(layer.locator('..')).toHaveAttribute('aria-hidden', 'true');
  await expect(card).not.toHaveAttribute('data-mk', 'tilt');
  await card.scrollIntoViewIfNeeded();
  await card.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished.catch(() => {}))));
  const geometry = () => card.evaluate((element, selectors) => selectors.map(selector => {
    const target = element.querySelector(selector);
    const bounds = target.getBoundingClientRect();
    const { transform, translate, scale } = getComputedStyle(target);
    const hit = target.contains(document.elementFromPoint(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2));
    return { bounds: bounds.toJSON(), transform, translate, scale, hit };
  }), selectors);
  const before = await geometry();
  expect(before.every(target => target.hit)).toBe(true);

  const transform = () => layer.evaluate(el => getComputedStyle(el).transform);
  const resting = await transform();
  await card.hover({ position: { x: 12, y: 12 } });
  await expect.poll(transform).not.toBe(resting);
  await expect.poll(() => layer.evaluate(el => getComputedStyle(el, '::after').opacity)).toBe('1');
  expect(await geometry()).toEqual(before);

  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect.poll(transform).toBe(resting);
  await card.hover({ position: { x: 30, y: 30 } });
  expect(await layer.evaluate(el => el.style.getPropertyValue('--mk-on'))).toBe('');
  expect(await layer.evaluate(el => getComputedStyle(el, '::after').opacity)).toBe('0');
  expect(await geometry()).toEqual(before);
}

test('the broker backplate follows the pointer while the verified count and action stay flat', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const card = await openBroker(page);
  await expectDecorativeTilt(page, card, ['.bc-tool-count', '.bc-card-bottom button']);
  const disconnect = card.getByRole('button', { name: 'Disconnect Robinhood MCP', exact: true });
  await disconnect.focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('alertdialog', { name: 'Disconnect Robinhood MCP', exact: true });
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(disconnect).toBeFocused();
});

test('the login backplate follows the pointer while the fields and submit stay flat', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const form = await openLogin(page);
  await expectDecorativeTilt(page, form, ['#auth-email', '#auth-password', '.auth-submit']);
  await page.keyboard.press('Tab');
  await expect(form.locator('.auth-lang')).toBeFocused();
  const email = form.getByRole('textbox', { name: 'Email address' });
  await email.click();
  await expect(email).toBeFocused();
  await email.fill('tester@example.test');
  await expect(email).toHaveValue('tester@example.test');
});

test.describe('coarse pointer', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 800 } });

  test('touch keeps both backplates at rest and leaves the primary controls usable', async ({ page }) => {
    expect(await page.evaluate(() => matchMedia('(hover: hover) and (pointer: fine)').matches)).toBe(false);
    const broker = await openBroker(page);
    await broker.getByRole('button', { name: 'Disconnect Robinhood MCP', exact: true }).tap();
    const confirmation = page.getByRole('alertdialog', { name: 'Disconnect Robinhood MCP', exact: true });
    await expect(confirmation).toBeVisible();
    await confirmation.getByRole('button', { name: 'Cancel' }).tap();
    expect(await broker.locator('[data-mk-backplate]').evaluate(el => el.style.getPropertyValue('--mk-on'))).toBe('');
    const form = await openLogin(page);
    const email = form.getByRole('textbox', { name: 'Email address' });
    await email.tap();
    await expect(email).toBeFocused();
    expect(await form.locator('[data-mk-backplate]').evaluate(el => el.style.getPropertyValue('--mk-on'))).toBe('');
  });
});
