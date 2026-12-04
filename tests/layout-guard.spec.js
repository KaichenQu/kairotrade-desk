const { test, expect } = require('@playwright/test');
const { mockAccount } = require('./helpers/account');
const { mockScan } = require('./helpers/scan-fixture');
const { mockStrategies } = require('./helpers/strategy-fixture');
const { collectOverlaps, collectClippedText, expectCleanLayout, expectDialogContract } = require('./helpers/layout-guard');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

async function setup(page, theme = 'light') {
  await page.addInitScript(theme => {
    localStorage.setItem('ab-theme-v2', theme);
    localStorage.setItem('ab-lang', 'zh');
    localStorage.setItem('ab-engine', 'false');
  }, theme);
  await page.context().route('**/*', route => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'No live API in layout tests' } }));}
async function open(page, path) {
  await page.goto(`${BASE}${path}`);
  if (path !== '/login' && await page.locator('.login-bypass').isVisible()) await page.locator('.login-bypass').click();
  await page.waitForLoadState('networkidle');
  await page.evaluate(() => document.fonts.ready);
}

const routes = [
  { path: '/', owner: 'WP1' },
  { path: '/strategies', owner: 'WP1', signedIn: true },
  { path: '/strategies/scan', owner: 'WP1', signedIn: true },
  { path: '/strategies/c41-core-v2', owner: 'WP1', signedIn: true },
  { path: '/research', owner: 'WP3' },
  { path: '/plan', owner: 'WP6' },
  { path: '/disclosures', owner: 'WP6' },
  { path: '/agent-watch', owner: 'WP6' },
  { path: '/desk', owner: 'WP4' },
  { path: '/journal', owner: 'WP6' },
  { path: '/connections', owner: 'WP3' },
  { path: '/methods/price-action', owner: 'WP6' },
  { path: '/login', owner: 'WP2' },
];
const views = [
  { name: '375-light', viewport: { width: 375, height: 812 }, hasTouch: true, isMobile: true, theme: 'light' },
  { name: '390-light', viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, theme: 'light' },
  { name: '1000-light', viewport: { width: 1000, height: 800 }, theme: 'light' },
  { name: '1440-light', viewport: { width: 1440, height: 900 }, theme: 'light' },
  { name: '1440-dark', viewport: { width: 1440, height: 900 }, theme: 'dark' },
];
for (const view of views) test.describe(`layout ${view.name}`, () => {
  test.use({ viewport: view.viewport, hasTouch: !!view.hasTouch, isMobile: !!view.isMobile });
  test.beforeEach(async ({ page }) => setup(page, view.theme));
  for (const route of routes) test(`${route.owner} ${route.path}`, async ({ page }) => {
    if (route.owner === 'WP6') await mockAccount(page, { signedIn: false });
    if (route.signedIn) { await mockAccount(page); await mockScan(page); await mockStrategies(page); }
    await open(page, route.path);
    const label = `${route.owner}-${route.path}-${view.name}`;
    if (route.path === '/strategies/c41-core-v2' && view.viewport.width < 1180) {
      // The sheet intentionally covers the signal list. Probe each layer separately so overlaps inside either layer
      // still fail, while the shared Inspector's fixed composition is allowed to cover the canvas.
      const inspector = page.locator('.strategy-inspector');
      const main = page.locator('.strategy-main');
      await inspector.evaluate(el => el.setAttribute('data-overlay-ok', ''));
      try { await expectCleanLayout(page, label); }
      finally { await inspector.evaluate(el => el.removeAttribute('data-overlay-ok')); }
      await main.evaluate(el => el.setAttribute('data-overlay-ok', ''));
      try { await expectCleanLayout(page, `${label}-inspector`); }
      finally { await main.evaluate(el => el.removeAttribute('data-overlay-ok')); }
    } else await expectCleanLayout(page, label);
  });
});

// English titles are the longest; the phone header must stay one row and keep the full title text.
const englishWidths = [320, 390, 430];
const tradeSwitchPaths = ['/desk', '/plan', '/journal'];
for (const width of englishWidths) test.describe(`english header ${width}`, () => {
  test.use({ viewport: { width, height: 844 }, hasTouch: true, isMobile: true });
  test.beforeEach(async ({ page }) => {
    await setup(page);
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
  });
  for (const route of routes.filter(r => r.path !== '/login')) test(`${route.path}`, async ({ page }) => {
    if (route.owner === 'WP6') await mockAccount(page, { signedIn: false });
    if (route.signedIn) { await mockAccount(page); await mockScan(page); }
    await open(page, route.path);
    const bar = page.locator('.workspace-header .workspace-bar');
    const chrome = await page.evaluate(() => { const probe = document.body.appendChild(document.createElement('div')); probe.style.cssText = 'position:absolute;height:var(--chrome-height)'; const h = probe.getBoundingClientRect().height; probe.remove(); return h; });
    // One row: every visible child is centred inside the bar, every pair overlaps vertically (children of different
    // heights centre at different tops, so tops cannot be compared), and nothing spills out of the bar either way.
    const row = await bar.evaluate(el => {
      const box = el.getBoundingClientRect();
      // .workspace-bar-lead is display: contents below 1000px, so its children are the row items there.
      const kids = [...el.querySelectorAll(':scope > :not(.workspace-bar-lead), :scope > .workspace-bar-lead, :scope > .workspace-bar-lead > *')].map(c => ({ name: c.className || c.tagName, r: c.getBoundingClientRect() })).filter(k => k.r.width && k.r.height);
      const outside = kids.filter(({ r }) => (r.top + r.bottom) / 2 < box.top || (r.top + r.bottom) / 2 > box.bottom || r.left < box.left - 0.5 || r.right > box.right + 0.5).map(k => k.name);
      const apart = [];
      for (let i = 0; i < kids.length; i++) for (let j = i + 1; j < kids.length; j++)
        if (Math.min(kids[i].r.bottom, kids[j].r.bottom) <= Math.max(kids[i].r.top, kids[j].r.top)) apart.push(`${kids[i].name} / ${kids[j].name}`);
      return { outside, apart, spillY: el.scrollHeight - el.clientHeight, spillX: el.scrollWidth - el.clientWidth };
    });
    if (!tradeSwitchPaths.includes(route.path)) {
      expect((await bar.boundingBox()).height).toBeLessThanOrEqual(chrome + 0.5);
      expect(row).toEqual({ outside: [], apart: [], spillY: 0, spillX: 0 });
    }
    const title = page.locator('.workspace-title');
    if (await title.count()) {
      // A redirect (/agent-watch to /watch) can land between two reads, and the document title follows the header in
      // an effect, so read the header once and wait for the document title to match it.
      await expect(page).toHaveTitle(`${await title.textContent()} · KairoTrade`);
    }
  });
});

// At 320 px the title is whole or visually hidden, never cut. Its text stays the full title either way. The room
// depends on "Sign in" versus the avatar, so both states run.
const titlePaths = ['/research', '/watch', '/connections', '/methods/price-action'];
for (const lang of ['en', 'zh']) for (const signedIn of [false, true]) test.describe(`header title 320 ${lang} ${signedIn ? 'signed in' : 'guest'}`, () => {
  test.use({ viewport: { width: 320, height: 844 }, hasTouch: true, isMobile: true });
  test.beforeEach(async ({ page }) => {
    await setup(page);
    await page.addInitScript(lang => localStorage.setItem('ab-lang', lang), lang);
    await mockAccount(page, { signedIn });
  });
  for (const path of titlePaths) test(path, async ({ page }) => {
    await open(page, path);
    const title = await page.locator('.workspace-title').evaluate(el => {
      const r = el.getBoundingClientRect();
      return { width: r.width, height: r.height, hidden: getComputedStyle(el).clipPath === 'inset(50%)', whole: el.scrollWidth <= el.clientWidth, text: el.textContent };
    });
    // The document title follows the header in an effect, so wait for it instead of reading it once.
    await expect(page).toHaveTitle(`${title.text} · KairoTrade`);
    const ok = title.hidden ? title.width <= 1 && title.height <= 1 : title.whole;
    expect(ok, JSON.stringify(title)).toBe(true);
  });
});

// Every titled route at a phone and a desktop width: the header title is whole or not shown, and Chinese fits a phone.
const titledPaths = ['/strategies', '/strategies/scan', '/research', '/watch', '/connections', '/methods/price-action'];
for (const lang of ['zh', 'en']) for (const width of [390, 1440]) test.describe(`header title ${width} ${lang}`, () => {
  test.use(width === 390 ? { viewport: { width, height: 844 }, hasTouch: true, isMobile: true } : { viewport: { width, height: 900 } });
  test.beforeEach(async ({ page }) => {
    await setup(page);
    await page.addInitScript(lang => localStorage.setItem('ab-lang', lang), lang);
    await mockAccount(page, { signedIn: false });
  });
  for (const path of titledPaths) test(path, async ({ page }) => {
    await open(page, path);
    const title = await page.locator('.workspace-header .workspace-title').evaluate(el => {
      const r = el.getBoundingClientRect();
      return { width: r.width, hidden: getComputedStyle(el).clipPath === 'inset(50%)', whole: el.scrollWidth <= el.clientWidth };
    });
    expect(title.hidden ? title.width <= 1 : title.whole, JSON.stringify(title)).toBe(true);
    if (width === 390 && lang === 'zh') expect(title.hidden, JSON.stringify(title)).toBe(false);
  });
});

// A Segmented tab and its count stay on one line on a phone. The journal mode tabs are the only Segmented that shows counts.
for (const lang of ['zh', 'en']) test.describe(`segmented counts 390 ${lang}`, () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  test.beforeEach(async ({ page }) => {
    await setup(page);
    await page.addInitScript(lang => localStorage.setItem('ab-lang', lang), lang);
    await mockAccount(page);
  });
  test('/journal', async ({ page }) => {
    await page.route('**/api/journal*', route => route.fulfill({ json: { entries: [
      { id: 'layout-entry-1', symbol: 'NVDA', entry_type: 'review', note: 'Fixture review', created_at: '2026-10-16T10:00:00Z' },
      { id: 'layout-entry-2', symbol: 'MES', entry_type: 'observation', note: 'Fixture observation', created_at: '2026-10-15T10:00:00Z' },
    ] } }));
    await page.route('**/api/notes?*', route => route.fulfill({ json: { notes: [
      { id: 'layout-note-1', symbol_base: 'NVDA', symbol_raw: 'NASDAQ:NVDA', note_date: '2026-10-16', direction: 'long', outcome: 'win', source: 'csv', created_at: '2026-10-16T18:00:00Z' },
      { id: 'layout-note-2', symbol_base: 'SPY', symbol_raw: 'SPY', note_date: '2026-10-15', direction: 'short', outcome: 'open', source: 'csv', created_at: '2026-10-15T18:00:00Z' },
    ] } }));
    await open(page, '/journal');
    const group = page.getByRole('group', { name: lang === 'zh' ? '复盘类型' : 'Journal mode', exact: true });
    await expect(group.getByRole('button')).toHaveText(lang === 'zh' ? ['日志 2', '交易笔记 2'] : ['Entries 2', 'Trade notes 2']);
    const tabs = await group.getByRole('button').evaluateAll(buttons => buttons.map(button => {
      const range = document.createRange();
      const lines = new Set();
      for (const node of button.childNodes) if (node.nodeType === Node.TEXT_NODE) {
        range.selectNodeContents(node);
        for (const rect of range.getClientRects()) lines.add(Math.round(rect.top));
      }
      return { text: button.textContent, lines: lines.size, spill: button.scrollWidth - button.clientWidth };
    }));
    for (const tab of tabs) expect(tab, JSON.stringify(tab)).toMatchObject({ lines: 1, spill: 0 });
    const box = await group.boundingBox();
    expect(box.x + box.width).toBeLessThanOrEqual(390);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  });
});

test.describe('foundation contracts', () => {
  test.beforeEach(async ({ page }) => setup(page));
  test('ConfirmDialog uses the real journal delete trigger and modal contract', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/journal*', route => route.fulfill({ json: { entries: [{ id: 'layout-entry', symbol: 'NVDA', entry_type: 'review', note: 'Fixture review', created_at: '2026-10-16T10:00:00Z' }] } }));
    await page.route('**/api/notes?*', route => route.fulfill({ json: { notes: [] } }));
    await open(page, '/journal');
    await expectDialogContract(page, { trigger: page.getByRole('button', { name: '删除日志 NVDA', exact: true }), dialog: page.getByRole('alertdialog', { name: '删除这条日志？' }), firstFocus: '[data-confirm-cancel]' });
  });

  test('overlap probe clips both axes and excludes hidden, inert and intentional overlays', async ({ page }) => {
    await page.setContent(`<style>body{margin:0}.box{position:absolute;width:40px;height:40px}#a{left:10px;top:10px}#b{left:30px;top:30px}</style><button id="a" class="box">A</button><button id="b" class="box">B</button><div inert><button class="box">Inert</button></div><button data-overlay-ok class="box">Overlay</button><details><summary style="position:absolute;top:100px">Details</summary><button class="box">Hidden</button></details><div aria-hidden="true"><button class="box">Hidden</button></div>`);
    expect(await collectOverlaps(page)).toEqual([{ a: '#a', b: '#b', w: 20, h: 20 }]);
    expect(await collectOverlaps(page, { minArea: 401 })).toEqual([]);
    await page.setContent('<div style="position:absolute;overflow:hidden;width:20px;height:20px"><button style="position:absolute;left:30px">Clipped</button></div><button style="position:absolute;left:30px">Visible</button>');
    expect(await collectOverlaps(page)).toEqual([]);
  });

  test('clipping probe catches overflowing text and respects ellipsis', async ({ page }) => {
    await page.setContent('<div id="clipped" style="width:30px;overflow:hidden;white-space:nowrap">Long clipped text</div><div style="width:30px;overflow:hidden;white-space:nowrap;text-overflow:ellipsis">Long ellipsis text</div>');
    expect(await collectClippedText(page)).toEqual(['#clipped']);
    await page.setContent('<div style="width:40px;overflow:hidden"><span id="edge" style="position:relative;left:-5px;white-space:nowrap">Edge text</span></div>');
    expect(await collectClippedText(page)).toEqual(['#edge']);
  });

  test('clipping probe allows text across an overflowing scroll edge but still detects a hidden crop', async ({ page }) => {
    await page.setContent(`<style>body{margin:0}p{margin:0;font:16px/20px sans-serif}.box{height:30px;width:200px}.scroll{overflow-y:auto}.crop{overflow:hidden;margin-top:20px}</style>
      <div class="box scroll"><p id="reachable">First reachable line<br>Second reachable line<br>Third reachable line</p></div>
      <div class="box crop"><p id="cropped">First cropped line<br>Second cropped line<br>Third cropped line</p></div>`);
    const scroller = page.locator('.scroll');
    expect(await scroller.evaluate(el => el.scrollHeight > el.clientHeight)).toBe(true);
    await scroller.evaluate(el => { el.scrollTop = 10; });
    expect(await collectClippedText(page)).toEqual(['#cropped']);
    await scroller.evaluate(el => { el.scrollTop = el.scrollHeight; });
    expect(await collectClippedText(page)).toEqual(['#cropped']);
  });

  test('visually hidden labels and nested text stay accessible without triggering either probe', async ({ page }) => {
    await page.setContent('<label class="ui-visually-hidden" for="field">Hidden <span>accessible label</span></label><input id="field"><div id="cropped" style="width:30px;overflow:hidden;white-space:nowrap;margin-top:20px">Long clipped text</div>');
    await page.addStyleTag({ path: 'web/src/styles/tokens.css' });
    await page.addStyleTag({ path: 'web/src/styles/ui.css' });
    await expect(page.getByRole('textbox', { name: 'Hidden accessible label' })).toBeVisible();
    await expect(page.locator('.ui-visually-hidden')).toHaveCSS('opacity', '1');
    expect(await collectClippedText(page)).toEqual(['#cropped']);
    expect(await collectOverlaps(page)).toEqual([]);
  });

  test('intentional horizontal clipping still exposes overlaps and vertical crops', async ({ page }) => {
    await page.setContent(`<style>body{margin:0}#mask{position:relative;width:120px;height:40px;overflow:hidden}#moving{position:absolute;left:-10px;top:0;white-space:nowrap}button{position:absolute;top:20px;width:40px;height:20px}#a{left:20px}#b{left:40px}#vertical{position:absolute;top:32px;left:80px}</style>
      <div id="mask" data-clip-ok="x"><span id="moving">Moving masked text</span><button id="a">A</button><button id="b">B</button><span id="vertical">Crop</span></div>`);
    expect(await collectClippedText(page)).toEqual(['#vertical']);
    expect(await collectOverlaps(page)).toEqual([{ a: '#a', b: '#b', w: 20, h: 20 }]);
  });
});

async function mountPrimitives(page, { drawer = false, mobile = false } = {}) {
  if (mobile) await page.setViewportSize({ width: 390, height: 844 });
  await open(page, '/');
  await page.evaluate(async ({ drawer }) => {
    const reactModule = await import('/node_modules/.vite/deps/react.js');
    const React = reactModule.default || reactModule;
    const dom = await import('/node_modules/.vite/deps/react-dom_client.js');
    const createRoot = dom.createRoot || dom.default.createRoot;
    const { Dialog } = await import('/src/components/ui/Dialog.tsx');
    const { Drawer } = await import('/src/components/ui/Drawer.tsx');
    const { default: ConfirmDialog } = await import('/src/components/ConfirmDialog.tsx');
    const { Select, SelectOption } = await import('/src/components/ui/Select.tsx');
    const { Segmented } = await import('/src/components/ui/Segmented.tsx');
    const { StateLine } = await import('/src/components/ui/StateLine.tsx');
    const h = React.createElement;
    function Harness() {
      const [open, setOpen] = React.useState(false);
      const [dirty, setDirty] = React.useState(false);
      const [busy, setBusy] = React.useState(false);
      const [confirm, setConfirm] = React.useState(false);
      const [value, setValue] = React.useState('a');
      const [loading, setLoading] = React.useState(false);
      const Modal = drawer ? Drawer : Dialog;
      return h(React.Fragment, null,
        h('button', { onClick: () => setOpen(true) }, '打开测试弹层'),
        h(Select, { 'aria-label': '独立测试选择', defaultValue: '0', style: { position: 'fixed', top: 245, left: 140, zIndex: 99 } }, ...Array.from({ length: 45 }, (_, i) => h(SelectOption, { key: i, value: String(i) }, `项目 ${i}`))),
        h(Modal, { open, onClose: () => setOpen(false), title: '测试弹层', dismissible: !dirty, footer: h('button', { onClick: () => setOpen(false) }, '完成') },
          h('label', null, '测试输入', h('input', { 'aria-label': '测试输入' })),
          h('button', { onClick: () => setDirty(!dirty) }, dirty ? '清除修改' : '保留修改'),
          h(Select, { 'aria-label': '测试选择', defaultValue: 'a' }, h(SelectOption, { value: 'a' }, '选项甲'), h(SelectOption, { value: 'b' }, '选项乙'))),
        h('button', { onClick: () => setConfirm(true) }, '打开删除确认'),
        confirm && h(ConfirmDialog, { title: '测试删除', confirmLabel: '删除', busy, onCancel: () => setConfirm(false), onConfirm: () => setBusy(true) }),
        h(Segmented, { label: '测试分段', items: [{ value: 'a', label: '甲' }, { value: 'b', label: '乙' }, { value: 'c', label: '丙' }], value, onChange: setValue }),
        h('button', { onClick: () => setLoading(!loading) }, '切换加载'),
        loading && h(StateLine, { kind: 'loading' }, '正在加载测试'));
    }
    const host = document.createElement('div');
    host.id = 'foundation-harness';
    document.querySelector('.workspace-content').prepend(host);
    createRoot(host).render(h(Harness));
  }, { drawer });
}

test.describe('shared primitive interactions', () => {
  test.beforeEach(async ({ page }) => setup(page));
  test('Dialog nests Select, guards dirty dismissal and rejects inside-to-backdrop drag', async ({ page }) => {
    await mountPrimitives(page);
    const trigger = page.getByRole('button', { name: '打开测试弹层', exact: true });
    const dialog = page.getByRole('dialog', { name: '测试弹层', exact: true });
    await expectDialogContract(page, { trigger, dialog, firstFocus: 'input', nested: '[data-app-select]' });
    await trigger.click();
    const field = dialog.getByRole('textbox');
    const box = await field.boundingBox();
    await page.mouse.move(box.x + 4, box.y + 4); await page.mouse.down();
    await page.mouse.move(8, 8); await page.mouse.up();
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: '保留修改' }).click();
    await page.keyboard.press('Escape');
    await page.mouse.click(8, 8);
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: '关闭', exact: true })).toBeDisabled();
    await dialog.getByRole('button', { name: '清除修改' }).click();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
  });
  test('Drawer uses the modal contract and fills the mobile viewport', async ({ page }) => {
    await mountPrimitives(page, { drawer: true });
    await expectDialogContract(page, { trigger: page.getByRole('button', { name: '打开测试弹层' }), dialog: page.getByRole('dialog', { name: '测试弹层' }), firstFocus: 'input' });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.getByRole('button', { name: '打开测试弹层' }).click();
    await expect.poll(() => page.getByRole('dialog', { name: '测试弹层' }).boundingBox()).toMatchObject({ x: 0, y: 0, width: 390, height: 844 });
  });
  test('danger confirmation starts on Cancel, Enter cancels, and busy blocks repeated confirmation', async ({ page }) => {
    await mountPrimitives(page);
    const trigger = page.getByRole('button', { name: '打开删除确认' });
    await trigger.click();
    const dialog = page.getByRole('alertdialog', { name: '测试删除' });
    await expect(dialog.getByRole('button', { name: '取消', exact: true })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
    await trigger.click();
    const confirm = dialog.getByRole('button', { name: '删除', exact: true });
    await confirm.click();
    await expect(confirm).toBeDisabled();
    await expect(confirm).toHaveAttribute('aria-busy', 'true');
    await page.keyboard.press('Escape'); await page.mouse.click(8, 8);
    await expect(dialog).toBeVisible();
  });
  test('Segmented roves focus and loading remains hidden for its first 300ms under reduced motion', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await mountPrimitives(page);
    const group = page.getByRole('group', { name: '测试分段' });
    await group.getByRole('button', { name: '甲', exact: true }).focus();
    for (const [key, label] of [['ArrowRight', '乙'], ['End', '丙'], ['ArrowRight', '甲'], ['ArrowLeft', '丙'], ['Home', '甲']]) {
      await page.keyboard.press(key);
      await expect(group.getByRole('button', { name: label, exact: true })).toBeFocused();
      await expect(group.getByRole('button', { name: label, exact: true })).toHaveAttribute('aria-pressed', 'true');
      expect(await group.locator('[tabindex="0"]').count()).toBe(1);
    }
    await page.getByRole('button', { name: '切换加载' }).click();
    await expect(page.locator('.ui-state-loading')).toBeHidden();
    await expect(page.locator('.ui-state-loading')).toBeVisible();
    await page.getByRole('button', { name: '打开测试弹层' }).click();
    expect(await page.getByRole('dialog', { name: '测试弹层' }).evaluate(el => getComputedStyle(el).transform)).toBe('none');
  });
});

test('legacy page Select stays above the unmigrated fixed header', async ({ page }) => {
  await setup(page);
  await page.setViewportSize({ width: 1000, height: 300 });
  await mountPrimitives(page);
  await page.getByRole('combobox', { name: '独立测试选择' }).click();
  const menu = page.getByRole('listbox');
  await expect(menu).toBeVisible();
  await expect.poll(() => menu.evaluate(el => {
    const chrome = document.querySelector('.workspace-header');
    const header = chrome.getBoundingClientRect();
    const box = el.getBoundingClientRect();
    const x = Math.max(box.left, header.left) + 10;
    const top = Math.max(box.top, header.top);
    const bottom = Math.min(box.bottom, header.bottom);
    // Radix disables outside pointer events; include the header when probing paint order.
    const previous = chrome.style.pointerEvents;
    chrome.style.pointerEvents = 'auto';
    const above = bottom > top && el.contains(document.elementFromPoint(x, (top + bottom) / 2));
    chrome.style.pointerEvents = previous;
    return above;
  })).toBe(true);
});
