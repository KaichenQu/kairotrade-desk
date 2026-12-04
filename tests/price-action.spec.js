const { test, expect } = require('@playwright/test');
const { mockPreviewAccount } = require('./helpers/preview-account');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const SOURCE = '/methods/price-action';
const DIAGRAMS = ['acceptance', 'failed-breakout', 'signal-followthrough', 'candle-pressure', 'range-location'];
const externalRequests = new WeakMap();
function bars(count = 24) {
  return Array.from({ length: count }, (_, index) => ({
    time: new Date(Date.UTC(2026, 8, index + 1)).toISOString(),
    open: 100 + index * 0.5, high: 102 + index * 0.5,
    low: 99 + index * 0.5, close: 101 + index * 0.5, volume: 1000 + index,
  }));
}
function report(count = 2, long = false) {
  const principles = [4, 5, 7, 8, 10];
  const observations = Array.from({ length: count }, (_, index) => ({
    id: `test-observation-${index}`, title: `测试边界观察 ${index + 1}`,
    direction: 'neutral', confirmation: 'provisional', barTimes: ['2026-09-23T00:00:00Z', '2026-09-24T00:00:00Z'],
    interpretation: long ? '测试解释：前一根柱提供方向线索，后一根仍需要核对收盘位置、参考边界与后续跟随。当前加载窗口不足以确认完整趋势，不能据此命名反转，也不产生自动交易指令。'.repeat(3) : '测试解释：收盘位置提供线索，仍需观察后续跟随。',
    invalidation: `测试失效条件 ${index + 1}：后续收盘重回参考范围时，撤销当前延续解释。`,
    source: { caseNumber: principles[index % principles.length], title: '测试本地规则', origin: '本地价格行为规则', url: SOURCE, diagramUrl: `/price-action/diagrams/${DIAGRAMS[index % DIAGRAMS.length]}.svg` },
  }));
  return {
    available: true, status: 'observations', barsUsed: 24, lastBarTime: '2026-09-24T00:00:00Z', lastBarClosed: false,
    referenceRange: { lookback: 20, high: 111.5, low: 99, lastClosePosition: 0.9 },
    observations,
    sources: observations.map(item => item.source),
  };
}

async function openDesk(page, count = 24) {
  await page.route('**/api/bars?**', route => route.fulfill({ json: { bars: bars(count), source: 'Mock OHLC', delayed: true } }));
  await page.goto(`${BASE}/desk?symbol=NVDA`);
  const bypass = page.locator('button.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.studio-ai-disclosure')).not.toHaveAttribute('open', '');
  await expect(page.locator('.studio-pa-disclosure')).not.toHaveAttribute('open', '');
  await expect(page.locator('.studio-pa-disclosure > summary')).toHaveText('价格行为核对');
  await page.locator('.studio-pa-disclosure > summary').click();
  await expect(page.getByRole('button', { name: '核对结构', exact: true })).toBeVisible();
  await expect(page.locator('.pa-review h2')).toHaveCount(0);
  expect(await page.locator('.pa-review > .ui-section').evaluate(element => getComputedStyle(element).borderTopWidth)).toBe('0px');
  await expect(page.locator('.studio-chart-footer')).not.toContainText(/\d\s*根/);
}

async function scrollWorkspaceTo(page, locator) {
  await locator.evaluate(element => {
    const workspace = document.querySelector('.workspace-content');
    // From 1000px the desk inspector beside the chart scrolls on its own; below that the workspace is the only scroller.
    const inspector = element.closest('.studio-inspector');
    const scroller = inspector && /auto|scroll/.test(getComputedStyle(inspector).overflowY) ? inspector : workspace;
    const target = element.getBoundingClientRect();
    const outer = scroller.getBoundingClientRect();
    // Match the shell's inset so the sticky header cannot cover the hit-test point.
    const inset = scroller === workspace ? parseFloat(getComputedStyle(workspace).scrollPaddingTop) || 0 : 0;
    scroller.scrollTop += target.top - outer.top - inset - 24;
  });
  await expect.poll(() => locator.evaluate(element => {
    const rect = element.getBoundingClientRect();
    const workspace = document.querySelector('.workspace-content').getBoundingClientRect();
    const x = Math.min(innerWidth - 2, Math.max(2, rect.left + Math.min(rect.width / 2, 50)));
    const y = Math.max(rect.top, workspace.top) + Math.min(rect.height / 2, 10);
    if (rect.bottom <= workspace.top || y >= Math.min(workspace.bottom, innerHeight)) return false;
    const top = document.elementFromPoint(x, y);
    return top === element || element.contains(top);
  })).toBe(true);
}

test.describe('本地价格行为核对', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-chart-cache', '{}'); });
    const requests = [];
    externalRequests.set(page, requests);
    await page.context().route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin === new URL(BASE).origin) return route.continue();
      requests.push(url.origin);
      return route.abort('blockedbyclient');
    });
    // No unmocked API may reach a model, broker or market-data service.
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未配置此接口。' } }));
  });
  test.afterEach(async ({ page }) => {
    expect(externalRequests.get(page).length, 'Price-action flows must not request another origin').toBe(0);
  });

  test('少于 22 根 K 线禁用核对，22 根时由显式点击发起', async ({ page }) => {
    let evaluations = 0;
    await page.route('**/api/price-action/evaluate', route => { evaluations++; return route.fulfill({ json: report() }); });
    await openDesk(page, 21);
    await expect(page.getByRole('button', { name: '核对结构', exact: true })).toBeDisabled();
    await expect(page.locator('.pa-review .ui-state-empty')).toHaveText('数据不足，加载更多 K 线再核对');
    expect(evaluations).toBe(0);
    await page.route('**/api/bars?**', route => route.fulfill({ json: { bars: bars(22), source: 'Mock OHLC', delayed: true } }));
    await page.locator('.studio-periods').getByRole('button', { name: '日线', exact: true }).click(); // the deep link is US-exchange daily; intraday periods are disabled there
    await page.locator('.studio-pa-disclosure > summary').click();
    await expect(page.getByRole('button', { name: '核对结构', exact: true })).toBeEnabled();
    expect(evaluations).toBe(0);
    await page.getByRole('button', { name: '核对结构', exact: true }).click();
    await expect(page.locator('.pa-review-results')).toBeVisible();
    expect(evaluations).toBe(1);
  });

  test('核对请求保留结构化 OHLC，并展示观察、失效条件、待收盘和来源', async ({ page }) => {
    let body;
    await page.route('**/api/price-action/evaluate', route => { body = route.request().postDataJSON(); return route.fulfill({ json: report() }); });
    await openDesk(page);
    expect(body).toBeUndefined();
    await page.getByRole('button', { name: '核对结构', exact: true }).click();
    await expect(page.locator('.pa-observations')).toContainText('测试边界观察 1');
    const observation = page.locator('.pa-observations > details').first();
    await expect(observation).not.toHaveAttribute('open', '');
    await expect(observation.locator('summary > svg')).toBeVisible();
    await expect(observation.locator('.pa-invalidation')).not.toBeVisible();
    await observation.locator('summary').click();
    await expect(observation.locator('.pa-invalidation')).toContainText('测试失效条件 1');
    await expect(page.locator('.pa-review').getByText('末根收盘未确认', { exact: true })).toBeVisible();
    await expect(page.locator('.pa-range')).toContainText('111.5');
    await expect(page.locator('.pa-summary')).not.toContainText('根观察窗口');
    await expect(page.locator('.pa-range')).not.toContainText('前');
    await expect(observation.getByRole('link', { name: '判断依据', exact: true })).toHaveAttribute('href', `${SOURCE}#case-4`);
    expect(body.symbol).toBe('NVDA');
    expect(body.interval).toBe('1d');
    expect(body.lastBarClosed).toBe(true);
    expect(body.bars).toHaveLength(24);
    expect(body.bars[0]).toMatchObject({ open: 100, high: 102, low: 99, close: 101 });
    expect(body.bars[0].time).toBe(Date.UTC(2026, 8, 1) / 1000);
    expect(body.bars[0]).not.toHaveProperty('volume');
    await expect(page.locator('.pa-review iframe, .pa-review embed, .pa-review img')).toHaveCount(0);
    await observation.getByRole('link', { name: '判断依据', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}${SOURCE}#case-4`);
    await expect(page.locator('#case-4').getByRole('heading', { name: '突破接受', exact: true })).toBeVisible();
  });

  test('更换标的后清除过期报告，下一次核对仍需点击', async ({ page }) => {
    let evaluations = 0;
    await page.route('**/api/price-action/evaluate', route => { evaluations++; return route.fulfill({ json: report() }); });
    await openDesk(page);
    await page.getByRole('button', { name: '核对结构', exact: true }).click();
    await expect(page.locator('.pa-review-results')).toBeVisible();
    await page.getByRole('button', { name: '选择标的', exact: true }).click();
    await page.getByRole('textbox', { name: '股票代码', exact: true }).fill('AAPL');
    await page.getByRole('button', { name: '加载K线', exact: true }).click();
    await expect(page.locator('.studio-symbol')).toContainText('AAPL');
    await expect(page.locator('.pa-review-results')).toHaveCount(0);
    await page.locator('.studio-pa-disclosure > summary').click();
    await expect(page.getByRole('button', { name: '核对结构', exact: true })).toBeEnabled();
    expect(evaluations).toBe(1);
  });

  test('接口失败后可重试，400 错误保留明确原因', async ({ page }) => {
    let attempt = 0;
    await page.route('**/api/price-action/evaluate', route => {
      attempt++;
      return attempt === 1 ? route.fulfill({ status: 503, json: { error: '测试核对服务暂时不可用。' } }) : attempt === 2 ? route.fulfill({ status: 400, json: { error: 'K 线时间重复或未递增。', code: 'INVALID_PRICE_ACTION' } }) : route.fulfill({ json: report() });
    });
    await openDesk(page);
    const button = page.getByRole('button', { name: '核对结构', exact: true });
    await button.click();
    await expect(page.locator('.pa-review .ui-state-error')).toHaveText('测试核对服务暂时不可用。');
    await expect(button).toBeEnabled();
    await button.click();
    await expect(page.locator('.pa-review .ui-state-error')).toHaveText('K 线时间重复或未递增。');
    await expect(page.locator('.pa-review-results')).toHaveCount(0);
    await button.click();
    await expect(page.locator('.pa-observations')).toContainText('测试边界观察 1');
    await expect(page.locator('.pa-review .ui-state-error')).toHaveCount(0);
  });

  test('已收盘的日线序列不再显示末根收盘未确认', async ({ page }) => {
    await page.route('**/api/price-action/evaluate', route => route.fulfill({ json: { ...report(), lastBarClosed: route.request().postDataJSON().lastBarClosed } }));
    await openDesk(page);
    await page.getByRole('button', { name: '核对结构', exact: true }).click();
    await expect(page.locator('.pa-review').getByText('末根已收盘', { exact: true })).toBeVisible();
    await expect(page.locator('.pa-review').getByText('末根收盘未确认')).toHaveCount(0);
  });

  test('English review labels, status and disclosures come from the UI language', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    const english = report();
    english.observations = english.observations.map((item, index) => ({ ...item, title: `Test observation ${index + 1}`, interpretation: 'Test interpretation.', invalidation: 'Test invalidation text.' }));
    await page.route('**/api/bars?**', route => route.fulfill({ json: { bars: bars(24), source: 'Mock OHLC', delayed: true } }));
    await page.route('**/api/price-action/evaluate', route => route.fulfill({ json: english }));
    await page.goto(`${BASE}/desk?symbol=NVDA`);
    const bypass = page.locator('button.login-bypass');
    await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    await page.locator('.studio-pa-disclosure > summary').click();
    const review = page.locator('.pa-review');
    await review.getByRole('button', { name: 'Check structure', exact: true }).click();
    await expect(review.getByText('Last close unconfirmed', { exact: true })).toBeVisible();
    await review.locator('.pa-observations > details').first().locator('summary').click();
    await expect(review.locator('.pa-invalidation span').first()).toHaveText('Invalidation');
    await expect(review.locator('.pa-limitations')).toHaveCount(0);
    await expect(review).not.toContainText('Data scope and method');
    expect(await review.innerText()).not.toMatch(/[一-鿿]/);
  });

  test('不足的数据报告不会显示观察结果', async ({ page }) => {
    await page.route('**/api/price-action/evaluate', route => route.fulfill({ json: { available: false, status: 'insufficient_data', reason: '测试有效观察窗口不足。', observations: [], sources: [] } }));
    await openDesk(page);
    await page.getByRole('button', { name: '核对结构', exact: true }).click();
    await expect(page.locator('.pa-review-results')).toContainText('测试有效观察窗口不足。');
    await expect(page.locator('.pa-observations')).toHaveCount(0);
  });

  for (const provider of ['server', 'kairo-high']) {
    test(`${provider} 的图表分析请求仅使用公开模型标识`, async ({ page }) => {
      const { expectPublicModelRequest } = require('./helpers/model-identity');
      let chatBody;
      await page.route('**/api/chat', route => {
        chatBody = route.request().postDataJSON();
        return route.fulfill({ contentType: 'text/event-stream', body: 'data: {"text":"测试图表分析。"}\n\ndata: [DONE]\n\n' });
      });
      await openDesk(page);
      await page.evaluate(async selected => (await import('/src/lib/localModel.ts')).setResearchProvider(selected), provider);
      await page.locator('.studio-ai-disclosure > summary').click();
      await page.getByRole('button', { name: '即时分析', exact: true }).click();
      await expect.poll(() => Boolean(chatBody)).toBe(true);
      expectPublicModelRequest(chatBody, provider);
      expect(chatBody.priceAction.bars).toHaveLength(24);
    });
  }

  test('即时分析由手动点击触发，模拟聊天请求携带价格结构数据', async ({ page }) => {
    let chatBody;
    let evaluations = 0;
    await page.route('**/api/price-action/evaluate', route => { evaluations++; return route.fulfill({ json: report() }); });
    await page.route('**/api/chat', route => { chatBody = route.request().postDataJSON(); return route.fulfill({ contentType: 'text/event-stream', body: 'data: {"text":"测试图表分析：仅核对价格结构与失效条件。"}\n\ndata: [DONE]\n\n' }); });
    await openDesk(page);
    expect(chatBody).toBeUndefined();
    expect(evaluations).toBe(0);
    await page.locator('.studio-ai-disclosure > summary').click();
    await page.getByRole('button', { name: '即时分析', exact: true }).click();
    await expect(page.locator('.studio-research .analysis-stream')).toContainText('测试图表分析');
    expect(chatBody.priceAction).toMatchObject({ symbol: 'NVDA', interval: '1d', lastBarClosed: true });
    expect(chatBody.priceAction.bars).toHaveLength(24);
    expect(chatBody.priceAction.bars[0]).toMatchObject({ open: 100, high: 102, low: 99, close: 101 });
    expect(chatBody.messages[0].content).toContain('OHLCV');
    expect(evaluations).toBe(0);
  });

  for (const viewport of [{ width: 1280, height: 720 }, { width: 320, height: 760 }]) {
    test(`长报告在 ${viewport.width}px 中可通过工作区滚动访问全部观察与页脚`, async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.route('**/api/price-action/evaluate', route => route.fulfill({ json: report(8, true) }));
      await openDesk(page);
      const card = page.locator('.pa-review');
      await scrollWorkspaceTo(page, card.getByRole('button', { name: '核对结构', exact: true }));
      await card.getByRole('button', { name: '核对结构', exact: true }).click();
      await expect(card.locator('.pa-observations > details')).toHaveCount(8);
      for (const observation of await card.locator('.pa-observations > details').all()) {
        await scrollWorkspaceTo(page, observation.locator('summary'));
        await expect(observation).not.toHaveAttribute('open', '');
        await observation.locator('summary').click();
        await scrollWorkspaceTo(page, observation.getByRole('link'));
      }
      await expect(card.getByText('数据范围与计算口径', { exact: true })).toHaveCount(0);
      await scrollWorkspaceTo(page, page.locator('.studio-research-foot'));
      const geometry = await page.evaluate(() => ({ viewport: innerWidth, document: document.documentElement.scrollWidth, workspaceScroll: document.querySelector('.workspace-content').scrollTop, inspectorScroll: document.querySelector('.studio-inspector').scrollTop, innerScrollers: [...document.querySelectorAll('.studio-research,.pa-review,.pa-review-results,.pa-observations')].filter(element => ['auto', 'scroll'].includes(getComputedStyle(element).overflowY) && element.scrollHeight > element.clientHeight + 2).length }));
      expect(geometry.document).toBeLessThanOrEqual(geometry.viewport);
      // The report was reached by scrolling: the workspace below 1000px, the inspector beside the chart above it.
      expect(geometry.workspaceScroll + geometry.inspectorScroll).toBeGreaterThan(0);
      expect(geometry.innerScrollers).toBe(0);
      await page.screenshot({ path: `/tmp/kairo-pa-${viewport.width}.png`, fullPage: true });
    });
  }

  test('方法页与五张原创图解均在本站提供，全部详情可展开', async ({ page }) => {
    await page.goto(`${BASE}${SOURCE}`);
    await expect(page.locator('.pa-methods').getByRole('heading', { name: '价格行为', exact: true })).toBeVisible();
    await expect(page.locator('.pa-method-grid article')).toHaveCount(5);
    const images = page.locator('.pa-method-grid img');
    await expect(images).toHaveCount(5);
    await expect.poll(() => images.evaluateAll(items => items.every(image => image.complete && image.naturalWidth > 0))).toBe(true);
    const resources = await page.evaluate(async files => Promise.all(files.map(async file => {
      const response = await fetch(`/price-action/diagrams/${file}.svg`);
      const svg = await response.text();
      return { status: response.status, svgType: (response.headers.get('content-type') || '').includes('image/svg+xml'), svg: /<svg\b/.test(svg), unsafe: /<script\b|<foreignObject\b|\bon\w+\s*=|(?:href|src)\s*=\s*["'](?:https?:|\/\/)/i.test(svg) };
    })), DIAGRAMS);
    expect(resources).toEqual(DIAGRAMS.map(() => ({ status: 200, svgType: true, svg: true, unsafe: false })));
    for (const details of await page.locator('.pa-method-grid details').all()) {
      await expect(details).not.toHaveAttribute('open', '');
      await details.locator('summary').click();
      await expect(details.locator('p')).toBeVisible();
    }
    await expect(page.locator('.pa-methods a[href^="http"], .pa-methods iframe, .pa-methods embed')).toHaveCount(0);
    const details = page.locator('.pa-method-grid details p');
    await expect(details.first()).toContainText('参考高点、参考低点');
    expect((await details.allInnerTexts()).join(' ')).not.toMatch(/\d+ ?根/);
    await page.locator('.pa-methods header').getByRole('link', { name: '图表', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(page.locator('.chart-studio')).toBeVisible();
  });

  for (const width of [1440, 390, 320]) {
    test(`方法页在 ${width}px 上下排列且无横向溢出`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`${BASE}${SOURCE}`);
      const h1 = page.locator('.pa-methods .ui-page-header h1');
      await expect(h1).toBeVisible();
      const [title, card, header] = await Promise.all([h1.boundingBox(), page.locator('.pa-method-grid article').first().boundingBox(), page.locator('.pa-methods > header').boundingBox()]);
      expect(header.y).toBeLessThanOrEqual(title.y);
      expect(header.y + header.height).toBeLessThanOrEqual(card.y + 1);
      expect(title.y + title.height).toBeLessThanOrEqual(card.y + 1);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth && document.querySelector('.workspace-content').scrollWidth <= document.querySelector('.workspace-content').clientWidth)).toBe(true);
    });
  }

  test('方法页按 #case-N 滚动到对应案例并展开详情', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 500 });
    await page.goto(`${BASE}${SOURCE}#case-10`);
    const card = page.locator('#case-10');
    await expect(card.locator('details')).toHaveAttribute('open', '');
    await expect.poll(() => card.evaluate(element => { const top = element.getBoundingClientRect().top; return top >= document.querySelector('.workspace-header').getBoundingClientRect().bottom && top < innerHeight; })).toBe(true);
    expect(await page.locator('.workspace-content').evaluate(element => element.scrollTop)).toBeGreaterThan(0);
    await expect(page.locator('#case-4 details')).not.toHaveAttribute('open', '');
    await page.evaluate(() => { location.hash = '#case-4'; });
    await expect(page.locator('#case-4 details')).toHaveAttribute('open', '');
  });

  test('判断口径带展开标记，点击和回车都能切换，键盘聚焦有焦点环', async ({ page }) => {
    await page.goto(`${BASE}${SOURCE}`);
    const details = page.locator('.pa-method-grid details').first();
    const summary = details.locator('summary');
    const marker = summary.locator('svg');
    await expect(marker).toBeVisible();
    await expect(summary).toHaveCSS('cursor', 'pointer');
    await summary.click();
    await expect(details).toHaveAttribute('open', '');
    await expect(marker).toHaveCSS('transform', /^matrix\(-1,/);
    await summary.click();
    await expect(details).not.toHaveAttribute('open', '');
    // Reached by Tab from the header link, so the focus ring is the keyboard one.
    await page.locator('.pa-methods header').getByRole('link', { name: '图表', exact: true }).focus();
    await page.keyboard.press('Tab');
    await expect(summary).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(details).toHaveAttribute('open', '');
    await expect(summary).toHaveCSS('outline-style', 'solid');
  });

  test('方法页没有本地规则标签与图解说明，图解不含英文文字并在深色主题下反相', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-theme-v2', 'dark'));
    await page.goto(`${BASE}${SOURCE}`);
    await expect(page.locator('.pa-methods')).not.toContainText(/本地规则|结构示意|Schematic/);
    await expect(page.locator('.pa-methods > header span')).toHaveCount(0);
    const texts = await page.evaluate(async files => Promise.all(files.map(async file => (await (await fetch(`/price-action/diagrams/${file}.svg`)).text()).includes('<text'))), DIAGRAMS);
    expect(texts).toEqual(DIAGRAMS.map(() => false));
    await expect(page.locator('.pa-method-grid img').first()).toHaveCSS('filter', /invert/);
  });
});

test('English method page has no bar-count caption', async ({ page }) => {
  await mockPreviewAccount(page);
  await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
  await page.goto(`${BASE}${SOURCE}`);
  await expect(page.locator('.pa-method-grid article')).toHaveCount(5);
  for (const summary of await page.locator('.pa-method-grid details summary').all()) await summary.click();
  const text = (await page.locator('.pa-method-grid details p').allInnerTexts()).join(' ');
  expect(text).toContain('reference high and reference low');
  expect(text).not.toMatch(/\b\d+ bars\b/);
});
