const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');
const { collectOverlaps, collectClippedText } = require('./helpers/layout-guard');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';

test.beforeEach(async ({ page }) => {
  await mockPreviewAccount(page);
  await page.addInitScript(() => {
    localStorage.setItem('ab-theme-v2', 'light');
    localStorage.setItem('ab-lang', 'zh');
    localStorage.setItem('ab-engine', 'false');
  });
  await page.context().route('**/*', route => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
});

for (const width of [1440, 390]) {
  test(`${width}px navigation leads with four main entries, then the quieter group and bottom connections`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(`${BASE}/`);
    if (width < 1024) {
      await expect(page.locator('.workspace-tabbar').getByRole('navigation', { name: '主导航', exact: true }).getByRole('link')).toHaveText(['市场', '交易台', '观察', '策略']);
      await page.locator('.workspace-tabbar').getByRole('button', { name: '更多', exact: true }).click();
      await expect(page.locator('.workspace-sidebar .workspace-nav').getByRole('link')).toHaveText(['研究', '交易计划', '交易复盘']);
    } else {
      const nav = page.getByRole('navigation', { name: '主导航', exact: true });
      await expect(nav.getByRole('link')).toHaveText(['市场', '交易台', '研究观察', '策略', '研究', '交易计划', '交易复盘']);
      await expect(page.locator('.workspace-tabbar')).toHaveCount(0);
    }
    await expect(page.locator('.workspace-sidebar-bottom > a')).toHaveAttribute('href', '/connections');
    await expect(page.locator('.workspace-topnav')).toHaveCount(0);
    if (width >= 1024) await expect(page.locator('.workspace-sidebar')).toHaveJSProperty('inert', false);
  });
}

for (const [path, tab, label] of [['/agent-watch', 'agent', 'Agent 观察'], ['/disclosures', 'disclosures', '披露研究']]) {
  test(`${path} redirects to the matching watch tab and preserves filters`, async ({ page }) => {
    await page.goto(`${BASE}${path}?symbol=NVDA&dataset=insiders#sample`);
    await expect(page).toHaveURL(`${BASE}/watch?symbol=NVDA&dataset=insiders&tab=${tab}#sample`);
    await expect(page.getByRole('tab', { name: label, exact: true })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tabpanel', { name: label, exact: true })).toBeVisible();
    await expect(page.locator('.workspace-nav a[href="/watch"]')).toHaveAttribute('aria-current', 'page');
  });
}

test('watch tabs support keyboard, browser history and unchanged disclosure filters', async ({ page }) => {
  await page.goto(`${BASE}/watch?tab=agent&dataset=insiders&symbol=NVDA`);
  const agent = page.getByRole('tab', { name: 'Agent 观察', exact: true });
  const disclosures = page.getByRole('tab', { name: '披露研究', exact: true });
  await agent.focus();
  await page.keyboard.press('ArrowRight');
  await expect(disclosures).toBeFocused();
  await expect(disclosures).toHaveAttribute('aria-selected', 'true');
  await expect(page).toHaveURL(`${BASE}/watch?tab=disclosures&dataset=insiders&symbol=NVDA`);
  await expect(page.locator('#watch-panel-agent')).toHaveJSProperty('inert', true);
  await page.goBack();
  await expect(agent).toHaveAttribute('aria-selected', 'true');
  await page.goForward();
  await expect(disclosures).toHaveAttribute('aria-selected', 'true');
});

test('the desk navigation item uses an inline drawing; the sidebar reaches plan and journal and the top bar names each', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/connections`);
  const button = page.locator('.workspace-nav a[href="/desk"]');
  await expect(button.locator('svg')).toHaveAttribute('viewBox', '0 0 28 28');
  await expect(button.locator('.lucide')).toHaveCount(0);
  await button.click();
  await expect(page).toHaveURL(`${BASE}/desk`);
  const nav = page.getByRole('navigation', { name: '主导航', exact: true });
  await expect(page.locator('.workspace-trade-switch')).toHaveCount(0);
  for (const [label, path] of [['交易计划', '/plan'], ['交易复盘', '/journal'], ['交易台', '/desk']]) {
    await nav.getByRole('link', { name: label, exact: true }).click();
    await expect(page).toHaveURL(`${BASE}${path}`);
    await expect(nav.getByRole('link', { name: label, exact: true })).toHaveAttribute('aria-current', 'page');
    await expect(page.locator('.workspace-header .workspace-title')).toHaveText(label);
  }
  await page.keyboard.press('ControlOrMeta+k');
  const palette = page.getByRole('dialog', { name: '搜索标的或页面' });
  for (const label of ['市场研究', '交易计划', '交易复盘']) await expect(palette.getByRole('option', { name: label, exact: true })).toBeVisible();
});

test('1440px sidebar opens labelled, collapses to an icon rail and remembers it', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/`);
  const sidebar = page.locator('.workspace-sidebar');
  await expect.poll(async () => (await sidebar.boundingBox()).width).toBe(232);
  await expect(sidebar.locator('.workspace-brand-name')).toBeVisible();
  const items = sidebar.locator('.workspace-nav-link, .workspace-new');
  expect(await items.count()).toBe(9);
  await expect(sidebar.locator('.workspace-search')).toHaveCount(0);
  for (const item of await items.all()) {
    const icon = await item.locator('svg').first().boundingBox();
    const label = await item.locator('span:not(.workspace-new-chip)').last().boundingBox();
    expect(label.x, await item.textContent()).toBeGreaterThanOrEqual(icon.x + icon.width - 1);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  const collapse = sidebar.getByRole('button', { name: '收起侧栏' });
  await expect(collapse).toHaveAttribute('aria-expanded', 'true');
  await collapse.click();
  await expect(sidebar.getByRole('button', { name: '展开侧栏' })).toHaveAttribute('aria-expanded', 'false');
  await expect.poll(async () => (await sidebar.boundingBox()).width).toBe(56);
  await expect(sidebar.locator('.workspace-brand-name')).toBeHidden();
  for (const item of await items.all()) {
    await expect(item.locator('svg').first()).toBeVisible();
    await expect(item.locator('span:not(.workspace-new-chip)').last()).toBeHidden();
  }
  await page.reload();
  await expect(sidebar.getByRole('button', { name: '展开侧栏' })).toHaveAttribute('aria-expanded', 'false');
  await sidebar.getByRole('button', { name: '展开侧栏' }).click();
  await expect.poll(async () => (await sidebar.boundingBox()).width).toBe(232);
});

// Every navigation label is one line and whole, in both languages, in the sidebar (≥ 1024) and in the 更多 sheet (below).
for (const lang of ['zh', 'en']) for (const width of [1440, 1280, 1024, 390]) test(`${width}px ${lang}: every navigation label is one line`, async ({ page }) => {
  await page.addInitScript(lang => localStorage.setItem('ab-lang', lang), lang);
  // The ≥ 1024 sidebar shows labels only when expanded.
  await page.addInitScript(() => localStorage.setItem('kairo:sidebar', 'expanded'));
  await page.setViewportSize({ width, height: 900 });
  await page.goto(`${BASE}/`);
  if (width < 1024) await page.locator('.workspace-tabbar').getByRole('button', { name: lang === 'en' ? 'More' : '更多', exact: true }).click();
  // Below 1024 the 更多 sheet holds only the quieter group and the bottom entries; the main four live in the tab bar.
  const sidebar = page.locator('.workspace-sidebar');
  await expect(sidebar.locator('.workspace-nav-link:visible').first()).toBeVisible();
  const labels = await page.locator('.workspace-sidebar :is(.workspace-nav-link, .workspace-new) > span:not(.workspace-new-chip), .workspace-tabbar :is(a, button) > span').evaluateAll(spans => spans.filter(span => span.getClientRects().length).map(span => {
    const line = parseFloat(getComputedStyle(span).lineHeight);
    return { text: span.textContent, height: span.getBoundingClientRect().height, line, cut: span.scrollWidth > span.clientWidth + 1 };
  }));
  // Below 1024: the five tab-bar labels plus the 更多 sheet's five.
  expect(labels.length).toBe(width < 1024 ? 10 : 9);
  for (const label of labels) {
    expect(label.height, JSON.stringify(label)).toBeLessThanOrEqual(label.line + 1);
    expect(label.cut, JSON.stringify(label)).toBe(false);
  }
});

test('sidebar indicator slides between entries and reduced motion removes shell and tab transitions', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/`);
  const indicator = page.locator('.workspace-nav-indicator');
  await expect(indicator).not.toHaveCSS('transition-duration', '0s');
  await page.locator('.workspace-nav a[href="/watch"]').click();
  // /watch is the third main entry (index 2); the pitch is --nav-item-h 36px + --space-1 4px: 2 * 40.
  await expect(indicator).toHaveCSS('transform', 'matrix(1, 0, 0, 1, 0, 80)');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(indicator).toHaveCSS('transition-duration', '0s');
  await page.locator('.workspace-nav a[href="/"]').click();
  await expect(indicator).toHaveCSS('transform', 'matrix(1, 0, 0, 1, 0, 0)');
  await page.locator('.workspace-nav a[href="/watch"]').click();
  await page.getByRole('tab', { name: '披露研究', exact: true }).click();
  await expect(page.locator('#watch-panel-disclosures')).toHaveCSS('transition-duration', '0s');
  await expect(page.locator('.route-view')).toHaveCSS('animation-name', 'none');
});

for (const theme of ['light', 'dark']) {
  for (const lang of ['zh', 'en']) {
    test(`${theme} ${lang} shell remains inside 390px on trading and watch pages`, async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      await page.addInitScript(({ theme, lang }) => {
        localStorage.setItem('ab-theme-v2', theme);
        localStorage.setItem('ab-lang', lang);
      }, { theme, lang });
      for (const path of ['/desk', '/plan', '/journal', '/watch?tab=disclosures']) {
        await page.goto(`${BASE}${path}`);
        await expect(page.locator('.workspace-shell')).toBeVisible();
        await page.evaluate(() => {
          for (const el of document.querySelectorAll('.workspace-content > :not(.workspace-header, .workspace-notice)')) el.setAttribute('data-overlay-ok', '');
        });
        expect(await collectOverlaps(page), path).toEqual([]);
        expect(await collectClippedText(page), path).toEqual([]);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), path).toBe(true);
      }
    });
  }
}

for (const theme of ['light', 'dark']) {
  test(`${theme} shell text, actions and market signals meet WCAG AA`, async ({ page }) => {
    await page.addInitScript(theme => localStorage.setItem('ab-theme-v2', theme), theme);
    await page.goto(`${BASE}/connections`);
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    // theme-init.js sets data-theme before React mounts; the evaluate below reads the header search, so wait for it.
    await expect(page.locator('.workspace-header .workspace-search kbd')).toBeVisible();
    const ratios = await page.evaluate(() => {
      // Resolve through a probe so color-mix() tokens compare as their rendered sRGB value.
      const probe = document.body.appendChild(document.createElement('i'));
      const color = name => {
        probe.style.color = `var(--${name})`;
        const value = getComputedStyle(probe).color;
        const parts = value.match(/[\d.]+/g).map(Number);
        return value.startsWith('color(') ? parts.slice(0, 3) : parts.slice(0, 3).map(v => v / 255);
      };
      const luminance = rgb => rgb.map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0);
      const ratio = (a, b) => { const [low, high] = [luminance(a), luminance(b)].sort((a, b) => a - b); return (high + .05) / (low + .05); };
      const checks = [];
      // Every text tier passes on the ground and the card; a --panel2 well carries only --text and --text2 (docs/design/system.md §1).
      for (const text of ['text', 'text2', 'text3', 'chart-axis', 'accent', 'market-green', 'market-red']) {
        for (const background of ['bg', 'panel', ...(['text', 'text2'].includes(text) ? ['panel2'] : [])]) checks.push({ pair: `${text}/${background}`, value: ratio(color(text), color(background)) });
      }
      for (const [text, background] of [['accent', 'accent-bg'], ['primary-fg', 'primary'], ['primary-fg', 'primary-hover'], ['market-green', 'market-green-soft'], ['market-red', 'market-red-soft']]) checks.push({ pair: `${text}/${background}`, value: ratio(color(text), color(background)) });
      // The top band and sidebar are the translucent chrome tint over whatever scrolls beneath: the card or the ground.
      probe.style.color = 'var(--material-chrome-tint)';
      const tint = getComputedStyle(probe).color.match(/[\d.]+/g).map(Number);
      const alpha = tint[3] ?? 1;
      for (const surface of ['panel', 'bg']) {
        const composite = color(surface).map((v, i) => alpha * tint[i] / 255 + (1 - alpha) * v);
        for (const text of ['text', 'text2', 'text3', 'accent']) checks.push({ pair: `${text}/chrome over ${surface}`, value: ratio(color(text), composite) });
      }
      probe.remove();
      // Call sites: the top-bar search sits on a --panel2 well, so its label must use a well-safe tier.
      const search = document.querySelector('.workspace-header .workspace-search');
      const rgb = value => value.match(/[\d.]+/g).slice(0, 3).map(v => Number(v) / 255);
      checks.push({ pair: 'workspace-search label', value: ratio(rgb(getComputedStyle(search).color), rgb(getComputedStyle(search).backgroundColor)) });
      // A font shorthand resets font-variant-numeric; base.css keeps figures tabular anyway.
      return { checks, figures: getComputedStyle(search.querySelector('kbd')).fontVariantNumeric };
    });
    for (const { pair, value } of ratios.checks) expect(value, `${theme} ${pair}`).toBeGreaterThanOrEqual(4.5);
    expect(ratios.figures, `${theme} search shortcut figures`).toBe('tabular-nums');
  });
}

for (const lang of ['zh', 'en']) {
  for (const width of [320, 390, 601, 760]) {
    test(`${lang} ${width}px touch header contains paid quota controls and clears the page`, async ({ browser }) => {
      const context = await browser.newContext({ viewport: { width, height: 844 }, isMobile: true, hasTouch: true });
      const page = await context.newPage();
      await require('./helpers/account').mockAccount(page, { email: 'trader@example.test' });
      await page.addInitScript(lang => { localStorage.setItem('ab-theme-v2', 'light'); localStorage.setItem('ab-lang', lang); localStorage.setItem('ab-engine', 'false'); }, lang);
      await context.route('**/*', route => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
      await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
      await page.route('**/api/credits', route => route.fulfill({ json: {
        enabled: true, balance: 0, balanceUnits: 1234567890, reservedUnits: 0, currency: 'CNY', unitsPerYuan: 100000000,
        freeQuestionsRemaining: 5, dailyFreeQuestionsLimit: 5, plan: 'max', planExpiresAt: '2026-11-20T12:00:00Z',
        planFlashRemaining: 12, planFlashLimit: 30, planStrongRemaining: 3, planStrongLimit: 20,
      } }));
      for (const path of ['/', '/connections', '/watch?tab=agent', '/desk', '/plan', '/journal']) {
        await page.goto(`${BASE}${path}`);
        await expect(page.locator('.credits-badge')).toBeVisible();
        const header = await page.locator('.workspace-header').boundingBox();
        const route = await page.locator('.route-view:visible').boundingBox();
        expect(route.y, path).toBeGreaterThanOrEqual(header.y + header.height - 1);
        for (const control of await page.locator('.workspace-header button').all()) {
          if (!await control.isVisible()) continue;
          const box = await control.boundingBox();
          expect(box.x, path).toBeGreaterThanOrEqual(0);
          expect(box.x + box.width, path).toBeLessThanOrEqual(width);
        }
        await page.evaluate(() => {
          for (const el of document.querySelectorAll('.workspace-content > :not(.workspace-header, .workspace-notice)')) el.setAttribute('data-overlay-ok', '');
        });
        expect(await collectOverlaps(page), path).toEqual([]);
      }
      await context.close();
    });
  }
}

for (const reducedMotion of ['no-preference', 'reduce']) {
  test(`${reducedMotion} browser history closes a quote dialog before hiding its watch tab`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion });
    const record = { source: 'kalshi-fed', agent: 'Hike 0bps', symbol: 'KXFEDDECISION-26DEC', direction: 'yes', since: '2026-12-10', score: .71, text: 'Fed decision in Dec 2026', url: 'https://kalshi.com/markets/kxfeddecision', observedAt: '2026-10-24T00:00:04Z', id: 'kalshi-fed-quote' };
    const source = { source: 'kalshi-fed', label: '联储决议预测', sourceUrl: 'https://kalshi.com/markets/kxfeddecision', enabled: true, snapshotId: 'fixture-snapshot', observedAt: record.observedAt, stale: false, code: '', count: 1 };
    await page.route('**/api/agent-watch*', route => route.fulfill({ json: new URL(route.request().url()).searchParams.has('source') ? { ...source, nextRefreshAt: null, records: [record] } : { sources: [{ ...source, top: [record] }] } }));
    await page.goto(`${BASE}/watch?tab=disclosures`);
    const agent = page.getByRole('tab', { name: 'Agent 观察', exact: true });
    await agent.click();
    await page.locator('.aw-quote-button').first().click();
    await expect(page.getByRole('dialog', { name: 'Hike 0bps', exact: true })).toBeVisible();
    await page.goBack();
    await expect(page.getByRole('tab', { name: '披露研究', exact: true })).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await page.goForward();
    await expect(agent).toHaveAttribute('aria-selected', 'true');
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await page.locator('.aw-quote-button').first().click();
    await expect(page.getByRole('dialog', { name: 'Hike 0bps', exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await page.getByRole('tab', { name: '披露研究', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/watch?tab=disclosures`);
  });
}

test('top bar: a labelled search box folds to an icon on a phone; the desk is a navigation item at both widths', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${BASE}/connections`);
  const header = page.locator('.workspace-header');
  const search = header.locator('.workspace-search');
  await expect(search.locator('span')).toBeVisible();
  expect((await search.boundingBox()).width).toBeGreaterThanOrEqual(180);
  await expect(header.getByRole('button', { name: '交易台', exact: true })).toHaveCount(0);
  await expect(page.locator('.workspace-sidebar').getByRole('link', { name: '交易台', exact: true })).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`${BASE}/connections`);
  const small = await header.locator('.workspace-search').boundingBox();
  expect(Math.round(small.width)).toBe(Math.round(small.height));
  await expect(page.locator('.workspace-tabbar').getByRole('link', { name: '交易台', exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test('390px inspector with a default-open section starts in peek; only a section the user opens raises it', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`${BASE}/`);
  await expect(page.locator('.workspace-shell')).toBeVisible();
  // Render the shared Inspector with the app's own React (the same pre-bundled modules the page loaded).
  await page.evaluate(async () => {
    const dep = (source, name) => source.match(new RegExp(`"([^"]*/deps/${name}\\.js[^"]*)"`))[1];
    const inspectorSource = await (await fetch('/src/components/ui/Inspector.tsx')).text();
    const mainSource = await (await fetch('/src/main.tsx')).text();
    const React = (await import(dep(inspectorSource, 'react'))).default;
    const client = await import(dep(mainSource, 'react-dom_client'));
    const createRoot = client.createRoot || client.default.createRoot;
    const { Inspector } = await import('/src/components/ui/Inspector.tsx');
    const host = document.body.appendChild(document.createElement('div'));
    createRoot(host).render(React.createElement(Inspector, { label: '规则', className: 'probe-inspector', sections: [
      { id: 'source', title: '来源', defaultOpen: true, content: '来源内容' },
      { id: 'rules', title: '规则', content: '规则内容' },
    ] }));
  });
  const inspector = page.locator('.probe-inspector');
  await expect(inspector.locator('details').first()).toHaveAttribute('open', '');
  // Let the mount's native toggle event run before reading the state.
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 50))));
  await expect(inspector).not.toHaveAttribute('data-open', /.*/);
  await expect(inspector.getByRole('button', { name: '规则', exact: true })).toHaveAttribute('aria-expanded', 'false');
  await inspector.locator('summary').nth(1).evaluate(summary => summary.click());
  await expect(inspector).toHaveAttribute('data-open', 'true');
});

test('the top bar names the page only after the page title has scrolled under it', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 600 });
  await page.goto(`${BASE}/connections`);
  const h1 = page.locator('.ui-page-header h1');
  await expect(h1).toBeVisible();
  const title = page.locator('.workspace-header .workspace-title');
  // The element stays for assistive tech and keeps the route's name; only its opacity changes.
  await expect(title).toHaveText('连接中心');
  await expect(title).toHaveCSS('opacity', '0');
  await page.locator('#workspace-content').evaluate(content => {
    const pad = content.appendChild(document.createElement('div'));
    pad.style.height = '2000px';
    content.scrollTop = 400;
  });
  await expect(title).toHaveCSS('opacity', '1');
  await page.locator('#workspace-content').evaluate(content => { content.scrollTop = 0; });
  await expect(title).toHaveCSS('opacity', '0');
});

test('stat tiles never leave a short last row and never pass --card-max: three in one row, 2 × 2, 3 + 2 or 3 + 2 + 2 below 1024, one row from 1024', async ({ page }) => {
  await page.goto(`${BASE}/`);
  await expect(page.locator('.workspace-shell')).toBeVisible();
  // Tiles per row, top to bottom; a row that does not span the grid's full width is negative.
  const rows = (count, widest) => page.evaluate(([count, widest]) => {
    const grid = document.body.appendChild(document.createElement('div'));
    grid.className = 'ui-stats';
    for (let i = 0; i < count; i += 1) grid.appendChild(document.createElement('div')).className = 'ui-stat';
    const byTop = new Map();
    for (const tile of grid.children) {
      const box = tile.getBoundingClientRect(), top = Math.round(box.top);
      const row = byTop.get(top) || { tiles: 0, width: 0 };
      byTop.set(top, { tiles: row.tiles + 1, width: row.width + box.width });
    }
    const full = grid.getBoundingClientRect().width;
    const tileMax = Math.max(...[...grid.children].map(tile => tile.getBoundingClientRect().width));
    grid.remove();
    if (widest) return Math.round(tileMax);
    return [...byTop.values()].map(row => Math.abs(row.width - full) < 2 ? row.tiles : -row.tiles);
  }, [count, widest]);
  // A lone tile, or a row of tiles wider than --card-max each, stops short of the grid's right edge.
  const expected = { 390: { 1: [1], 2: [2], 3: [3], 4: [2, 2], 5: [2, 2, 1], 6: [2, 2, 2] }, 681: { 1: [-1], 2: [2], 3: [3], 4: [2, 2], 5: [3, 2], 6: [3, 3], 7: [3, 2, 2], 10: [3, 3, 2, 2] }, 1024: { 1: [-1], 2: [2], 3: [3], 4: [4], 5: [5] }, 1280: { 1: [-1], 2: [-2], 3: [3] } };
  for (const [width, cases] of Object.entries(expected)) {
    await page.setViewportSize({ width: Number(width), height: 900 });
    for (const [count, tiles] of Object.entries(cases)) expect.soft(await rows(Number(count)), `${count} tiles at ${width}`).toEqual(tiles);
  }
  const over = [];
  for (const width of [360, 390, 599, 600, 681, 1023, 1024, 1280, 1440, 1920, 2560]) {
    await page.setViewportSize({ width, height: 900 });
    for (let count = 1; count <= 10; count += 1) { const widest = await rows(count, true); if (widest > 560) over.push(`${count} tiles at ${width}: ${widest}`); }
  }
  expect(over).toEqual([]);
});
