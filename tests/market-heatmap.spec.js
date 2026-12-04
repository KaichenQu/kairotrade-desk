const { test, expect } = require('@playwright/test');
const { expectCleanLayout } = require('./helpers/layout-guard');
const BASE = process.env.TEST_BASE_URL || 'http://127.0.0.1:5174';
const sectors = [
  ['technology', '科技', 'Technology', 'XLK'], ['financials', '金融', 'Financials', 'XLF'], ['healthcare', '医疗', 'Healthcare', 'XLV'],
  ['consumer-discretionary', '可选消费', 'Consumer discretionary', 'XLY'], ['consumer-staples', '必需消费', 'Consumer staples', 'XLP'],
  ['energy', '能源', 'Energy', 'XLE'], ['industrials', '工业', 'Industrials', 'XLI'], ['materials', '材料', 'Materials', 'XLB'],
  ['utilities', '公用事业', 'Utilities', 'XLU'], ['real-estate', '房地产', 'Real estate', 'XLRE'], ['communication-services', '通信', 'Communication services', 'XLC'],
];
const techLeaders = [['NVDA', 'NVIDIA'], ['AAPL', 'Apple'], ['MSFT', 'Microsoft'], ['AVGO', 'Broadcom'], ['ORCL', 'Oracle'], ['PLTR', 'Palantir'], ['AMD', 'AMD'], ['CSCO', 'Cisco']].map(([symbol, name]) => ({ symbol, name }));
function snapshot(missing = false) {
  return { market: 'us', currency: 'USD', timezone: 'America/New_York', session: 'regular', universe: 'us-sector-etfs', metric: 'regular_market_change_pct', status: missing ? 'unavailable' : 'ready', checkedAt: '2026-10-17T22:20:34Z', fetchedAt: '2026-10-17T22:20:34Z', cached: false, stale: false, coverage: { available: missing ? 0 : 11, total: 11 }, sectors: sectors.map(([id, label, labelEn, ticker], index) => ({ id, label, labelEn, ticker, leaders: id === 'technology' ? techLeaders : [{ symbol: `${ticker}1`, name: `${labelEn} leader` }], price: missing ? null : 100 + index, previousClose: missing ? null : 100, changePct: missing ? null : (index % 3 - 1) * (index + 1) / 4, asOf: missing ? null : '2026-10-16T20:00:00Z', currency: 'USD', status: missing ? 'unavailable' : 'ready', delayed: true, provenance: { id: 'yahoo', label: 'Yahoo Finance' } })) };
}
// The heatmap is the ?tab=sectors view of the markets home; the default view is the overview.
async function open(page, path = '/?tab=sectors') {
  await page.goto(`${BASE}${path}`);
  const bypass = page.locator('.login-bypass');
  await expect(page.locator('.workspace-shell').or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  if (path.includes('tab=sectors')) await expect(page.getByRole('heading', {name:'板块热力图', exact:true})).toBeVisible();
}
test.describe('独立市场热力图', () => {
  test.beforeEach(async ({page}) => {
    await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); localStorage.setItem('ab-market-colors', 'us'); });
    await page.route('**/api/**', route => route.fulfill({status:503,json:{error:'Mock API unavailable'}}));
    await page.route('**/api/market-heatmap?**', route => route.fulfill({json:snapshot()}));
  });
  test('无需AI选股即可展示11个独立板块，首屏不加载外部筛选器', async ({page}) => {
    const picks = [];
    page.on('request', request => { if (request.url().includes('/api/picks')) picks.push(request.url()); });
    await open(page);
    await expect(page.locator('.sector-map-tile')).toHaveCount(11);
    await expect(page.locator('.sector-map-summary')).toContainText('11 / 11');
    await expect(page.locator('[data-ticker="XLK"] strong')).toHaveText('-0.25%');
    await expect(page.locator('[data-ticker="XLV"] strong')).toHaveText('+0.75%');
    await expect(page.locator('[data-ticker="XLF"] strong')).toHaveText('0.00%');
    await expect(page.locator('.sector-snapshot')).toContainText('10/16');
    await expect(page.getByRole('button', {name:'A股',exact:true})).toHaveCount(0);
    await expect(page.getByText('11 个板块 ETF', {exact:true})).toHaveCount(0);
    await expect(page.locator('iframe')).toHaveCount(0);
    expect(picks).toEqual([]);
    await page.getByLabel('更新时间',{exact:true}).click();
    await expect(page.locator('.sector-map-footer details li')).toHaveCount(11);
    await expect(page.locator('.sector-map-footer details')).not.toContainText('不是个股市值分布');
  });
  test('缺失行情显示空值，不生成零涨跌或虚构数据', async ({page}) => {
    await page.route('**/api/market-heatmap?**', route => route.fulfill({status:503,json:snapshot(true)}));
    await open(page);
    await expect(page.locator('.sector-map [role="alert"]')).toContainText('行情暂不可用');
    await expect(page.locator('.sector-map-tile')).toHaveCount(11);
    expect(await page.locator('.sector-map-tile strong').allTextContents()).toEqual(Array(11).fill('—'));
    await expect(page.locator('.sector-map-tile.is-flat')).toHaveCount(11);
    await expect(page.locator('.sector-map-summary')).toContainText('0 / 11');
  });
  test('冷快照只在建议时间后重读一次', async ({page}) => {
    await page.clock.install({ time: new Date('2026-10-20T12:00:00Z') });
    let pending = true, calls = 0;
    await page.route('**/api/market-heatmap?**', route => {
      calls++;
      return route.fulfill(pending
        ? { status: 503, json: { code: 'SNAPSHOT_PENDING', retryAfterSeconds: 60 } }
        : { json: snapshot() });
    });
    await open(page);
    await expect(page.locator('.sector-map .ui-state-loading')).toHaveText('正在加载行情');
    await expect(page.locator('.sector-map [role="alert"]')).toHaveCount(0);
    await expect(page.locator('.sector-map')).not.toContainText('快照');
    const initial = calls;
    pending = false;
    await page.clock.fastForward(59000);
    expect(calls).toBe(initial);
    await page.clock.fastForward(1000);
    await expect(page.locator('.sector-map-tile')).toHaveCount(11);
    expect(calls).toBe(initial + 1);
    await page.clock.fastForward(240000);
    await expect.poll(() => calls).toBe(initial + 2);
  });
  test('冷快照重读后仍未就绪才报行情暂不可用', async ({page}) => {
    await page.clock.install({ time: new Date('2026-10-20T12:00:00Z') });
    await page.route('**/api/market-heatmap?**', route => route.fulfill({ status: 503, json: { code: 'SNAPSHOT_PENDING', retryAfterSeconds: 60 } }));
    await open(page);
    await expect(page.locator('.sector-map .ui-state-loading')).toHaveText('正在加载行情');
    await page.clock.fastForward(60000);
    await expect(page.locator('.sector-map [role="alert"]')).toContainText('行情暂不可用');
    await expect(page.locator('.sector-map .ui-state-loading')).toHaveCount(0);
    await expect(page.locator('.sector-map-footer details')).toHaveCount(0);
  });
  test('失败后重试按钮重新读取，5 分钟定时刷新且页面隐藏时暂停', async ({page}) => {
    await page.clock.install({ time: new Date('2026-10-20T12:00:00Z') });
    let fail = true, calls = 0;
    await page.route('**/api/market-heatmap?**', route => { calls++; return fail ? route.fulfill({status:503,json:snapshot(true)}) : route.fulfill({json:snapshot()}); });
    await open(page);
    const map = page.locator('.sector-map');
    await expect(map.getByRole('alert')).toContainText('行情暂不可用');
    fail = false;
    await map.getByRole('button', {name:'重试', exact:true}).click();
    await expect(map.getByRole('alert')).toHaveCount(0);
    await expect(page.locator('[data-ticker="XLV"] strong')).toHaveText('+0.75%');
    const base = calls;
    await page.clock.fastForward(299000);
    expect(calls).toBe(base);
    await page.clock.fastForward(1000);
    await expect.poll(() => calls).toBe(base + 1);
    await page.evaluate(() => Object.defineProperty(document, 'hidden', { configurable: true, get: () => true }));
    await page.clock.fastForward(600000);
    expect(calls).toBe(base + 1);
  });
  test('部分板块缺失时一分钟补读，完整后恢复五分钟轮询', async ({page}) => {
    await page.clock.install({ time: new Date('2026-10-20T12:00:00Z') });
    let partial = true, calls = 0;
    await page.route('**/api/market-heatmap?**', route => {
      calls++;
      const value = snapshot();
      if (partial) {
        value.status = 'partial';
        value.coverage.available = 10;
        value.sectors[1] = { ...value.sectors[1], price: null, previousClose: null, changePct: null, asOf: null, status: 'unavailable' };
      }
      return route.fulfill({ json: value });
    });
    await open(page);
    await expect(page.locator('[data-ticker="XLF"] strong')).toHaveText('—');
    const initial = calls;
    await page.clock.fastForward(59000);
    expect(calls).toBe(initial);
    partial = false;
    await page.clock.fastForward(1000);
    await expect(page.locator('[data-ticker="XLF"] strong')).toHaveText('0.00%');
    expect(calls).toBe(initial + 1);
    await page.clock.fastForward(60000);
    expect(calls).toBe(initial + 1);
    await page.clock.fastForward(240000);
    await expect.poll(() => calls).toBe(initial + 2);
  });
  test('选股表使用内嵌组件且无新窗口链接，浏览器错误页也触发 load', async ({page}) => {
    await page.route('https://www.tradingview-widget.com/**', route => route.abort('blockedbyclient'));
    await open(page);
    await page.getByRole('button', {name:'个股筛选', exact:true}).click();
    await expect(page.locator('.screener-mount header a')).toHaveCount(0);
    await expect(page.locator('.screener-mount footer .ready')).toHaveText('已加载');
    await expect(page.locator('.scr-failed')).toHaveCount(0);
    await expect(page.locator(".scr-tv-frame")).toBeVisible();
  });
  test('选股表 10 秒未触发 load 显示错误和重新加载，迟到的 load 撤掉错误层', async ({page}) => {
    await page.clock.install({ time: new Date('2026-10-20T12:00:00Z') });
    const pending = [];
    await page.route('https://www.tradingview-widget.com/**', route => { pending.push(route); });
    await open(page);
    await page.getByRole('button', {name:'个股筛选', exact:true}).click();
    // The widget is a cross-origin iframe; no TradingView script runs in the app origin.
    const frame = page.locator('.scr-tv-frame');
    await expect(frame).toHaveAttribute('src', /^https:\/\/www\.tradingview-widget\.com\/embed-widget\/screener\/\?locale=zh_CN#/);
    const settings = JSON.parse(decodeURIComponent(new URL(await frame.getAttribute('src')).hash.slice(1)));
    expect(settings).toMatchObject({ market: 'america', colorTheme: 'light', defaultColumn: 'overview', defaultScreen: 'most_capitalized' });
    // A ticker click in the widget opens the desk on that symbol.
    expect(settings.largeChartUrl).toBe(`${new URL(page.url()).origin}/desk?symbol={tvprosymbol}`);
    expect(await page.evaluate(() => document.querySelectorAll('script[src*="tradingview"]').length)).toBe(0);
    await expect(page.locator('.screener-mount footer')).not.toContainText('MARKET US');
    await expect(page.locator('.screener-mount footer')).toContainText('美股');
    await page.clock.fastForward(9000);
    await expect(page.locator('.scr-failed')).toHaveCount(0);
    await page.clock.fastForward(1500);
    const failed = page.locator('.scr-failed');
    await expect(failed.getByRole('alert')).toBeVisible();
    await expect(failed).toContainText('选股表无法加载');
    await failed.getByRole('button', {name:'重新加载', exact:true}).click();
    await expect(page.locator('.scr-failed')).toHaveCount(0);
    await expect(page.locator('.scr-loading')).toBeVisible();
    await page.clock.fastForward(10500);
    await expect(page.locator('.scr-failed')).toBeVisible();
    // The widget answers after the timeout: its load must remove the overlay that covers the frame.
    await expect.poll(() => pending.length).toBeGreaterThan(1);
    await pending.at(-1).fulfill({ contentType: 'text/html', body: '<main>screener</main>' });
    await expect(page.locator('.scr-failed')).toHaveCount(0);
    await expect(page.locator('.screener-mount footer .ready')).toHaveText('已加载');
  });
  test('涨跌配色独立于市场且不重新抓取', async ({page}) => {
    let calls = 0;
    await page.route('**/api/market-heatmap?**', route => { calls++; return route.fulfill({json:snapshot()}); });
    await open(page);
    const tile = page.locator('[data-ticker="XLV"]');
    const before = await tile.evaluate(element => getComputedStyle(element).backgroundColor);
    const beforeCalls = calls;
    await page.locator('.workspace-settings-entry').click();
    await page.getByRole('radio',{name:'红涨绿跌',exact:true}).check();
    await page.keyboard.press('Escape');
    await expect.poll(() => tile.evaluate(element => getComputedStyle(element).backgroundColor)).not.toBe(before);
    expect(calls).toBe(beforeCalls);
    await expect(page.getByRole('button',{name:'刷新板块行情',exact:true})).toHaveCount(0);
    await expect(tile.locator('strong')).toHaveText('+0.75%');
  });
  test('点击板块展开龙头股走势列表，再点、关闭或 Esc 收起，ETF 行仍可打开日线', async ({page}) => {
    const sparkRanges = [];
    await page.route('**/api/spark?**', route => {
      const url = new URL(route.request().url());
      sparkRanges.push(url.searchParams.get('range'));
      const symbols = url.searchParams.get('symbols').split(',');
      return route.fulfill({ json: Object.fromEntries(symbols.map(symbol => [symbol, { timestamp: [1_790_000_000, 1_790_000_300, 1_790_000_600], close: [100, 101, 102], previousClose: 100 }])) });
    });
    await page.route('**/api/quotes?**', route => route.fulfill({ json: { quotes: {}, pending: [] } }));
    const bars = [];
    page.on('request', request => { if (request.url().includes('/api/bars?')) bars.push(new URL(request.url())); });
    await open(page);
    const start = page.url();
    const tile = page.locator('[data-ticker="XLK"]');
    await expect(tile).toHaveAttribute('aria-expanded', 'false');
    await expect(page.locator('.sector-map a[href^="/desk"]')).toHaveCount(0);
    await tile.click();
    await expect(tile).toHaveAttribute('aria-expanded', 'true');
    const list = page.locator(`[id="${await tile.getAttribute('aria-controls')}"]`);
    await expect(list).toBeVisible();
    await expect(list.getByRole('heading', {name:'科技', exact:true})).toBeVisible();
    const rows = list.locator('tbody tr');
    await expect(rows).toHaveCount(9);
    await expect(rows.first().locator('strong')).toHaveText('XLK');
    await expect(rows.first().getByRole('link')).toHaveAttribute('href', '/desk?symbol=XLK');
    expect(await rows.locator('strong').allTextContents()).toEqual(['XLK', ...techLeaders.map(leader => leader.symbol)]);
    await expect(rows.nth(1).locator('small')).toHaveText('NVIDIA');
    await expect(list.locator('svg.market-sparkline')).toHaveCount(9);
    await expect(rows.first().locator('td').nth(4)).toHaveText('+2.00%');
    expect(sparkRanges).toContain('1d');
    expect(page.url()).toBe(start);
    await tile.click();
    await expect(tile).toHaveAttribute('aria-expanded', 'false');
    await expect(list).toHaveCount(0);
    await tile.click();
    await expect(list).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(list).toHaveCount(0);
    await expect(tile).toHaveAttribute('aria-expanded', 'false');
    await expect(tile).toBeFocused();
    await page.locator('[data-ticker="XLF"]').click();
    const financials = page.locator('.sector-leaders');
    await expect(financials.locator('tbody tr strong')).toHaveText(['XLF', 'XLF1']);
    await financials.getByRole('button', {name:'收起', exact:true}).click();
    await expect(financials).toHaveCount(0);
    await expect(page.locator('[data-ticker="XLF"]')).toBeFocused();
    expect(page.url()).toBe(start);
    await tile.click();
    await list.getByRole('link').first().click();
    await expect(page).toHaveURL(/\/desk\?symbol=XLK$/);
    await expect(page.locator('.chart-studio')).toBeVisible();
    await expect.poll(() => bars.length).toBeGreaterThan(0);
    expect(bars.at(-1).searchParams.get('symbol')).toBe('XLK');
    expect(bars.at(-1).searchParams.get('exchange')).toBe('AMEX');
    expect(bars.at(-1).searchParams.get('interval')).toBe('1d');
  });
  test('市场双栏顶部对齐，新闻列吸顶并在内部滚动，中等屏幕与手机改为顺序阅读', async ({page}) => {
    await page.route('**/api/news*', route => route.fulfill({json:{articles:Array.from({length:30},(_,index)=>({id:String(index),title:'企业季度业绩公布，市场关注需求变化',url:`https://example.com/${index}`,sources:['Reuters'],translation_status:'translated'})),translationStatus:'translated'}}));
    await page.setViewportSize({width:1440,height:1000});
    await open(page);
    const map = page.locator('.sector-map'), news = page.locator('.news-flash');
    const left = await map.boundingBox(), right = await news.boundingBox();
    expect(Math.abs(left.y - right.y)).toBeLessThan(2);
    expect(right.width).toBeGreaterThanOrEqual(320);
    expect(right.height).toBeLessThanOrEqual(1000 - 96 + 1);
    expect(await page.locator('.market-insights').evaluate(element => getComputedStyle(element).position)).toBe('sticky');
    expect(await page.locator('.news-feed').evaluate(element => element.scrollHeight > element.clientHeight)).toBe(true);
    await page.screenshot({path:'/tmp/kairo-market-balanced-desktop.png',animations:'disabled'});
    for (const width of [768,375]) {
      await page.setViewportSize({width,height:1000});
      // Read the settled layout: the columns restack a frame or two after the resize.
      await expect(async () => {
        const top = await map.boundingBox(), bottom = await news.boundingBox();
        expect(bottom.y).toBeGreaterThanOrEqual(top.y + top.height);
      }).toPass({ timeout: 5000 });
      expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    }
  });
  test('概览/热力图/个股筛选写入 ?tab= 历史，返回回到热力图，方向键与 Home/End 切换', async ({page}) => {
    await open(page);
    const view = page.getByRole('group', {name:'市场视图', exact:true});
    const overview = view.getByRole('button', {name:'概览', exact:true}), sectors = view.getByRole('button', {name:'热力图', exact:true}), screener = view.getByRole('button', {name:'个股筛选', exact:true});
    await expect(sectors).toHaveAttribute('aria-pressed', 'true');
    await screener.click();
    await expect(page).toHaveURL(/\/\?tab=screener$/);
    await expect(screener).toHaveAttribute('aria-pressed', 'true');
    await page.goBack();
    await expect(page).toHaveURL(/\/\?tab=sectors$/);
    await expect(sectors).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('heading', {name:'板块热力图', exact:true})).toBeVisible();
    await sectors.focus();
    await page.keyboard.press('End');
    await expect(screener).toBeFocused();
    await expect(page).toHaveURL(/tab=screener/);
    await expect(screener).toHaveAttribute('aria-pressed', 'true');
    await page.keyboard.press('Home');
    await expect(overview).toBeFocused();
    await expect(page).toHaveURL(/\/$/);
    await expect(page.locator('.market-home')).toBeVisible();
  });
  test('更新时间入口是 32px 以上的点击目标，Enter 展开各板块时间', async ({page}) => {
    await open(page);
    const info = page.getByLabel('更新时间', {exact:true});
    const box = await info.boundingBox();
    expect(box.width).toBeGreaterThanOrEqual(32);
    expect(box.height).toBeGreaterThanOrEqual(32);
    await info.focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('.sector-map-footer details li')).toHaveCount(11);
    await expect(page.locator('.sector-map-footer details')).not.toContainText('11 只美股板块 ETF');
  });
  for (const [width, height] of [[390, 844], [1000, 800], [1440, 900]]) {
    test(`${width}px 首页概览和热力图加载新闻与宏观数据后无重叠或裁切`, async ({page}) => {
      await page.route('**/api/news*', route => route.fulfill({json:{articles:Array.from({length:6},(_,index)=>({id:String(index),title:'企业季度业绩公布，市场关注需求变化',description:'公司公布季度业绩',url:`https://example.com/${index}`,sources:['Reuters'],translation_status:'translated',published_at:new Date().toISOString()})),translationStatus:'translated'}}));
      await page.route('**/api/macro*', route => route.fulfill({json:{status:'ready',asOf:'2026-09',fetchedAt:'2026-10-16T12:00:00Z',cached:true,stale:false,source:{id:'bls',label:'BLS',url:'https://www.bls.gov/cpi/'},items:[{id:'cpi-yoy',value:2.4,unit:'%',period:'2026-09',sourceSeries:'a'},{id:'unemployment',value:4.1,unit:'%',period:'2026-08',sourceSeries:'b'}]}}));
      await page.setViewportSize({width,height});
      await open(page, '/');
      await expect(page.locator('.news-article').first()).toBeVisible();
      await expect(page.locator('.om-cell .om-value').first()).toHaveText('2.4%');
      await page.evaluate(() => document.fonts.ready);
      await expectCleanLayout(page, `home-fixtures-${width}`);
      await open(page);
      await expect(page.locator('.news-article').first()).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      await expectCleanLayout(page, `heatmap-fixtures-${width}`);
    });
  }
  for (const width of [320, 375, 768, 1440]) {
    test(`${width}px热力图无横向溢出并可访问全部板块`, async ({page}) => {
      await page.setViewportSize({width,height:900});
      await open(page);
      await expect(page.locator('.sector-map-tile')).toHaveCount(11);
      const sizes = await page.evaluate(() => ({view:innerWidth,page:document.documentElement.scrollWidth}));
      expect(sizes.page).toBeLessThanOrEqual(sizes.view);
      await page.locator('.sector-map-tile').last().scrollIntoViewIfNeeded();
      await expect(page.locator('.sector-map-tile').last()).toBeInViewport();
      if (width === 1440 || width === 375) { await page.locator('.workspace-content').evaluate(element=>element.scrollTop=0); await page.screenshot({path:`/tmp/kairo-market-heatmap-${width}.png`,animations:'disabled'}); }
    });
  }
});
