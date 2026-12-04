const { test, expect } = require('@playwright/test');

// The login page keeps the product diagram (the Plans dialog no longer shows it); it must still work with the kit
// script blocked. At 390px it starts assembled.
test('the login diagram expands and assembles with the kit script blocked', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await page.route('**/kit/0.1.0/motion.js', route => route.abort());

  await page.goto('/login');
  const figure = page.locator('.login-product .product-layers');
  const control = figure.getByRole('button', { name: /^(Explode|Assemble)$/ });
  const layers = figure.locator('[data-mk-layer]');
  const transforms = () => layers.evaluateAll(elements => elements.map(element => getComputedStyle(element).transform));

  await expect(control).toHaveAccessibleName('Explode');
  await expect(control).toHaveAttribute('aria-expanded', 'false');
  expect(await page.evaluate(() => Boolean(window.MotionKit))).toBe(false);
  const assembled = await transforms();
  expect(new Set(assembled).size).toBe(4);

  await control.focus();
  await page.keyboard.press('Enter');
  await expect(control).toHaveAccessibleName('Assemble');
  await expect(control).toHaveAttribute('aria-expanded', 'true');
  await expect(figure).toHaveAttribute('data-open', '');
  await expect.poll(async () => (await transforms()).filter((value, index) => value !== assembled[index]).length).toBe(3);
  await expect(control).toBeFocused();

  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.keyboard.press('Space');
  await expect(control).toHaveAccessibleName('Explode');
  await expect(control).toHaveAttribute('aria-expanded', 'false');
  await expect(figure).not.toHaveAttribute('data-open', '');
  await expect.poll(transforms).toEqual(assembled);
  await expect(control).toBeFocused();
});
