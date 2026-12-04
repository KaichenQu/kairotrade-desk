const { test, expect } = require("@playwright/test");
const { expectBundledLogoOrText } = require('./helpers/local-logos');
const { mockPreviewAccount } = require("./helpers/preview-account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";

test.beforeEach(async ({ page }) => { await mockPreviewAccount(page); });
const quotes = {
  NVDA: { exchange: "NASDAQ", price: 123.45, prevClose: 121.93, changePct: 1.25 },
  AAPL: { exchange: "NASDAQ", price: 210.5, prevClose: 215, changePct: -2.09 },
  MSFT: { exchange: "NASDAQ", price: 430.25, prevClose: 425, changePct: 1.24 },
  BA: { exchange: "NYSE", price: 180, prevClose: 178, changePct: 1.12 },
  ZZZ: { exchange: null, price: 10, prevClose: 10, changePct: 0 },
  "MES=F": { exchange: null, price: 7000, prevClose: 6930.69, changePct: 1 },
  "MNQ=F": { exchange: null, price: 7000, prevClose: 6930.69, changePct: 1 },
  "MGC=F": { exchange: null, price: 7000, prevClose: 6930.69, changePct: 1 },
  "MCL=F": { exchange: null, price: 7000, prevClose: 6930.69, changePct: 1 },
};
const bars = Array.from({ length: 30 }, (_, index) => ({
  time: new Date(
    Date.parse("2026-10-12T13:30:00Z") + index * 300000,
  ).toISOString(),
  open: 120 + index,
  high: 122 + index,
  low: 119 + index,
  close: 121 + index,
  volume: 1000 + index,
}));

async function openWatchlist(page, english = false) {
  await page.goto(`${BASE}/desk`);
  const bypass = page.locator("button.login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await page.getByRole("button", { name: english ? "Choose symbol" : "选择标的", exact: true }).click();
  const drawer = page.getByRole("dialog", {
    name: english ? "Watchlist" : "自选列表",
    exact: true,
  });
  await expect(drawer).toBeVisible();
  return drawer;
}

async function waitForDrawerEntry(drawer) {
  await drawer.evaluate(async (element) => {
    const entry = element.getAnimations().find((animation) =>
      animation.transitionProperty === "transform" || animation.animationName === "ui-drawer-enter",
    );
    await entry?.finished;
  });
}

async function settle(page) {
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter(
          (animation) =>
            animation.timeline instanceof DocumentTimeline &&
            animation.effect?.getComputedTiming().iterations !== Infinity,
        )
        .map((animation) => animation.finished.catch(() => undefined)),
    ),
  );
}

test.describe("自选列表抽屉", () => {
  test.beforeEach(async ({ page }, testInfo) => {
    await page.addInitScript(
      (lang) => {
        localStorage.setItem("ab-lang", lang);
        localStorage.setItem("ab-theme", "light");
        localStorage.setItem("ab-symbol", "NVDA");
        localStorage.setItem("ab-exchange", "NASDAQ");
        localStorage.setItem("ab-interval-v2","5m");
        localStorage.setItem("ab-engine", "false");
        localStorage.setItem(
          "ab-watchlist-favs:preview",
          JSON.stringify(["NASDAQ:NVDA"]),
        );
      },
      testInfo.title.includes("English") ? "en" : "zh",
    );
    await page.route("**/api/**", (route) =>
      route.fulfill({
        status: 503,
        json: { error: "No real service calls in this test." },
      }),
    );
    await page.route("**/rest/v1/**", (route) => route.fulfill({ json: [] }));
    await page.route("**/auth/v1/**", (route) =>
      route.fulfill({ status: 401, json: { error: "Test session only." } }),
    );
    await page.route("**/api/quotes?*", (route) => {
      const symbols = new URL(route.request().url()).searchParams
        .get("symbols")
        .split(",");
      return route.fulfill({
        json: {
          quotes: Object.fromEntries(
            symbols
              .filter((symbol) => quotes[symbol])
              .map((symbol) => [symbol, quotes[symbol]]),
          ),
        },
      });
    });
    await page.route("**/api/spark?*", (route) =>
      route.fulfill({
        json: { NVDA: { timestamp: [1, 2, 3], close: [120, 122, 123.45] } },
      }),
    );
    await page.route("**/api/bars?*", (route) =>
      route.fulfill({ json: { bars } }),
    );
  });

  test("中文分组、真实报价和单层搜索焦点样式清晰，Escape 返回触发按钮", async ({
    page,
  }) => {
    const calls = [];
    page.on("request", (request) => {
      if (
        request.url().includes("/api/picks") ||
        request.url().includes("/api/chat")
      )
        calls.push(request.url());
    });
    await page.setViewportSize({ width: 1440, height: 1000 });
    const drawer = await openWatchlist(page);
    await expect(drawer.getByRole("textbox", { name: "股票代码", exact: true })).toBeFocused();
    const search = drawer.getByRole("searchbox", {
      name: "搜索标的",
      exact: true,
    });
    await search.focus();
    await expect(search).toBeFocused();
    await expect(
      drawer.getByRole("heading", { name: "半导体", exact: true }),
    ).toBeVisible();
    const favorites = drawer.getByRole("region", { name: "自选", exact: true });
    await expect(favorites.locator(".wl-price")).toHaveText("123.45");
    await expect(favorites.getByRole("button", { name: "选择 NVDA，123.45，+1.25%", exact: true })).toHaveAttribute("title", "选择 NVDA，123.45，+1.25%");
    await expect(favorites.locator("svg.market-sparkline, .wl-exchange")).toHaveCount(0);
    const avatar = favorites.locator(".wl-company-logo");
    expect(
      await avatar.evaluate((element) =>
        Math.round(element.getBoundingClientRect().width),
      ),
    ).toBe(28);
    expect(
      await search.evaluate(
        (element) => getComputedStyle(element).outlineStyle,
      ),
    ).toBe("none");
    expect(
      await drawer
        .locator(".wl-search-field")
        .evaluate((element) => getComputedStyle(element).boxShadow),
    ).not.toBe("none");
    const surface = await drawer.evaluate(
      (element) => getComputedStyle(element).backgroundColor,
    );
    expect(surface).not.toMatch(/rgba\([^)]*,\s*0(?:\.\d+)?\)/);
    const ticker = favorites.locator(".wl-sym");
    expect(
      await ticker.evaluate(
        (element) => getComputedStyle(element).backgroundColor,
      ),
    ).toBe("rgba(0, 0, 0, 0)");
    await settle(page);
    await drawer.screenshot({ path: "/tmp/kairo-watchlist-desktop.png" });
    await search.fill("NO_SUCH_SYMBOL");
    await expect(drawer.getByRole("status")).toHaveText("未找到标的，仅支持按代码或交易所搜索");
    await expect(drawer.locator(".wl-tile")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "选择标的", exact: true }),
    ).toBeFocused();
    expect(calls).toEqual([]);
  });

  test("公司图标使用本地素材、透明容器并补齐缺失标识", async ({ page }) => {
    const externalImages = [];
    page.on('request', request => {
      if (request.resourceType() === 'image' && !request.url().startsWith(BASE)) externalImages.push(request.url());
    });
    const drawer = await openWatchlist(page);
    const search = drawer.getByRole('searchbox', { name: '搜索标的', exact: true });
    for (const symbol of ['ASML', 'LRCX', 'MRVL', 'KLAC', 'MPWR']) {
      await search.fill(symbol);
      const logo = drawer.getByRole('button', { name: `选择 ${symbol}`, exact: true }).locator('.wl-company-logo');
      const file = `${symbol}.${symbol === 'MPWR' ? 'png' : 'svg'}`;
      await expectBundledLogoOrText(logo, 'companies', file, symbol.slice(0, 2));
      expect(await logo.evaluate(el => getComputedStyle(el).backgroundColor)).toBe('rgba(0, 0, 0, 0)');
      expect(await logo.evaluate(el => getComputedStyle(el).borderTopWidth)).toBe('0px');
    }
    await search.fill('GLXY');
    await expect(drawer.locator('.wl-company-monogram')).toHaveText('GL');
    expect(externalImages).toEqual([]);
  });

  test("行情错误在标的面板与图表之间只显示一次", async ({ page }) => {
    await page.addInitScript(() => { localStorage.setItem("ab-symbol", "XOM"); localStorage.setItem("ab-exchange", "NYSE"); }); // a tile never shows an error
    await page.route("**/api/bars?*", (route) => route.fulfill({
      status: 503,
      json: { error: "Market data fixture unavailable" },
    }));
    const drawer = await openWatchlist(page);
    const message = "暂时无法取得行情，请稍后重试。";
    await expect(drawer.getByRole("alert")).toHaveText(message);
    await expect(page.getByRole("alert")).toHaveCount(1);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("alert")).toHaveText(message);
    await expect(page.getByRole("alert")).toHaveCount(1);
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    await expect(drawer.getByRole("alert")).toHaveText(message);
    await expect(page.getByRole("alert")).toHaveCount(1);
  });

  test("添加与取消收藏保留持久化行为，验证失败不添加虚构标的", async ({
    page,
  }) => {
    const drawer = await openWatchlist(page);
    await drawer.getByRole("button", { name: "添加标的", exact: true }).click();
    const symbol = drawer.getByRole("textbox", {
      name: "添加自选代码",
      exact: true,
    });
    await expect(symbol).toBeFocused();
    await expect(drawer.getByRole("textbox", { name: "股票代码", exact: true })).toHaveCount(1);
    await symbol.fill("NASDAQ:AAPL");
    await symbol.press("Enter");
    const favorites = drawer.getByRole("region", { name: "自选", exact: true });
    await expect(
      favorites.getByRole("button", { name: "选择 AAPL，210.50，-2.09%", exact: true }),
    ).toBeVisible();
    expect(
      await page.evaluate(() =>
        JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")),
      ),
    ).toContain("NASDAQ:AAPL");
    await favorites
      .getByRole("button", { name: "取消收藏 AAPL", exact: true })
      .click();
    await expect(
      favorites.getByRole("button", { name: "选择 AAPL" }),
    ).toHaveCount(0);
    expect(
      await page.evaluate(() =>
        JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")),
      ),
    ).not.toContain("NASDAQ:AAPL");
    await drawer.getByRole("button", { name: "添加标的", exact: true }).click();
    await symbol.fill("UNKNOWN");
    await symbol.press("Enter");
    await expect(drawer.getByRole("alert")).toHaveText("未找到报价");
    expect(
      await page.evaluate(() =>
        JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")),
      ),
    ).not.toContain("NASDAQ:UNKNOWN");
  });

  test("保存的 NYSE:QBTS 自选，点击按 NASDAQ 请求", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("ab-watchlist-favs:preview", JSON.stringify(["NYSE:QBTS"])));
    const drawer = await openWatchlist(page);
    const request = page.waitForRequest((r) => r.url().includes("/api/bars?") && new URL(r.url()).searchParams.get("symbol") === "QBTS");
    await drawer.getByRole("region", { name: "自选", exact: true }).getByRole("button", { name: /^选择 QBTS/ }).click();
    expect(Object.fromEntries(new URL((await request).url()).searchParams)).toMatchObject({ symbol: "QBTS", exchange: "NASDAQ" });
  });

  test("保存 NYSE:QBTS 时，NASDAQ:QBTS 方块已是收藏，取消收藏删掉保存的条目，再收藏存 NASDAQ:QBTS", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("ab-watchlist-favs:preview", JSON.stringify(["NYSE:QBTS"])));
    const drawer = await openWatchlist(page);
    const stored = () => page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")));
    const unstar = drawer.getByRole("button", { name: "取消收藏 QBTS", exact: true });
    await expect(unstar).toHaveCount(2);
    await unstar.last().click();
    await expect.poll(stored).toEqual([]);
    await expect(unstar).toHaveCount(0);
    await drawer.getByRole("button", { name: "收藏 QBTS", exact: true }).click();
    await expect.poll(stored).toEqual(["NASDAQ:QBTS"]);
  });

  test("裸代码使用报价服务解析的交易所，无交易所时要求输入 交易所:代码", async ({ page }) => {
    const drawer = await openWatchlist(page);
    await drawer.getByRole("button", { name: "添加标的", exact: true }).click();
    const symbol = drawer.getByRole("textbox", { name: "添加自选代码", exact: true });
    await symbol.fill("BA");
    await symbol.press("Enter");
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")))).toContain("NYSE:BA");
    await expect(drawer.getByRole("region", { name: "自选", exact: true }).getByRole("button", { name: "选择 BA，180.00，+1.12%", exact: true })).toBeVisible();
    await drawer.getByRole("button", { name: "添加标的", exact: true }).click();
    await symbol.fill("ZZZ");
    await symbol.press("Enter");
    await expect(drawer.getByRole("alert")).toContainText("交易所:代码");
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")))).toEqual(["NASDAQ:NVDA", "NYSE:BA"]);
    await symbol.fill("NYSE:ZZZ");
    await symbol.press("Enter");
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")))).toContain("NYSE:ZZZ");
  });

  test("今日精选为空时按钮停用并写明暂无，有数据时状态行带精选日期", async ({ page }) => {
    let empty = true;
    await page.route("**/api/picks", (route) => route.fulfill({
      json: empty ? { picks: [], file: null, date: null } : { picks: [{ symbol: "MSFT" }], file: "Selected-2026-10-21.json", date: "2026-10-21" },
    }));
    const drawer = await openWatchlist(page);
    await drawer.getByRole("button", { name: "今日精选", exact: true }).click();
    const none = drawer.getByRole("button", { name: "暂无今日精选", exact: true });
    await expect(none).toBeDisabled();
    await expect(drawer.getByRole("status")).toHaveCount(0);
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")))).toEqual(["NASDAQ:NVDA"]);
    await page.reload();
    empty = false;
    const next = await openWatchlist(page);
    await next.getByRole("button", { name: "今日精选", exact: true }).click();
    await expect(next.getByRole("status")).toHaveText("2026-10-21 精选，已加入 1 个标的");
  });

  test("今日精选的裸代码按报价解析交易所，无交易所的跳过并说明", async ({ page }) => {
    await page.route("**/api/picks", (route) => route.fulfill({
      json: { picks: [{ symbol: "BA" }, { symbol: "MSFT" }, { symbol: "ZZZ" }, { symbol: "TSM", exchange: "NYSE" }], file: "test-picks.json" },
    }));
    const drawer = await openWatchlist(page);
    await drawer.getByRole("button", { name: "今日精选", exact: true }).click();
    await expect(drawer.getByRole("status")).toHaveText("已加入 3 个标的，1 个未能确定交易所");
    expect((await page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")))).sort()).toEqual(["NASDAQ:MSFT", "NASDAQ:NVDA", "NYSE:BA", "NYSE:TSM"]);
  });

  test("新标的快照准备中不会误报未找到，只在等待期后核验一次", async ({ page }) => {
    await page.clock.install({ time: new Date('2026-10-20T12:00:00Z') });
    // The second AAPL-only request validates the pending add. Once added, the shared market store
    // fetches the newly subscribed symbol in one further AAPL-only request.
    let ready = false, calls = 0, refreshes = 0;
    await page.route('**/api/quotes?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      if (!symbols.includes('AAPL')) return route.fulfill({ json: { quotes: { NVDA: quotes.NVDA } } });
      if (symbols.length > 1) refreshes++;
      else calls++;
      return route.fulfill({ json: ready
        ? { quotes: { AAPL: quotes.AAPL } }
        : { quotes: {}, pending: ['AAPL'], retryAfterSeconds: 60 } });
    });
    const drawer = await openWatchlist(page);
    await drawer.getByRole('button', { name: '添加标的', exact: true }).click();
    await drawer.getByRole('textbox', { name: '添加自选代码', exact: true }).fill('NASDAQ:AAPL');
    await drawer.getByRole('button', { name: '添加', exact: true }).click();
    await expect(drawer.locator('.ui-state-loading')).toHaveText('正在加载报价');
    await expect(drawer.getByRole('alert')).toHaveCount(0);
    expect(calls).toBe(1);
    ready = true;
    await page.clock.fastForward(59000);
    expect(calls).toBe(1);
    await page.clock.fastForward(1000);
    await expect(drawer.getByRole('region', { name: '自选', exact: true }).getByRole('button', { name: '选择 AAPL' })).toBeVisible();
    await expect.poll(() => calls).toBe(3);
    expect(refreshes).toBeGreaterThan(0);
    await expect(drawer.locator('.ui-state-loading')).toHaveCount(0);
  });

  test("新标的重试后仍无报价才显示错误", async ({ page }) => {
    await page.clock.install({ time: new Date('2026-10-20T12:00:00Z') });
    await page.route('**/api/quotes?*', route => {
      const symbols = new URL(route.request().url()).searchParams.get('symbols').split(',');
      if (!symbols.includes('AAPL')) return route.fulfill({ json: { quotes: { NVDA: quotes.NVDA } } });
      return route.fulfill({ json: { quotes: {}, pending: ['AAPL'], retryAfterSeconds: 60 } });
    });
    const drawer = await openWatchlist(page);
    await drawer.getByRole('button', { name: '添加标的', exact: true }).click();
    await drawer.getByRole('textbox', { name: '添加自选代码', exact: true }).fill('NASDAQ:AAPL');
    await drawer.getByRole('button', { name: '添加', exact: true }).click();
    await expect(drawer.locator('.ui-state-loading')).toHaveText('正在加载报价');
    await page.clock.fastForward(60000);
    await expect(drawer.getByRole('alert')).toContainText('暂无报价，请稍后再试');
    await expect(drawer.locator('.ui-state-loading')).toHaveCount(0);
  });

  test("今日精选仅点击时读取并正确处理交易所前缀与重复标的", async ({
    page,
  }) => {
    let picksCalls = 0;
    await page.route("**/api/picks", (route) => {
      picksCalls += 1;
      return route.fulfill({
        json: {
          picks: [
            { symbol: "NYSE:TSM" },
            { symbol: "MSFT" },
            { symbol: "NVDA" },
            { symbol: "MSFT" },
          ],
          file: "test-picks.json",
        },
      });
    });
    const drawer = await openWatchlist(page);
    expect(picksCalls).toBe(0);
    await drawer.getByRole("button", { name: "今日精选", exact: true }).click();
    await expect(drawer.getByRole("status")).toHaveText("已加入 2 个标的");
    const stored = await page.evaluate(() =>
      JSON.parse(localStorage.getItem("ab-watchlist-favs:preview")),
    );
    expect(stored.sort()).toEqual(["NASDAQ:MSFT", "NASDAQ:NVDA", "NYSE:TSM"]);
    expect(picksCalls).toBe(1);
    const tsm = drawer
      .getByRole("region", { name: "自选", exact: true })
      .getByRole("button", { name: "选择 TSM", exact: true });
    await expect(tsm.locator(".wl-price")).toHaveText("—");
    await expect(tsm.locator(".wl-price")).not.toHaveClass(/is-(up|down)/);
  });

  test('裸代码有日线回退但交易所仍 pending 时等待快照后添加', async ({ page }) => {
    await page.clock.install();
    let ready = false;
    await page.route('**/api/quotes?*', route => route.fulfill({ json: {
      quotes: { ANET: { price: 110, prevClose: 100, changePct: 10, exchange: ready ? 'NYSE' : null, stale: !ready } },
      pending: ready ? [] : ['ANET'], retryAfterSeconds: 60,
    } }));
    const drawer = await openWatchlist(page);
    await drawer.getByRole('button', { name: '添加标的', exact: true }).click();
    await drawer.getByRole('textbox', { name: '添加自选代码', exact: true }).fill('ANET');
    await drawer.getByRole('button', { name: '添加', exact: true }).click();
    await expect(drawer.locator('.ui-state-loading')).toHaveText('正在加载报价');
    await expect(drawer.getByRole('alert')).toHaveCount(0);
    ready = true;
    await page.clock.fastForward(60_000);
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('ab-watchlist-favs:preview')))).toContain('NYSE:ANET');
  });

  test("超过 30 个自选会请求后续报价，不再显示价格上限", async ({ page }) => {
    const many = Array.from({ length: 31 }, (_, index) => `NASDAQ:T${index}`);
    await page.addInitScript((favorites) => localStorage.setItem("ab-watchlist-favs:preview", JSON.stringify(favorites)), many);
    const requested = [];
    await page.route("**/api/quotes?*", route => {
      requested.push(new URL(route.request().url()).searchParams.get("symbols").split(","));
      return route.fulfill({ json: { quotes: {} } });
    });
    const drawer = await openWatchlist(page);
    await expect(drawer.getByText("仅前 30 个自选显示行情", { exact: true })).toHaveCount(0);
    await expect.poll(() => requested.flat().includes("T30")).toBe(true);
    expect(requested.every(batch => batch.length <= 50)).toBe(true);
  });

  test("行情请求失败时显示重试行，修复后点击重试恢复报价", async ({ page }) => {
    let failing = true;
    await page.route("**/api/quotes?*", (route) => failing
      ? route.fulfill({ status: 500, json: { error: "Quote fixture failure" } })
      : route.fulfill({ json: { quotes: { NVDA: quotes.NVDA } } }));
    const drawer = await openWatchlist(page);
    const retry = drawer.getByRole("alert").filter({ hasText: "行情加载失败" });
    await expect(retry).toBeVisible();
    await expect(drawer.getByRole("region", { name: "自选", exact: true }).locator(".wl-price")).toHaveText("—");
    failing = false;
    await retry.getByRole("button", { name: "重试", exact: true }).click();
    await expect(drawer.getByRole("region", { name: "自选", exact: true }).locator(".wl-price")).toHaveText("123.45");
    await expect(retry).toHaveCount(0);
  });

  test("后续行情失败不清除已显示的报价", async ({ page }) => {
    const drawer = await openWatchlist(page);
    const favorites = drawer.getByRole("region", { name: "自选", exact: true });
    await expect(favorites.locator(".wl-price")).toHaveText("123.45");
    await page.route("**/api/quotes?*", (route) => route.fulfill({ status: 500, json: { error: "Quote fixture failure" } }));
    await drawer.getByRole("button", { name: "收藏 AAPL" }).first().click();
    await expect(drawer.getByRole("alert").filter({ hasText: "行情加载失败" })).toBeVisible();
    await expect(favorites.locator(".wl-price").first()).toHaveText("123.45");
  });

  test("期货在所有分组之后，方块内不显示每跳价值但标签保留", async ({ page }) => {
    const drawer = await openWatchlist(page);
    const futures = drawer.getByRole("region", { name: "期货", exact: true });
    for (const [name, tick] of [["MES", "$1.25"], ["MCL", "$1"], ["MGC", "$1"], ["MNQ", "$0.50"]]) {
      const tile = futures.getByRole("button", { name: `选择 ${name}，每跳 ${tick}，7000.00，+1.00%`, exact: true });
      await expect(tile).toHaveAttribute("title", `选择 ${name}，每跳 ${tick}，7000.00，+1.00%`);
      await expect(tile).not.toContainText("每跳");
    }
    await expect(futures.locator(".wl-price").first()).toHaveClass(/is-up/);
    const order = await drawer.locator("section.wl-group").evaluateAll((sections) => sections.map((section) => section.querySelector("h3").textContent));
    expect(order.at(-1)).toBe("期货");
    expect(order.indexOf("自选")).toBe(0);
    await expect(drawer.locator(".wl-futures .wl-star")).toHaveCount(0);
  });

  test("快照覆盖全部 tile 且分批，不请求 MES1!", async ({ page }) => {
    const requests = [];
    await page.route("**/api/quotes?*", (route) => {
      const symbols = new URL(route.request().url()).searchParams.get("symbols").split(",");
      requests.push(symbols);
      return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter((symbol) => symbol.endsWith("=F")).map((symbol) => [symbol, { exchange: null, price: 7000, prevClose: 6930, changePct: 1 }])) } });
    });
    await openWatchlist(page);
    await expect.poll(() => requests.length).toBeGreaterThan(0);
    await expect.poll(() => new Set(requests.flat()).size).toBe(tileSymbols.length + 4);
    const all = requests.flat();
    expect(requests.every(batch => batch.length <= 50)).toBe(true);
    expect(all.some((symbol) => symbol.includes("!"))).toBe(false);
  });

  test("键盘选择期货用5分钟，再选股票用日线", async ({ page }) => {
    const errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    let drawer = await openWatchlist(page);
    const futureRequest = page.waitForRequest(
      (request) =>
        request.url().includes("/api/bars?") &&
        new URL(request.url()).searchParams.get("symbol") === "MES1!",
    );
    await drawer.getByRole("button", { name: "选择 MES，每跳 $1.25" }).focus();
    await page.keyboard.press("Enter");
    expect(
      new URL((await futureRequest).url()).searchParams.get("interval"),
    ).toBe("5m");
    await expect(drawer).toHaveCount(0);
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    drawer = page.getByRole("dialog", { name: "自选列表", exact: true });
    await drawer
      .getByRole("searchbox", { name: "搜索标的", exact: true })
      .fill("AAPL");
    const stockRequest = page.waitForRequest(
      (request) =>
        request.url().includes("/api/bars?") &&
        new URL(request.url()).searchParams.get("symbol") === "AAPL",
    );
    await drawer
      .getByRole("button", { name: "选择 AAPL" })
      .focus();
    await page.keyboard.press("Enter");
    expect(
      new URL((await stockRequest).url()).searchParams.get("interval"),
    ).toBe("1d");
    await expect(drawer).toHaveCount(0);
    expect(errors).toEqual([]);
  });

  test("方块为正方形，自选方块自上而下为图标、代码、现价，价格颜色对应涨跌", async ({ page }) => {
    for (const [width, height, columns] of [[1440, 900, null], [390, 844, 3]]) {
      await page.setViewportSize({ width, height });
      const drawer = await openWatchlist(page);
      await drawer.getByRole("button", { name: "添加标的", exact: true }).click();
      const add = drawer.getByRole("textbox", { name: "添加自选代码", exact: true });
      await add.fill("NASDAQ:AAPL");
      await add.press("Enter");
      const favorites = drawer.getByRole("region", { name: "自选", exact: true });
      const nvda = favorites.getByRole("button", { name: "选择 NVDA，123.45，+1.25%", exact: true });
      const aapl = favorites.getByRole("button", { name: "选择 AAPL，210.50，-2.09%", exact: true });
      await expect(aapl).toBeVisible();
      await expect(nvda.locator(".wl-price")).toHaveClass(/is-up/);
      await expect(aapl.locator(".wl-price")).toHaveClass(/is-down/);
      await expect(nvda).toHaveAttribute("aria-pressed", "true");
      await expect(aapl).toHaveAttribute("aria-pressed", "false");
      await settle(page);
      // Stock groups are rows: logo, symbol, then the price at the row's end.
      const [logo, sym, price] = await Promise.all(
        [".wl-company-logo", ".wl-sym", ".wl-price"].map((selector) => nvda.locator(selector).boundingBox()),
      );
      expect(logo.x + logo.width).toBeLessThanOrEqual(sym.x + 1);
      expect(sym.x + sym.width).toBeLessThanOrEqual(price.x + 1);
      const rows = await drawer.locator(".wl-group:not(.wl-futures) .wl-tile").evaluateAll((nodes) => nodes.map((node) => {
        const box = node.getBoundingClientRect();
        return { width: box.width, height: box.height, list: node.parentElement.getBoundingClientRect().width };
      }));
      expect(rows.length).toBeGreaterThan(10);
      for (const row of rows) {
        expect(row.height).toBeGreaterThanOrEqual(44);
        expect(row.height).toBeLessThanOrEqual(56);
        expect(Math.abs(row.width - row.list)).toBeLessThanOrEqual(2);
      }
      // Futures stay square tiles.
      const tiles = await drawer.locator(".wl-futures .wl-tile").evaluateAll((nodes) => nodes.map((node) => {
        const box = node.getBoundingClientRect();
        return { width: box.width, height: box.height };
      }));
      expect(tiles.length).toBeGreaterThan(3);
      for (const tile of tiles) expect(Math.abs(tile.width - tile.height)).toBeLessThanOrEqual(2);
      if (columns) {
        expect(await drawer.locator(".wl-futures .wl-tiles").evaluate((node) => getComputedStyle(node).gridTemplateColumns.split(" ").length)).toBe(columns);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        expect(await drawer.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
        expect(await drawer.locator(".wl-groups").evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
      }
      await page.keyboard.press("Escape");
      await expect(drawer).toHaveCount(0);
    }
  });

  test("没有现价的方块显示破折号且不带涨跌色", async ({ page }) => {
    const drawer = await openWatchlist(page);
    const semis = drawer.getByRole("region", { name: "半导体", exact: true });
    const smci = semis.getByRole("button", { name: "选择 SMCI", exact: true });
    await expect(smci.locator(".wl-price")).toHaveText("—");
    await expect(smci.locator(".wl-price")).not.toHaveClass(/is-(up|down)/);
  });

  test("方块现价下方显示带符号涨跌幅，无百分比或无现价时不画这一行", async ({ page }) => {
    await page.route("**/api/quotes?*", (route) => {
      const symbols = new URL(route.request().url()).searchParams.get("symbols").split(",");
      const body = Object.fromEntries(symbols.filter((symbol) => quotes[symbol]).map((symbol) => [symbol, symbol === "MSFT" ? { exchange: "NASDAQ", price: 430.25 } : quotes[symbol]]));
      return route.fulfill({ json: { quotes: body } });
    });
    const drawer = await openWatchlist(page);
    const tile = (name) => drawer.locator(".wl-tile").filter({ has: page.locator(".wl-sym", { hasText: new RegExp(`^${name}$`) }) }).first();
    await expect(tile("NVDA").locator(".wl-change")).toHaveText("+1.25%");
    await expect(tile("NVDA").locator(".wl-change")).toHaveClass(/is-up/);
    await expect(tile("ZZZ").locator(".wl-change")).toHaveCount(0);
    await expect(tile("MSFT").locator(".wl-price")).toHaveText("430.25");
    await expect(tile("MSFT").locator(".wl-change")).toHaveCount(0);
    await expect(tile("SMCI").locator(".wl-price")).toHaveText("—");
    await expect(tile("SMCI").locator(".wl-change")).toHaveCount(0);
    await expect(tile("MES").locator(".wl-change")).toHaveText("+1.00%");
    await expect(tile("MES").locator(".wl-change")).toHaveClass(/is-up/);
  });

  test("下跌方块显示负号与 is-down，持平显示 0.00% 且不带涨跌色", async ({ page }) => {
    const drawer = await openWatchlist(page);
    await drawer.getByRole("button", { name: "添加标的", exact: true }).click();
    const add = drawer.getByRole("textbox", { name: "添加自选代码", exact: true });
    await add.fill("NASDAQ:AAPL");
    await add.press("Enter");
    const aapl = drawer.getByRole("region", { name: "自选", exact: true }).getByRole("button", { name: "选择 AAPL，210.50，-2.09%", exact: true });
    await expect(aapl.locator(".wl-change")).toHaveText("-2.09%");
    await expect(aapl.locator(".wl-change")).toHaveClass(/is-down/);
  });

  test("最窄方块里长涨跌幅、五位价格与过期后缀都不溢出", async ({ page }) => {
    await page.route("**/api/quotes?*", (route) => {
      const symbols = new URL(route.request().url()).searchParams.get("symbols").split(",");
      const long = { exchange: null, price: 28534, prevClose: 32550, changePct: -12.34, stale: true, asOf: "2026-10-28T20:00:00Z" };
      return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter((symbol) => quotes[symbol]).map((symbol) => [symbol, symbol === "MNQ=F" || symbol === "NVDA" ? long : quotes[symbol]])) } });
    });
    await page.setViewportSize({ width: 320, height: 800 });
    const drawer = await openWatchlist(page);
    // The tile and its parts are measured separately, so wait for the drawer to stop moving.
    await waitForDrawerEntry(drawer);
    for (const name of ["NVDA", "MNQ"]) {
      const tile = drawer.locator(".wl-tile").filter({ has: page.locator(".wl-sym", { hasText: new RegExp(`^${name}$`) }) }).first();
      await expect(tile.locator(".wl-change")).toHaveText("-12.34%");
      await expect(tile.locator(".wl-price")).toHaveText("28534.00 过期");
      const box = await tile.boundingBox();
      // NVDA is a stock row (full width); MNQ is a square futures tile.
      if (name === "MNQ") expect(Math.abs(box.width - box.height)).toBeLessThanOrEqual(2);
      expect(box.width).toBeGreaterThanOrEqual(90);
      expect(await tile.evaluate((node) => node.scrollWidth <= node.clientWidth && node.querySelector(".wl-select").scrollHeight <= node.querySelector(".wl-select").clientHeight)).toBe(true);
      const inner = await tile.locator(".wl-select").boundingBox();
      for (const selector of [".wl-company-logo, .wl-avatar", ".wl-sym", ".wl-price", ".wl-change"]) {
        const part = await tile.locator(selector).first().boundingBox();
        expect(part.x).toBeGreaterThanOrEqual(inner.x - 0.5);
        expect(part.x + part.width).toBeLessThanOrEqual(inner.x + inner.width + 0.5);
        expect(part.y).toBeGreaterThanOrEqual(inner.y - 0.5);
        expect(part.y + part.height).toBeLessThanOrEqual(inner.y + inner.height + 0.5);
      }
      expect(await tile.locator(".wl-price, .wl-change").evaluateAll((nodes) => nodes.every((node) => node.scrollWidth <= node.clientWidth))).toBe(true);
    }
  });

  test.describe("触屏", () => {
    test.use({ hasTouch: true, isMobile: true });
    test("English controls, narrow screens and reduced transparency retain readable material surfaces", async ({
      page,
    }) => {
      await page.route("**/companies/NVDA.png", (route) => route.abort());
      await page.setViewportSize({ width: 320, height: 812 });
      const session = await page.context().newCDPSession(page);
      await session.send("Emulation.setEmulatedMedia", {
        features: [
          { name: "prefers-reduced-motion", value: "reduce" },
          { name: "prefers-reduced-transparency", value: "reduce" },
        ],
      });
      const drawer = await openWatchlist(page, true);
      const symbol = drawer.getByRole("textbox", { name: "Symbol", exact: true });
      await expect(symbol).toBeFocused();
      await drawer.getByRole("button", { name: "Add symbol", exact: true }).click();
      await expect(drawer.getByRole("textbox", { name: "Symbol to add to watchlist", exact: true })).toBeFocused();
      await expect(symbol).toHaveCount(1);
      await drawer.getByRole("button", { name: "Add symbol", exact: true }).click();
      await expect(
        drawer.getByRole("searchbox", { name: "Search symbols", exact: true }),
      ).toBeVisible();
      await expect(
        drawer.getByRole("button", { name: "Top picks", exact: true }),
      ).toBeVisible();
      await expect(
        drawer.getByRole("heading", { name: "Semiconductors", exact: true }),
      ).toBeVisible();
      await expect(
        drawer
          .getByRole("region", { name: "Favorites", exact: true })
          .locator(".wl-company-monogram"),
      ).toHaveText("NV");
      expect(
        await drawer.evaluate(
          (element) => getComputedStyle(element).backdropFilter,
        ),
      ).toBe("none");
      expect(
        await drawer.evaluate(
          (element) => getComputedStyle(element).animationName,
        ),
      ).toBe("none");
      for (const width of [320, 375, 414, 768]) {
        await page.setViewportSize({ width, height: 812 });
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth),
        ).toBeLessThanOrEqual(width);
        expect(
          await drawer.evaluate(
            (element) => element.scrollWidth <= element.clientWidth,
          ),
        ).toBe(true);
      }
      await page.setViewportSize({ width: 375, height: 812 });
      await drawer.screenshot({
        path: "/tmp/kairo-watchlist-mobile.png",
        animations: "disabled",
      });
      // Coarse pointer: the tile is the 44px+ target, the corner star is at least 32px and always visible.
      const star = drawer.locator(".wl-star").nth(1);
      const touch = await star.boundingBox();
      expect(touch.width).toBeGreaterThanOrEqual(32);
      expect(touch.height).toBeGreaterThanOrEqual(32);
      await expect(star).toHaveCSS("opacity", "1");
      const tile = await drawer.locator(".wl-select").first().boundingBox();
      expect(tile.width).toBeGreaterThanOrEqual(44);
      expect(tile.height).toBeGreaterThanOrEqual(44);
    });
  });
  test("深色实底抽屉在320px保留多列期货，焦点循环且长列表仅内部滚动", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const drawer = await openWatchlist(page);
    await page.evaluate(() => {
      document.documentElement.dataset.theme = "dark";
    });
    const geometry = await drawer.evaluate((element) => {
      const computed = getComputedStyle(element);
      const rgb = computed.backgroundColor.match(/[\d.]+/g).map(Number);
      const groups = element.querySelector(".wl-groups");
      return {
        rgb,
        width: element.clientWidth,
        scroll: element.scrollWidth,
        listClient: groups.clientHeight,
        listScroll: groups.scrollHeight,
        columns: getComputedStyle(
          element.querySelector(".wl-futures .wl-tiles"),
        ).gridTemplateColumns.split(" ").length,
      };
    });
    expect(Math.max(...geometry.rgb.slice(0, 3))).toBeLessThan(110);
    expect(geometry.rgb.length === 3 || geometry.rgb[3] === 1).toBe(true);
    expect(geometry.scroll).toBeLessThanOrEqual(geometry.width);
    expect(geometry.columns).toBeGreaterThanOrEqual(2);
    expect(geometry.listScroll).toBeGreaterThan(geometry.listClient);
    const controls = drawer.locator("button:not(:disabled),input");
    await controls.last().focus();
    await page.keyboard.press("Tab");
    await expect(controls.first()).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await expect(controls.last()).toBeFocused();
    await drawer
      .getByRole("searchbox", { name: "搜索标的", exact: true })
      .focus();
    await settle(page);
    await drawer.locator(".wl-groups").evaluate((element) => {
      element.scrollTop = 0;
    });
    await drawer.screenshot({
      path: "/tmp/kairo-watchlist-dark-320.png",
      animations: "disabled",
    });
    await page.keyboard.press("Escape");
    await expect(
      page.getByRole("button", { name: "选择标的", exact: true }),
    ).toBeFocused();
  });
});

async function mockWatchlistOwners(page, delayA = false, writeFails = false, slowWrite = false) {
  await page.addInitScript(() => {
    localStorage.setItem("ab-lang", "zh");
    localStorage.setItem("ab-theme", "light");
    localStorage.setItem("ab-watchlist-favs", JSON.stringify(["NYSE:TSM"]));
    localStorage.setItem("ab-watchlist-favs:user-A", JSON.stringify(["NASDAQ:NVDA"]));
    localStorage.setItem("ab-watchlist-favs:signed-out", JSON.stringify(["NASDAQ:AAPL"]));
    localStorage.setItem("ab-watchlist-favs:user-B", JSON.stringify(["NASDAQ:MSFT"]));
    sessionStorage.setItem("kairo-private-owner", "user-A");
  });
  await page.route("**/src/lib/supabase.ts*", (route) =>
    route.fulfill({
      contentType: "application/javascript",
      body: `
        let session={access_token:'token-A',user:{id:'A',email:'A@example.test'}};
        const callbacks=new Set();
        window.__authSwitch=id=>{session=id?{access_token:'token-'+id,user:{id,email:id+'@example.test'}}:null;for(const callback of callbacks)callback(session?'SIGNED_IN':'SIGNED_OUT',session)};
        window.__watchlistAPending=false;
        window.__watchlistWrites=0;
        window.__watchlistWrite=async()=>{window.__watchlistWrites+=1;if(${slowWrite})await new Promise(resolve=>{window.__releaseWrite=resolve});return{error:${writeFails}?{message:'new row violates row-level security policy',code:'42501',status:403}:null}};
        export const supabaseEnabled=true;
        export const supabase={auth:{
          getSession:async()=>({data:{session}}),
          onAuthStateChange:callback=>{callbacks.add(callback);return{data:{subscription:{unsubscribe:()=>callbacks.delete(callback)}}}},
          getUser:async()=>({data:{user:session?.user||null}}),
          signOut:async()=>{window.__authSwitch(null);return{error:null}},
        },from:table=>table==='watchlist'?{
          select:()=>session?.user.id==='A'&&${delayA}
            ?new Promise(resolve=>{window.__watchlistAPending=true;window.__releaseWatchlistA=()=>resolve({data:[{exchange:'NASDAQ',symbol:'NVDA'}],error:null})})
            :Promise.resolve({data:session?.user.id==='A'?[{exchange:'NASDAQ',symbol:'NVDA'}]:[],error:null}),
          upsert:()=>window.__watchlistWrite(),delete:()=>({eq:()=>({eq:()=>({eq:()=>window.__watchlistWrite()})})}),
        }:{select:()=>({eq:()=>({maybeSingle:async()=>({data:{use_trade_notes:false},error:null})})})}};
      `,
    }),
  );
  await page.route("**/api/**", (route) =>
    route.fulfill({ status: 503, json: { error: "Watchlist owner fixture" } }),
  );
}

test.describe("自选账户隔离", () => {
  test("A 退出后访客保留自己的收藏，B 的远端空列表清除旧缓存", async ({ page }) => {
    await mockWatchlistOwners(page);
    let drawer = await openWatchlist(page);
    await expect(drawer.getByRole("region", { name: "自选" }).getByRole("button", { name: "选择 NVDA" })).toBeVisible();
    expect(await page.evaluate(() => localStorage.getItem("ab-watchlist-favs"))).toBe(null);

    await page.evaluate(() => window.__authSwitch(null));
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem("kairo-private-owner"))).toBe("signed-out");
    await expect(drawer).toHaveCount(0);
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    drawer = page.getByRole("dialog", { name: "自选列表" });
    await expect(drawer.getByRole("region", { name: "自选" }).getByRole("button", { name: "选择 AAPL" })).toBeVisible();
    await drawer.getByRole("button", { name: "收藏 MSFT" }).first().click();
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:signed-out")))).toContain("NASDAQ:MSFT");
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:user-A")))).toEqual(["NASDAQ:NVDA"]);

    await page.evaluate(() => window.__authSwitch("B"));
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem("kairo-private-owner"))).toBe("user-B");
    await expect(drawer).toHaveCount(0);
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    drawer = page.getByRole("dialog", { name: "自选列表" });
    await expect(drawer.getByRole("region", { name: "自选" })).toHaveCount(0);
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:user-B")))).toEqual([]);

    await page.evaluate(() => window.__authSwitch(null));
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem("kairo-private-owner"))).toBe("signed-out");
    await expect(drawer).toHaveCount(0);
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    drawer = page.getByRole("dialog", { name: "自选列表" });
    await expect(drawer.getByRole("region", { name: "自选" }).getByRole("button", { name: "选择 MSFT" })).toBeVisible();
  });

  test("远端写入失败时撤销本地收藏变更", async ({ page }) => {
    await mockWatchlistOwners(page, false, true);
    const drawer = await openWatchlist(page);
    const stored = () => page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:user-A")));
    await drawer.getByRole("button", { name: "收藏 MSFT" }).first().click();
    await expect(drawer.getByRole("button", { name: "收藏 MSFT" }).first()).toHaveAttribute("aria-pressed", "false");
    await expect(drawer.getByRole("alert").filter({ hasText: "保存失败，已撤回修改" })).toBeVisible();
    await expect.poll(stored).toEqual(["NASDAQ:NVDA"]);
    await drawer.getByRole("button", { name: "取消收藏 NVDA" }).first().click();
    await expect(drawer.getByRole("button", { name: "取消收藏 NVDA" }).first()).toHaveAttribute("aria-pressed", "true");
    await expect(drawer.getByRole("alert").filter({ hasText: "保存失败，已撤回修改" })).toBeVisible();
    await expect.poll(stored).toEqual(["NASDAQ:NVDA"]);
  });
  test("远端写入失败后收藏状态恢复，提示数秒后自行消失", async ({ page }) => {
    await mockWatchlistOwners(page, false, true);
    const drawer = await openWatchlist(page);
    const star = drawer.getByRole("button", { name: "收藏 MSFT" }).first();
    await star.click();
    const message = drawer.getByRole("alert").filter({ hasText: "保存失败，已撤回修改" });
    await expect(message).toBeVisible();
    await expect(star).toHaveAttribute("aria-pressed", "false");
    await expect(message).toHaveCount(0, { timeout: 8000 });
    await expect(star).toHaveAttribute("aria-pressed", "false");
  });
  test("星标连点在写入完成前只发一次请求，完成后下一次点击才发下一次", async ({ page }) => {
    await mockWatchlistOwners(page, false, false, true);
    const drawer = await openWatchlist(page);
    const writes = () => page.evaluate(() => window.__watchlistWrites);
    await drawer.getByRole("button", { name: "收藏 MSFT" }).first().dblclick();
    await expect.poll(writes).toBe(1);
    const on = drawer.getByRole("button", { name: "取消收藏 MSFT" }).first();
    await expect(on).toHaveAttribute("aria-pressed", "true");
    await expect(on).toHaveAttribute("aria-busy", "true");
    // Closing and reopening the drawer keeps the in-flight guard.
    await page.keyboard.press("Escape");
    await expect(drawer).toHaveCount(0);
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    await expect(on).toHaveAttribute("aria-busy", "true");
    // A forced click can run while the entering drawer is still offscreen.
    await waitForDrawerEntry(drawer);
    // The busy star is aria-disabled; force the click a user can still make on it.
    await on.click({ force: true });
    expect(await writes()).toBe(1);
    await page.evaluate(() => window.__releaseWrite());
    await expect(on).not.toHaveAttribute("aria-busy", "true");
    expect(await writes()).toBe(1);
    await on.click();
    await expect.poll(writes).toBe(2);
    await page.evaluate(() => window.__releaseWrite());
    await expect(drawer.getByRole("button", { name: "收藏 MSFT" }).first()).toHaveAttribute("aria-pressed", "false");
    expect(await writes()).toBe(2);
  });
  test("A 的迟到请求不会覆盖 B 的空收藏", async ({ page }) => {
    await mockWatchlistOwners(page, true);
    await openWatchlist(page);
    await expect.poll(() => page.evaluate(() => window.__watchlistAPending)).toBe(true);
    await page.evaluate(() => window.__authSwitch("B"));
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem("kairo-private-owner"))).toBe("user-B");
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:user-B")))).toEqual([]);
    await page.evaluate(() => window.__releaseWatchlistA());
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem("ab-watchlist-favs:user-B")))).toEqual([]);
  });
});

const tileSource = require('node:fs').readFileSync(require('node:path').join(__dirname, '../web/src/lib/sectors.ts'), 'utf8').split('export const SECTORS = {')[1].split('\n};')[0];
const tileSymbols = [...tileSource.matchAll(/(?:NASDAQ|NYSE|AMEX|CBOE):([A-Z0-9.]+)/g)].map(match => match[1]);

test.describe('tile quote coverage', () => {
  async function setupTiles(page, { missing = '', favorites = [], live = 'NVDA', stale = [] } = {}) {
    await require('./helpers/account').mockAccount(page, { signedIn: favorites.length > 0 });
    await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-engine', 'false'); });
    await page.route('**/src/lib/supabaseHelpers.ts*', route => route.fulfill({ contentType: 'application/javascript', body: `
      export async function loadUserWatchlist() { return { favorites: new Set(${JSON.stringify(favorites)}) }; }
      export async function syncWatchlistItem() {}
      export async function loadUserSettings() { return { use_trade_notes: false }; }
      export async function updateUserSettings() {}
    ` }));
    const requested = [];
    await page.route('**/api/**', route => {
      const url = new URL(route.request().url());
      if (url.pathname === '/api/sentiment') return route.fulfill({ status: 404, json: { error: 'not configured' } });
      if (url.pathname === '/api/quotes') {
        const symbols = url.searchParams.get('symbols').split(',');
        requested.push({ symbols, authorization: route.request().headers().authorization });
        return route.fulfill({ json: { quotes: Object.fromEntries(symbols.filter(symbol => symbol !== missing).map(symbol => [symbol, { price: 100.25, prevClose: 100, changePct: .25, stale: stale.includes(symbol), asOf: '2026-10-28T20:00:00Z' }])), pending: missing ? [missing] : [] } });
      }
      if (url.pathname === '/api/spark') return route.fulfill({ json: { [live]: { timestamp: [1, 2], close: [122, 124], previousClose: 100 } } });
      if (url.pathname === '/api/bars') return route.fulfill({ json: { bars } });
      return route.fulfill({ json: { articles: [], rows: [], sources: [], entries: [], sectors: [], auth: {}, balance: 0 } });
    });
    return requested;
  }

  test('匿名所有行业 tile 包含三十之后都有报价，按五十个分批', async ({ page }) => {
    const requests = await setupTiles(page);
    const drawer = await openWatchlist(page);
    const tiles = drawer.locator('.wl-group:not(.wl-futures) .wl-tile');
    await expect(tiles).toHaveCount(tileSymbols.length);
    await expect.poll(() => tiles.locator('.wl-price').allTextContents()).toEqual(tileSymbols.map(symbol => symbol === 'NVDA' ? '124.00' : '100.25'));
    expect(new Set(requests.flatMap(request => request.symbols)).size).toBeGreaterThan(50);
    expect(requests.every(request => request.symbols.length <= 50 && !request.authorization)).toBe(true);
    expect(requests.length).toBeGreaterThan(1);
  });

  test('匿名缺少一个 ticker 时只有该 tile 显示破折号', async ({ page }) => {
    await setupTiles(page, { missing: 'ANET' });
    const drawer = await openWatchlist(page);
    const tiles = drawer.locator('.wl-group:not(.wl-futures) .wl-tile');
    await expect.poll(() => tiles.locator('.wl-price').allTextContents()).toEqual(tileSymbols.map(symbol => symbol === 'ANET' ? '—' : symbol === 'NVDA' ? '124.00' : '100.25'));
  });

  test('日线回退报价显示过期状态及真实日期，实时价格优先', async ({ page }) => {
    await setupTiles(page, { stale: ['ANET', 'NVDA'] });
    const drawer = await openWatchlist(page);
    const anet = drawer.locator('.wl-tile').filter({ has: page.locator('.wl-sym', { hasText: /^ANET$/ }) });
    await expect(anet.locator('.wl-price')).toHaveText('100.25 过期');
    await expect(anet.locator('.wl-select')).toHaveAttribute('title', /行情已过期.*2026-10-28T20:00:00Z/);
    const nvda = drawer.locator('.wl-tile').filter({ has: page.locator('.wl-sym', { hasText: /^NVDA$/ }) });
    await expect(nvda.locator('.wl-price')).toHaveText('124.00');
    await expect(nvda.locator('.wl-select')).not.toHaveAttribute('title', /行情已过期/);
  });

  test('登录用户超过三十个自选仍显示最后一个报价', async ({ page }) => {
    await setupTiles(page, { favorites: Array.from({ length: 65 }, (_, i) => `NASDAQ:T${i}`) });
    const drawer = await openWatchlist(page);
    const favorites = drawer.getByRole('region', { name: '自选', exact: true });
    await expect(favorites.locator('.wl-tile')).toHaveCount(65);
    await expect(favorites.locator('.wl-price').last()).toHaveText('100.25');
    await expect(drawer.getByText('仅前 30 个自选显示行情', { exact: true })).toHaveCount(0);
  });

  test('离开实时订阅范围的 tile 使用新快照而非残留实时值', async ({ page }) => {
    await setupTiles(page, { favorites: ['NYSE:ANET', ...Array.from({ length: 30 }, (_, i) => `NASDAQ:T${i}`)], live: 'ANET' });
    const drawer = await openWatchlist(page);
    const favorites = drawer.getByRole('region', { name: '自选', exact: true });
    await expect(favorites.getByRole('button', { name: '选择 ANET，124.00，+24.00%', exact: true })).toBeAttached();
    await favorites.getByRole('button', { name: '取消收藏 ANET', exact: true }).click();
    await expect(drawer.getByRole('button', { name: '选择 ANET，100.25，+0.25%', exact: true })).toBeAttached();
  });

  test('补充报价每五分钟刷新且隐藏页面暂停', async ({ page }) => {
    await page.clock.install();
    const requests = await setupTiles(page);
    const drawer = await openWatchlist(page);
    await expect(drawer.getByRole('button', { name: '选择 ANET，100.25，+0.25%', exact: true })).toBeAttached();
    const count = () => requests.filter(request => request.symbols.includes('ANET')).length;
    const initial = count();
    await page.clock.fastForward(300_000);
    await expect.poll(count).toBe(initial + 1);
    await page.evaluate(() => { Object.defineProperty(document, 'hidden', { configurable: true, get: () => true }); document.dispatchEvent(new Event('visibilitychange')); });
    await page.clock.fastForward(300_000);
    expect(count()).toBe(initial + 1);
    await page.evaluate(() => { Object.defineProperty(document, 'hidden', { configurable: true, get: () => false }); document.dispatchEvent(new Event('visibilitychange')); });
    await expect.poll(count).toBe(initial + 2);
  });

  test('刷新失败保留真实价格并标记过期，恢复后清除过期状态', async ({ page }) => {
    await page.clock.install();
    await setupTiles(page);
    const drawer = await openWatchlist(page);
    const anet = drawer.locator('.wl-tile').filter({ has: page.locator('.wl-sym', { hasText: /^ANET$/ }) });
    await expect(anet.locator('.wl-price')).toHaveText('100.25');
    await page.route('**/api/quotes?**', route => route.fulfill({ status: 503, json: { error: 'temporarily unavailable' } }));
    await page.clock.fastForward(300_000);
    await expect(anet.locator('.wl-price')).toHaveText('100.25 过期');
    await expect(anet.locator('.wl-select')).toHaveAttribute('title', /行情已过期.*2026-10-28T20:00:00Z/);
    await page.unroute('**/api/quotes?**');
    await page.clock.fastForward(300_000);
    await expect(anet.locator('.wl-price')).toHaveText('100.25');
  });
});
