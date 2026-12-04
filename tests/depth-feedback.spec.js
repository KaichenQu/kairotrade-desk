const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { mockScan } = require('./helpers/scan-fixture');

async function fixtures(page, { theme = 'light', lang = 'zh' } = {}) {
  await page.addInitScript(({ theme, lang }) => {
    localStorage.setItem('ab-lang', lang);
    localStorage.setItem('ab-theme-v2', theme);
  }, { theme, lang });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
}

const credits = { enabled: true, plan: 'free', balanceUnits: 0, unitsPerYuan: 100000000, freeQuestionsRemaining: 10, dailyFreeQuestionsLimit: 10 };
async function plansButton(page, options) {
  await fixtures(page, options);
  await mockAccount(page);
  await page.route('**/api/credits', route => route.fulfill({ json: credits }));
  await page.route('**/api/packs', route => route.fulfill({ json: {
    basic: { id: 'free', label: 'Basic', dailyFlash: 10 },
    plans: [{ id: 'pro', label: 'Pro', priceCny: 50, period: 'month', dailyFlash: 100 }],
    packs: [], payments: { configured: false, methods: [] },
  } }));
  await page.goto('/research');
  const opener = page.locator('.credits-badge');
  await expect(opener).toBeVisible();
  return opener;
}

function luminance(color) {
  const channels = color.match(/\d+/g).slice(0, 3).map(channel => Number(channel) / 255)
    .map(channel => channel <= .04045 ? channel / 12.92 : ((channel + .055) / 1.055) ** 2.4);
  return channels[0] * .2126 + channels[1] * .7152 + channels[2] * .0722;
}

function contrast(a, b) {
  const [dark, light] = [luminance(a), luminance(b)].sort((a, b) => a - b);
  return (light + .05) / (dark + .05);
}

async function expectRaisedCaptionContrast(captions, surface, theme) {
  for (const caption of captions) {
    await expect(caption.first()).toBeVisible();
    const pairs = await caption.evaluateAll((elements, surface) => elements.map(element => ({
      text: element.textContent.trim(),
      color: getComputedStyle(element).color,
      background: getComputedStyle(element.closest(surface)).backgroundColor,
    })), surface);
    for (const { text, color, background } of pairs) {
      expect(background).toBe(theme === 'dark' ? 'rgb(44, 44, 46)' : 'rgb(255, 255, 255)');
      expect(contrast(color, background), `${text}: ${color} on ${background}`).toBeGreaterThanOrEqual(4.5);
    }
  }
}

for (const theme of ['light', 'dark']) {
  test(`the mobile Desk header keeps exchange and bar captions readable in ${theme}`, async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 900 });
    await fixtures(page, { theme, lang: 'en' });
    await mockPreviewAccount(page);
    await page.route('**/api/calendar?*', route => route.fulfill({ json: {
      stale: true,
      events: [{ id: 'fixture-cpi', name: 'CPI', unofficial: false, time: new Date(Date.now() + 7200000).toISOString() }],
    } }));
    await page.goto('/desk?symbol=NASDAQ%3AAAPL');
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    const header = page.locator('.studio-overlay-head');
    const exchange = header.getByText('NASDAQ', { exact: true });
    await expectRaisedCaptionContrast([
      exchange,
      header.getByText('Next event', { exact: true }),
      header.locator('.studio-ohlc i'),
    ], '.studio-overlay-head', theme);
    if (theme === 'light') await expect(exchange).toHaveCSS('color', 'rgb(110, 110, 115)');
  });

  test(`the desktop Scan list keeps heading, ladder and detail captions readable in ${theme}`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await fixtures(page, { theme, lang: 'en' });
    await mockAccount(page);
    await mockScan(page);
    await page.goto('/strategies/scan');
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    const list = page.locator('.scan-list');
    const symbol = list.getByRole('columnheader', { name: 'Symbol', exact: true });
    await list.getByRole('button', { name: 'JOBY details' }).press('Enter');
    await expectRaisedCaptionContrast([
      symbol,
      list.locator('.scan-row-head .scan-lb'),
      list.getByText(/^Max \d+ days$/),
      list.locator('.scan-detail dt'),
    ], '.scan-list', theme);
    if (theme === 'light') await expect(symbol).toHaveCSS('color', 'rgb(110, 110, 115)');
  });
}

test('the plans redemption uses one spinner, stable width, and visible top-layer results', async ({ page }) => {
  const opener = await plansButton(page, { theme: 'dark' });
  let reply = Promise.withResolvers();
  const requests = [];
  await page.route('**/api/redeem', async route => {
    requests.push(route.request().postDataJSON());
    await route.fulfill(await reply.promise);
  });
  const dialog = page.getByRole('dialog', { name: '订阅', exact: true });
  await opener.click();
  const input = dialog.getByLabel('兑换码');
  const button = dialog.locator('.redeem-submit');
  const width = await button.evaluate(el => el.offsetWidth);
  const errorId = await input.getAttribute('aria-describedby');
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));

  await input.fill('7GH2K9QM4TXE');
  await expect(button).toHaveAttribute('data-state', 'busy');
  await expect(button).toHaveAttribute('aria-busy', 'true');
  await expect(button).toBeDisabled();
  await expect(button.locator('.mk-status')).toHaveCount(1);
  await expect(button.locator('.ui-spinner')).toHaveCount(0);
  expect(await button.evaluate(el => el.offsetWidth)).toBe(width);
  await expect(input).toBeFocused();
  reply.resolve({ status: 409, json: { code: 'REDEEM_USED', error: 'used' } });
  const alert = dialog.getByRole('alert');
  await expect(alert).toHaveText('兑换码已使用');
  await expect(alert.locator('svg')).toHaveCount(1);
  const errorSlot = alert.locator('span[data-mk-error]');
  await expect(errorSlot).toHaveAttribute('id', errorId);
  await expect(errorSlot).toHaveCSS('opacity', '1');
  expect(await alert.evaluate(el => el.closest('dialog').matches(':modal'))).toBe(true);
  await expect(page.locator('.mk-toasts')).toHaveCount(0);
  await expect(button.locator('.mk-status')).toHaveCount(0);
  await expect(input).toHaveAttribute('aria-invalid', 'true');
  await expect(input).toBeFocused();

  reply = Promise.withResolvers();
  await input.fill('9ABC-DEFG-HJKM');
  await expect(button).toHaveAttribute('data-state', 'busy');
  await expect(input).toHaveAttribute('aria-describedby', errorId);
  await expect(input).toHaveAttribute('aria-invalid', 'false');
  await expect(dialog.locator('.redeem-error span')).toHaveText('');
  reply.resolve({ json: { kind: 'kits_10', plan: 'free', kitsAdded: 1000, credits } });
  const done = dialog.getByRole('status');
  await expect(done).toHaveText('已到账 1,000 Kits');
  await expect(done).toBeFocused();
  await expect(button).toHaveAttribute('data-state', 'done');
  await expect(button.locator('.mk-status svg')).toBeVisible();
  expect(await button.evaluate(el => el.getAnimations({ subtree: true }).some(animation => animation.animationName === 'mk-spin'))).toBe(false);
  await expect(input).toHaveCount(0);
  await expect(page.locator('.mk-toasts')).toHaveCount(0);
  await expect(button).toHaveCount(0);
  expect(requests).toEqual([{ code: 'KT-7GH2-K9QM-4TXE', lang: 'zh' }, { code: 'KT-9ABC-DEFG-HJKM', lang: 'zh' }]);
  expect(errors).toEqual([]);
  await page.keyboard.press('Escape');
  await expect(opener).toBeFocused();
});

for (const name of ['订阅', '设置']) {
  for (const success of [true, false]) {
    test(`${name} redemption ${success ? 'success' : 'failure'} recovers without the :modal selector`, async ({ page }) => {
      await page.addInitScript(() => {
        // Leave native showModal() intact while simulating an older selector parser.
        const closest = Element.prototype.closest;
        Element.prototype.closest = function (selector) {
          if (selector.includes(':modal')) throw new DOMException(`Unsupported selector: ${selector}`, 'SyntaxError');
          return closest.call(this, selector);
        };
      });
      const plans = await plansButton(page);
      const opener = name === '订阅' ? plans : page.getByRole('button', { name: '设置', exact: true });
      const reply = Promise.withResolvers();
      const requests = [];
      const errors = [];
      page.on('pageerror', error => errors.push(`${error.name}: ${error.message}`));
      await page.route('**/api/redeem', async route => {
        requests.push({ method: route.request().method(), body: route.request().postDataJSON() });
        await route.fulfill(await reply.promise);
      });

      const dialog = page.getByRole('dialog', { name, exact: true });
      await opener.click();
      await expect(dialog).toHaveJSProperty('open', true);
      if (name === '设置') await dialog.getByRole('button', { name: '模型', exact: true }).click();
      const form = dialog.locator('.redeem');
      const input = form.getByLabel('兑换码');
      const submit = form.getByRole('button', { name: '兑换', exact: true });
      const close = dialog.getByRole('button', { name: name === '订阅' ? '关闭' : '关闭设置', exact: true });
      const expectedRequests = [{ method: 'POST', body: { code: 'KT-7GH2-K9QM-4TXE', lang: 'zh' } }];

      await input.fill('7GH2K9QM4TXE');
      await expect.poll(() => ({ requests, errors })).toEqual({ requests: expectedRequests, errors: [] });
      await expect(submit).toHaveAttribute('aria-busy', 'true');
      await expect(submit).toBeDisabled();
      await expect(input).not.toBeEditable();
      await expect(close).toBeDisabled();
      await input.press('Enter');
      await page.keyboard.press('Escape');
      await expect(dialog).toBeVisible();

      reply.resolve(success
        ? { json: { kind: 'kits_10', plan: 'free', kitsAdded: 1000, credits } }
        : { status: 409, json: { code: 'REDEEM_USED', error: 'used' } });
      if (success) {
        const status = form.getByRole('status');
        await expect(status).toHaveText('已到账 1,000 Kits');
        await expect(status).toBeVisible();
        await expect(status).toBeFocused();
        await expect(input).toHaveCount(0);
      } else {
        const alert = form.getByRole('alert');
        await expect(alert).toHaveText('兑换码已使用');
        await expect(alert).toBeVisible();
        await expect(input).toHaveAccessibleDescription('兑换码已使用');
        await expect(input).toHaveAttribute('aria-invalid', 'true');
        await expect(input).toBeFocused();
        await expect(input).toBeEditable();
        await expect(submit).toBeEnabled();
        await expect(submit).not.toHaveAttribute('aria-busy', 'true');
      }
      await expect(page.locator('.mk-toasts')).toHaveCount(0);
      await expect(close).toBeEnabled();
      await close.click();
      await expect(dialog).toBeHidden();
      await expect(opener).toBeFocused();
      expect(requests).toEqual(expectedRequests);
      expect(errors).toEqual([]);
    });
  }
}

test('a shared workspace button clears pressed ripples after cancellation and CSS suppression', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 700 });
  await fixtures(page);
  await mockAccount(page, { signedIn: false });
  await page.goto('/login');
  const button = page.locator('.login-product .product-explode-control');
  const ripple = button.locator('.mk-ripple');
  const press = () => button.dispatchEvent('pointerdown', { pointerType: 'mouse', clientX: 640, clientY: 320 });

  await press();
  await expect(ripple).toHaveCount(1);
  await expect(ripple).toHaveCount(0);

  await press();
  await expect(ripple).toHaveCount(1);
  const suppression = await page.addStyleTag({ content: '.product-layers .mk-ripple { animation: none !important; }' });
  await expect(ripple).toHaveCount(0);
  for (let i = 0; i < 6; i++) await press();
  await expect(ripple).toHaveCount(0);
  await suppression.evaluate(el => el.remove());

  await page.emulateMedia({ reducedMotion: 'reduce' });
  for (let i = 0; i < 6; i++) await press();
  await expect(ripple).toHaveCount(0);
  await button.click();
  await expect(button).toHaveAttribute('aria-expanded', 'true');
});

for (const width of [390, 681, 1024, 1440]) {
  test(`login keyboard order follows the form before the product figure at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 700 });
    await fixtures(page, { lang: 'en' });
    await mockAccount(page, { signedIn: false });
    await page.goto('/login');
    const form = page.locator('.auth-modal');
    const figure = page.locator('.login-product');
    await expect(form.getByRole('textbox', { name: 'Email address' })).toBeVisible();
    const order = await page.evaluate(() => {
      const form = document.querySelector('.auth-modal');
      const figure = document.querySelector('.login-product');
      return { follows: Boolean(form.compareDocumentPosition(figure) & Node.DOCUMENT_POSITION_FOLLOWING), form: form.getBoundingClientRect().toJSON(), figure: figure.getBoundingClientRect().toJSON() };
    });
    expect(order.follows).toBe(true);
    if (width < 1024) expect(order.form.bottom).toBeLessThanOrEqual(order.figure.top);
    else {
      expect(order.figure.right).toBeLessThan(order.form.left);
      expect(order.figure.top).toBeCloseTo(order.form.top, 0);
    }
    await page.keyboard.press('Tab');
    await expect(form.locator('.auth-lang')).toBeFocused();
    await form.locator('.auth-return').focus();
    await page.keyboard.press('Tab');
    const control = figure.locator('.product-explode-control');
    const wide = width >= 1024;
    await expect(control).toHaveAccessibleName(wide ? 'Assemble' : 'Explode');
    await expect(control).toHaveAttribute('aria-expanded', String(wide));
    await expect(control).toBeFocused();
    await expect(figure.locator('[data-mk-for][tabindex]')).toHaveCount(0);
    await page.keyboard.press('Enter');
    await expect(control).toHaveAttribute('aria-expanded', String(!wide));
  });
}

test('desktop callback centers the actual recovery form and the expired link state', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await fixtures(page);
  await page.route('**/src/lib/supabase.ts*', route => route.fulfill({
    contentType: 'application/javascript',
    body: `
      export const supabaseEnabled = true;
      export const supabase = { auth: {
        getSession: async () => ({ data: { session: null } }),
        onAuthStateChange: () => ({ data: { subscription: { unsubscribe() {} } } }),
        exchangeCodeForSession: async () => ({ data: { session: { user: { id: 'fixture' } } } }),
      } };
    `,
  }));
  const panel = page.locator('.auth-modal');
  async function expectCentered() {
    const box = await panel.boundingBox();
    expect(box).not.toBeNull();
    expect(box.x + box.width / 2).toBeCloseTo(720, 0);
    expect(box.y + box.height / 2).toBeCloseTo(450, 0);
    await expect(page.locator('.login-product')).toHaveCount(0);
  }
  await page.goto('/auth/callback?code=fixture&recovery=1');
  await expect(panel.getByLabel('新密码', { exact: true })).toBeVisible();
  await expectCentered();
  await page.goto('/auth/callback?error=expired&error_code=otp_expired');
  await expect(panel.getByRole('alert')).toContainText('登录链接已失效');
  await expectCentered();
});

for (const reducedMotion of ['no-preference', 'reduce']) {
  test(`heatmap placeholders settle into data with matching geometry in ${reducedMotion}`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion });
    await page.setViewportSize({ width: 390, height: 844 });
    await fixtures(page);
    await mockPreviewAccount(page);
    const snapshot = Promise.withResolvers();
    await page.route('**/api/market-heatmap?**', async route => route.fulfill({ json: await snapshot.promise }));
    await page.goto('/?tab=sectors');
    const bone = page.locator('.sector-map-skeleton .ui-skeleton').first();
    await expect(bone).toBeVisible();
    const geometry = await bone.boundingBox();
    if (reducedMotion === 'reduce') {
      expect(await bone.evaluate(el => getComputedStyle(el, '::after').content)).toBe('none');
    } else {
      const animation = await bone.evaluate(el => {
        const sweep = el.getAnimations({ subtree: true }).find(animation => animation.animationName === 'ui-skeleton-sweep');
        return sweep?.effect.getTiming();
      });
      expect(animation).toMatchObject({ duration: 1400, iterations: 1 });
      await expect.poll(() => bone.evaluate(el => el.getAnimations({ subtree: true }).length)).toBe(0);
    }
    snapshot.resolve({
      market: 'us', currency: 'USD', status: 'ready', session: 'regular', stale: false,
      sectors: [{ id: 'energy', ticker: 'XLE', label: '能源', labelEn: 'Energy', status: 'ready', price: 100, changePct: 1, leaders: [] }],
    });
    const tile = page.locator('.sector-map-tile[data-ticker="XLE"]');
    await expect(tile.locator('strong')).toHaveText('+1.00%');
    await expect(bone).toHaveCount(0);
    await expect(page.locator('.sector-map-grid')).toHaveCSS('animation-name', reducedMotion === 'reduce' ? 'none' : 'ui-skeleton-reveal');
    if (reducedMotion === 'no-preference') await expect(page.locator('.sector-map-grid')).toHaveCSS('animation-duration', '0.32s');
    const loaded = await tile.boundingBox();
    expect(loaded).toMatchObject(geometry);
  });
}

test('desktop research history and the watchlist use the modal and drawer distances and overlay contrast', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.addInitScript(() => {
    window.overlayEntries = [];
    document.addEventListener('transitionrun', event => {
      const dialog = event.target;
      if (!dialog.matches('dialog[open]') || event.propertyName !== 'transform') return;
      const animation = dialog.getAnimations().find(animation => animation.transitionProperty === 'transform');
      if (!animation) return;
      const [first] = animation.effect.getKeyframes();
      const width = dialog.offsetWidth;
      const matrix = new DOMMatrix(first.transform.replace(/(\d+)%/, (_, percentage) => `${width * Number(percentage) / 100}px`));
      window.overlayEntries.push({ duration: animation.effect.getTiming().duration, x: matrix.m41, y: matrix.m42, scale: matrix.a, width });
    });
  });
  await fixtures(page, { theme: 'dark' });
  await mockPreviewAccount(page);
  await page.addInitScript(() => localStorage.setItem('kairo-research-history-v1:preview', JSON.stringify([
    { id: 'saved', question: '研究市场证据', answer: '测试结论', sources: [], createdAt: '2026-10-17T12:00:00.000Z' },
  ])));
  await page.goto('/research');
  const opener = page.getByRole('button', { name: '全部记录', exact: true }).or(page.getByRole('button', { name: /^最近研究/ })).first();
  await opener.click();
  const history = page.getByRole('dialog', { name: '最近研究', exact: true });
  await expect(history).toBeVisible();
  await expect.poll(() => page.evaluate(() => window.overlayEntries[0])).toMatchObject({ duration: 320, x: 0, y: 8 });
  expect(await page.evaluate(() => window.overlayEntries[0].scale)).toBeCloseTo(.96, 5);
  const colors = await history.locator('.rw-history-row small').evaluate(el => {
    const dialog = getComputedStyle(el.closest('dialog'));
    return { text: getComputedStyle(el).color, background: dialog.backgroundColor, shadow: dialog.boxShadow };
  });
  expect(colors.background).toBe('rgb(44, 44, 46)');
  expect(colors.shadow).toContain('inset');
  expect(contrast(colors.text, colors.background)).toBeGreaterThanOrEqual(4.5);
  await page.keyboard.press('Escape');
  await expect(opener).toBeFocused();

  await page.goto('/desk');
  const trigger = page.getByRole('button', { name: '选择标的', exact: true });
  await trigger.click();
  const drawer = page.getByRole('dialog', { name: '自选列表', exact: true });
  await expect(drawer).toBeVisible();
  await expect.poll(() => page.evaluate(() => window.overlayEntries[0])).toMatchObject({ duration: 320, y: 0, scale: 1 });
  const entry = await page.evaluate(() => window.overlayEntries[0]);
  expect(entry.x).toBe(entry.width);
  expect(entry.width).toBeGreaterThan(0);
  await expect(drawer).toHaveCSS('background-color', 'rgb(44, 44, 46)');
  await expect(drawer.locator('#studio-symbol')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(trigger).toBeFocused();
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await trigger.click();
  await expect(drawer).toBeVisible();
  await expect(drawer).toHaveCSS('transition-property', 'none');
  expect(await page.evaluate(() => window.overlayEntries)).toHaveLength(1);
});
