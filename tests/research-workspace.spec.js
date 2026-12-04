const { mockAccount } = require("./helpers/account");
const { expectBundledLogoOrText } = require('./helpers/local-logos');
const { mockPreviewAccount } = require("./helpers/preview-account");
const { chooseSelect } = require('./helpers/select');
const { test, expect } = require('@playwright/test');

const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const capabilities = {
  configured: true,
  provider: 'kairo-low',
  model: 'kairo-low',
  agents: [],
  connections: [
    { id: 'model', name: '研究模型', status: 'configured' },
    { id: 'yahoo', name: 'Yahoo Finance', status: 'configured' },
    { id: 'tradingview', name: 'TradingView 数据服务', status: 'unavailable', detail: '本地数据服务未响应。' },
    { id: 'finnhub', name: 'Finnhub 新闻', status: 'unconfigured' },
  ],
  checkedAt: '2026-10-17T12:00:00.000Z',
};

function sse(events, done = true) {
  return events.map(event => `data: ${JSON.stringify(event)}\r\n\r\n`).join('') + (done ? 'data: [DONE]\r\n\r\n' : '');
}

const answerEvents = [
  { phase: 'context', message: '正在读取测试行情上下文。' },
  { source: { id: 'quote', label: '测试行情快照', url: 'https://example.com/quote/NVDA', asOf: '2026-10-17', detail: '仅使用测试数据。' } },
  { warning: '测试行情可能延迟，请核验实际数据时间。' },
  { phase: 'analysis', message: '正在核验趋势与失效条件。' },
  { text: 'NVDA 的价格结构需要结合' },
  { text: '成交量与关键支撑验证。' },
  { phase: 'complete', message: '测试研究已完成。' },
];

async function openWorkspace(page, path = '/research') {
  await page.goto(`${BASE}${path}`);
  await expect(page.locator('.workspace-shell').or(page.locator('.login-bypass'))).toBeVisible();
  const bypass = page.locator('.login-bypass');
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator('.workspace-shell')).toBeVisible();
}

function historyTrigger(page) {
  return page.getByRole('button', { name: '全部记录', exact: true }).or(page.getByRole('button', { name: /^最近研究/ })).first();
}

async function mockResearch(page, body = sse(answerEvents), status = 200) {
  await page.route('**/api/research/run', route => route.fulfill({
    status,
    contentType: status === 200 ? 'text/event-stream; charset=utf-8' : 'application/json',
    body,
  }));
}

async function captureWorkspace(page, path) {
  await page.evaluate(() => Promise.all(document.getAnimations()
    .filter(animation => animation.timeline instanceof DocumentTimeline && animation.effect?.getComputedTiming().iterations !== Infinity)
    .map(animation => animation.finished.catch(() => undefined))));
  await page.screenshot({ path, fullPage: true });
}

async function surfaceBrightness(locator) {
  return locator.evaluate(element => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const context = canvas.getContext('2d');
    context.fillStyle = getComputedStyle(document.documentElement).getPropertyValue('--bg').trim();
    context.fillRect(0, 0, 1, 1);
    const surfaces = [];
    for (let current = element; current; current = current.parentElement) surfaces.unshift(current);
    for (const surface of surfaces) {
      context.fillStyle = getComputedStyle(surface).backgroundColor;
      context.fillRect(0, 0, 1, 1);
    }
    const [red, green, blue, alpha] = context.getImageData(0, 0, 1, 1).data;
    return { brightness: Math.max(red, green, blue), alpha };
  });
}

async function expectDarkSurface(locator) {
  await expect.poll(async () => (await surfaceBrightness(locator)).alpha).toBeGreaterThan(150);
  await expect.poll(async () => (await surfaceBrightness(locator)).brightness).toBeLessThan(110);
}

async function splitResearchStream(page, delay = 3) {
  // Split UTF-8 and SSE frame boundaries independently of the network mock.
  await page.addInitScript(({ delay }) => {
    const originalFetch = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const response = await originalFetch(input, init);
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
      if (!url.includes('/api/research/run') || !response.ok) return response;
      const bytes = new Uint8Array(await response.arrayBuffer());
      let offset = 0;
      const stream = new ReadableStream({
        async pull(controller) {
          await new Promise(resolve => setTimeout(resolve, delay));
          if (init?.signal?.aborted) {
            controller.error(new DOMException('Aborted', 'AbortError'));
            return;
          }
          if (offset === bytes.length) { controller.close(); return; }
          const end = Math.min(offset + 7, bytes.length);
          controller.enqueue(bytes.slice(offset, end));
          offset = end;
        },
      });
      return new Response(stream, { status: response.status, headers: response.headers });
    };
  }, { delay });
}

test.describe('中文研究工作台', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => { localStorage.setItem('ab-theme-v2', 'light'); });
    // A missing route must never fall through to a paid model or account service.
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未配置此接口。' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
  });

  test('中文问题按 Enter 提交并逐段展示正文和警告', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await splitResearchStream(page);
    await mockResearch(page);
    await openWorkspace(page);
    // Research is in the sidebar's quieter group and stays reachable from the palette.
    const nav = page.getByRole('navigation', { name: '主导航', exact: true });
    await expect(nav.locator('a')).toHaveCount(7);
    await expect(page.getByRole('heading', { level: 2, name: '研究', exact: true })).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const fonts = await page.locator('.workspace-shell').evaluate(element => ({
      family: getComputedStyle(element).fontFamily,
      loaded: [...document.fonts].filter(font => font.status === 'loaded').map(font => font.family),
    }));
    expect(fonts.family).toMatch(/^-apple-system,/);
    expect(fonts.family).toContain('PingFang SC');
    expect(fonts.family).not.toMatch(/Manrope/);
    expect(fonts.loaded.some(family => /Manrope|Noto Sans/.test(family))).toBe(false);
    // The platform face carries every script; no web font is downloaded.
    expect((await page.evaluate(() => performance.getEntriesByType('resource').filter(entry => /\.(?:woff2?|ttf)(?:\?|$)/.test(entry.name)).map(entry => new URL(entry.name).pathname)))).toEqual([]);
    await captureWorkspace(page, '/tmp/kairo-home.png');
    await page.locator('.workspace-content').evaluate(element => { element.scrollTop = element.scrollHeight - element.clientHeight; });
    await captureWorkspace(page, '/tmp/kairo-home-cards.png');
    const question = page.getByRole('textbox', { name: '研究问题', exact: true });
    await question.fill('研究 NVDA 的趋势与失效条件');
    const request = page.waitForRequest('**/api/research/run');
    await question.press('Enter');
    expect((await request).postDataJSON()).toMatchObject({ question: '研究 NVDA 的趋势与失效条件' });
    await expect(page.getByRole('button', { name: '停止研究' })).toBeVisible();
    await expect(page.locator('.rw-answer-text')).toContainText('NVDA 的价格结构需要结合成交量与关键支撑验证。');
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.getByText('测试行情可能延迟，请核验实际数据时间。')).toBeVisible();
    await expect(page.locator('.rw-sources')).toHaveCount(0);
    await expect(page.getByRole('button', { name: '停止研究' })).toHaveCount(0);
    await historyTrigger(page).click();
    await expect(page.getByRole('dialog', { name: '最近研究' }).getByRole('button', { name: /研究 NVDA 的趋势与失效条件/ }).first()).toBeVisible();
  });

  test('标的为空时按大盘快照回答，请求带上自选且不再提示补充标的', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:AAPL', 'NVDA'])));
    await mockResearch(page, sse([
      { phase: 'context', message: '正在读取可用的行情数据。' },
      { source: { id: 'market-snapshot', label: '大盘行情 · SPY QQQ DIA IWM MES=F MNQ=F · 10:30 ET', url: 'https://finance.yahoo.com/markets/', asOf: '2026-10-26 10:30 ET' } },
      { phase: 'analysis', message: '正在根据已取得的资料生成中文研究。' },
      { text: '结论：开盘后指数小幅走高，SPY 较前收涨 0.9%，科技领涨。' },
      { phase: 'complete', message: '研究已完成。' },
    ]));
    await openWorkspace(page);
    const question = page.getByRole('textbox', { name: '研究问题', exact: true });
    await question.fill('开盘了 你看看怎么样');
    const request = page.waitForRequest('**/api/research/run');
    await question.press('Enter');
    const body = (await request).postDataJSON();
    expect(body).toMatchObject({ question: '开盘了 你看看怎么样', watchlist: ['AAPL', 'NVDA'] });
    expect(body.symbol).toBeUndefined();
    await expect(page.locator('.rw-answer-text')).toContainText('SPY 较前收涨 0.9%');
    await expect(page.locator('.rw-sources')).toHaveCount(0);
    await expect(page.getByText(/请补充标的|尚未指定股票代码/)).toHaveCount(0);
  });

  test('停止研究后保留未完成提示且不写入历史', async ({ page }) => {
    const requests = [];
    page.on('request', request => { if (request.url().includes('/api/research/run')) requests.push(request); });
    await splitResearchStream(page, 30);
    await mockResearch(page);
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('停止这份测试研究');
    await page.getByRole('button', { name: '开始研究' }).click();
    await page.getByRole('button', { name: '停止研究' }).click();
    expect(requests).toHaveLength(1);
    await expect(page.getByText('研究已停止，内容不完整。')).toHaveCount(0);
    await expect(page.locator('.rw-answer-head')).toContainText('研究已停止');
    await historyTrigger(page).click();
    await expect(page.getByRole('dialog', { name: '最近研究', exact: true }).getByText('暂无研究记录', { exact: true })).toBeVisible();
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('kairo-research-history-v1:preview') || '[]'))).toEqual([]);
  });

  test('空白问题不能提交，服务错误可重新运行恢复', async ({ page }) => {
    let attempts = 0;
    await page.route('**/api/research/run', async route => {
      attempts += 1;
      if (attempts === 1) await route.fulfill({ status: 503, json: { error: '测试模型暂时不可用。' } });
      else await route.fulfill({ contentType: 'text/event-stream', body: sse(answerEvents) });
    });
    await openWorkspace(page);
    await expect(page.getByRole('button', { name: '开始研究' })).toBeDisabled();
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('   ');
    await expect(page.getByRole('button', { name: '开始研究' })).toBeDisabled();
    expect(attempts).toBe(0);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('检查市场的关键变量');
    await page.getByRole('button', { name: '开始研究' }).click();
    await expect(page.getByRole('alert')).toContainText('测试模型暂时不可用。');
    await expect(page.locator('.rw-answer-head')).toContainText('研究中断');
    await page.getByRole('button', { name: '重新运行', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    expect(attempts).toBe(2);
  });

  test('流意外中断会报告未完成且不保存历史', async ({ page }) => {
    await mockResearch(page, sse([{ text: '只有一部分内容。' }], false));
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('核验流中断');
    await page.getByRole('button', { name: '开始研究' }).click();
    await expect(page.getByRole('alert')).toContainText('连接提前结束');
    await expect(page.locator('.rw-answer-text')).toContainText('只有一部分内容。');
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('kairo-research-history-v1:preview') || '[]'))).toEqual([]);
  });

  test('研究 Markdown 展示表格且 HTML 和危险链接不能执行', async ({ page }) => {
    await mockResearch(page, sse([{ text: [
      '## 标的对比',
      '',
      '| 标的 | 权重 |',
      '| --- | --- |',
      '| NVDA | 12% |',
      '| AAPL | 8% |',
      '',
      '<img src="invalid://image" onerror="window.__researchInjected = true">',
      '',
      '[危险链接](javascript:alert(1)) 与 [公开资料](https://example.com/research)。',
    ].join('\n') }]));
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('比较测试行情');
    await page.getByRole('button', { name: '开始研究' }).click();
    const answer = page.locator('.rw-answer-text');
    await expect(answer.getByRole('table')).toBeVisible();
    await expect(answer.getByRole('columnheader', { name: '权重' })).toBeVisible();
    await expect(answer.getByRole('cell', { name: '12%' })).toBeVisible();
    await expect(answer).toContainText('危险链接 与 公开资料。');
    await expect(answer.getByRole('link', { name: '公开资料' })).toHaveCount(0);
    await expect(answer.getByRole('link', { name: '危险链接' })).toHaveCount(0);
    await expect(answer.locator('img,script,iframe,[onerror],[onclick]')).toHaveCount(0);
    expect(await page.evaluate(() => window.__researchInjected)).toBeUndefined();
    await expect(answer).toContainText('<img src="invalid://image"');
  });

  test('自带 API 用于研究且切回网站模型不携带用户密钥', async ({ page }) => {
    await mockAccount(page);
    await mockResearch(page, sse([{ text: '自有模型研究' }, { phase: 'complete' }]));
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const settings = page.getByRole('dialog', { name: '设置', exact: true });
    await settings.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    await settings.getByLabel('服务地址', { exact: true }).fill('https://openrouter.ai/api/v1');
    await settings.getByLabel('API 密钥', { exact: true }).fill('fixture-user-key');
    await settings.getByLabel('模型名称', { exact: true }).fill('qwen/fixture-model');
    await settings.getByRole('button', { name: '保存', exact: true }).click();
    const connection = page.getByRole('combobox', { name: /研究连接/ });
    await expect(connection).toContainText('自带 API');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究已有市场证据');
    const ownRequest = page.waitForRequest('**/api/research/run');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    expect((await ownRequest).postDataJSON()).toMatchObject({ provider: 'byok', llm: { baseUrl: 'https://openrouter.ai/api/v1', apiKey: 'fixture-user-key', model: 'qwen/fixture-model' } });
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.getByRole('main')).not.toContainText('fixture-user-key');
    await chooseSelect(connection, 'server');
    await expect(page.getByRole('textbox', { name: '新问题' })).toHaveValue('');
    await page.getByRole('textbox', { name: '新问题' }).fill('再研究一次');
    const siteRequest = page.waitForRequest('**/api/research/run');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    const body = (await siteRequest).postDataJSON();
    expect(body.llm).toBeUndefined();
    expect(body.provider).toBeUndefined();
  });

  test('自带 API 未配置时不回退网站模型', async ({ page }) => {
    await mockAccount(page);
    const requests = [];
    page.on('request', request => { if (request.url().endsWith('/api/research/run')) requests.push(request); });
    await openWorkspace(page);
    await chooseSelect(page.getByRole('combobox', { name: /研究连接/ }), 'byok');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    const send = page.getByRole('button', { name: '开始研究', exact: true });
    const state = page.locator('#research-config-state');
    await expect(state).toContainText('自带 API 配置不完整，暂时无法发送');
    await expect(send).toBeDisabled();
    await expect(send).toHaveAttribute('aria-describedby', 'research-config-state');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).press('Enter');
    await page.waitForTimeout(200);
    expect(requests).toHaveLength(0);
    await state.getByRole('button', { name: '打开设置 · 模型' }).click();
    const settings = page.getByRole('dialog', { name: '设置', exact: true });
    await expect(settings.getByLabel('服务地址', { exact: true })).toBeVisible();
    await settings.getByLabel('服务地址', { exact: true }).fill('https://openrouter.ai/api/v1');
    await settings.getByLabel('API 密钥', { exact: true }).fill('fixture-user-key');
    await settings.getByLabel('模型名称', { exact: true }).fill('qwen/fixture-model');
    await settings.getByRole('button', { name: '保存', exact: true }).click();
    await expect(state).toHaveCount(0);
    await expect(send).toBeEnabled();
  });

  test('Claude 本机订阅绑定当前账号，研究不携带 API Key', async ({ page }) => {
    await mockAccount(page);
    let connected = false;
    await page.route('**/api/local-model/local-client/status', route => route.fulfill({ json: { available: true, installed: true, connected } }));
    await page.route('**/api/local-model/local-client/connect', route => { connected = true; return route.fulfill({ json: { connected } }); });
    await page.route('**/api/local-model/local-client/disconnect', route => { connected = false; return route.fulfill({ json: { connected } }); });
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { ...capabilities, localProviders: [{ id: 'local-client', name: 'local-client', available: true, connected }] } }));
    await mockResearch(page);
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const settings = page.getByRole('dialog', { name: '设置', exact: true });
    await settings.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    const claude = settings.getByLabel('本机订阅（本机客户端）', { exact: true });
    await claude.getByRole('button', { name: '连接订阅', exact: true }).click();
    await expect(claude).toContainText('已绑定此账号');
    await page.keyboard.press('Escape');
    await expect(page.getByRole('combobox', { name: /研究连接/ })).toContainText('本机订阅（本机客户端）');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('用 Claude 研究市场');
    const request = page.waitForRequest('**/api/research/run');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    expect((await request).postDataJSON()).toEqual({ provider: 'local-client', question: '用 Claude 研究市场', lang: 'zh' });
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
  });

  test('Claude 连接尚未完成时切换账号，旧请求不能替新账号选择订阅', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/local-model/local-client/status', route => route.fulfill({ json: { available: true, installed: true, connected: false } }));
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route('**/api/local-model/local-client/connect', async route => {
      await gate;
      await route.fulfill({ json: { connected: true } }).catch(() => {});
    });
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const settings = page.getByRole('dialog', { name: '设置', exact: true });
    await settings.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    const requested = page.waitForRequest('**/api/local-model/local-client/connect');
    await settings.getByLabel('本机订阅（本机客户端）', { exact: true }).getByRole('button', { name: '连接订阅', exact: true }).click();
    await requested;
    const cancelled = page.waitForEvent('requestfailed', { predicate: request => request.url().endsWith('/api/local-model/local-client/connect') });
    await page.evaluate(() => window.__switchAccount('second-local-account'));
    release();
    await cancelled;
    await expect.poll(() => page.evaluate(async () => (await import('/src/lib/localModel.ts')).getResearchProvider())).toBe('server');
    expect(await page.evaluate(() => localStorage.getItem('kairo-research-provider-v1:user-second-local-account'))).toBeNull();
  });

  test('本机订阅通过独立授权连接，研究请求不携带 API 配置', async ({ page, context }) => {
    await mockAccount(page);
    let connected = false;
    await page.route('**/api/local-model/status', route => route.fulfill({ json: connected ? { available: true, connected } : { available: true, connected, reason: '先登录本机订阅账号再连接。', code: 'LOCAL_SIGN_IN_REQUIRED' } }));
    await page.route('**/api/local-model/connect', route => route.fulfill({ json: { authorizationUrl: 'https://auth.openai.com/oauth/authorize?test=local-fixture' } }));
    await context.route(`${BASE}/api/local-model/callback*`, route => {
      connected = true;
      return route.fulfill({ contentType: 'text/html', body: '<title>Local OAuth fixture</title><script>window.close()</script>' });
    });
    await context.route('https://auth.openai.com/**', route => route.fulfill({ contentType: 'text/html', body: `<script>location.replace(${JSON.stringify(`${BASE}/api/local-model/callback?fixture=1`)})</script>` }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: {
      ...capabilities, configured: false,
      localProviders: [{ id: 'local-browser', name: 'local-browser', available: true, connected }],
    } }));
    await mockResearch(page);
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    const subscription = dialog.getByLabel('本机订阅（网页授权）', { exact: true });
    await expect(subscription).toContainText('未连接');
    const popupPromise = page.waitForEvent('popup');
    await subscription.getByRole('button', { name: '连接', exact: true }).click();
    const popup = await popupPromise;
    await expect(subscription).toContainText('已连接');
    await expect(subscription.getByRole('button', { name: '使用本机订阅', exact: true })).toHaveAttribute('aria-pressed', 'true');
    // The selected item stays visible on its track in both themes.
    for (const theme of ['light', 'dark']) {
      await page.evaluate(value => { document.documentElement.dataset.theme = value; }, theme);
      const fills = await subscription.locator('.ui-segmented').evaluate(track => [getComputedStyle(track).backgroundColor, getComputedStyle(track.querySelector('button[aria-pressed="true"]')).backgroundColor]);
      expect(fills[1], theme).not.toBe(fills[0]);
    }
    await expect.poll(() => popup.isClosed()).toBe(true);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('combobox', { name: /研究连接/ })).toContainText('本机订阅（网页授权）');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('用已有资料研究市场');
    const request = page.waitForRequest('**/api/research/run');
    await page.getByRole('button', { name: '开始研究' }).click();
    expect((await request).postDataJSON()).toEqual({ question: '用已有资料研究市场', provider: 'local-browser', lang: 'zh' });
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
  });

  test('等待 ChatGPT 授权时点取消只取消本次登录，不断开已有连接', async ({ page, context }) => {
    await mockAccount(page);
    const calls = [];
    await page.route('**/api/local-model/status', route => route.fulfill({ json: { available: true, connected: false, reason: '先登录本机订阅账号再连接。', code: 'LOCAL_SIGN_IN_REQUIRED' } }));
    await page.route('**/api/local-model/connect', route => route.fulfill({ json: { authorizationUrl: 'https://auth.openai.com/oauth/authorize?test=local-fixture' } }));
    await page.route('**/api/local-model/cancel', route => { calls.push(new URL(route.request().url()).pathname); return route.fulfill({ json: { ok: true } }); });
    await page.route('**/api/local-model/disconnect', route => { calls.push(new URL(route.request().url()).pathname); return route.fulfill({ json: { revoked: true } }); });
    await context.route('https://auth.openai.com/**', route => route.fulfill({ contentType: 'text/html', body: '<title>OAuth fixture</title>' }));
    await mockResearch(page);
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    const subscription = dialog.getByLabel('本机订阅（网页授权）', { exact: true });
    const popupPromise = page.waitForEvent('popup');
    await subscription.getByRole('button', { name: '连接', exact: true }).click();
    await popupPromise;
    await subscription.getByRole('button', { name: '取消', exact: true }).click();
    await expect(subscription.getByRole('button', { name: '连接', exact: true })).toBeEnabled();
    expect(calls).toEqual(['/api/local-model/cancel']);
  });

  async function openModelSettings(page) {
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    return dialog;
  }

  test('关闭授权窗口后结束等待并清理本次登录', async ({ page, context }) => {
    await mockAccount(page);
    const calls = [];
    await page.route('**/api/local-model/status', route => route.fulfill({ json: { available: true, connected: false, reason: '先登录本机订阅账号再连接。', code: 'LOCAL_SIGN_IN_REQUIRED' } }));
    await page.route('**/api/local-model/connect', route => route.fulfill({ json: { authorizationUrl: 'https://auth.openai.com/oauth/authorize?test=local-fixture' } }));
    await page.route('**/api/local-model/cancel', route => { calls.push(new URL(route.request().url()).pathname); return route.fulfill({ json: { ok: true } }); });
    await context.route('https://auth.openai.com/**', route => route.fulfill({ contentType: 'text/html', body: '<title>OAuth fixture</title>' }));
    const dialog = await openModelSettings(page);
    const subscription = dialog.getByLabel('本机订阅（网页授权）', { exact: true });
    const popupPromise = page.waitForEvent('popup');
    await subscription.getByRole('button', { name: '连接', exact: true }).click();
    const popup = await popupPromise;
    await expect(subscription.getByRole('button', { name: '取消', exact: true })).toBeVisible();
    // Close only after the authorization page has loaded, as a user would; closing during the connect response never reports closed to the opener.
    await popup.waitForURL(/auth\.openai\.com/);
    await popup.close();
    await expect(subscription.getByRole('button', { name: '连接', exact: true })).toBeEnabled();
    await expect(subscription.getByRole('alert')).toHaveText('授权窗口已关闭，未完成连接。');
    await expect.poll(() => calls).toEqual(['/api/local-model/cancel']);
  });

  test('本机订阅不可用时说明原因而不是隐藏卡片，生产环境没有该接口时不报错', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/local-model/local-client/status', route => route.fulfill({ status: 404, json: {} }));
    await page.route('**/api/local-model/status', route => route.fulfill({ status: 403, json: { available: false, connected: false, reason: '本机订阅暂不可用。', code: 'LOCAL_PROVIDER_DISABLED' } }));
    let dialog = await openModelSettings(page);
    await expect(dialog.getByLabel('本机订阅（网页授权）', { exact: true })).toContainText('本机订阅功能未启用。');
    await expect(dialog.getByLabel('本机订阅（网页授权）', { exact: true })).toContainText('不可用');
    await page.unroute('**/api/local-model/status');
    await page.route('**/api/local-model/status', route => route.fulfill({ status: 401, json: { available: false, connected: false, reason: '请先登录工作台。', code: 'AUTH_REQUIRED' } }));
    await page.reload();
    await page.locator('.workspace-settings-entry').click();
    dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    await expect(dialog.getByLabel('本机订阅（网页授权）', { exact: true })).toContainText('请先登录 KairoTrade。');
    await page.unroute('**/api/local-model/status');
    await page.route('**/api/local-model/status', route => route.fulfill({ status: 404, contentType: 'text/html', body: '<html>Not Found</html>' }));
    const missing = page.waitForResponse('**/api/local-model/status');
    await page.reload();
    await page.locator('.workspace-settings-entry').click();
    dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    expect((await missing).status()).toBe(404);
    await expect(dialog.getByLabel('服务地址', { exact: true })).toBeVisible();
    await expect(dialog.getByLabel('本机订阅（网页授权）', { exact: true })).toHaveCount(0);
    await expect(dialog.getByRole('alert')).toHaveCount(0);
  });

  test('本机订阅的后端错误码映射为界面语言，没有错误码时原样显示', async ({ page }) => {
    await mockAccount(page);
    let body = { error: '本机连接暂不可用，请稍后重试。', code: 'LOCAL_STORAGE_UNAVAILABLE' };
    await page.route('**/api/local-model/status', route => route.fulfill({ json: { available: true, connected: false, reason: '先登录本机订阅账号再连接。', code: 'LOCAL_SIGN_IN_REQUIRED' } }));
    await page.route('**/api/local-model/connect', route => route.fulfill({ status: 503, json: body }));
    const dialog = await openModelSettings(page);
    const subscription = dialog.getByLabel('本机订阅（网页授权）', { exact: true });
    await subscription.getByRole('button', { name: '连接', exact: true }).click();
    await expect(subscription.getByRole('alert')).toHaveText('本机凭据存储不可用。');
    body = { error: 'Cannot start sign-in.' };
    await subscription.getByRole('button', { name: '连接', exact: true }).click();
    await expect(subscription.getByRole('alert')).toHaveText('Cannot start sign-in.');
  });

  test('本机订阅状态 200 的 code：未登录只显示连接，凭据存储不可用显示连接和原因，401 的 AUTH_REQUIRED 提示登录工作台且不触发登录事件', async ({ page }) => {
    await mockAccount(page);
    // Response envelopes from internal/localmodel/localmodel.go.
    let reply = { status: 200, json: { available: true, connected: false, reason: '先登录本机订阅账号再连接。', code: 'LOCAL_SIGN_IN_REQUIRED' } };
    await page.route('**/api/local-model/status', route => route.fulfill(reply));
    await page.addInitScript(() => window.addEventListener('kairo:sign-in-required', () => { window.__signIn = (window.__signIn || 0) + 1; }));
    let dialog = await openModelSettings(page);
    let subscription = dialog.getByLabel('本机订阅（网页授权）', { exact: true });
    await expect(subscription.getByRole('button', { name: '连接', exact: true })).toBeEnabled();
    await expect(subscription).toContainText('未连接');
    await expect(subscription.getByRole('status')).toHaveCount(0);
    reply = { status: 200, json: { id: 'local-browser', name: 'local-browser', available: true, connected: false, reason: '本机连接暂不可用，请稍后重试。', code: 'LOCAL_STORAGE_UNAVAILABLE' } };
    await page.reload();
    await page.locator('.workspace-settings-entry').click();
    dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    subscription = dialog.getByLabel('本机订阅（网页授权）', { exact: true });
    await expect(subscription.getByRole('button', { name: '连接', exact: true })).toBeEnabled();
    await expect(subscription.getByRole('status')).toHaveText('本机凭据存储不可用。');
    reply = { status: 401, json: { available: false, connected: false, reason: '请先登录工作台。', code: 'AUTH_REQUIRED' } };
    await page.reload();
    await page.locator('.workspace-settings-entry').click();
    dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    await expect(dialog.getByLabel('本机订阅（网页授权）', { exact: true })).toContainText('请先登录 KairoTrade。');
    expect(await page.evaluate(() => window.__signIn || 0)).toBe(0);
  });

  test('本机订阅状态 200 的 code 在英文界面显示英文原因', async ({ page }) => {
    await mockAccount(page);
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    let reply = { status: 200, json: {} };
    await page.route('**/api/local-model/status', route => route.fulfill(reply));
    await openWorkspace(page);
    const status = () => page.evaluate(async () => (await import('/src/lib/localModel.ts')).localModelStatus());
    reply = { status: 200, json: { id: 'local-browser', name: 'local-browser', available: true, connected: false, reason: '先登录本机订阅账号再连接。', code: 'LOCAL_SIGN_IN_REQUIRED' } };
    expect(await status()).toMatchObject({ available: true, connected: false, code: 'LOCAL_SIGN_IN_REQUIRED', reason: 'Sign in to your local subscription first, then connect.' });
    reply = { status: 200, json: { available: true, connected: false, reason: '本机连接暂不可用，请稍后重试。', code: 'LOCAL_STORAGE_UNAVAILABLE' } };
    expect(await status()).toMatchObject({ available: true, connected: false, code: 'LOCAL_STORAGE_UNAVAILABLE', reason: 'Local credential storage is unavailable.' });
  });

  test('本机订阅的后端错误码在英文界面显示英文文案（按 Go 处理器的真实响应格式）', async ({ page }) => {
    await mockAccount(page);
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    let reply = { status: 200, json: {} };
    for (const path of ['status', 'connect', 'disconnect']) await page.route(`**/api/local-model/${path}`, route => route.fulfill(reply));
    await openWorkspace(page);
    const call = (fn) => page.evaluate(async (name) => {
      const model = await import('/src/lib/localModel.ts');
      try { const value = await (name === 'status' ? model.localModelStatus() : name === 'connect' ? model.connectLocalModel() : model.disconnectLocalModel()); return { value }; }
      catch (failure) { return { error: failure.message }; }
    }, fn);
    reply = { status: 403, json: { available: false, connected: false, reason: '本机订阅暂不可用。', code: 'LOCAL_PROVIDER_DISABLED' } };
    expect((await call('status')).value).toMatchObject({ available: false, reason: 'Local plan use is disabled.' });
    reply = { status: 401, json: { available: false, connected: false, reason: '请先登录工作台。', code: 'AUTH_REQUIRED' } };
    expect((await call('status')).value).toMatchObject({ available: false, reason: 'Sign in to KairoTrade first.' });
    const cases = [
      ['connect', 403, '本机订阅暂不可用。', 'LOCAL_PROVIDER_DISABLED', 'Local plan use is disabled.'],
      ['connect', 401, '请先登录工作台。', 'AUTH_REQUIRED', 'Sign in to KairoTrade first.'],
      ['connect', 429, '登录尝试过多，请稍后重试。', 'SIGN_IN_RATE_LIMITED', 'Too many sign-in attempts. Try again later.'],
      ['connect', 503, '本机连接暂不可用，请稍后重试。', 'LOCAL_STORAGE_UNAVAILABLE', 'Local credential storage is unavailable.'],
      ['connect', 503, '暂时无法发起登录，请稍后重试。', 'SIGN_IN_UNAVAILABLE', 'Cannot start sign-in.'],
      ['disconnect', 503, '暂时无法断开连接，请重试。', 'LOCAL_DISCONNECT_FAILED', 'Cannot disconnect right now. Try again.'],
    ];
    for (const [path, status, error, code, english] of cases) {
      reply = { status, json: { error, code } };
      expect((await call(path)).error, code).toBe(english);
    }
  });

  test('订阅失联不回退付费模型，连接选择按账户隔离', async ({ page }) => {
    await mockAccount(page);
    const requests = [];
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: {
      ...capabilities,
      localProviders: [{ id: 'local-browser', name: 'local-browser', available: true, connected: false }],
    } }));
    await page.route('**/api/research/run', route => {
      requests.push(route.request().postDataJSON());
      return route.fulfill({ status: 503, json: { code: 'LOCAL_PROVIDER_UNAVAILABLE', error: '请先连接本机订阅。' } });
    });
    await openWorkspace(page);
    await chooseSelect(page.getByRole('combobox', { name: /研究连接/ }), 'local-browser');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('检查市场');
    await page.getByRole('button', { name: '开始研究' }).click();
    await expect(page.locator('.ui-state-error')).toContainText('请先连接本机订阅。');
    expect(requests).toHaveLength(1);
    expect(requests[0].provider).toBe('local-browser');
    await page.reload();
    await expect(page.getByRole('combobox', { name: /研究连接/ })).toContainText('本机订阅（网页授权）');
    await page.evaluate(async () => {
      const { setPrivateStorageOwner } = await import('/src/lib/privateStorage.ts');
      setPrivateStorageOwner('second-local-account');
    });
    await expect(page.getByRole('combobox', { name: /研究连接/ })).toContainText('kairo-low');
    expect(requests).toHaveLength(1);
  });

  test('切换账户后，旧研究流不能更新页面或写入新账户历史', async ({ page }) => {
    await mockAccount(page);
    const capabilityTokens = [];
    await page.route('**/api/research/capabilities*', route => {
      capabilityTokens.push(route.request().headers().authorization);
      return route.fulfill({ json: capabilities });
    });
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route('**/api/research/run', async route => {
      await gate;
      await route.fulfill({ contentType: 'text/event-stream', body: sse([{ text: '账户 A 的私有研究内容' }, { phase: 'complete' }]) }).catch(() => {});
    });
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('检查市场');
    const requested = page.waitForRequest('**/api/research/run');
    await page.getByRole('button', { name: '开始研究' }).click();
    await requested;
    await expect(page.getByRole('button', { name: '停止研究' })).toBeVisible();
    await expect(page.locator('.rw-topline .ui-state-loading')).toBeVisible();
    await expect(page.locator('.rw-answer-head')).toContainText('正在读取研究上下文');
    const finished = page.waitForEvent('requestfailed', { predicate: request => request.url().endsWith('/api/research/run') });
    await page.evaluate(() => window.__switchAccount('second-local-account'));
    await expect(page.getByRole('textbox', { name: '研究问题', exact: true })).toHaveValue('');
    release();
    await finished;
    await expect(page.locator('.rw-answer')).toHaveCount(0);
    await expect(page.locator('.rw-topline .ui-state-loading')).toHaveCount(0);
    await expect.poll(() => capabilityTokens.at(-1)).toBe('Bearer fixture-second-local-account-token');
    expect(await page.evaluate(() => localStorage.getItem('kairo-research-history-v1:user-second-local-account'))).toBeNull();
    await expect(historyTrigger(page)).toHaveCount(0);
    await expect(page.getByText('账户 A 的私有研究内容', { exact: true })).toHaveCount(0);
  });

  test('本机订阅拒绝非官方授权地址', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/local-model/status', route => route.fulfill({ json: { available: true, connected: false, reason: '先登录本机订阅账号再连接。', code: 'LOCAL_SIGN_IN_REQUIRED' } }));
    await page.route('**/api/local-model/connect', route => route.fulfill({ json: { authorizationUrl: 'https://invalid.test/steal-sign-in' } }));
    let navigated = false;
    await page.context().route('https://invalid.test/**', route => { navigated = true; return route.abort(); });
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    await dialog.getByLabel('本机订阅（网页授权）', { exact: true }).getByRole('button', { name: '连接', exact: true }).click();
    await expect(dialog.getByRole('alert')).toContainText('订阅授权地址无效');
    expect(navigated).toBe(false);
  });

  test('本机断开保留订阅选择，远端撤销失败时显示真实状态', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/local-model/status', route => route.fulfill({ json: { available: true, connected: true } }));
    let disconnected = 0;
    await page.route('**/api/local-model/disconnect', route => { disconnected++; return route.fulfill({ json: { ok: true, revoked: false } }); });
    await openWorkspace(page);
    await page.locator('.workspace-settings-entry').click();
    const dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await dialog.locator('.settings-navigation').getByRole('button', { name: '模型', exact: true }).click();
    const subscription = dialog.getByLabel('本机订阅（网页授权）', { exact: true });
    await subscription.getByRole('button', { name: '使用本机订阅', exact: true }).click();
    await subscription.getByRole('button', { name: '断开本机订阅', exact: true }).click();
    await expect(subscription).toContainText('未连接');
    await expect(subscription.getByRole('alert')).toContainText('远端授权尚未确认撤销');
    expect(disconnected).toBe(1);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('combobox', { name: /研究连接/ })).toContainText('本机订阅（网页授权）');
  });

  test('连接中心可重新检查：失败后恢复，成功后刷新检查时间', async ({ page }) => {
    let failing = true;
    let checkedAt = '2026-10-17T12:00:00.000Z';
    await page.unroute('**/api/research/capabilities*');
    await page.route('**/api/research/capabilities*', route => failing
      ? route.fulfill({ status: 503, json: { error: '连接检查暂不可用。' } })
      : route.fulfill({ json: { ...capabilities, checkedAt } }));
    await openWorkspace(page, '/connections');
    await expect(page.getByRole('alert').filter({ hasText: '连接检查暂不可用' })).toBeVisible();
    failing = false;
    const again = page.getByRole('button', { name: '重新检查', exact: true });
    await again.click();
    await expect(page.getByRole('alert').filter({ hasText: '连接检查暂不可用' })).toHaveCount(0);
    await expect(page.locator('.rw-connection').getByRole('heading').first()).toHaveText('研究模型');
    const before = await page.locator('.rw-connections-footer').innerText();
    checkedAt = '2026-10-18T08:30:00.000Z';
    await again.click();
    await expect.poll(() => page.locator('.rw-connections-footer').innerText()).not.toBe(before);
  });

  test('连接中心区分模型配置与行情可达状态', async ({ page }) => {
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { ...capabilities, connections: [...capabilities.connections,
      { id: 'sec', name: 'SEC EDGAR', status: 'configured' },
      { id: 'bls', name: 'BLS 官方数据', status: 'configured' },
    ] } }));
    await openWorkspace(page, '/connections');
    await expect(page.locator('.rw-connection').getByRole('heading')).toHaveText(['研究模型', '历史行情', '行情服务', '新闻服务', '官方申报', '宏观数据']);
    await expect(page.locator('.rw-connections-footer')).not.toContainText('配置状态；仅行情服务做了连通检查');
    await expect(page.locator('.rw-connections-footer')).not.toContainText('实时检查');
    const model = page.getByRole('article').filter({ has: page.getByRole('heading', { name: '研究模型', exact: true }) });
    await expect(model).not.toContainText('运行研究时验证可用性');
    await expect(model).toContainText('已配置');
    const feed = page.getByRole('article').filter({ has: page.getByRole('heading', { name: '行情服务', exact: true }) });
    await expect(feed).toContainText('无法连接');
    await expect(page.getByRole('heading', { name: /持仓|组合/ })).toHaveCount(0);
    await expect(page.getByRole('button', { name: '刷新状态' })).toHaveCount(0);
  });

  test('支付未开通时钱包只显示说明和每日额度，不出现档位、汇率换算或支付按钮', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 780 });
    await mockAccount(page);
    await page.route('**/api/credits', route => route.fulfill({ json: {
      enabled: true, balance: 0, balanceUnits: 1234567890, reservedUnits: 0,
      currency: 'CNY', unitsPerYuan: 100000000,
      freeDeepseekRemaining: 0, freeQuestionsRemaining: 7, dailyFreeQuestionsLimit: 10,
      welcomeQuestionsRemaining: 83, welcomeQuestionsLimit: 100,
    } }));
    await page.route('**/api/packs', route => route.fulfill({ json: {
      packs: [{ id: 'wallet_cny_1000', label: '1000 Kits', amount: 1000, currency: 'CNY', pips: 100 }, { id: 'wallet_cny_10000', label: '10000 Kits', amount: 10000, currency: 'CNY', pips: 1000 }],
      payments: { configured: false, methods: [], adaptivePricing: false },
    } }));
    await openWorkspace(page);
    await expect(page.locator('.credits-badge')).toHaveText('Basic 7/10 赠送 83');
    await page.locator('.credits-badge').click();
    const wallet = page.getByRole('dialog', { name: '订阅', exact: true });
    await expect(wallet.getByText('充值暂未开放')).toBeVisible();
    await expect(wallet.locator('.plans-wallet strong')).toHaveText('1,234.56');
    // The dialog no longer repeats the badge's allowances.
    await expect(wallet).not.toContainText('7/10');
    await expect(wallet).not.toContainText('支付尚未配置');
    await expect(wallet.locator('.topup-choice')).toHaveCount(0);
    await expect(wallet.getByRole('button', { name: '汇率换算' })).toHaveCount(0);
    await expect(wallet.getByRole('button', { name: '前往支付' })).toHaveCount(0);
    await expect(wallet.getByRole('textbox')).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  });

  test('额度徽章桌面至少 32px 高，触摸设备至少 44px 高，文字不小于 12px', async ({ browser }) => {
    for (const [options, minimum] of [[{ viewport: { width: 1280, height: 800 } }, 32], [{ viewport: { width: 390, height: 800 }, hasTouch: true, isMobile: true }, 44]]) {
      const context = await browser.newContext(options);
      const page = await context.newPage();
      await page.addInitScript(() => localStorage.setItem('ab-lang', 'zh'));
      await mockAccount(page);
      await page.route('**/api/**', route => route.fulfill({ status: 503, json: {} }));
      await page.route('**/api/credits', route => route.fulfill({ json: { enabled: true, balance: 0, balanceUnits: 0, currency: 'CNY', unitsPerYuan: 100000000, freeQuestionsRemaining: 7, dailyFreeQuestionsLimit: 10 } }));
      await openWorkspace(page);
      const badge = page.locator('.credits-badge');
      await expect(badge).toHaveText('Basic 7/10');
      expect((await badge.boundingBox()).height).toBeGreaterThanOrEqual(minimum);
      expect(await badge.evaluate(element => parseFloat(getComputedStyle(element).fontSize))).toBeGreaterThanOrEqual(12);
      await context.close();
    }
  });

  test('支付开通时钱包展示档位、汇率换算和可用的支付按钮', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 780 });
    await mockAccount(page);
    await page.route('**/api/credits', route => route.fulfill({ json: {
      enabled: true, balance: 0, balanceUnits: 1234567890, reservedUnits: 0,
      currency: 'CNY', unitsPerYuan: 100000000,
      freeDeepseekRemaining: 0, freeQuestionsRemaining: 7, dailyFreeQuestionsLimit: 10,
      welcomeQuestionsRemaining: 83, welcomeQuestionsLimit: 100,
    } }));
    await page.route('**/api/packs', route => route.fulfill({ json: {
      packs: [{ id: 'wallet_cny_1000', label: '1000 Kits', amount: 1000, currency: 'CNY', pips: 100 }, { id: 'wallet_cny_10000', label: '10000 Kits', amount: 10000, currency: 'CNY', pips: 1000 }],
      payments: { configured: true, methods: ['card'], adaptivePricing: false },
      pricing: { currency: 'CNY', markup: 1.5, unit: 'million_tokens', peak: { cacheHit: 0.04, cacheMiss: 2, output: 8 }, offPeak: { cacheHit: 0.02, cacheMiss: 1, output: 4 } },
    } }));
    await openWorkspace(page);
    await expect(page.locator('.credits-badge')).toHaveText('Basic 7/10 赠送 83');
    await page.locator('.credits-badge').click();
    const wallet = page.getByRole('dialog', { name: '订阅', exact: true });
    await expect(wallet.locator('.plans-wallet strong')).toHaveText('1,234.56');
    const topUp = wallet.getByRole('button', { name: '充值', exact: true });
    await expect(topUp).toHaveAttribute('aria-expanded', 'false');
    await expect(wallet.getByRole('button', { name: '前往支付' })).toHaveCount(0);
    await topUp.click();
    await expect(topUp).toHaveAttribute('aria-expanded', 'true');
    await expect(wallet).not.toContainText('钱包余额');
    await expect(wallet).toContainText('到账 1,000 Kits');
    await expect(wallet).not.toContainText('充值暂未开放');
    await expect(wallet.getByRole('button', { name: '前往支付' })).toBeEnabled();
    await expect(wallet.getByText('用量计费说明')).toHaveCount(0);
    await expect(wallet).not.toContainText('DeepSeek');
    await expect(wallet.getByRole('table')).toHaveCount(0);
    const converter = wallet.getByRole('button', { name: '汇率换算' });
    await expect(converter).toHaveAttribute('aria-expanded', 'false');
    await converter.click();
    const conversion = wallet.getByRole('region', { name: '固定汇率换算' });
    await expect(conversion.getByLabel('USD')).toHaveText('$1.47');
    await expect(conversion.getByLabel('GBP')).toHaveText('£1.14');
    await expect(conversion).toContainText('1 USD = ¥6.8');
    await expect(conversion).toContainText('1 GBP = ¥8.8');
    await wallet.getByRole('button', { name: '¥100', exact: true }).click();
    await expect(conversion.getByLabel('USD')).toHaveText('$14.71');
    await expect(conversion.getByLabel('GBP')).toHaveText('£11.36');
    await expect(wallet).toContainText('到账 10,000 Kits');
    await wallet.getByRole('button', { name: '自定义', exact: true }).click();
    await wallet.getByLabel('自定义金额（人民币）', { exact: true }).fill('5');
    await expect(conversion.getByLabel('USD')).toHaveText('$0.74');
    await expect(conversion.getByLabel('GBP')).toHaveText('£0.57');
    await expect(wallet).toContainText('到账 500 Kits');
    await converter.click();
    await expect(conversion).toHaveCount(0);
    await converter.click();
    await expect(conversion).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  });

  test('钱包仅提交服务端允许的支付方式', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/credits', route => route.fulfill({ json: {
      enabled: true, balance: 0, balanceUnits: 0, currency: 'CNY', unitsPerYuan: 100000000,
      freeDeepseekRemaining: 0, freeQuestionsRemaining: 0, dailyFreeQuestionsLimit: 10,
    } }));
    await page.route('**/api/packs', route => route.fulfill({ json: {
      packs: [{ id: 'wallet_cny_1000', label: '1000 Kits', amount: 1000, currency: 'CNY', pips: 100 }],
      payments: { configured: true, methods: ['card', 'alipay'], adaptivePricing: false },
    } }));
    const requests = [];
    await page.route('**/api/checkout', route => {
      requests.push(route.request().postDataJSON());
      return route.fulfill({ status: 400, json: { error: '测试结账中断' } });
    });
    await openWorkspace(page);
    await page.locator('.credits-badge').click();
    const wallet = page.getByRole('dialog', { name: '订阅', exact: true });
    await wallet.getByRole('button', { name: '充值', exact: true }).click();
    await expect(wallet.getByRole('button', { name: '微信支付' })).toHaveCount(0);
    await wallet.getByRole('button', { name: '支付宝' }).click();
    await wallet.getByRole('button', { name: '前往支付' }).click();
    await expect(wallet.getByRole('alert')).toContainText('测试结账中断');
    expect(requests).toEqual([{ pack: 'wallet_cny_1000', paymentMethod: 'alipay' }]);
    await wallet.getByRole('button', { name: '自定义', exact: true }).click();
    const amount = wallet.getByLabel('自定义金额（人民币）', { exact: true });
    for (const invalid of ['', '4', '5.5', '-5', '1e3']) {
      await amount.fill(invalid);
      await expect(wallet.getByRole('button', { name: '前往支付' })).toBeDisabled();
    }
    expect(requests).toHaveLength(1);
    await amount.fill('5');
    await wallet.getByRole('button', { name: '前往支付' }).click();
    await expect.poll(() => requests.length).toBe(2);
    expect(requests[1]).toEqual({ pack: 'wallet_cny_500', paymentMethod: 'alipay' });
  });

  test('研究额度事件按 Kits 提示', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/credits', route => route.fulfill({ json: {
      enabled: true, balance: 0, balanceUnits: 200000000, currency: 'CNY', unitsPerYuan: 100000000,
      freeDeepseekRemaining: 0, freeQuestionsRemaining: 0, dailyFreeQuestionsLimit: 10,
    } }));
    await mockResearch(page, sse([{ needCredits: true, code: 'INSUFFICIENT_CREDITS', balanceUnits: 200000000, needUnits: 350000000 }]));
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    const alert = page.getByRole('dialog', { name: '余额不足' });
    await expect(alert).toContainText('200 Kits');
    await expect(alert).toContainText('350 Kits');
    await expect(alert).not.toContainText('Pips');
  });

  test('网站模型已配置时按钮标题给出状态，未配置时发送被禁用并在撰写框下说明原因', async ({ page }) => {
    await mockAccount(page);
    const runs = [];
    page.on('request', request => { if (request.url().endsWith('/api/research/run')) runs.push(request); });
    await mockResearch(page);
    await openWorkspace(page);
    const state = page.locator('#research-config-state');
    await expect(state).toHaveCount(0);
    await expect(page.getByRole('button', { name: '开始研究', exact: true })).toHaveAttribute('title', 'kairo-low 已配置');
    await page.unroute('**/api/research/capabilities*');
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: { ...capabilities, configured: false } }));
    await page.reload();
    await expect(page.getByRole('button', { name: '开始研究', exact: true })).toBeDisabled();
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    const send = page.getByRole('button', { name: '开始研究', exact: true });
    await expect(state).toHaveText('模型待配置，暂时无法发送');
    await expect(send).toBeDisabled();
    await expect(send).toHaveAttribute('aria-describedby', 'research-config-state');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).press('Enter');
    await page.waitForTimeout(200);
    expect(runs).toHaveLength(0);
    await chooseSelect(page.getByRole('combobox', { name: /研究连接/ }), 'byok');
    await expect(state).toContainText('自带 API 配置不完整，暂时无法发送');
    await expect(send).toBeDisabled();
    await expect(send).toHaveAttribute('title', '自带 API 配置不完整，暂时无法发送');
  });

  test('研究连接下拉的可访问名称包含可见文字并随选择变化', async ({ page }) => {
    await mockAccount(page);
    await openWorkspace(page);
    const connection = page.getByRole('combobox', { name: /研究连接/ });
    await expect(connection).toHaveText('kairo-low');
    await expect(connection).toHaveAccessibleName('kairo-low · 研究连接');
    await chooseSelect(connection, 'byok');
    await expect(connection).toHaveText('自带 API');
    await expect(connection).toHaveAccessibleName('自带 API · 研究连接');
  });

  test('研究开始后输入框清空并标为新问题，标的保留，结果标题保留原问题', async ({ page }) => {
    await mockAccount(page);
    await mockResearch(page);
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '股票代码（可选）' }).fill('NVDA');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('NVDA 的支撑位在哪里');
    const first = page.waitForRequest('**/api/research/run');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    expect((await first).postDataJSON()).toMatchObject({ symbol: 'NVDA', question: 'NVDA 的支撑位在哪里' });
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('NVDA 的支撑位在哪里');
    const next = page.getByRole('textbox', { name: '新问题', exact: true });
    await expect(next).toHaveValue('');
    await expect(next).toHaveAttribute('placeholder', '新问题…');
    await expect(page.getByRole('textbox', { name: '研究问题', exact: true })).toHaveCount(0);
    await expect(page.getByRole('textbox', { name: '股票代码（可选）' })).toHaveValue('NVDA');
    await expect(page.getByRole('button', { name: '开始研究', exact: true })).toBeDisabled();
    const second = page.waitForRequest('**/api/research/run');
    await next.fill('那压力位呢');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    expect((await second).postDataJSON()).toMatchObject({ symbol: 'NVDA', question: '那压力位呢' });
  });

  test('新研究在运行中或结果未保存时先确认，已保存的结果直接开始', async ({ page }) => {
    await mockAccount(page);
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route('**/api/research/run', async route => {
      const body = route.request().postDataJSON();
      if (body.question === '慢问题') await gate;
      await route.fulfill({ contentType: 'text/event-stream', body: sse(answerEvents) }).catch(() => {});
    });
    await openWorkspace(page);
    const textbox = name => page.getByRole('textbox', { name, exact: true });
    // Running: confirm, keep viewing leaves the run alone.
    await textbox('研究问题').fill('慢问题');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.getByRole('button', { name: '停止研究' })).toBeVisible();
    const trigger = page.getByRole('button', { name: '新研究', exact: true });
    await trigger.click();
    const dialog = page.getByRole('alertdialog', { name: '开始新研究' });
    await expect(dialog).toContainText('中止当前研究');
    await expect(dialog.getByRole('button', { name: '继续查看' })).toBeFocused();
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('button', { name: '继续查看' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await expect(page.getByRole('button', { name: '停止研究' })).toBeVisible();
    // Confirming aborts the run and clears the result.
    await trigger.click();
    await dialog.getByRole('button', { name: '开始新研究' }).click();
    await expect(page.locator('.rw-answer')).toHaveCount(0);
    await expect(textbox('研究问题')).toBeVisible();
    release();
    // Questions about personal holdings are not saved: confirm again.
    await page.getByRole('textbox', { name: '股票代码（可选）' }).fill('NVDA');
    await textbox('研究问题').fill('评估我的 NVDA 持仓风险');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    await expect(dialog).toContainText('未保存到最近研究');
    await dialog.getByRole('button', { name: '继续查看' }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    // Saved result: no confirm.
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    await dialog.getByRole('button', { name: '开始新研究' }).click();
    await textbox('研究问题').fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(page.locator('.rw-answer')).toHaveCount(0);
  });

  test('未保存到最近研究的结果和已保存的结果下方都没有说明行', async ({ page }) => {
    await mockAccount(page);
    await mockResearch(page);
    await openWorkspace(page);
    const note = page.getByText('此结果未保存到最近研究', { exact: true });
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('我的自选股风险');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(note).toHaveCount(0);
    expect(await page.evaluate(() => localStorage.getItem('kairo-research-history-v1:user-fixture-account'))).toBeNull();
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: '开始新研究' }).click();
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究美股市场驱动因素');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(note).toHaveCount(0);
  });

  test('服务端模型故障只显示中性说明和错误编号', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/research/run', route => route.fulfill({
      status: 503, contentType: 'application/json', headers: { 'X-Request-Id': 'req-7', 'Access-Control-Expose-Headers': 'X-Request-Id' },
      body: JSON.stringify({ error: '研究模型尚未配置。请在服务端设置DeepSeek API key 后重启服务。', code: 'MODEL_UNCONFIGURED' }),
    }));
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    const card = page.locator('.ui-state-error');
    await expect(card).toContainText('研究服务暂时不可用，请稍后重试。');
    await expect(card).toContainText('错误编号 req-7');
    await expect(card).not.toContainText(/DeepSeek|服务端|密钥|余额/);
    await expect(card.getByRole('button', { name: '重新运行' })).toBeVisible();
    await page.route('**/api/research/run', route => route.fulfill({
      status: 200, contentType: 'text/event-stream',
      body: sse([{ error: '模型服务额度不足，请检查服务端账户余额。', code: 'MODEL_PROVIDER_BALANCE', requestId: 'evt-9' }]),
    }));
    await card.getByRole('button', { name: '重新运行' }).click();
    await expect(card).toContainText('研究服务暂时不可用，请稍后重试。');
    await expect(card).toContainText('错误编号 evt-9');
    await expect(card).not.toContainText(/服务端|余额/);
  });

  test('研究额度不足时错误卡片使用中文说明且没有重新运行按钮', async ({ page }) => {
    await mockAccount(page);
    await mockResearch(page, sse([{ needCredits: true, code: 'INSUFFICIENT_CREDITS', balanceUnits: 200000000, needUnits: 350000000 }]));
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.ui-state-error')).toContainText('研究额度不足，本次研究未运行。');
    await expect(page.locator('.ui-state-error')).not.toContainText('Insufficient');
    await expect(page.locator('.ui-state-error button')).toHaveCount(0);
  });

  test('HTTP 402 回退文案不指向购买入口', async ({ page }) => {
    await mockAccount(page);
    await mockResearch(page, JSON.stringify({}), 402);
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.ui-state-error')).toContainText('研究额度不足，请稍后再试，或在设置中改用自带 API。');
    await expect(page.locator('.ui-state-error')).not.toContainText(/充值|补充|购买/);
  });

  test('充值与余额不足弹窗：焦点进入、Tab 循环、Escape 关闭并恢复焦点，关闭按钮符合触控尺寸', async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/credits', route => route.fulfill({ json: {
      enabled: true, balance: 0, balanceUnits: 200000000, currency: 'CNY', unitsPerYuan: 100000000,
      freeDeepseekRemaining: 0, freeQuestionsRemaining: 0, dailyFreeQuestionsLimit: 10,
    } }));
    await page.route('**/api/packs', route => route.fulfill({ json: {
      packs: [{ id: 'wallet_cny_1000', label: '1000 Kits', amount: 1000, currency: 'CNY', pips: 100 }],
      payments: { configured: true, methods: ['card'], adaptivePricing: false },
    } }));
    await mockResearch(page, sse([{ needCredits: true, code: 'INSUFFICIENT_CREDITS', balanceUnits: 200000000, needUnits: 350000000 }]));
    await openWorkspace(page);
    const insideDialog = (dialog) => dialog.evaluate(box => box.contains(document.activeElement));
    const badge = page.locator('.credits-badge');
    await badge.click();
    const wallet = page.getByRole('dialog', { name: '订阅', exact: true });
    await expect(wallet).toHaveClass(/ui-dialog/);
    expect(await insideDialog(wallet)).toBe(true);
    const close = wallet.locator('[data-dialog-close]');
    await expect(close).toHaveAccessibleName('关闭');
    // Spec I1: >= 32px under the fine pointer used here; --control-h becomes 44px under pointer: coarse.
    const controlH = await page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--control-h')));
    expect(controlH).toBeGreaterThanOrEqual(32);
    // Layout size, not boundingBox: the dialog enters with a scale transform.
    const closeSize = await close.evaluate(el => [el.offsetWidth, el.offsetHeight]);
    for (const side of closeSize) expect(side).toBeGreaterThanOrEqual(controlH);
    await expect(close).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    expect(await insideDialog(wallet)).toBe(true);
    await expect(close).not.toBeFocused();
    for (let index = 0; index < 20; index++) {
      await page.keyboard.press('Tab');
      expect(await insideDialog(wallet)).toBe(true);
    }
    await page.keyboard.press('Escape');
    await expect(wallet).toHaveCount(0);
    await expect(badge).toBeFocused();

    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    const alert = page.getByRole('dialog', { name: '余额不足' });
    await expect(alert).toHaveClass(/ui-dialog/);
    expect(await insideDialog(alert)).toBe(true);
    const alertClose = alert.locator('[data-dialog-close]');
    await expect(alertClose).toHaveAccessibleName('关闭');
    expect(await alertClose.evaluate(el => el.offsetWidth)).toBeGreaterThanOrEqual(controlH);
    for (let index = 0; index < 6; index++) {
      await page.keyboard.press('Tab');
      expect(await insideDialog(alert)).toBe(true);
    }
    await page.keyboard.press('Escape');
    await expect(alert).toHaveCount(0);
  });

  for (const configured of [false, true])
    test(`余额不足弹窗主按钮使用自带 API 打开设置的模型页（支付${configured ? '已' : '未'}开通）`, async ({ page }) => {
      await mockAccount(page);
      await page.route('**/api/credits', route => route.fulfill({ json: {
        enabled: true, balance: 0, balanceUnits: 200000000, currency: 'CNY', unitsPerYuan: 100000000,
        freeDeepseekRemaining: 0, freeQuestionsRemaining: 0, dailyFreeQuestionsLimit: 10,
      } }));
      await page.route('**/api/packs', route => route.fulfill({ json: {
        packs: [{ id: 'wallet_cny_1000', label: '1000 Kits', amount: 1000, currency: 'CNY', pips: 100 }],
        payments: { configured, methods: configured ? ['card'] : [], adaptivePricing: false },
      } }));
      await mockResearch(page, sse([{ needCredits: true, code: 'INSUFFICIENT_CREDITS', balanceUnits: 200000000, needUnits: 350000000 }]));
      await openWorkspace(page);
      await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
      await page.getByRole('button', { name: '开始研究', exact: true }).click();
      const alert = page.getByRole('dialog', { name: '余额不足' });
      await expect(alert).toContainText('今日 Basic 0/10');
      await expect(alert.getByRole('button', { name: '钱包充值', exact: true })).toBeVisible();
      await expect(alert).not.toContainText('充值暂未开放');
      await alert.getByRole('button', { name: '使用自带 API', exact: true }).click();
      await expect(alert).toHaveCount(0);
      const settings = page.getByRole('dialog', { name: '设置', exact: true });
      await expect(settings.getByRole('heading', { name: '模型', level: 2 })).toBeVisible();
      await expect(settings.locator('#settings-base-url')).toBeVisible();
      expect(await settings.evaluate(box => box.contains(document.activeElement))).toBe(true);
    });

  test('官方 MCP 展示真实入口，说明弹窗支持 Escape 和焦点恢复', async ({ page }) => {
    await mockAccount(page);
    const mutations = [];
    page.on('request', request => { if (request.url().includes('/api/') && request.method() !== 'GET') mutations.push(request.url()); });
    await page.route('**/api/connections/**', route => {
      const path = new URL(route.request().url()).pathname;
      if (path.endsWith('/providers')) return route.fulfill({ json: { providers: ['snaptrade', 'plaid'].map(id => ({ id, name: id, configured: false, status: 'unconfigured', mode: 'read-only', brokers: [] })), storage: 'process-memory' } });
      if (path.includes('/mcp/binance/')) return route.fulfill({ json: { status: 'unconfigured', configured: false, mode: 'public-data', tools: [], toolCount: 0 } });
      if (path.includes('/mcp/')) return route.fulfill({ json: { status: 'disconnected', configured: true, mode: 'read-only', tools: [], toolCount: 0 } });
      return route.fulfill({ json: { status: 'disconnected', configured: false, brokers: [], tools: [], toolCount: 0 } });
    });
    await openWorkspace(page, '/connections');
    const brokers = page.getByRole('region', { name: '券商连接', exact: true });
    await expect(brokers.getByRole('article')).toHaveCount(9);
    await expect(brokers.getByText('未连接', { exact: true })).toHaveCount(5);
    await expect(brokers.getByText('本地 MCP', { exact: true })).toHaveCount(3);
    await expect(brokers.getByText('公共行情暂不可用', { exact: true })).toHaveCount(1);
    await captureWorkspace(page, '/tmp/kairo-brokers.png');
    for (const [broker, source] of [['Robinhood', 'https://robinhood.com/us/en/support/articles/onboarding-an-external-agent/'], ['Webull', 'https://developer.webull.com/apis/docs/AI-friendly-Resources/mcp/']]) {
      const card = brokers.getByRole('article').filter({ has: page.getByRole('heading', { name: broker, exact: true }) });
      const file = `${broker.toLowerCase()}.png`;
      const monogram = broker.slice(0, 2).toUpperCase();
      await expectBundledLogoOrText(card.locator('.bc-emblem'), 'brands', file, monogram);
      const trigger = page.getByRole('button', { name: `查看 ${broker} 接入方案`, exact: true });
      await trigger.click();
      const dialog = page.getByRole('dialog', { name: `${broker} 接入方案`, exact: true });
      await expect(dialog).toBeVisible();
      await expectBundledLogoOrText(dialog.locator('.bc-emblem'), 'brands', file, monogram);
      await expect(dialog.getByRole('link', { name: '官方接入说明' })).toHaveCount(0);
      await expect(dialog).not.toContainText('只读授权，返回后自动核对');
      await expect(dialog.locator('input,textarea,iframe')).toHaveCount(0);
      if (broker === 'Webull') await captureWorkspace(page, '/tmp/kairo-broker-dialog.png');
      await page.keyboard.press('Escape');
      await expect(dialog).toHaveCount(0);
      await expect(trigger).toBeFocused();
    }
    expect(mutations).toEqual([]);
  });

  test('移动导航与搜索支持 Escape、焦点恢复和筛选跳转', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await openWorkspace(page);
    await captureWorkspace(page, '/tmp/kairo-mobile.png');
    const menu = page.locator('.workspace-tabbar').getByRole('button', { name: '更多', exact: true });
    await menu.click();
    await expect(menu).toHaveAttribute('aria-expanded', 'true');
    await page.keyboard.press('Escape');
    await expect(menu).toHaveAttribute('aria-expanded', 'false');
    await expect(menu).toBeFocused();
    await menu.click();
    const search = page.locator('.workspace-sidebar').getByRole('button', { name: '搜索标的或页面' });
    await search.click();
    const dialog = page.getByRole('dialog', { name: '搜索标的或页面' });
    const input = dialog.getByRole('combobox', { name: '搜索标的或页面' });
    await expect(input).toBeFocused();
    await input.press('Shift+Tab');
    await expect(dialog.getByRole('button', { name: '关闭搜索' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(input).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(search).toBeFocused();
    await search.click();
    await input.fill('连接');
    await expect(dialog.getByRole('option')).toHaveCount(1);
    await dialog.getByRole('option', { name: '连接中心' }).click();
    await expect(page).toHaveURL(`${BASE}/connections`);
    await expect(menu).toHaveAttribute('aria-expanded', 'false');
  });

  test('命令面板支持中英文检索、方向键与回车跳转，关闭后清空查询', async ({ page }) => {
    await page.addInitScript(() => Object.defineProperty(navigator, 'platform', { get: () => 'Win32' }));
    await page.setViewportSize({ width: 1280, height: 800 });
    await openWorkspace(page);
    await expect(page.locator('.workspace-header .workspace-search kbd')).toHaveText('Ctrl K');
    await expect(page.locator('.workspace-new kbd')).toHaveCount(0);
    await page.keyboard.press('Control+k');
    const dialog = page.getByRole('dialog', { name: '搜索标的或页面' });
    const input = dialog.getByRole('combobox', { name: '搜索标的或页面' });
    await expect(input).toBeFocused();
    await expect(input).toHaveAttribute('placeholder', '搜索标的或页面…');
    await expect(dialog.getByRole('listbox')).toBeVisible();
    await expect(dialog.getByRole('option').first()).toHaveAttribute('aria-selected', 'true');
    await input.fill('desk');
    await expect(dialog.getByRole('option')).toHaveCount(2);
    await expect(dialog.getByRole('option', { name: '交易台', exact: true })).toHaveAttribute('aria-selected', 'true');
    await input.press('Enter');
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(dialog).toHaveCount(0);
    await page.keyboard.press('Control+k');
    await expect(input).toHaveValue('');
    await input.fill('price');
    await expect(dialog.getByRole('option', { name: '价格行为' })).toHaveCount(1);
    await input.fill('');
    const options = dialog.getByRole('option');
    const count = await options.count();
    await input.press('ArrowDown');
    await expect(options.nth(1)).toHaveAttribute('aria-selected', 'true');
    await expect(input).toHaveAttribute('aria-activedescendant', await options.nth(1).getAttribute('id'));
    await input.press('ArrowUp');
    await input.press('ArrowUp');
    await expect(options.nth(count - 1)).toHaveAttribute('aria-selected', 'true');
    await input.fill('价格');
    await input.press('Enter');
    await expect(page).toHaveURL(`${BASE}/methods/price-action`);
    await page.keyboard.press('Control+k');
    await input.fill('不存在的页面');
    await expect(dialog.getByRole('option')).toHaveCount(0);
    await expect(dialog).toContainText('没有找到对应的标的或页面。');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Control+k');
    await expect(input).toHaveValue('');
  });

  test('触摸设备不显示快捷键提示，侧栏不出现价格行为入口', async ({ browser }) => {
    const context = await browser.newContext({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 800 } });
    const page = await context.newPage();
    await openWorkspace(page);
    expect(await page.locator('.workspace-header .workspace-search kbd').evaluate(element => getComputedStyle(element).display)).toBe('none');
    await expect(page.locator('.workspace-nav').getByRole('link', { name: '价格行为' })).toHaveCount(0);
    await context.close();
  });

  test('手机宽度下输入框 16px、目标 44px，Enter 换行由按钮发送', async ({ browser }) => {
    const context = await browser.newContext({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 800 } });
    const page = await context.newPage();
    const runs = [];
    page.on('request', request => { if (request.url().endsWith('/api/research/run')) runs.push(request); });
    await mockPreviewAccount(page);
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未配置此接口。' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
    await mockResearch(page);
    await openWorkspace(page, '/');
    await page.getByRole('button', { name: '研究', exact: true }).click();
    await expect(page.getByRole('dialog', { name: '研究' }).getByRole('button', { name: '最近研究' })).toHaveCount(0);
    const box = async locator => locator.evaluate(element => { const { width, height } = element.getBoundingClientRect(); return { width, height, font: getComputedStyle(element).fontSize }; });
    const field = page.getByRole('textbox', { name: '研究问题', exact: true });
    expect((await box(field)).font).toBe('16px');
    expect((await box(page.getByRole('textbox', { name: '股票代码（可选）' }))).font).toBe('16px');
    // Measure after the sheet's entrance transition settles.
    await expect.poll(async () => (await box(page.getByRole('dialog', { name: '研究' }).getByRole('button', { name: '关闭', exact: true }))).height).toBeGreaterThanOrEqual(44);
    await page.getByRole('dialog', { name: '研究' }).getByRole('button', { name: '关闭', exact: true }).click();
    await page.getByRole('button', { name: '研究', exact: true }).click();
    await field.fill('第一行');
    await field.press('Enter');
    await field.type('第二行');
    expect(await field.inputValue()).toBe('第一行\n第二行');
    expect(runs).toHaveLength(0);
    await page.getByRole('button', { name: '开始研究', exact: true }).tap();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    expect(runs).toHaveLength(1);
    await context.close();
  });

  test('深色模式覆盖研究内容与券商弹窗并保存偏好', async ({ page }) => {
    await openWorkspace(page);
    expect((await surfaceBrightness(page.locator('.research-workspace'))).brightness).toBeGreaterThan(220);
    const lightBackground = await page.locator('.workspace-shell').evaluate(element => getComputedStyle(element).backgroundColor);
    await page.getByRole('button', { name: '切换深色模式' }).click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    const darkBackground = await page.locator('.workspace-shell').evaluate(element => getComputedStyle(element).backgroundColor);
    expect(darkBackground).not.toBe(lightBackground);
    expect(await page.evaluate(() => localStorage.getItem('ab-theme-v2'))).toBe('dark');
    await expectDarkSurface(page.locator('.research-workspace'));
    await expectDarkSurface(page.locator('.rw-composer'));
    await captureWorkspace(page, '/tmp/kairo-dark.png');
    await page.getByRole('link', { name: '连接中心', exact: true }).click();
    await expectDarkSurface(page.locator('.research-workspace'));
    await page.getByRole('button', { name: '查看 Webull 接入方案', exact: true }).click();
    await expectDarkSurface(page.getByRole('dialog', { name: 'Webull 接入方案', exact: true }));
    await captureWorkspace(page, '/tmp/kairo-dark-broker.png');
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: '切换浅色模式' }).click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    expect((await surfaceBrightness(page.locator('.research-workspace'))).brightness).toBeGreaterThan(220);
  });

  test('窄于导航条时顶栏显示每个路由的页面名称，包括不在导航里的价格行为', async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 1000 });
    for (const [path, title] of [['/research', '市场研究'], ['/', '市场'], ['/disclosures', '研究观察'], ['/desk', '交易台'], ['/journal', '交易复盘'], ['/connections', '连接中心'], ['/methods/price-action', '价格行为'], ['/portfolio', '交易台']]) {
      await openWorkspace(page, path);
      // The brand already names home, so `/` shows no page name.
      if (path === '/') {
        await expect(page.locator('.workspace-title')).toHaveCount(0);
        continue;
      }
      await expect(page.locator('.workspace-header .workspace-title'), path).toHaveText(title);
    }
    await openWorkspace(page, '/methods/price-action');
    const home = page.locator('.workspace-header').getByRole('link', { name: 'KairoTrade 首页', exact: true });
    await home.focus();
    await expect(home).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(`${BASE}/`);
    await expect(page.locator('.workspace-header').getByRole('region', { name: '行情跑马灯' })).toBeVisible();
  });

  test('触摸设备上顶栏首页链接至少 44px', async ({ browser }) => {
    const context = await browser.newContext({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 800 } });
    const page = await context.newPage();
    await openWorkspace(page, '/connections');
    const box = await page.locator('.workspace-header').getByRole('link', { name: 'KairoTrade 首页', exact: true }).boundingBox();
    expect(box.width).toBeGreaterThanOrEqual(44);
    expect(box.height).toBeGreaterThanOrEqual(44);
    await context.close();
  });

  test('图表、市场和日志页面可打开，旧组合链接转向图表且设置正常关闭', async ({ page }) => {
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.setViewportSize({ width: 1440, height: 1000 });
    for (const [path, selector] of [['/desk', '.chart-studio'], ['/', '.market-home'], ['/portfolio', '.chart-studio'], ['/journal', '.journal-page']]) {
      await openWorkspace(page, path);
      await expect(page.locator(selector)).toBeVisible();
      if (path === '/portfolio') await expect(page).toHaveURL(`${BASE}/desk`);
      await expect(page.getByRole('link', { name: '我的组合', exact: true })).toHaveCount(0);
      expect(errors, `runtime errors on ${path}`).toEqual([]);
    }
    const settings = page.getByRole('button', { name: '设置', exact: true });
    await settings.click();
    const dialog = page.getByRole('dialog', { name: '设置', exact: true });
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(settings).toBeFocused();
    expect(errors).toEqual([]);
  });

  for (const width of [320, 375, 414, 768]) {
    test(`${width}px 下研究与连接页面没有横向溢出`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await openWorkspace(page);
      for (const [path, title] of [['/research', '研究'], ['/connections', '连接中心']]) {
        if (path !== '/research') {
          const menu = page.locator('.workspace-tabbar').getByRole('button', { name: '更多', exact: true });
          if (await menu.isVisible()) await menu.click();
          await page.getByRole('complementary', { name: '主导航' }).getByRole('link', { name: '连接中心' }).click();
        }
        await expect(path === '/research' ? page.getByRole('heading', { level: 2, name: title, exact: true }) : page.getByRole('heading', { level: 1 })).toContainText(title);
        const dimensions = await page.evaluate(() => ({ content: document.documentElement.scrollWidth, viewport: innerWidth, documentHeight: document.documentElement.scrollHeight, viewportHeight: innerHeight }));
        expect(dimensions.content, `${path} at ${width}px`).toBeLessThanOrEqual(dimensions.viewport + 1);
        expect(dimensions.documentHeight, `document height for ${path} at ${width}px`).toBeLessThanOrEqual(dimensions.viewportHeight + 1);
        if (path === '/research') {
          const content = page.locator('.workspace-content');
          const hasScroll = await content.evaluate(element => element.scrollHeight > element.clientHeight);
          if (hasScroll) {
            await page.mouse.move(Math.floor(width / 2), 750);
            await page.mouse.wheel(0, 2000);
            await expect.poll(() => content.evaluate(element => element.scrollTop)).toBeGreaterThan(0);
          }
          await expect(page.locator('.rw-home-solo .rw-composer')).toBeVisible();
        }
      }
    });
  }
  test('结构图随SSE返回并随本地历史恢复，依据默认折叠', async ({ page }) => {
    const bars = Array.from({length: 24}, (_, index) => ({t: 1790000000 + index * 86400, open: 100 + index, high: 102 + index, low: 99 + index, close: 101 + index, volume: 100}));
    const chart = {version:1,type:'ohlc',symbol:'NVDA',interval:'1d',bars,levels:[],scale:{x:'time',y:'linear',startTime:bars[0].t,endTime:bars[23].t,minPrice:99,maxPrice:125},provisional:true,provenance:{id:'yahoo',label:'测试行情',asOf:'2026-10-16T20:00:00.000Z',fetchedAt:'2026-10-17T12:00:00.000Z',delayed:true,verified:true}};
    await mockResearch(page, sse([{chart}, {text:'## 数据状态\n测试快照。\n\n## 结构判断\n测试结构依据。\n\n## 关键位置\n| 价位 | 性质 |\n| --- | --- |\n| 105 | 支撑 |\n| 120 | 阻力 |\n\n## 当前结论\n测试判断：等待确认。\n\n## 确认条件\n测试后续确认条件。'}]));
    await openWorkspace(page);
    await page.getByRole('textbox', {name: '研究问题', exact: true }).fill('分析 NVDA 价格结构');
    await page.getByRole('button', {name:'开始研究',exact:true}).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.locator('.analysis-chart .ac-candle')).toHaveCount(24);
    await expect(page.locator('.rw-analysis-tools').getByRole('button', {name:'期权推演',exact:true})).toBeVisible();
    await expect(page.locator('.analysis-chart .ac-meta')).toContainText('延迟');
    await expect(page.locator('.rw-answer-evidence')).not.toHaveAttribute('open','');
    await expect(page.locator('.rw-answer-sections > section').first()).toContainText('当前结论');
    expect(await page.locator('.analysis-chart').evaluate(element => element.getBoundingClientRect().top)).toBeLessThan(await page.locator('.rw-answer-sections').evaluate(element => element.getBoundingClientRect().top));
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('kairo-research-history-v1:preview'))[0]?.chart?.bars.length)).toBe(24);
    await page.reload();
    await historyTrigger(page).click();
    const dialog = page.getByRole('dialog', {name:'最近研究',exact:true});
    await dialog.getByRole('button', {name:/分析 NVDA 价格结构/}).first().click();
    await expect(dialog).toHaveCount(0);
    await expect(page.locator('.analysis-chart .ac-candle')).toHaveCount(24);
    await page.screenshot({path:'/tmp/kairo-analysis-structured.png',fullPage:true});
  });

  test('期权推演只在带标的图表的完整回答下出现，无标的回答和生成中都没有', async ({ page }) => {
    const bars = Array.from({length: 24}, (_, index) => ({t: 1790000000 + index * 86400, open: 100 + index, high: 102 + index, low: 99 + index, close: 101 + index, volume: 100}));
    const chart = {version:1,type:'ohlc',symbol:'NVDA',interval:'1d',bars,levels:[],scale:{x:'time',y:'linear',startTime:bars[0].t,endTime:bars[23].t,minPrice:99,maxPrice:125},provisional:true,provenance:{id:'yahoo',label:'测试行情',asOf:'2026-10-16T20:00:00.000Z',fetchedAt:'2026-10-17T12:00:00.000Z',delayed:true,verified:true}};
    const tool = page.locator('.rw-analysis-tools').getByRole('button', {name:'期权推演',exact:true});
    await mockResearch(page, sse([{text:'当前美股市场的主要驱动因素。'}, {phase:'complete'}]));
    await openWorkspace(page);
    await page.getByRole('textbox', {name: '研究问题', exact: true }).fill('梳理市场驱动因素');
    await page.getByRole('button', {name:'开始研究',exact:true}).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(tool).toHaveCount(0);
    await page.unroute('**/api/research/run');
    await splitResearchStream(page);
    await mockResearch(page, sse([{chart}, ...Array.from({length:60}, () => ({text:'NVDA 的价格结构需要结合成交量验证。'})), {phase:'complete'}]));
    await page.goto(`${BASE}/research`);
    await page.getByRole('textbox', {name: '研究问题', exact: true }).fill('分析 NVDA 价格结构');
    await page.getByRole('button', {name:'开始研究',exact:true}).click();
    await expect(page.locator('.analysis-chart .ac-candle')).toHaveCount(24);
    await expect(page.locator('.rw-stream-cursor')).toBeVisible();
    await expect(tool).toHaveCount(0);
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成', {timeout: 15000});
    await expect(tool).toBeVisible();
  });

  test('研究进行中历史记录不可打开，并就地说明禁用原因', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('kairo-research-history-v1:preview', JSON.stringify([
      { id: 'kept', question: '保留的旧研究', answer: '已有结论', sources: [], createdAt: '2026-10-17T12:00:00.000Z' },
    ])));
    let release;
    const held = new Promise(resolve => { release = resolve; });
    await page.route('**/api/research/run', async route => {
      await held;
      await route.fulfill({ contentType: 'text/event-stream', body: sse(answerEvents) }).catch(() => {});
    });
    await openWorkspace(page);
    try {
      await page.locator('#research-question').fill('核对市场证据');
      const requested = page.waitForRequest('**/api/research/run');
      await page.getByRole('button', { name: '开始研究', exact: true }).click();
      await requested;
      await historyTrigger(page).click();
      const record = page.getByRole('dialog', { name: '最近研究', exact: true }).getByRole('button', { name: /^保留的旧研究/ });
      await expect(record).toHaveCount(1);
      await expect(record).toBeDisabled();
      await expect(record).toHaveAttribute('title', '研究进行中');
      await expect(record).toHaveAttribute('aria-describedby', 'rw-running-reason');
      await expect(record).toHaveAccessibleDescription('研究进行中');
      release();
      await expect(record).toBeEnabled();
    } finally {
      release();
    }
  });

  test('最近研究使用弹窗，Escape关闭后恢复焦点且首页不移位', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('kairo-research-history-v1:preview', JSON.stringify([{ id: 'saved', question: '研究已有市场证据', answer: '测试结论', sources: [], createdAt: '2026-10-17T12:00:00.000Z' }])));
    await openWorkspace(page);
    const heading = page.getByRole('heading',{level:1});
    const before = await heading.boundingBox();
    const trigger = historyTrigger(page);
    await trigger.click();
    await expect(page.getByRole('dialog',{name:'最近研究',exact:true})).toBeVisible();
    const after = await heading.boundingBox();
    expect(after.y).toBe(before.y);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog',{name:'最近研究',exact:true})).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });

  test('删除最近研究可撤销并回到原位置，存储写入失败时说明结果只留在当前页面', async ({ page }) => {
    const entry = (id, question) => ({ id, question, answer: `${question}的结论`, sources: [], createdAt: '2026-10-17T12:00:00.000Z' });
    await page.addInitScript(history => { localStorage.setItem('kairo-research-history-v1:preview', JSON.stringify(history)); },
      [entry('a', '第一条研究'), entry('b', '第二条研究'), entry('c', '第三条研究')]);
    await openWorkspace(page);
    await historyTrigger(page).first().click();
    const dialog = page.getByRole('dialog', { name: '最近研究', exact: true });
    const rows = dialog.locator('.rw-history-row');
    await dialog.getByRole('button', { name: '删除研究：第二条研究' }).click();
    await expect(rows).toHaveCount(2);
    await dialog.getByRole('button', { name: '撤销', exact: true }).click();
    await expect(rows).toHaveCount(3);
    await expect(rows.nth(1)).toContainText('第二条研究');
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('kairo-research-history-v1:preview')).map(item => item.id))).toEqual(['a', 'b', 'c']);
    await page.keyboard.press('Escape');
    await page.evaluate(() => {
      const original = Storage.prototype.setItem;
      Storage.prototype.setItem = function (key, value) {
        if (String(key).startsWith('kairo-research-history')) throw new DOMException('full', 'QuotaExceededError');
        return original.call(this, key, value);
      };
    });
    await mockResearch(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究已有市场证据');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.getByRole('alert').filter({ hasText: '记录仅保留到关闭页面' })).toBeVisible();
  });

  test('已保存的结果写入 ?r= 并可刷新、后退、前进恢复，未保存的结果和失效 id 保持 /research', async ({ page }) => {
    await mockResearch(page);
    await openWorkspace(page, '/research?utm=1');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究已有市场证据');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page).toHaveURL(/\/research\?utm=1&r=[0-9a-f-]{36}$/);
    const saved = page.url();
    await page.reload();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('研究已有市场证据');
    await expect(page.locator('.rw-answer-text')).toContainText('NVDA 的价格结构');
    await page.goBack();
    await expect(page).toHaveURL(`${BASE}/research?utm=1`);
    await expect(page.getByRole('heading', { level: 2, name: '研究', exact: true })).toBeVisible();
    await page.goForward();
    await expect(page).toHaveURL(saved);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('研究已有市场证据');
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/research?utm=1`);
    await page.getByRole('button', { name: '全部记录', exact: true }).or(page.getByRole('button', { name: /^最近研究/ })).first().click();
    await page.getByRole('dialog', { name: '最近研究', exact: true }).getByRole('button', { name: /研究已有市场证据/ }).first().click();
    await expect(page).toHaveURL(saved);
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('我的持仓有什么风险');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page).toHaveURL(`${BASE}/research?utm=1`);
    await page.goto(`${BASE}/research?r=missing-id&utm=1`);
    await expect(page).toHaveURL(`${BASE}/research?utm=1`);
    await expect(page.getByRole('heading', { level: 2, name: '研究', exact: true })).toBeVisible();
  });

  test('首页不再显示研究起点与角色入口', async ({ page }) => {
    await openWorkspace(page, '/');
    await expect(page.locator('.rw-starters, .rw-agent-card, a[href="/agents"]')).toHaveCount(0);
    await expect(page.locator('.rw-categories, .rw-quick-prompts, .rw-home-calendar, .rw-home-news')).toHaveCount(0);
  });

  test('首页五个断点无横向溢出且桌面首屏至少六行', async ({ page }) => {
    for (const theme of ['light', 'dark']) {
      for (const width of [320, 375, 414, 768, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        await openWorkspace(page, '/');
        if (theme === 'dark') await page.getByRole('button', { name: '切换深色模式' }).click();
        await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(1);
        if (width === 1440) {
          await expect.poll(() => page.locator('.rw-market-table tbody tr').evaluateAll(rows => rows.filter(row => row.getBoundingClientRect().bottom <= innerHeight + 1).length)).toBeGreaterThanOrEqual(6);
        }
      }
    }
  });

  test('首页以行情表为主，主栏与右侧研究保持原有布局', async ({ page }) => {
    const calls = [];
    for (const pattern of ['**/api/research/run', '**/api/chat']) {
      await page.route(pattern, route => { calls.push(route.request().url()); return route.abort(); });
    }
    await page.setViewportSize({ width: 1440, height: 900 });
    await openWorkspace(page, '/');
    await expect(page.locator('.rw-market-table tbody tr')).toHaveCount(6);
    await expect(page.locator('.rw-home.mh-grid')).toBeVisible();
    const geometry = await page.evaluate(() => ({
      main: document.querySelector('.mh-main').getBoundingClientRect(),
      rail: document.querySelector('.mh-rail').getBoundingClientRect(),
      visibleRows: [...document.querySelectorAll('.rw-market-table tbody tr')].filter(row => row.getBoundingClientRect().bottom <= innerHeight + 1).length,
    }));
    expect(geometry.main.right).toBeLessThanOrEqual(geometry.rail.left);
    expect(geometry.rail.width).toBeCloseTo(400, 1);
    expect(geometry.visibleRows).toBeGreaterThanOrEqual(6);
    expect(calls).toEqual([]);
  });

  test('移动端研究抽屉锁定焦点并支持 Escape 关闭', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await openWorkspace(page, '/');
    await page.getByRole('button', { name: '研究', exact: true }).click();
    const sheet = page.getByRole('dialog', { name: '研究' });
    await expect(sheet).toHaveAttribute('aria-modal', 'true');
    await expect(sheet.getByRole('textbox', { name: '研究问题', exact: true })).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    expect(await page.evaluate(() => document.activeElement.closest('dialog[open]') !== null)).toBe(true);
    const researcher = sheet.getByRole('combobox', { name: /研究连接/ });
    await researcher.click();
    await expect(page.getByRole('listbox')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await expect(sheet).toBeVisible();
    await expect(researcher).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(sheet).toHaveCount(0);
    await expect(page.getByRole('button', { name: '研究', exact: true })).toBeFocused();
  });

  test('首页只保留行情与研究，日历和速递不再请求或显示', async ({ page }) => {
    await openWorkspace(page);
    await expect(page.locator('.rw-home-calendar, .news-flash-compact')).toHaveCount(0);
    await expect(page.getByRole('region', { name: '最近研究' })).toHaveCount(0);
  });

  test('首页分类使用现有行情字段，期货与板块可进入交易台', async ({ page }) => {
    await page.route('**/api/quotes*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols')?.split(',') || [];
      const quotes = Object.fromEntries(symbols.map(symbol => [symbol, { price: 100, prevClose: 99, changePct: 100 / 99 - 1 }]));
      return route.fulfill({ json: { quotes, pending: [] } });
    });
    await page.route('**/api/spark*', route => route.fulfill({ json: {} }));
    await page.route('**/api/market-heatmap*', route => route.fulfill({ json: {
      market: 'us', sectors: [{ id: 'technology', ticker: 'XLK', label: '科技', labelEn: 'Technology', price: 210, previousClose: 200, changePct: 5, status: 'ready' }],
    } }));
    await openWorkspace(page, '/');
    const table = page.locator('.rw-market-table');
    await expect(table.locator('thead th')).toHaveText(['代码 / 名称', '走势', '最新', '涨跌', '涨跌幅']);
    await page.getByRole('group', { name: '行情分类' }).getByRole('button', { name: '期货', exact: true }).click();
    await expect(table.locator('tbody tr')).toHaveCount(4);
    await expect(table.locator('tbody tr').first()).toContainText('100.00');
    await expect(table.locator('tbody tr').first().getByRole('link')).toHaveAttribute('href', '/desk?symbol=CME_MINI%3AMES1!');
    await page.getByRole('group', { name: '行情分类' }).getByRole('button', { name: '板块', exact: true }).click();
    await expect(table.locator('tbody tr')).toHaveCount(1);
    await expect(table.locator('tbody tr').first()).toContainText('科技');
    await expect(table.locator('tbody tr').first().getByRole('link')).toHaveAttribute('href', '/desk?symbol=XLK');
  });

  test('首页板块行用线条图标替代代码字母，其他 ETF 仍显示字母', async ({ page }) => {
    const sectors = [['technology', 'XLK', '科技', 'Technology'], ['financials', 'XLF', '金融', 'Financials'], ['healthcare', 'XLV', '医疗保健', 'Health Care'], ['consumer-discretionary', 'XLY', '可选消费', 'Consumer Discretionary'], ['consumer-staples', 'XLP', '必需消费', 'Consumer Staples'], ['energy', 'XLE', '能源', 'Energy'], ['industrials', 'XLI', '工业', 'Industrials'], ['materials', 'XLB', '原材料', 'Materials'], ['utilities', 'XLU', '公用事业', 'Utilities'], ['real-estate', 'XLRE', '房地产', 'Real Estate'], ['communication-services', 'XLC', '通信服务', 'Communication Services']];
    await page.route('**/api/quotes*', route => route.fulfill({ json: { quotes: {}, pending: [] } }));
    await page.route('**/api/spark*', route => route.fulfill({ json: {} }));
    await page.route('**/api/market-heatmap*', route => route.fulfill({ json: {
      market: 'us', sectors: sectors.map(([id, ticker, label, labelEn]) => ({ id, ticker, label, labelEn, price: 210, previousClose: 200, changePct: 5, status: 'ready' })),
    } }));
    await openWorkspace(page, '/');
    const table = page.locator('.rw-market-table');
    const spy = table.locator('tbody tr').filter({ hasText: 'SPY' }).first().locator('.rw-market-badge');
    await expect(spy).toHaveText('SPY');
    await expect(spy.locator('svg')).toHaveCount(0);
    await page.getByRole('group', { name: '行情分类' }).getByRole('button', { name: '板块', exact: true }).click();
    await expect(table.locator('tbody tr')).toHaveCount(11);
    for (const [, , label] of sectors) {
      const badge = table.locator('tbody tr').filter({ hasText: label }).locator('.rw-market-badge');
      await expect(badge.locator('svg')).toHaveCount(1);
      await expect(badge).toHaveText('');
    }
  });

  test('首页每行折线、数值和跑马灯使用相同的日内涨跌方向', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const fixtures = {
      SPY: { close: [95, 99.48], previousClose: 100, quote: { price: 105, prevClose: 100, changePct: 5 }, last: '99.48', pct: '-0.52%' },
      QQQ: { close: [105, 102], previousClose: 100, quote: { price: 95, prevClose: 100, changePct: -5 }, last: '102.00', pct: '+2.00%' },
      DIA: { close: [98, 100], previousClose: 100, quote: { price: 95, prevClose: 100, changePct: -5 }, last: '100.00', pct: '0.00%' },
      IWM: { close: [105, 110], quote: { price: 99, prevClose: 100, changePct: 99 }, last: '99.00', pct: '-1.00%' },
      VTI: { close: [95, 105], previousClose: 100, quote: { price: 90, prevClose: 100, changePct: -10 }, last: '105.00', pct: '+5.00%' },
      RSP: { close: [105, 95], previousClose: 100, quote: { price: 110, prevClose: 100, changePct: 10 }, last: '95.00', pct: '-5.00%' },
    };
    await page.route('**/api/spark?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      return route.fulfill({ json: Object.fromEntries(symbols.filter(symbol => fixtures[symbol]).map(symbol => [symbol, {
        timestamp: [1_790_000_000, 1_790_000_900], close: fixtures[symbol].close,
        ...(fixtures[symbol].previousClose === undefined ? {} : { previousClose: fixtures[symbol].previousClose }),
      }])) });
    });
    await page.route('**/api/quotes?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter(symbol => fixtures[symbol]).map(symbol => [symbol, fixtures[symbol].quote])) } });
    });
    await openWorkspace(page, '/');
    const table = page.locator('.rw-market-table');
    await expect(table.getByRole('heading', { name: '行情', exact: true })).toBeVisible();
    await expect(page.locator('.workspace-breadcrumb')).toHaveCount(0);
    for (const theme of ['light', 'dark']) {
      if (theme === 'dark') await page.getByRole('button', { name: '切换深色模式' }).click();
      for (const [symbol, fixture] of Object.entries(fixtures)) {
        const row = table.locator('tbody tr').filter({ has: page.getByRole('link').filter({ has: page.locator('strong', { hasText: new RegExp(`^${symbol}$`) }) }) });
        await expect(row.locator('td').nth(2)).toHaveText(fixture.last);
        const percent = row.locator('td').nth(4);
        await expect(percent).toHaveText(fixture.pct);
        const displayed = await percent.innerText();
        const expected = displayed.startsWith('-') ? 'is-down' : displayed.startsWith('+') ? 'is-up' : 'is-flat';
        await expect(row.locator('svg.market-sparkline')).toHaveClass(new RegExp(`\\b${expected}\\b`));
        await expect(row.locator('td').nth(3)).toHaveClass(new RegExp(`\\b${expected}\\b`));
        await expect(percent).toHaveClass(new RegExp(`\\b${expected}\\b`));
        const colors = await row.evaluate(element => ({
          stroke: getComputedStyle(element.querySelector('polyline')).stroke,
          percentage: getComputedStyle(element.querySelector('td:last-child')).color,
        }));
        expect(colors.stroke, `${symbol} ${theme} spark and displayed percentage`).toBe(colors.percentage);
        const tape = page.locator('.ticker-tape-cycle').first().locator(`[data-symbol="${symbol}"] .ticker-tape-change`);
        if (await tape.count()) {
          await expect(tape).toHaveClass(new RegExp(`\\b${expected}\\b`));
          await expect(tape).toHaveText(fixture.pct.replace('-', '−'));
        }
      }
      if (process.env.KAIRO_HOME_SHOTS) await page.screenshot({
        path: `${process.env.KAIRO_HOME_SHOTS}/home-1440-review${theme === 'dark' ? '-dark' : ''}.png`,
        fullPage: true, animations: 'disabled',
      });
    }
  });

  test('首页五分钟折线按实际像素绘制且完整保留 78 个点', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.route('**/api/spark?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      return route.fulfill({ json: Object.fromEntries(symbols.map((symbol, row) => [symbol, {
        interval: '5m',
        timestamp: Array.from({ length: 78 }, (_, i) => 1_790_000_000 + i * 300),
        close: Array.from({ length: 78 }, (_, i) => 100 + Math.sin(i / 9 + row) * 0.4 + i * (row % 2 ? -0.012 : 0.012)),
        previousClose: 100,
      }])) });
    });
    await openWorkspace(page, '/');
    const sparks = page.locator('.rw-market-spark svg');
    await expect(sparks).toHaveCount(6);
    for (const spark of await sparks.all()) {
      await expect(spark).toHaveAttribute('width', '64');
      await expect(spark).toHaveAttribute('height', '24');
      await expect(spark).toHaveAttribute('viewBox', '0 0 64 24');
      expect(await spark.getAttribute('preserveAspectRatio')).toBeNull();
      await expect(spark).toHaveCSS('width', '64px');
      await expect(spark).toHaveCSS('height', '24px');
      const line = spark.locator('polyline');
      await expect(line).toHaveAttribute('stroke-width', '1.25');
      await expect(line).toHaveAttribute('vector-effect', 'non-scaling-stroke');
      const geometry = await spark.evaluate(svg => ({
        xScale: svg.getScreenCTM().a, yScale: svg.getScreenCTM().d,
        points: [...svg.querySelector('polyline').points].map(point => [point.x, point.y]),
      }));
      expect(geometry.xScale).toBe(1);
      expect(geometry.yScale).toBe(1);
      expect(geometry.points).toHaveLength(78);
      expect(geometry.points[0][0]).toBe(1);
      expect(geometry.points.at(-1)[0]).toBe(63);
    }
    if (process.env.KAIRO_SPARK_SHOT) await page.screenshot({
      path: process.env.KAIRO_SPARK_SHOT, fullPage: true, animations: 'disabled',
    });
    await page.setViewportSize({ width: 375, height: 812 });
    // The 市场 page's phone layout narrows the spark column to 56px.
    await expect(sparks.first()).toHaveCSS('width', '56px');
    await expect(sparks.first()).toHaveCSS('height', '24px');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });

  test('首页行情表与跑马灯每轮共享一次盘中批量请求', async ({ page }) => {
    await page.clock.install({ time: new Date('2026-10-24T18:00:00Z') });
    await page.addInitScript(() => localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['NASDAQ:AAPL'])));
    const sparks = [];
    const quotes = [];
    await page.route('**/api/spark?*', route => {
      const params = new URL(route.request().url()).searchParams;
      const symbols = params.get('symbols').split(',');
      sparks.push({ range: params.get('range'), symbols });
      const data = Object.fromEntries(symbols.map(symbol => [symbol, {
        timestamp: [1_790_000_000, 1_790_000_900], close: [99, 100], previousClose: 99,
      }]));
      return route.fulfill({ json: data });
    });
    await page.route('**/api/quotes?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      quotes.push(symbols);
      return route.fulfill({ json: { quotes: Object.fromEntries(symbols.map(symbol => [symbol, { price: 98, prevClose: 97, changePct: 1 }])) } });
    });
    await openWorkspace(page, '/');
    await expect(page.locator('.rw-market-table tbody tr').first()).toContainText('100.00');
    await expect(page.locator('.rw-market-spark svg').first()).toHaveCSS('width', '64px');
    await expect(page.locator('.rw-market-spark svg').first()).toHaveCSS('height', '24px');
    await expect(page.locator('.ticker-tape-cycle').first().locator('[data-symbol="AAPL"]')).toContainText('1.01%');
    const firstSparkCount = sparks.filter(request => request.range === '1d').length;
    const firstQuoteCount = quotes.length;
    await page.clock.fastForward(150_000);
    await expect.poll(() => sparks.filter(request => request.range === '1d').length).toBe(firstSparkCount + 1);
    expect(quotes).toHaveLength(firstQuoteCount);
    const refresh = sparks.filter(request => request.range === '1d').at(-1);
    expect(refresh.symbols).toContain('AAPL');
    expect(refresh.symbols).toContain('SPY');
    expect(refresh.symbols.length).toBeLessThanOrEqual(20);
  });

  test('请求携带 lang：研究、对话、翻译的请求体和能力读取的查询参数', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('ab-lang', 'en'));
    await mockAccount(page);
    const urls = [];
    await page.route('**/api/research/capabilities*', route => { urls.push(route.request().url()); return route.fulfill({ json: capabilities }); });
    await mockResearch(page);
    await openWorkspace(page);
    await expect.poll(() => urls.length).toBeGreaterThan(0);
    expect(new URL(urls[0]).searchParams.get('lang')).toBe('en');
    const request = page.waitForRequest('**/api/research/run');
    await page.getByRole('textbox', { name: 'Your research question' }).fill('Research the market');
    await page.getByRole('button', { name: 'Start research', exact: true }).click();
    expect((await request).postDataJSON()).toMatchObject({ lang: 'en' });
    const sent = [];
    await page.route('**/api/chat', route => { sent.push(route.request().postDataJSON()); return route.fulfill({ contentType: 'text/event-stream', body: sse([{ text: 'ok' }]) }); });
    await page.route('**/api/translate', route => { sent.push(route.request().postDataJSON()); return route.fulfill({ json: { text: 'x' } }); });
    await page.evaluate(async () => {
      const api = await import('/src/lib/api.ts');
      await api.streamChatAPI({ messages: [{ role: 'user', content: 'hi' }] }, () => {});
      await api.translate('hello', 'zh');
    });
    expect(sent).toHaveLength(2);
    expect(sent[0]).toMatchObject({ lang: 'en', messages: [{ role: 'user', content: 'hi' }] });
    expect(sent[1]).toEqual({ text: 'hello', target: 'zh', lang: 'en' });
  });

  test('没有对应文案的错误码显示服务端 error 原文，已知的模型错误码仍用界面语言文案', async ({ page }) => {
    await mockAccount(page);
    // Response envelopes from internal/ai/research.go for body lang "en".
    const failures = [
      [503, 'ACCOUNTING_PENDING', 'Credits are being reconciled. Please do not repeat the request.', 'Credits are being reconciled. Please do not repeat the request.'],
      [504, 'RESEARCH_TIMEOUT', 'Research timed out. Please try again later or narrow your question.', 'Research timed out. Please try again later or narrow your question.'],
      [503, 'CREDITS_UNAVAILABLE', 'Credits are temporarily unavailable. Please try again later.', 'Credits are temporarily unavailable. Please try again later.'],
      [503, 'MODEL_PROVIDER_BALANCE', 'Research is temporarily unavailable. Please try again later.', '研究服务暂时不可用，请稍后重试。'],
    ];
    for (const [status, code, error, shown] of failures) {
      await page.unroute('**/api/research/run').catch(() => {});
      await mockResearch(page, JSON.stringify({ error, code }), status);
      await openWorkspace(page);
      await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究市场');
      await page.getByRole('button', { name: '开始研究', exact: true }).click();
      await expect(page.getByRole('alert'), code).toContainText(shown);
    }
  });

  test('期权问题的结果会保存到最近研究，问到我的持仓的问题仍不保存', async ({ page }) => {
    await mockResearch(page);
    await openWorkspace(page, '/');
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究 MSFT 期权持仓量的变化');
    await page.getByRole('textbox', { name: '股票代码（可选）' }).fill('MSFT');
    await expect(page.getByRole('textbox', { name: '研究问题', exact: true })).toHaveValue(/持仓量/);
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.getByText('此结果未保存到最近研究')).toHaveCount(0);
    await page.getByRole('button', { name: '全部记录', exact: true }).or(page.getByRole('button', { name: /^最近研究/ })).first().click();
    const dialog = page.getByRole('dialog', { name: '最近研究', exact: true });
    await expect(dialog.locator('.rw-history-row')).toHaveCount(1);
    await expect(dialog.locator('.rw-history-row').first()).toContainText('持仓量');
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('我的持仓有什么风险');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.getByText('此结果未保存到最近研究')).toHaveCount(0);
    await page.getByRole('button', { name: '全部记录', exact: true }).or(page.getByRole('button', { name: /^最近研究/ })).first().click();
    await expect(page.getByRole('dialog', { name: '最近研究', exact: true }).locator('.rw-history-row')).toHaveCount(1);
  });

  test('参考网站显示为文字，站内方法链接可打开', async ({ page }) => {
    await mockResearch(page, sse([{source:{id:'pa',label:'价格行为方法',url:'/methods/price-action'}},{text:'[价格行为](/methods/price-action) [披露样本](https://www.quiverquant.com/insiders/) [期权参考](https://optionstrat.com/optimize)'}]));
    await openWorkspace(page);
    await page.getByRole('textbox',{name: '研究问题', exact: true }).fill('核验本地方法');
    await page.getByRole('button',{name:'开始研究',exact:true}).click();
    await expect(page.locator('.rw-answer-text').getByRole('link',{name:'价格行为',exact:true})).toHaveAttribute('href','/methods/price-action');
    await expect(page.locator('.rw-answer-text')).toContainText('披露样本');
    await expect(page.locator('.rw-answer-text').getByRole('link',{name:'披露样本',exact:true})).toHaveCount(0);
    await expect(page.locator('.rw-answer-text').getByRole('link',{name:'期权参考',exact:true})).toHaveCount(0);
    await expect(page.locator('.rw-sources')).toHaveCount(0);
  });

  test('首页研究快速完成后保留标的并写入历史', async ({ page }) => {
    await mockAccount(page);
    await page.addInitScript(() => {
      const history = [0, 1].map(index => ({ id: `interest-${index}`, symbol: 'AAPL', question: '公开事实核对', answer: '已核对', sources: [], createdAt: new Date(Date.now() - index * 86400000).toISOString() }));
      localStorage.setItem('kairo-research-history-v1:user-fixture-account', JSON.stringify(history));
    });
    await page.route('**/src/lib/supabaseHelpers.ts*', route => route.fulfill({ contentType: 'application/javascript', body: `
      export async function loadUserWatchlist(){return{favorites:new Set(['NASDAQ:MSFT','NASDAQ:AAPL','not a ticker'])}};
      export async function loadUserSettings(){return{use_trade_notes:false}};
      export async function updateUserSettings(){};
      export async function syncWatchlistItem(){};
    ` }));
    const runs = [];
    await page.route('**/api/research/run', route => { runs.push(route.request().postDataJSON()); return route.fulfill({ contentType: 'text/event-stream', body: sse([{text:'已核对公开事实。'},{phase:'complete'}]) }); });
    await openWorkspace(page, '/');
    await page.locator('#research-symbol').fill('MSFT');
    await page.locator('#research-question').fill('研究 MSFT 期权持仓量的变化');
    expect(runs).toHaveLength(0);
    // A slow CPU lets the mocked run finish while the navigation to /research is pending; that run must not lose the navigation's follow state.
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: 3 });
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect.poll(() => runs.length).toBe(1);
    expect(runs[0]).toMatchObject({ symbol: 'MSFT' });
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: 1 });
    await expect(page).toHaveURL(/\/research\?r=/);
    await expect(page.locator('#research-symbol')).toHaveValue('MSFT');
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('kairo-research-history-v1:user-fixture-account'))[0].question)).toBe('研究 MSFT 期权持仓量的变化');
    await page.getByRole('button', { name: '新研究', exact: true }).click();
    // The question mentions 持仓量 (open interest), which is not account data, so the answer is saved and no confirm appears.
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
  });

  for (const [name, signedIn, favorites, path, pressed] of [
    ['登录且有自选时行情默认显示自选', true, ['NASDAQ:AAPL'], '/', '自选'],
    ['登录但自选为空时行情默认显示指数', true, [], '/', '指数'],
    ['访客即使有本地自选，行情也默认显示指数', false, ['NASDAQ:AAPL'], '/', '指数'],
    ['地址里的分类优先于默认的自选', true, ['NASDAQ:AAPL'], '/?market=futures', '期货'],
  ]) {
    test(name, async ({ page }) => {
      if (signedIn) {
        await mockAccount(page);
        await page.route('**/src/lib/supabaseHelpers.ts*', route => route.fulfill({ contentType: 'application/javascript', body: `
          export async function loadUserWatchlist(){return{favorites:new Set(${JSON.stringify(favorites)})}};
          export async function loadUserSettings(){return{use_trade_notes:false}};
          export async function updateUserSettings(){};
          export async function syncWatchlistItem(){};
        ` }));
      }
      await page.addInitScript(([owner, list]) => localStorage.setItem(`ab-watchlist-favs:${owner}`, JSON.stringify(list)), [signedIn ? 'user-fixture-account' : 'preview', favorites]);
      await openWorkspace(page, path);
      const group = page.getByRole('group', { name: '行情分类' });
      await expect(group.getByRole('button', { name: pressed, exact: true })).toHaveAttribute('aria-pressed', 'true');
      await expect(group.locator('[aria-pressed="true"]')).toHaveCount(1);
    });
  }

  test('研究自选按账户隔离，旧账户迟到的自选不能覆盖新账户', async ({ page }) => {
    await mockAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem('ab-watchlist-favs:user-fixture-account', JSON.stringify(['NASDAQ:MSFT']));
      localStorage.setItem('ab-watchlist-favs:user-B', JSON.stringify(['NASDAQ:TSLA']));
      localStorage.setItem('kairo-research-history-v1:user-fixture-account', JSON.stringify([{id:'private-A',agent:'technical',symbol:'MSFT',question:'核对事实',answer:'已核对',sources:[],createdAt:new Date().toISOString()}]));
    });
    await page.route('**/src/lib/supabaseHelpers.ts*', route => route.fulfill({ contentType: 'application/javascript', body: `
      export function loadUserWatchlist(){return sessionStorage.getItem('kairo-private-owner')==='user-fixture-account'?new Promise(resolve=>{window.__releaseInterestA=()=>resolve({favorites:new Set(['NASDAQ:NVDA'])})}):Promise.resolve({favorites:new Set()})};
      export async function loadUserSettings(){return{use_trade_notes:false}};
      export async function updateUserSettings(){};
      export async function syncWatchlistItem(){};
    ` }));
    await openWorkspace(page, '/');
    await expect.poll(() => page.evaluate(() => typeof window.__releaseInterestA)).toBe('function');
    await page.evaluate(() => window.__switchAccount('B'));
    await mockResearch(page);
    const watchlist = async () => {
      await page.locator('#research-question').fill('核验市场变量');
      const request = page.waitForRequest('**/api/research/run');
      await page.getByRole('button', { name: '开始研究', exact: true }).click();
      const body = (await request).postDataJSON();
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      await page.getByRole('button', { name: '新研究', exact: true }).click();
      await expect(page.locator('#research-question')).toHaveValue('');
      return body.watchlist || [];
    };
    expect(await watchlist()).toEqual([]);
    await page.evaluate(() => window.__releaseInterestA());
    expect(await watchlist()).toEqual([]);
    await page.evaluate(() => {
      localStorage.setItem('ab-watchlist-favs:user-B', JSON.stringify(['NASDAQ:AMD']));
      window.dispatchEvent(new CustomEvent('kairo-watchlist-change',{detail:'ab-watchlist-favs:user-B'}));
    });
    expect(await watchlist()).toEqual(['AMD']);
    await page.evaluate(() => window.dispatchEvent(new CustomEvent('kairo-watchlist-change',{detail:'ab-watchlist-favs:user-fixture-account'})));
    expect(await watchlist()).toEqual(['AMD']);
  });

  test('自选离线时保留本账户缓存，坏数据不会进入研究请求', async ({ page }) => {
    await mockAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem('ab-watchlist-favs:user-fixture-account',JSON.stringify(['NASDAQ:TSLA',null,'<script>','CME_MINI:MES1!']));
      localStorage.setItem('kairo-research-history-v1:user-fixture-account',JSON.stringify([
        {id:'old',agent:'technical',symbol:'NVDA',question:'旧观察',answer:'旧结果',sources:[],createdAt:'2020-01-01'},
        {id:'invalid',agent:'technical',symbol:{ticker:'MSFT'},question:'无效观察',answer:'无效结果',sources:[],createdAt:new Date().toISOString()},
      ]));
    });
    await page.route('**/src/lib/supabaseHelpers.ts*', route => route.fulfill({ contentType:'application/javascript',body:`
      export async function loadUserWatchlist(){return{favorites:new Set(),error:true}};
      export async function loadUserSettings(){return{use_trade_notes:false}};
      export async function updateUserSettings(){};
      export async function syncWatchlistItem(){};
    `}));
    await page.setViewportSize({width:375,height:812});
    await page.emulateMedia({reducedMotion:'reduce'});
    await openWorkspace(page, '/');
    await page.getByRole('button',{name:'切换深色模式',exact:true}).click();
    await page.getByRole('button', { name: '研究', exact: true }).click();
    await mockResearch(page);
    await page.locator('#research-question').fill('核验市场变量');
    const request = page.waitForRequest('**/api/research/run');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    expect((await request).postDataJSON().watchlist).toEqual(['TSLA']);
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBe(375);
    await page.screenshot({path:'/tmp/kairo-personalized-eight-mobile.png',fullPage:true,animations:'disabled'});
    await page.setViewportSize({width:812,height:375});
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBe(812);
  });

  for (const mode of ['research', 'chat']) test(`${mode} 取消后自动核对释放额度，切换账号会清理延迟核对`, async ({ page }) => {
    await mockAccount(page);
    await page.clock.install();
    await page.addInitScript(() => {
      const original = window.fetch.bind(window);
      window.fetch = async (input, init) => {
        const response = await original(input, init);
        const url = typeof input === 'string' ? input : input.url;
        if (!/\/api\/(research\/run|chat)$/.test(url)) return response;
        return new Response(new ReadableStream({
          start(controller) {
            controller.enqueue(new TextEncoder().encode('data: {"phase":"analysis"}\n\n'));
            init.signal.addEventListener('abort', () => controller.error(new DOMException('Cancelled', 'AbortError')), { once: true });
          },
        }), { headers: { 'Content-Type': 'text/event-stream' } });
      };
    });
    let remaining = 10;
    let starts = 0;
    let reads = 0;
    await page.route('**/api/credits', route => {
      reads++;
      return route.fulfill({ json: {
        balance: 0, enabled: true, freeDeepseekRemaining: 200,
        freeQuestionsRemaining: route.request().headers().authorization === 'Bearer fixture-B-token' ? 10 : remaining,
        dailyFreeQuestionsLimit: 10,
      } });
    });
    await page.route(mode === 'research' ? '**/api/research/run' : '**/api/chat', route => {
      starts++;
      remaining--;
      return route.fulfill({ contentType: 'text/event-stream', body: '' });
    });
    await openWorkspace(page);
    await expect(page.locator('.credits-badge')).toHaveText('Basic 10/10');
    async function cancelRound() {
      const previous = starts;
      if (mode === 'research') {
        await page.getByRole('textbox', { name: /^(研究问题|新问题)$/ }).fill('取消额度验收');
        await page.getByRole('button', { name: '开始研究', exact: true }).click();
      } else {
        await page.evaluate(async () => {
          const { streamChatAPI } = await import('/src/lib/api.ts');
          const controller = new AbortController();
          window.__cancelMeteredTest = () => controller.abort();
          void streamChatAPI({ messages: [{ role: 'user', content: '取消额度验收' }] }, () => {}, controller.signal).catch(() => {});
        });
      }
      await expect.poll(() => starts).toBe(previous + 1);
      if (mode === 'research') await page.getByRole('button', { name: '停止研究', exact: true }).click();
      else await page.evaluate(() => window.__cancelMeteredTest());
      await expect(page.locator('.credits-badge')).toHaveText('Basic 9/10');
    }
    await cancelRound();
    remaining = 10;
    await page.clock.runFor(6500);
    await expect(page.locator('.credits-badge')).toHaveText('Basic 10/10');
    await cancelRound();
    await page.evaluate(() => window.__switchAccount('B'));
    await expect(page.locator('.credits-badge')).toHaveText('Basic 10/10');
    const readsAfterSwitch = reads;
    await page.clock.runFor(6500);
    expect(reads).toBe(readsAfterSwitch);
  });

  // A held research stream the test feeds by hand; window.__runAborted counts client aborts.
  async function holdResearchStream(page) {
    await page.addInitScript(() => {
      const original = window.fetch.bind(window);
      window.__runAborted = 0;
      window.fetch = async (input, init) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
        if (!url.includes('/api/research/run')) return original(input, init);
        const encoder = new TextEncoder();
        return new Response(new ReadableStream({
          start(controller) {
            window.__send = frames => controller.enqueue(encoder.encode(frames.map(frame => `data: ${typeof frame === 'string' ? frame : JSON.stringify(frame)}\n\n`).join('')));
            window.__end = () => controller.close();
            init.signal.addEventListener('abort', () => { window.__runAborted++; controller.error(new DOMException('Cancelled', 'AbortError')); }, { once: true });
          },
        }), { headers: { 'Content-Type': 'text/event-stream' } });
      };
    });
  }
  async function startHeldResearch(page) {
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('美股趋势背景');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect.poll(() => page.evaluate(() => typeof window.__send)).toBe('function');
    await page.evaluate(() => window.__send([{ phase: 'context' }, { text: '前半段。' }]));
    await expect(page.locator('.rw-answer-text')).toContainText('前半段。');
  }
  const sidebarLink = (page, name) => ({ click: async () => {
    if (name === '市场发现') return page.locator('.workspace-nav a[href="/"]').click();
    await page.keyboard.press('ControlOrMeta+k');
    await page.getByRole('dialog', { name: '搜索标的或页面' }).getByRole('option', { name, exact: true }).click();
  } });

  test('研究进行中打开别的页面不会中止，回到研究页继续接收并在完成时写入 ?r=', async ({ page }) => {
    await holdResearchStream(page);
    await openWorkspace(page);
    await startHeldResearch(page);
    await sidebarLink(page, '市场发现').click();
    await expect(page).toHaveURL(`${BASE}/`);
    await page.evaluate(() => window.__send([{ text: '中段。' }]));
    expect(await page.evaluate(() => window.__runAborted)).toBe(0);
    await sidebarLink(page, '市场研究').click();
    await expect(page.getByRole('button', { name: '停止研究', exact: true })).toBeVisible();
    await expect(page.locator('.rw-answer-text')).toContainText('前半段。中段。');
    await page.evaluate(() => { window.__send([{ text: '后半段。' }, { phase: 'complete' }, '[DONE]']); window.__end(); });
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.locator('.rw-answer-text')).toContainText('前半段。中段。后半段。');
    await expect(page).toHaveURL(/\/research\?r=/);
    expect(await page.evaluate(() => window.__runAborted)).toBe(0);
  });

  test('研究在别的页面时完成，答案保存到最近研究，回来能看到完整结果', async ({ page }) => {
    await holdResearchStream(page);
    await openWorkspace(page);
    await startHeldResearch(page);
    await sidebarLink(page, '交易复盘').click();
    await expect(page).toHaveURL(/\/journal$/);
    await page.evaluate(() => { window.__send([{ text: '离开时完成。' }, { phase: 'complete' }, '[DONE]']); window.__end(); });
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('kairo-research-history-v1:preview') || '[]').length)).toBe(1);
    await sidebarLink(page, '市场研究').click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.locator('.rw-answer-text')).toContainText('前半段。离开时完成。');
    expect(await page.evaluate(() => window.__runAborted)).toBe(0);
    await page.getByRole('button', { name: '最近研究 1', exact: true }).click();
    await expect(page.getByRole('dialog', { name: '最近研究', exact: true })).toContainText('美股趋势背景');
  });

  test('从其他页面点导航开启新研究，直接回到空白输入框', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await mockResearch(page);
    await openWorkspace(page);
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究美股市场驱动因素');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page).toHaveURL(/\/research\?r=/);
    await sidebarLink(page, '交易复盘').click();
    await expect(page).toHaveURL(/\/journal$/);
    await page.getByRole('button', { name: '开启新研究', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/research`);
    const question = page.getByRole('textbox', { name: '研究问题', exact: true });
    await expect(question).toHaveValue('');
    await expect(question).toBeFocused();
    await expect(page.locator('.rw-answer-head')).toHaveCount(0);
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
  });

  test('研究进行中从其他页面点开启新研究，先确认，取消后继续运行', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await holdResearchStream(page);
    await openWorkspace(page);
    await startHeldResearch(page);
    await sidebarLink(page, '交易复盘').click();
    await expect(page).toHaveURL(/\/journal$/);
    await page.getByRole('button', { name: '开启新研究', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/research`);
    const dialog = page.getByRole('alertdialog', { name: '开始新研究' });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: '继续查看' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(page.getByRole('button', { name: '停止研究', exact: true })).toBeVisible();
    expect(await page.evaluate(() => window.__runAborted)).toBe(0);
  });

  test('交易复盘页代码仍在加载时点开启新研究，也先回到研究页再确认', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 1000 });
    await holdResearchStream(page);
    // Hold the lazy journal module so the route transition is still pending when the button is clicked.
    let releaseJournal;
    const journalHeld = new Promise(resolve => { releaseJournal = resolve; });
    await page.route('**/src/components/JournalPage.tsx*', async route => { await journalHeld; await route.continue(); });
    await openWorkspace(page);
    await startHeldResearch(page);
    await sidebarLink(page, '交易复盘').click();
    await expect(page).toHaveURL(/\/journal$/);
    await page.getByRole('button', { name: '开启新研究', exact: true }).click();
    releaseJournal();
    await expect(page).toHaveURL(`${BASE}/research`);
    const dialog = page.getByRole('alertdialog', { name: '开始新研究' });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: '继续查看' }).click();
    await expect(page.getByRole('button', { name: '停止研究', exact: true })).toBeVisible();
    expect(await page.evaluate(() => window.__runAborted)).toBe(0);
  });

  test('点停止才会中止运行；切换账户即使不在研究页也会中止并清空', async ({ page }) => {
    await mockAccount(page);
    await holdResearchStream(page);
    await openWorkspace(page);
    await startHeldResearch(page);
    await page.getByRole('button', { name: '停止研究', exact: true }).click();
    await expect.poll(() => page.evaluate(() => window.__runAborted)).toBe(1);
    await expect(page.locator('.rw-answer-head')).toContainText('研究已停止');
    await page.getByRole('textbox', { name: '新问题', exact: true }).fill('第二个问题');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect.poll(() => page.evaluate(() => window.__runAborted)).toBe(1);
    await page.evaluate(() => window.__send([{ text: '第二次。' }]));
    await expect(page.locator('.rw-answer-text')).toContainText('第二次。');
    await sidebarLink(page, '市场发现').click();
    await expect(page).toHaveURL(`${BASE}/`);
    await page.evaluate(() => window.__switchAccount('B'));
    await expect.poll(() => page.evaluate(() => window.__runAborted)).toBe(2);
    await expect(page.locator('.workspace-account b')).toHaveText('B');
    await sidebarLink(page, '市场研究').click();
    await expect(page.locator('.rw-conversation')).toHaveCount(0);
    await expect(page.getByRole('heading', { level: 2, name: '研究', exact: true })).toBeVisible();
  });

  test('零余额仍展示每日十问，研究和聊天完成后刷新同一个剩余次数', async ({ page }) => {
    await mockAccount(page);
    let remaining = 10;
    let fail = false;
    await page.route('**/api/credits', route => route.fulfill({json:{balance:0,enabled:true,freeDeepseekRemaining:200,freeQuestionsRemaining:route.request().headers().authorization==='Bearer fixture-B-token'?10:remaining,dailyFreeQuestionsLimit:10}}));
    await page.route('**/api/research/run', route => {
      if (fail) return route.fulfill({status:503,json:{error:'模型暂不可用'}});
      remaining--;
      return route.fulfill({contentType:'text/event-stream',body:sse([{text:'测试完成。'},{phase:'complete'}])});
    });
    await page.route('**/api/chat', route => {
      remaining--;
      return route.fulfill({contentType:'text/event-stream',body:sse([{text:'聊天完成。'}])});
    });
    await openWorkspace(page);
    await expect(page.locator('.credits-badge')).toHaveText('Basic 10/10');
    await page.getByRole('textbox',{name: '研究问题', exact: true }).fill('梳理市场');
    await page.getByRole('button',{name:'开始研究',exact:true}).click();
    await expect(page.locator('.credits-badge')).toHaveText('Basic 9/10');
    await page.getByRole('button',{name:'新研究',exact:true}).click();
    fail = true;
    await page.getByRole('textbox',{name: '研究问题', exact: true }).fill('再次研究');
    await page.getByRole('button',{name:'开始研究',exact:true}).click();
    await expect(page.locator('.ui-state-error')).toContainText('模型暂不可用');
    await expect(page.locator('.credits-badge')).toHaveText('Basic 9/10');
    await page.evaluate(async()=>{
      const {streamChatAPI}=await import('/src/lib/api.ts');
      await streamChatAPI({messages:[{role:'user',content:'核对市场事实'}]},()=>{});
    });
    await expect(page.locator('.credits-badge')).toHaveText('Basic 8/10');
    await page.evaluate(()=>window.__switchAccount('B'));
    await expect(page.locator('.credits-badge')).toHaveText('Basic 10/10');
    await page.setViewportSize({width:320,height:812});
    // The shell leaves the inline nav only after React handles the media-query change; until then the bar still holds the wide layout's buttons.
    await expect(page.locator('.workspace-tabbar').getByRole('button',{name:'更多',exact:true})).toBeVisible();
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBe(320);
    const badge = await page.locator('.credits-badge').boundingBox();
    expect(badge.x + badge.width).toBeLessThanOrEqual(320);
  });

  test('额度轮询在页面隐藏时暂停、显示后立即补一次，失败后间隔翻倍并在成功后恢复', async ({ page }) => {
    await mockAccount(page);
    await page.clock.install();
    await page.addInitScript(() => {
      window.__hidden = false;
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => window.__hidden });
    });
    let reads = 0;
    let failing = false;
    await page.route('**/api/credits', route => {
      reads++;
      if (failing) return route.fulfill({ status: 503, json: { error: 'down' } });
      return route.fulfill({ json: { balance: 0, enabled: true, freeDeepseekRemaining: 200, freeQuestionsRemaining: 10, dailyFreeQuestionsLimit: 10 } });
    });
    // The backoff timer starts only after the page has read the response, so wait for that before moving the clock.
    const handled = async trigger => {
      const response = page.waitForResponse('**/api/credits');
      await trigger();
      await (await response).finished();
      await page.evaluate(() => new Promise(resolve => { const channel = new MessageChannel(); channel.port1.onmessage = resolve; channel.port2.postMessage(0); }));
    };
    await openWorkspace(page);
    await expect(page.locator('.credits-badge')).toHaveText('Basic 10/10');
    await expect.poll(() => reads).toBe(1);
    await page.evaluate(() => { window.__hidden = true; document.dispatchEvent(new Event('visibilitychange')); });
    await page.clock.runFor(10 * 60 * 1000);
    expect(reads).toBe(1);
    failing = true;
    await handled(() => page.evaluate(() => { window.__hidden = false; document.dispatchEvent(new Event('visibilitychange')); }));
    await expect.poll(() => reads).toBe(2);
    // Failed: the next wait is 4 min, then 8 min, then the 10 min cap.
    await page.clock.runFor(239000);
    expect(reads).toBe(2);
    await handled(() => page.clock.runFor(2000));
    await expect.poll(() => reads).toBe(3);
    await page.clock.runFor(479000);
    expect(reads).toBe(3);
    await handled(() => page.clock.runFor(2000));
    await expect.poll(() => reads).toBe(4);
    await page.clock.runFor(599000);
    expect(reads).toBe(4);
    failing = false;
    await handled(() => page.clock.runFor(2000));
    await expect.poll(() => reads).toBe(5);
    // Success resets the interval to 2 minutes.
    await page.clock.runFor(121000);
    await expect.poll(() => reads).toBe(6);
  });

});

test.describe('研究问题与标的', () => {
  let requests;
  const question = page => page.getByRole('textbox', { name: '研究问题', exact: true });
  const ticker = page => page.getByRole('textbox', { name: '股票代码（可选）' });
  test.beforeEach(async ({ page }) => {
    requests = [];
    page.on('request', request => { if (/\/api\/(?:research\/run|chat)/.test(request.url())) requests.push(request); });
    await mockPreviewAccount(page);
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未配置此接口。' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
    await mockResearch(page);
  });

  test('不会替用户选择标的：空标的可研究市场', async ({ page }) => {
    await openWorkspace(page);
    await question(page).fill('这只票最近为什么波动');
    await expect(page.locator('#research-symbol-error')).toHaveCount(0);
    await page.getByRole('button', { name: '开始研究' }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    expect(requests).toHaveLength(1);
    expect(requests[0].postDataJSON().agent).toBeUndefined();
    expect(requests[0].postDataJSON().symbol).toBeUndefined();
  });

  test('无效标的在发送前报错', async ({ page }) => {
    await openWorkspace(page);
    await question(page).fill('看看这个标的');
    await ticker(page, false).fill('bad code');
    await page.getByRole('button', { name: '开始研究' }).click();
    await expect(page.locator('#research-symbol-error')).toContainText('请输入有效股票代码');
    expect(requests).toHaveLength(0);
  });

  test.describe('问题里写的标的优先于标的栏', () => {
    const send = page => page.getByRole('button', { name: '开始研究' }).click();
    const note = page => page.getByRole('status').filter({ hasText: /已按问题中的/ });

    test('问题只提到一个不同的标的时，发送前改写标的栏并说明，用户之后改标的栏则以标的栏为准', async ({ page }) => {
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('TSLA 最近的财报怎么样');
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests).toHaveLength(1);
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'TSLA', question: 'TSLA 最近的财报怎么样' });
      await expect(ticker(page, false)).toHaveValue('TSLA');
      await expect(note(page)).toHaveText('已按问题中的 TSLA 研究');
      await ticker(page, false).fill('AAPL');
      await expect(note(page)).toHaveCount(0);
      await page.getByRole('button', { name: '重新研究' }).click();
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests).toHaveLength(2);
      expect(requests[1].postDataJSON()).toMatchObject({ symbol: 'AAPL' });
    });

    test('输入问题时稍后自动改写标的栏，下一次编辑问题时说明消失；先改标的栏则不再被覆盖', async ({ page }) => {
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('TSLA 近期风险');
      await expect(ticker(page, false)).toHaveValue('TSLA');
      await expect(note(page)).toBeVisible();
      await question(page).fill('TSLA 近期风险有哪些');
      await expect(note(page)).toHaveCount(0);
      await ticker(page, false).fill('AMD');
      await question(page).fill('TSLA 近期风险有哪些，请详细说明');
      await page.waitForTimeout(600);
      await expect(ticker(page, false)).toHaveValue('AMD');
      await expect(note(page)).toHaveCount(0);
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'AMD' });
      expect(requests).toHaveLength(1);
    });

    test('问题提到多个标的时不发送，给出选项，点选后写入标的栏并聚焦，再发送', async ({ page }) => {
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('TSLA 和 AAPL 谁的风险更大');
      await send(page);
      await expect(page.getByRole('alert').filter({ hasText: '问题里提到了 TSLA 和 AAPL，请选择标的' })).toBeVisible();
      expect(requests).toHaveLength(0);
      await expect(ticker(page, false)).toHaveValue('NVDA');
      await page.getByRole('button', { name: 'AAPL', exact: true }).click();
      await expect(ticker(page, false)).toHaveValue('AAPL');
      await expect(ticker(page, false)).toBeFocused();
      await expect(page.getByRole('alert').filter({ hasText: '请选择标的' })).toHaveCount(0);
      expect(requests).toHaveLength(0);
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests).toHaveLength(1);
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'AAPL' });
    });

    test('问题里的美元金额（$100）不是标的，标的栏的 NVDA 照常发送且没有改写说明', async ({ page }) => {
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('价格能到 $100 吗');
      await page.waitForTimeout(600);
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests).toHaveLength(1);
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'NVDA' });
      await expect(ticker(page, false)).toHaveValue('NVDA');
      await expect(note(page)).toHaveCount(0);
    });

    test('用斜杠连接的两个标的（TSLA/AAPL）给出选项，不发送请求', async ({ page }) => {
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('TSLA/AAPL 哪个更好');
      await send(page);
      await expect(page.getByRole('alert').filter({ hasText: '问题里提到了 TSLA 和 AAPL，请选择标的' })).toBeVisible();
      expect(requests).toHaveLength(0);
      await expect(ticker(page, false)).toHaveValue('NVDA');
    });

    test('手动改标的栏后，调换问题里标的的顺序不会重新弹出选项，加入新标的才会', async ({ page }) => {
      await openWorkspace(page);
      const chooser = page.getByRole('alert').filter({ hasText: '请选择标的' });
      await question(page).fill('TSLA 和 AAPL');
      await expect(chooser).toBeVisible();
      await ticker(page, false).fill('NVDA');
      await expect(chooser).toHaveCount(0);
      await question(page).fill('AAPL 和 TSLA');
      await page.waitForTimeout(600);
      await expect(chooser).toHaveCount(0);
      await question(page).fill('AAPL 和 TSLA 和 MSFT');
      await expect(chooser).toBeVisible();
      await question(page).fill('TSLA 和 AAPL 谁更稳');
      await page.waitForTimeout(600);
      await expect(chooser).toHaveCount(0);
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests).toHaveLength(1);
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'NVDA' });
    });

    test('问题中的单一标的可直接用于研究', async ({ page }) => {
      await openWorkspace(page);
      await question(page).fill('NVDA 最近为什么波动');
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'NVDA' });
      await expect(ticker(page)).toHaveValue('NVDA');
    });

    test('通用大写词不是标的，没有提到标的时沿用标的栏', async ({ page }) => {
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('AI 行业前景，CPI 和 GDP 对 ETF 的影响，20 日 MA 走势');
      await page.waitForTimeout(600);
      await expect(note(page)).toHaveCount(0);
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'NVDA' });
    });

    test('同时是英文单词的内置代码（NOW）不算标的，标的栏的 NVDA 照常发送', async ({ page }) => {
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('What should I do NOW?');
      await page.waitForTimeout(600);
      await expect(note(page)).toHaveCount(0);
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'NVDA', question: 'What should I do NOW?' });
      await expect(ticker(page, false)).toHaveValue('NVDA');
      await expect(note(page)).toHaveCount(0);
    });

    test('第 6 个自选标的（不在推荐标签里）仍按代码识别：NOW 财报', async ({ page }) => {
      await page.addInitScript(() => {
        const favorites = JSON.stringify(['NASDAQ:AAPL', 'NASDAQ:MSFT', 'NASDAQ:GOOGL', 'NASDAQ:AMZN', 'NASDAQ:META', 'NYSE:NOW']);
        for (const owner of ['preview', 'signed-out']) localStorage.setItem(`ab-watchlist-favs:${owner}`, favorites);
      });
      await openWorkspace(page);
      await ticker(page, false).fill('NVDA');
      await question(page).fill('NOW 财报');
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'NOW' });
    });

    test('带交易所前缀的代码直接识别并填入标的栏', async ({ page }) => {
      await openWorkspace(page);
      await question(page).fill('CME_MINI:ES1! 与 CPI 的关系');
      await expect(ticker(page, false)).toHaveValue('CME_MINI:ES1!');
      await send(page);
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      expect(requests[0].postDataJSON()).toMatchObject({ symbol: 'CME_MINI:ES1!' });
    });
  });
});

// /api/credits freeResetAt is RFC 3339 UTC (internal/accounts/credits.go).
for (const [language, timezoneId, resets, upcoming] of [
  ['zh', 'Asia/Shanghai', 'Basic 额度 10/22 08:00 重置', /Basic 额度 .* 重置/],
  ['en', 'America/New_York', 'Basic allowance resets 10/21, 08:00 PM', /Basic allowance resets /],
]) {
  test.describe(`免费额度重置时间 ${language}`, () => {
    test.use({ timezoneId });
    const credits = { enabled: true, balance: 0, balanceUnits: 200000000, currency: 'CNY', unitsPerYuan: 100000000, freeDeepseekRemaining: 0, freeQuestionsRemaining: 0, dailyFreeQuestionsLimit: 10 };

    test('以本地时区显示，字段缺失时不显示该行', async ({ page }) => {
      await page.addInitScript((value) => localStorage.setItem('ab-lang', value), language);
      await mockAccount(page);
      let body = { ...credits, freeResetAt: '2026-10-22T00:00:00Z' };
      await page.route('**/api/credits', route => route.fulfill({ json: body }));
      await page.route('**/api/packs', route => route.fulfill({ json: { packs: [], payments: { configured: false, methods: [], adaptivePricing: false } } }));
      await page.route('**/api/live/ticket', route => route.fulfill({ status: 503, json: { error: 'Fixture live feed is unavailable' } }));
      // Without a site model key (the nightly runner) the real server reports unconfigured and send stays disabled.
      await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
      await mockResearch(page, sse([{ needCredits: true, code: 'INSUFFICIENT_CREDITS', balanceUnits: 200000000, needUnits: 350000000 }]));
      await openWorkspace(page);
      const badge = page.locator('.credits-badge');
      await expect(badge).toHaveAttribute('title', new RegExp(resets.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
      await badge.click();
      // The plans dialog shows no allowance; the badge title and the out-of-credits dialog carry the reset time.
      const wallet = page.getByRole('dialog').first();
      await expect(wallet).toBeVisible();
      await expect(wallet).not.toContainText(upcoming);
      await page.keyboard.press('Escape');
      await page.locator('textarea, [role="textbox"]').first().fill(language === 'zh' ? '研究市场' : 'Research the market');
      await page.keyboard.press('Control+Enter');
      const alert = page.locator('.out-of-credits-modal');
      await expect(alert).toContainText(resets);
      // Footer buttons and the close button take their shape from the shared tokens.
      const shape = await alert.evaluate(box => {
        const root = getComputedStyle(document.documentElement);
        return {
          radii: [...box.querySelectorAll('.ui-dialog-footer button')].map(button => parseFloat(getComputedStyle(button).borderTopLeftRadius)),
          control: parseFloat(root.getPropertyValue('--radius-control')),
          controlH: parseFloat(root.getPropertyValue('--control-h')),
          close: box.querySelector('[data-dialog-close]').offsetWidth,
        };
      });
      expect(shape.radii.length).toBeGreaterThan(0);
      for (const radius of shape.radii) expect(radius).toBe(shape.control);
      expect(shape.controlH).toBeGreaterThanOrEqual(32);
      expect(shape.close).toBe(shape.controlH);
      await page.keyboard.press('Escape');
      body = credits;
      await page.reload();
      await expect(page.locator('.credits-badge')).not.toHaveAttribute('title', upcoming);
      await page.locator('.credits-badge').click();
      await expect(page.getByRole('dialog').first()).not.toContainText(upcoming);
    });
  });
}

// Set KAIRO_HOME_SHOTS to capture breakpoint screenshots in a local directory.
test('首页断点截图与抽屉布局', async ({ page }) => {
  const directory = process.env.KAIRO_HOME_SHOTS;
  test.skip(!directory, 'Screenshots are captured for local review only.');
  await mockPreviewAccount(page);
  await page.addInitScript(() => localStorage.setItem('ab-theme', 'light'));
  for (const theme of ['light', 'dark']) {
    for (const width of [375, 768, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await openWorkspace(page);
      if (theme === 'dark' && await page.locator('html').getAttribute('data-theme') !== 'dark')
        await page.getByRole('button', { name: '切换深色模式' }).click();
      const suffix = theme === 'dark' ? '-dark' : '';
      await page.screenshot({ path: `${directory}/home-${width}${suffix}.png`, fullPage: true, animations: 'disabled' });
      if (width === 375) {
        const trigger = page.getByRole('button', { name: '研究', exact: true });
        expect(await trigger.evaluate(element => getComputedStyle(element).backgroundColor)).not.toBe('rgba(0, 0, 0, 0)');
        await trigger.click();
        await expect(page.getByRole('dialog', { name: '研究' })).toHaveAttribute('aria-modal', 'true');
        expect(await page.getByRole('dialog', { name: '研究' }).evaluate(element => getComputedStyle(element, '::backdrop').backgroundColor)).not.toBe('rgba(0, 0, 0, 0)');
        await page.screenshot({ path: `${directory}/home-375-sheet${suffix}.png`, fullPage: true, animations: 'disabled' });
        await page.keyboard.press('Escape');
      }
    }
  }
});

test.describe('首页研究输入体验', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
  });

  for (const theme of ['light', 'dark']) {
    for (const width of [430, 1280]) {
      test(`${width}px ${theme} 单层焦点、即时增高与工具栏`, async ({ page }) => {
        await page.setViewportSize({ width, height: 932 });
        await page.addInitScript(theme => {
          localStorage.setItem('ab-theme-v2', theme);
          localStorage.setItem('ab-lang', 'zh');
        }, theme);
        await openWorkspace(page, '/');
        const input = page.getByRole('textbox', { name: '研究问题', exact: true });
        const composer = page.locator('.rw-home .rw-composer');
        if (width === 430) {
          await page.getByRole('button', { name: '研究', exact: true }).click();
          // The sheet's entrance scale changes boundingBox() even when the textarea's layout height is stable.
          await expect(page.getByRole('dialog', { name: '研究', exact: true })).toHaveCSS('transform', 'none');
        } else await input.focus();
        await expect(input).toBeFocused();
        await expect(input).toHaveCSS('outline-style', 'none');
        await expect(composer).toHaveCSS('outline-style', 'none');
        await expect(composer).toHaveCSS('backdrop-filter', 'none');
        await expect.poll(() => composer.evaluate(e => getComputedStyle(e).boxShadow)).toContain('4px');
        await expect(input).toHaveCSS('resize', 'none');
        await expect(input).toHaveCSS('font-size', '16px');
        await expect(input).toHaveCSS('line-height', '24px');
        await expect(input).toHaveCSS('letter-spacing', /^(normal|0px)$/);
        await expect(input).toHaveCSS('transition-property', 'none');
        // One line to start, with the send button in the same row.
        expect((await input.boundingBox()).height).toBeCloseTo(32, 0);
        const send = await composer.locator('.rw-send').boundingBox();
        const field = await input.boundingBox();
        expect(Math.abs((send.y + send.height / 2) - (field.y + field.height / 2))).toBeLessThan(2);
        const controls = composer.locator('.app-select-trigger, .rw-symbol-control input, .rw-send');
        for (const control of await controls.all()) expect((await control.boundingBox()).height).toBeGreaterThanOrEqual(44);
        const toolbar = await composer.locator('.rw-composer-tools').evaluate(e => [...e.querySelectorAll('.rw-select-wrap, .rw-symbol-control')].map(e => e.getBoundingClientRect().y));
        expect(new Set(toolbar).size).toBe(1);
        if (width === 430) await expect(page.getByRole('dialog', { name: '研究', exact: true })).toHaveCSS('outline-style', 'none');
        const directory = process.env.KAIRO_COMPOSER_SHOTS;
        if (directory) await page.screenshot({ path: `${directory}/composer-${width}-${theme}-empty.png`, animations: 'disabled' });

        await input.fill('观察市场的主要驱动因素\n比较成交量与价格结构\n记录需要继续验证的风险');
        expect((await input.boundingBox()).height).toBeCloseTo(80, 0);
        await expect(input).toBeFocused();
        if (directory) await page.screenshot({ path: `${directory}/composer-${width}-${theme}-three-lines.png`, animations: 'disabled' });
        await input.fill(Array(12).fill('观察市场走势与风险').join('\n'));
        expect((await input.boundingBox()).height).toBeCloseTo(200, 0);
        expect(await input.evaluate(e => e.scrollHeight)).toBeGreaterThan(200);
        await input.press('ControlOrMeta+End');
        expect(await input.evaluate(e => e.scrollTop)).toBeGreaterThan(0);
        if (width === 1280) {
          // Past 1800 characters the counter sits at the end of the pickers line.
          await input.fill('观'.repeat(1801));
          const hint = composer.locator('.rw-key-hint');
          await expect(hint).toHaveText('1801/2000');
          const tools = await composer.locator('.rw-composer-tools').boundingBox();
          const counter = await hint.boundingBox();
          expect(counter.y).toBeGreaterThanOrEqual(tools.y);
          expect(counter.y + counter.height).toBeLessThanOrEqual(tools.y + tools.height);
          expect(counter.x).toBeGreaterThan(tools.x + tools.width - 1);
        }
        await input.fill('');
        expect((await input.boundingBox()).height).toBeCloseTo(32, 0);
        await page.keyboard.press('Tab');
        const agent = page.getByRole('combobox', { name: /研究连接/ });
        await expect(agent).toBeFocused();
        await expect(agent).toHaveCSS('outline-style', 'solid');
        await page.keyboard.press('Shift+Tab');
        await expect(input).toBeFocused();
      });
    }
  }

  test('换行随宽度重算，高对比和减少动态效果仍有焦点', async ({ page }) => {
    await page.setViewportSize({ width: 900, height: 932 });
    await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); });
    await openWorkspace(page);
    const input = page.getByRole('textbox', { name: '研究问题', exact: true });
    await input.fill('观察市场走势与风险'.repeat(12));
    const wide = (await input.boundingBox()).height;
    await page.setViewportSize({ width: 640, height: 932 });
    await expect.poll(async () => (await input.boundingBox()).height).toBeGreaterThan(wide);
    await page.setViewportSize({ width: 900, height: 932 });
    await expect.poll(async () => (await input.boundingBox()).height).toBeCloseTo(wide, 1);
    await page.emulateMedia({ reducedMotion: 'reduce', contrast: 'more' });
    const composer = page.locator('.rw-home .rw-composer');
    await expect(composer).toHaveCSS('transition-property', 'none');
    await expect.poll(() => composer.evaluate(e => getComputedStyle(e).boxShadow)).toMatch(/rgb\(.+\) 0px 0px 0px 2px/);
    await expect(input).toHaveCSS('outline-style', 'none');
    await input.blur();
    await expect(composer).toHaveCSS('box-shadow', 'none');
    await expect(composer).toHaveCSS('border-color', 'rgb(199, 199, 204)');
  });
});

test.describe('对话研究输入体验与回答排版', () => {
  test.beforeEach(async ({ page }) => {
    await mockAccount(page);
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: {
      ...capabilities,
    } }));
  });

  async function answer(page, text = '测试研究已完成。', chart) {
    await mockResearch(page, sse([{ ...(chart ? { chart } : {}), text }]));
    await openWorkspace(page, '/');
    if (page.viewportSize().width <= 600) await page.getByRole('button', { name: '研究', exact: true }).click();
    await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('比较市场结构与风险');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(page.locator('.rw-home')).toHaveCount(0);
  }

  for (const theme of ['light', 'dark']) {
    for (const width of [430, 760, 1000, 1280]) {
      test(`${width}px ${theme} 对话输入增高且所有工具与操作完整显示`, async ({ page }) => {
        await page.setViewportSize({ width, height: 932 });
        await page.addInitScript(theme => {
          localStorage.setItem('ab-theme-v2', theme);
          localStorage.setItem('ab-lang', 'zh');
        }, theme);
        await answer(page);
        const composer = page.locator('.rw-follow-up .rw-composer');
        const input = composer.locator('textarea');
        await input.fill('');
        await input.focus();
        await expect(input).toBeFocused();
        await expect(input).toHaveCSS('outline-style', 'none');
        await expect(input).toHaveCSS('resize', 'none');
        await expect(input).toHaveCSS('font-size', '16px');
        await expect(input).toHaveCSS('line-height', '24px');
        await expect(input).toHaveCSS('transition-property', 'none');
        await expect(composer).toHaveCSS('backdrop-filter', 'none');
        expect(await composer.evaluate(e => getComputedStyle(e, '::after').content)).toBe('none');
        await expect.poll(() => composer.evaluate(e => getComputedStyle(e).boxShadow)).toContain('4px');
        // The run started on 市场 and moved to /research; poll until the page's entrance motion settles.
        await expect.poll(async () => (await input.boundingBox()).height).toBeCloseTo(56, 1);
        await input.focus();
        if (width <= 560) await expect(composer.locator('.rw-key-hint')).toBeHidden();
        for (const control of await composer.locator('button, .app-select-trigger, .rw-symbol-control input').all()) {
          const box = await control.boundingBox();
          // Sub-pixel layout can report 43.99997 for a 44px control.
          expect(box.height).toBeGreaterThanOrEqual(43.99);
          expect(box.x).toBeGreaterThanOrEqual((await composer.boundingBox()).x);
          expect(box.x + box.width).toBeLessThanOrEqual((await composer.boundingBox()).x + (await composer.boundingBox()).width);
          expect(await control.evaluate(e => e.scrollWidth <= e.clientWidth + 1)).toBe(true);
        }
        const label = composer.locator('.rw-symbol-control > span');
        await expect(label).toHaveCSS('white-space', 'nowrap');
        expect((await label.boundingBox()).height).toBeLessThan(24);
        expect(await composer.evaluate(e => e.scrollWidth <= e.clientWidth)).toBe(true);
        const tools = await composer.locator('.rw-composer-tools').boundingBox();
        const actions = await composer.locator('.rw-composer-submit').boundingBox();
        // Send sits at the end of the pickers row, or wraps under it when the row is too narrow.
        expect(actions.x >= tools.x + tools.width - 1 || actions.y >= tools.y + tools.height).toBe(true);
        const directory = process.env.KAIRO_WORKSPACE_SHOTS;
        const screenshot = directory && [430, 1280].includes(width);
        if (screenshot) await page.screenshot({ path: `${directory}/workspace-composer-${width}-${theme}-empty.png`, animations: 'disabled' });
        await input.fill('观察市场的主要驱动因素\n比较成交量与价格结构\n记录需要继续验证的风险');
        await expect(input).toBeFocused();
        expect((await input.boundingBox()).height).toBeCloseTo(80, 1);
        if (screenshot) await page.screenshot({ path: `${directory}/workspace-composer-${width}-${theme}-three-lines.png`, animations: 'disabled' });
        await input.fill(Array(12).fill('观察市场走势与风险').join('\n'));
        expect((await input.boundingBox()).height).toBeCloseTo(200, 1);
        expect(await input.evaluate(e => e.scrollHeight)).toBeGreaterThan(200);
        await input.press('ControlOrMeta+End');
        expect(await input.evaluate(e => e.scrollTop)).toBeGreaterThan(0);
        await input.fill('');
        expect((await input.boundingBox()).height).toBeCloseTo(56, 1);
      });
    }

    test(`${theme} 回答结论、标题、强调与表格排版`, async ({ page }) => {
      await page.setViewportSize({ width: 1280, height: 1500 });
      await page.addInitScript(theme => {
        localStorage.setItem('ab-theme-v2', theme);
        localStorage.setItem('ab-lang', 'zh');
      }, theme);
      const bars = Array.from({ length: 8 }, (_, index) => ({ t: 1790000000 + index * 86400, open: 100 + index, high: 102 + index, low: 99 + index, close: 101 + index, volume: 100 }));
      const chart = { version: 1, type: 'ohlc', symbol: null, interval: '1d', bars, levels: [], scale: { x: 'time', y: 'linear', startTime: bars[0].t, endTime: bars[7].t, minPrice: 99, maxPrice: 109 }, provisional: true, provenance: { id: 'fixture', label: '测试行情', asOf: '2026-10-16T20:00:00Z', fetchedAt: '2026-10-17T12:00:00Z', delayed: true, verified: true } };
      await answer(page, '当前判断：价格结构仍需确认，重点观察 **108.50** 附近的成交量与回撤风险。\n\n# 当前结论\n价格延续区间整理，成交量较前期增加 **12.8%**，暂不足以确认突破。\n\n# 确认条件\n观察关键区间的收盘表现，并在证据变化后重新评估。\n\n| 观察项 | 当前值 | 参考值 |\n| --- | --- | --- |\n| 价格 | **108.50** | 110.00 |\n| 成交量 | 1,280,000 | 1,100,000 |\n| 波动率 | 24.60% | 22.80% |', chart);
      const markdown = page.locator('.rw-markdown');
      const lead = markdown.locator(':scope > p').first();
      await expect(markdown.locator('.analysis-chart')).toBeVisible();
      expect(await lead.evaluate(e => !!e.previousElementSibling && e.previousElementSibling.matches('.analysis-chart'))).toBe(true);
      await expect(lead).toHaveCSS('font-size', '16px');
      await expect(lead).toHaveCSS('padding-left', '14px');
      await expect(lead).toHaveCSS('border-left-width', '2px');
      await expect(lead).toHaveCSS('border-top-width', '0px');
      await expect(lead).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      await expect(markdown.locator('.analysis-chart')).toHaveCSS('border-top-width', '0px');
      await expect(markdown.locator('h3')).toHaveCount(2);
      for (const heading of await markdown.locator('h3').all()) {
        await expect(heading).toHaveCSS('font-size', '16px');
        await expect(heading).toHaveCSS('font-weight', '600');
        await expect(heading).toHaveCSS('margin-top', '0px');
        await expect(heading).toHaveCSS('border-left-width', '0px');
      }
      await expect(lead.locator('strong')).toHaveCSS('font-weight', '600');
      await expect(lead.locator('strong')).toHaveCSS('box-decoration-break', 'clone');
      await expect(markdown.locator('.rw-answer-table th').first()).toHaveCSS('font-weight', '400');
      await expect(markdown.locator('.rw-answer-table td').first()).toHaveCSS('font-variant-numeric', 'tabular-nums');
      // Tables have no zebra (docs/design/system.md §4).
      const stripe = markdown.locator('.rw-answer-table tbody tr').nth(1);
      expect(await stripe.evaluate(e => getComputedStyle(e).backgroundColor)).toBe('rgba(0, 0, 0, 0)');
      const sections = markdown.locator('.rw-answer-sections > section');
      for (const section of await sections.all()) {
        await expect(section).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
        await expect(section).toHaveCSS('border-left-width', '0px');
        await expect(section).toHaveCSS('padding-left', '0px');
      }
      await expect(sections.first()).toHaveCSS('border-top-width', '0px');
      await expect(sections.nth(1)).toHaveCSS('border-top-style', 'solid');
      expect(await markdown.locator('.rw-answer-table tbody tr').first().evaluate(e => getComputedStyle(e).backgroundColor)).toBe('rgba(0, 0, 0, 0)');
      const directory = process.env.KAIRO_WORKSPACE_SHOTS;
      if (directory) await page.screenshot({ path: `${directory}/answer-${theme}.png`, animations: 'disabled' });
    });
  }

  test('首段规则仅作用于对话开头，不作用于标题后的段落', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 932 });
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-lang', 'zh'); });
    await answer(page, '先观察风险，再核验成交量。');
    const paragraph = page.locator('.rw-answer-text > .rw-markdown > p');
    await expect(paragraph).toHaveCSS('border-left-width', '2px');
    await mockResearch(page, sse([{ text: '## 关键价位\n\n价格接近测试区间，仍需等待确认。' }]));
    await page.locator('.rw-follow-up textarea').fill('继续比较市场结构');
    await page.getByRole('button', { name: '开始研究', exact: true }).click();
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    await expect(paragraph).toHaveCSS('border-left-width', '0px');
    await expect(paragraph).toHaveCSS('font-size', '14px');
  });

  test('对话换行随宽度重算，减少动态与高对比保留单层焦点', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 932 });
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-lang', 'zh'); });
    await answer(page);
    const composer = page.locator('.rw-follow-up .rw-composer');
    const input = composer.locator('textarea');
    await input.fill('观察市场走势与风险'.repeat(12));
    const wide = (await input.boundingBox()).height;
    await page.setViewportSize({ width: 430, height: 932 });
    await expect.poll(async () => (await input.boundingBox()).height).toBeGreaterThan(wide);
    await page.setViewportSize({ width: 1280, height: 932 });
    await expect.poll(async () => Math.abs((await input.boundingBox()).height - wide)).toBeLessThan(1);
    await page.emulateMedia({ reducedMotion: 'reduce', contrast: 'more' });
    await expect(composer).toHaveCSS('transition-property', 'none');
    await expect.poll(() => composer.evaluate(e => getComputedStyle(e).boxShadow)).toMatch(/rgb\(.+\) 0px 0px 0px 2px/);
    await expect(input).toHaveCSS('outline-style', 'none');
    await input.blur();
    await expect(composer).toHaveCSS('box-shadow', 'none');
    await expect(composer).toHaveCSS('border-color', 'rgb(199, 199, 204)');
  });
});

test.describe('首页画布与研究抽屉手势', () => {
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-lang', 'zh'); });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
  });

  test('1440px 主栏至少 536px，48px 等高行情与统一基金徽章没有外框', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openWorkspace(page, '/');
    const main = await page.locator('.mh-main').boundingBox();
    // .workspace-content reserves a stable scrollbar gutter (spec I6); classic scrollbars take it from the main column.
    const gutter = await page.locator('.workspace-content').evaluate(el => el.offsetWidth - el.clientWidth);
    expect(main.width).toBeGreaterThanOrEqual(536 - gutter);
    expect((await page.locator('.mh-rail').boundingBox()).width).toBeCloseTo(400, 1);
    expect(await page.locator('.rw-market-table tbody tr').evaluateAll(rows => rows.map(row => row.getBoundingClientRect().height))).toEqual([48, 48, 48, 48, 48, 48]);
    await expect(page.locator('.rw-market-table .rw-market-badge')).toHaveCount(6);
    await expect(page.locator('.rw-market-table img')).toHaveCount(0);
    for (const target of ['.rw-market-table', '.mh-rail']) {
      await expect(page.locator(target)).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
      await expect(page.locator(target)).toHaveCSS('backdrop-filter', 'none');
      await expect(page.locator(target)).toHaveCSS('box-shadow', 'none');
    }
  });

  test('研究抽屉使用共享弹窗：关闭后保留草稿，重新打开仍是原问题', async ({ page }) => {
    await page.setViewportSize({ width: 393, height: 852 });
    await openWorkspace(page, '/');
    const trigger = page.getByRole('button', { name: '研究', exact: true });
    await trigger.click();
    const sheet = page.getByRole('dialog', { name: '研究', exact: true });
    await expect(sheet).toHaveClass(/ui-dialog/);
    await sheet.getByRole('textbox', { name: '研究问题', exact: true }).fill('保留这份草稿');
    await page.keyboard.press('Escape');
    await expect(sheet).toBeHidden();
    await expect(trigger).toBeFocused();
    await trigger.click();
    await expect(sheet.getByRole('textbox', { name: '研究问题', exact: true })).toHaveValue('保留这份草稿');
  });

  test('减少动态效果时切换分类和抽屉都不做位移动画', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.setViewportSize({ width: 393, height: 852 });
    await openWorkspace(page, '/');
    await page.getByRole('group', { name: '行情分类' }).getByRole('button', { name: '期货', exact: true }).click();
    await page.getByRole('button', { name: '研究', exact: true }).click();
    const sheet = page.getByRole('dialog', { name: '研究', exact: true });
    await expect(sheet).toHaveCSS('transform', 'none');
    await page.keyboard.press('Escape');
    await expect(sheet).toBeHidden();
    await expect(page.getByRole('button', { name: '研究', exact: true })).toBeFocused();
  });
});

test('自选混合基金与股票时保留公司标志，基金和期货使用同尺寸圆形徽章', async ({ page }) => {
  await mockPreviewAccount(page);
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-watchlist-favs:preview', JSON.stringify(['SPY', 'QQQ', 'AAPL'])); });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  await openWorkspace(page, '/');
  const table = page.locator('.rw-market-table');
  // A guest opens on 指数, so the watchlist is chosen explicitly.
  await page.getByRole('group', { name: '行情分类' }).getByRole('button', { name: '自选', exact: true }).click();
  await expect(table.locator('.rw-market-badge')).toHaveCount(2);
  await expectBundledLogoOrText(table.locator('.wl-company-logo'), 'companies', 'AAPL.png', 'AA');
  expect(await table.locator('.rw-market-art').evaluateAll(items => items.map(item => item.getBoundingClientRect().width))).toEqual([32, 32, 32]);
  await page.getByRole('group', { name: '行情分类' }).getByRole('button', { name: '期货', exact: true }).click();
  await expect(table.locator('.rw-market-badge')).toHaveCount(4);
  await expect(table.locator('img')).toHaveCount(0);
});

test.describe('WP3 acceptance', () => {
  const { expectCleanLayout, expectDialogContract } = require('./helpers/layout-guard');
  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未配置此接口。' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
  });

  test('最近研究弹窗遵守弹窗约定', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.addInitScript(() => localStorage.setItem('kairo-research-history-v1:preview', JSON.stringify([{ id: 'saved', question: '研究已有市场证据', answer: '测试结论', sources: [], createdAt: '2026-10-17T12:00:00.000Z' }])));
    await openWorkspace(page);
    await expectDialogContract(page, { trigger: page.getByRole('button', { name: '全部记录', exact: true }), dialog: page.getByRole('dialog', { name: '最近研究', exact: true }), firstFocus: '[data-dialog-close]' });
  });

  test('研究进行中没有可用的发送按钮，连按两次 Enter 只发出一次请求', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await splitResearchStream(page, 40);
    let posts = 0;
    await page.route('**/api/research/run', route => { posts += 1; return route.fulfill({ contentType: 'text/event-stream; charset=utf-8', body: sse(answerEvents) }); });
    await openWorkspace(page);
    const question = page.getByRole('textbox', { name: '研究问题', exact: true });
    await question.fill('研究 NVDA 的趋势与失效条件');
    await question.focus();
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    await expect(page.getByRole('button', { name: '停止研究' })).toBeVisible();
    await expect(page.locator('form.rw-composer button[type="submit"]:enabled')).toHaveCount(0);
    await expect(page.locator('form.rw-composer')).toHaveAttribute('aria-busy', 'true');
    await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
    expect(posts).toBe(1);
  });

  test('切换行情分类只替换地址参数，不新增历史记录', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await openWorkspace(page, '/');
    const before = await page.evaluate(() => history.length);
    const group = page.getByRole('group', { name: '行情分类' });
    await group.getByRole('button', { name: '指数', exact: true }).click();
    await expect(page).toHaveURL(/[?&]market=indices/);
    await expect(group.getByRole('button', { name: '指数', exact: true })).toHaveAttribute('aria-pressed', 'true');
    await group.getByRole('button', { name: '期货', exact: true }).click();
    await expect(page).toHaveURL(/[?&]market=futures/);
    expect(await page.evaluate(() => history.length)).toBe(before);
  });

  for (const width of [390, 1440]) {
    test(`${width} 宽度下回答渲染后版面无遮挡、无截断`, async ({ page }) => {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
      await mockResearch(page);
      await openWorkspace(page, '/');
      if (width === 390) await page.getByRole('button', { name: '研究', exact: true }).click();
      await page.getByRole('textbox', { name: '研究问题', exact: true }).fill('研究 NVDA 的趋势与失效条件');
      await page.getByRole('button', { name: '开始研究', exact: true }).click();
      await expect(page.locator('.rw-answer-head')).toContainText('研究完成');
      await page.evaluate(() => document.fonts.ready);
      await expectCleanLayout(page, `WP3-answer-${width}`);
    });
  }
});

test.describe('研究抽屉下拉手势', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  // Each event carries its own input timestamp (stepMs apart, holdMs before the lift), so the sheet's release velocity
  // does not depend on how long the CDP round trips take on a loaded machine.
  async function touchDrag(page, x, fromY, toY, { steps = 8, stepMs = 16, holdMs = 0 } = {}) {
    const session = await page.context().newCDPSession(page);
    const base = Date.now() / 1000;
    const at = ms => base + ms / 1000;
    await session.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y: fromY }], timestamp: at(0) });
    for (let step = 1; step <= steps; step += 1) {
      await session.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x, y: fromY + (toY - fromY) * step / steps }], timestamp: at(step * stepMs) });
    }
    await session.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [], timestamp: at(steps * stepMs + holdMs) });
    await session.detach();
  }

  test.beforeEach(async ({ page }) => {
    await mockPreviewAccount(page);
    await page.addInitScript(() => { localStorage.setItem('ab-theme', 'light'); });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: '测试未配置此接口。' } }));
    await page.route('**/api/research/capabilities*', route => route.fulfill({ json: capabilities }));
    await openWorkspace(page, '/');
  });

  test('拖过阈值关闭并把焦点还给研究按钮，短拖回弹', async ({ page }) => {
    const trigger = page.getByRole('button', { name: '研究', exact: true });
    await trigger.tap();
    const sheet = page.getByRole('dialog', { name: '研究', exact: true });
    await expect(sheet.getByRole('textbox', { name: '研究问题', exact: true })).toBeFocused();
    await expect(sheet).toHaveCSS('transform', 'none');
    const box = await sheet.boundingBox();
    const header = await sheet.locator('.ui-dialog-header h2').boundingBox();
    const x = header.x + header.width / 2, y = header.y + header.height / 2;

    // 40 px, then a pause before lifting: short of 30 % of the height and no release velocity.
    await touchDrag(page, x, y, y + 40, { holdMs: 150 });
    await expect(sheet).toBeVisible();
    await expect(sheet).toHaveCSS('transform', 'none');
    expect((await sheet.boundingBox()).y).toBeCloseTo(box.y, 0);

    await touchDrag(page, x, y, y + box.height * 0.6, { holdMs: 150 });
    await expect(sheet).toBeHidden();
    await expect(trigger).toBeFocused();
  });

  test('快速下滑即使距离短也关闭', async ({ page }) => {
    const trigger = page.getByRole('button', { name: '研究', exact: true });
    await trigger.tap();
    const sheet = page.getByRole('dialog', { name: '研究', exact: true });
    await expect(sheet).toHaveCSS('transform', 'none');
    const header = await sheet.locator('.ui-dialog-header h2').boundingBox();
    const x = header.x + header.width / 2, y = header.y + header.height / 2;
    await touchDrag(page, x, y, y + 80, { steps: 4, stepMs: 16 });
    await expect(sheet).toBeHidden();
    await expect(trigger).toBeFocused();
  });
});
