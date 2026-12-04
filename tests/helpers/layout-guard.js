const { expect } = require('@playwright/test');
const fs = require('node:fs/promises');

// Runs entirely in the page so clipping and visibility use the rendered CSS.
function inspectLayout({ minArea = 4 } = {}) {
  const interactive = 'a[href],button,input,select,textarea,summary,[role="button"],[role="tab"],[tabindex="0"]';
  const directText = el => [...el.childNodes].some(node => node.nodeType === Node.TEXT_NODE && node.textContent.trim());
  const ignored = el => el.closest('.ui-visually-hidden,[inert],[aria-hidden="true"],[data-overlay-ok]') || getComputedStyle(el).clipPath === 'inset(50%)' ||!el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true });
  const selector = el => {
    if (el.id) return `#${CSS.escape(el.id)}`;
    const classes = [...el.classList].slice(0, 2).map(name => `.${CSS.escape(name)}`).join('');
    const label = el.getAttribute('aria-label') || el.textContent?.trim().replace(/\s+/g, ' ').slice(0, 45);
    return `${el.tagName.toLowerCase()}${classes}${label ? ` (${label})` : ''}`;
  };
  const clips = el => {
    const result = [];
    for (let parent = el.parentElement; parent; parent = parent.parentElement) {
      const style = getComputedStyle(parent);
      const paint = /\b(paint|strict|content)\b/.test(style.contain);
      const x = paint || style.overflowX !== 'visible';
      const y = paint || style.overflowY !== 'visible';
      if (!x && !y) continue;
      const box = parent.getBoundingClientRect();
      result.push({ x, y, left: box.left + parent.clientLeft, top: box.top + parent.clientTop,
        right: box.left + parent.clientLeft + parent.clientWidth, bottom: box.top + parent.clientTop + parent.clientHeight,
        ellipsis: style.textOverflow === 'ellipsis',
        clipXOK: parent.getAttribute('data-clip-ok') === 'x',
        // Text crossing the edge of a scroller that overflows is reached by scrolling, not cut off.
        scrollY: /auto|scroll/.test(style.overflowY) && parent.scrollHeight > parent.clientHeight + 1 });
    }
    return result;
  };
  const candidates = [...document.querySelectorAll('body *')].filter(el => (directText(el) || el.matches(interactive)) && !ignored(el)).map(el => {
    const rect = el.getBoundingClientRect();
    const bounds = { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom };
    const ancestors = clips(el);
    for (const clip of ancestors) {
      if (clip.x) { bounds.left = Math.max(bounds.left, clip.left); bounds.right = Math.min(bounds.right, clip.right); }
      if (clip.y) { bounds.top = Math.max(bounds.top, clip.top); bounds.bottom = Math.min(bounds.bottom, clip.bottom); }
    }
    return { el, rect, bounds, ancestors };
  }).filter(({ bounds }) => bounds.right > bounds.left && bounds.bottom > bounds.top);
  const overlaps = [];
  for (let i = 0; i < candidates.length; i++) for (let j = i + 1; j < candidates.length; j++) {
    const a = candidates[i], b = candidates[j];
    if (a.el.contains(b.el) || b.el.contains(a.el)) continue;
    const w = Math.min(a.bounds.right, b.bounds.right) - Math.max(a.bounds.left, b.bounds.left);
    const h = Math.min(a.bounds.bottom, b.bounds.bottom) - Math.max(a.bounds.top, b.bounds.top);
    if (w > 2 && h > 2 && w * h >= minArea) overlaps.push({ a: selector(a.el), b: selector(b.el), w: +w.toFixed(2), h: +h.toFixed(2) });
  }
  const clippedText = candidates.filter(({ el, rect, ancestors }) => {
    if (!directText(el)) return false;
    const style = getComputedStyle(el);
    if (style.textOverflow === 'ellipsis' || ancestors.some(clip => clip.ellipsis)) return false;
    if (el.clientWidth > 0 && el.scrollWidth > el.clientWidth + 1) return true;
    // The nearest clipping ancestor on each axis defines the visible text boundary.
    const x = ancestors.find(clip => clip.x), y = ancestors.find(clip => clip.y);
    return (x && !x.clipXOK && (rect.left < x.left - 1 || rect.right > x.right + 1)) || (y && !y.scrollY && (rect.top < y.top - 1 || rect.bottom > y.bottom + 1));
  }).map(({ el }) => selector(el));
  return { overlaps, clippedText, documentWidth: document.documentElement.scrollWidth, viewportWidth: innerWidth };
}

async function collectOverlaps(page, { minArea = 4 } = {}) {
  return (await page.evaluate(inspectLayout, { minArea })).overlaps;
}
async function collectClippedText(page) {
  return (await page.evaluate(inspectLayout, {})).clippedText;
}
async function expectCleanLayout(page, label) {
  const result = await page.evaluate(inspectLayout, {});
  if (result.overlaps.length || result.clippedText.length || result.documentWidth > result.viewportWidth) {
    await fs.mkdir('test-results', { recursive: true });
    await page.screenshot({ path: `test-results/layout-${label.replace(/[^\w-]/g, '-')}.png`, animations: 'disabled' });
  }
  expect(result.overlaps, `${label}: overlapping elements`).toEqual([]);
  expect(result.clippedText, `${label}: clipped text`).toEqual([]);
  expect(result.documentWidth, `${label}: horizontal document overflow`).toBeLessThanOrEqual(result.viewportWidth);
}

async function expectDialogContract(page, { trigger, dialog, firstFocus, nested }) {
  const locate = value => typeof value === 'string' ? page.locator(value) : value;
  const entry = locate(trigger), layer = locate(dialog);
  await entry.click();
  await expect(layer).toBeVisible();
  const focusInside = () => layer.evaluate(el => el.contains(document.activeElement));
  await expect.poll(focusInside).toBe(true);
  if (firstFocus) await expect(typeof firstFocus === 'string' ? layer.locator(firstFocus) : firstFocus).toBeFocused();
  // Outside a modal dialog everything is inert, so Tab can leave only where the tab order wraps: test both ends.
  // Walking every stop cost a round trip each; the watchlist drawer has about 370 and outran the test timeout on a busy runner.
  expect(await layer.evaluate(el => el.matches(':modal'))).toBe(true);
  const stops = layer.locator(':is(button,input,select,textarea,a[href],[tabindex="0"]):not(:disabled,[tabindex="-1"])').filter({ visible: true });
  for (const [stop, key] of [[stops.last(), 'Tab'], [stops.first(), 'Shift+Tab']]) {
    await stop.focus();
    await expect(stop).toBeFocused();
    await page.keyboard.press(key);
    await expect.poll(focusInside).toBe(true);
  }
  if (nested) {
    await (typeof nested === 'string' ? layer.locator(nested) : nested).click();
    await expect(page.locator('[data-app-select-content]')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('[data-app-select-content]')).toHaveCount(0);
    await expect(layer).toBeVisible();
  }
  await page.keyboard.press('Escape');
  await expect(layer).toBeHidden();
  await expect(entry).toBeFocused();
  await entry.click();
  await expect(layer).toBeVisible();
  const scroller = page.locator('.workspace-content');
  const before = await scroller.evaluate(el => el.scrollTop);
  await page.mouse.move(8, 8);
  await page.mouse.wheel(0, 500);
  await page.waitForTimeout(100);
  expect(await scroller.evaluate(el => el.scrollTop)).toBe(before);
  await page.mouse.click(8, 8);
  await expect(layer).toBeHidden();
  await expect(entry).toBeFocused();
}

module.exports = { collectOverlaps, collectClippedText, expectCleanLayout, expectDialogContract };
