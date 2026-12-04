const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');
const { mockPreviewAccount } = require('./helpers/preview-account');

test.use({ viewport: { width: 1440, height: 900 } });

async function openOverlay(page, surface) {
  await page.addInitScript(() => {
    localStorage.setItem('ab-lang', 'en');
    localStorage.setItem('kairo-research-history-v1:preview', JSON.stringify([
      { id: 'saved', question: 'Market evidence', answer: 'Fixture', sources: [], createdAt: '2026-10-17T12:00:00.000Z' },
    ]));
  });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  if (surface === 'Plans') {
    await mockAccount(page);
    await page.route('**/api/credits', route => route.fulfill({ json: {
      enabled: true, plan: 'free', balanceUnits: 0, unitsPerYuan: 100000000,
    } }));
    await page.route('**/api/packs', route => route.fulfill({ json: {
      basic: { id: 'free', label: 'Basic', dailyFlash: 10 },
      plans: [], packs: [], payments: { configured: false, methods: [] },
    } }));
  } else {
    await mockPreviewAccount(page);
  }
  await page.goto(surface === 'Watchlist' ? '/desk' : '/research');
  const opener = {
    Watchlist: page.getByRole('button', { name: 'Choose symbol', exact: true }),
    'Recent research': page.getByRole('button', { name: 'All history', exact: true })
      .or(page.getByRole('button', { name: /^Recent research/ })).first(),
    Plans: page.locator('.credits-badge'),
  }[surface];
  const overlay = page.getByRole('dialog', { name: surface, exact: true });
  await opener.click();
  await expect(overlay).toBeVisible();
  await opener.evaluate(el => { window.overlayOpener = el; });
  await overlay.evaluate(async el => {
    window.originalOverlay = el;
    await Promise.allSettled(el.getAnimations().map(animation => animation.finished));
  });
  return { opener, overlay };
}

for (const surface of ['Watchlist', 'Recent research', 'Plans']) {
  for (const dismissal of ['Escape', 'backdrop']) {
    test(`${surface} releases modality immediately and paints a 200 ms exit on ${dismissal}`, async ({ page }) => {
      const { opener, overlay } = await openOverlay(page, surface);
      await overlay.evaluate(el => {
        const { left, top, width, height } = el.getBoundingClientRect();
        const x = Math.floor(left + width / 2), y = Math.floor(top + height / 2);
        const backgroundButton = document.createElement('button');
        Object.assign(backgroundButton.style, {
          position: 'fixed', left: `${x - 20}px`, top: `${y - 20}px`, width: '40px', height: '40px', zIndex: '10000',
        });
        document.body.append(backgroundButton);
        // Sample right after close() drops `open`, in the task that closed it. Transition events are no clock for this:
        // Chromium sends them from main-thread frames, and when the main thread is busy for longer than the exit it
        // sends transitionrun after the exit has ended, or never once the closed dialog is removed.
        const sample = new MutationObserver(() => {
          if (el.open) return;
          sample.disconnect();
          const animations = el.getAnimations();
          window.overlayExit = {
            connected: el.isConnected,
            painted: getComputedStyle(el).display !== 'none',
            modal: el.matches(':modal'),
            open: el.open,
            inert: el.inert,
            hidden: el.getAttribute('aria-hidden'),
            focused: document.activeElement === window.overlayOpener,
            dialogPointer: getComputedStyle(el).pointerEvents,
            backdropPointer: getComputedStyle(el, '::backdrop').pointerEvents,
            target: document.elementFromPoint(x, y) === backgroundButton,
            durations: Object.fromEntries(animations.map(animation => [animation.transitionProperty, animation.effect.getTiming().duration])),
          };
          // The exit is painted once opacity has run its full 200 ms on the page's animation timeline. On the busy desk under
          // CPU load Chromium can cancel all four transitions at 201 ms, where display and overlay flip, instead of
          // finishing them, and when the main thread is starved it cancels them before it ever learns the compositor's
          // start time; a cancel counts only if it came 200 ms after the start, or after the close when no start arrived.
          const closedAt = performance.now();
          const opacity = animations.find(animation => animation.transitionProperty === 'opacity');
          let start = null;
          opacity.ready.then(() => { start = opacity.startTime; }, () => {});
          opacity.addEventListener('finish', () => { window.opacityExitFinished = true; });
          opacity.addEventListener('cancel', event => {
            if (event.timelineTime - (start ?? closedAt) >= 200) window.opacityExitFinished = true;
          });
        });
        sample.observe(el, { attributes: true, attributeFilter: ['open'] });
      });

      if (dismissal === 'Escape') await page.keyboard.press('Escape');
      else await page.mouse.click(8, 8);
      await expect(opener).toBeFocused();
      const exit = await page.waitForFunction(() => window.overlayExit);
      expect(await exit.jsonValue()).toEqual({
        connected: true, painted: true, modal: false, open: false, inert: true, hidden: 'true', focused: true,
        dialogPointer: 'none', backdropPointer: 'none', target: true,
        durations: { display: 200, opacity: 200, overlay: 200, transform: 200 },
      });
      await expect(overlay).toHaveCount(0);
      await page.waitForFunction(() => window.opacityExitFinished && !window.originalOverlay.isConnected);
    });
  }
}

test('the Watchlist can reopen during exit with fresh state and close again using the keyboard', async ({ page }) => {
  const { opener, overlay } = await openOverlay(page, 'Watchlist');
  const search = overlay.getByRole('searchbox', { name: 'Search symbols', exact: true });
  await search.fill('AAPL');
  // Keep the first exit in flight until the real reopen, even on a slow test runner.
  await overlay.evaluate(el => {
    const rect = el.getBoundingClientRect();
    const button = document.createElement('button');
    Object.assign(button.style, {
      position: 'fixed', left: `${rect.left + rect.width / 2}px`, top: '50%', width: '44px', height: '44px', zIndex: '10000',
    });
    button.textContent = 'Background action';
    button.addEventListener('pointerdown', event => event.preventDefault());
    button.addEventListener('click', () => { button.dataset.clicked = String(el.isConnected && !el.open); });
    document.body.append(button);
    el.addEventListener('transitionrun', event => {
      if (!el.open && event.target === el) el.getAnimations().forEach(animation => animation.pause());
    });
  });
  await page.keyboard.press('Escape');
  await expect(opener).toBeFocused();
  await page.waitForFunction(() => window.originalOverlay.getAnimations().some(animation => animation.playState === 'paused'));
  const background = page.getByRole('button', { name: 'Background action' });
  await background.click();
  await expect(background).toHaveAttribute('data-clicked', 'true');
  await expect(opener).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(overlay.locator('#studio-symbol')).toBeFocused();
  await expect(search).toHaveValue('');
  expect(await page.evaluate(() => !window.originalOverlay.isConnected && document.querySelectorAll('dialog.studio-watchlist').length === 1)).toBe(true);
  await page.keyboard.press('Escape');
  await expect(opener).toBeFocused();
  await expect(page.locator('dialog.studio-watchlist')).toHaveCount(0);
});

test('live reduced motion cancels an exit and the next close leaves no visual or native modal', async ({ page }) => {
  const { opener, overlay } = await openOverlay(page, 'Recent research');
  await overlay.evaluate(el => {
    el.addEventListener('transitionrun', event => {
      if (!el.open && event.target === el) el.getAnimations().forEach(animation => animation.pause());
    });
  });
  await page.keyboard.press('Escape');
  await expect(opener).toBeFocused();
  await page.waitForFunction(() => window.originalOverlay.getAnimations().some(animation => animation.playState === 'paused'));
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(page.locator('dialog.rw-history')).toHaveCount(0);
  await opener.press('Enter');
  await expect(overlay.getByRole('button', { name: 'Close', exact: true })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(opener).toBeFocused();
  await expect(page.locator('dialog.rw-history')).toHaveCount(0);
  await expect(page.locator('dialog:modal')).toHaveCount(0);
});

test('closing Settings from its nested confirmation releases both dialogs and restores the Settings trigger', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await mockPreviewAccount(page);
  await page.goto('/research');
  const opener = page.getByRole('button', { name: 'Settings', exact: true });
  await opener.click();
  const settings = page.getByRole('dialog', { name: 'Settings', exact: true });
  await settings.locator('[data-settings-nav]').getByText('Model', { exact: true }).click();
  await settings.locator('#settings-base-url').fill('https://example.test/v1');
  await settings.getByRole('button', { name: 'Close settings', exact: true }).click();
  const confirm = settings.getByRole('alertdialog', { name: 'Discard unsaved changes?', exact: true });
  await expect(confirm.getByRole('button', { name: 'Keep editing', exact: true })).toBeFocused();
  await confirm.getByRole('button', { name: 'Discard changes', exact: true }).click();
  await expect(opener).toBeFocused();
  await expect(page.locator('dialog:modal')).toHaveCount(0);
  await expect(page.locator('dialog.settings-dialog, dialog.ui-confirm')).toHaveCount(0);
});
