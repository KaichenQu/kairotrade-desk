const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const brands =
  /Finnhub|Yahoo(?: Finance)?|Quiver|\bSEC\b|\bBLS\b|Alpaca|Reuters|CNBC|TradingView|ForexFactory/i;
// Settings 数据来源 is stricter than VENDOR: it also hides agency and agent-source names.
const sourceBrands = new RegExp(
  `${brands.source}|Kalshi|Polymarket|StockTwits|AI-Trader|EDGAR|\\b(?:CFTC|FRED)\\b`,
  "i",
);
const modelBrands = /DeepSeek|OpenAI|ChatGPT|Claude|Anthropic|Gemini|Grok|xAI|Qwen/i;
const asOf = "2026-10-16T20:00:00Z";
const rows = Array.from({ length: 30 }, (_, i) => ({
  time: 1700000000 + i * 300,
  open: 100 + i,
  high: 102 + i,
  low: 99 + i,
  close: 101 + i,
  volume: 1000,
}));

async function fixture(page, signedIn = false) {
  const state = { source: "Yahoo Finance" };
  await page.addInitScript(() => {
    localStorage.setItem("ab-lang", "zh");
    localStorage.setItem("ab-theme", "light");
  });
  await page
    .context()
    .route("**/*", (route) =>
      new URL(route.request().url()).origin === new URL(BASE).origin
        ? route.continue()
        : route.abort(),
    );
  await mockAccount(page, { signedIn });
  await page.route("**/api/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/bars")
      return route.fulfill({
        json: { bars: rows, source: state.source, delayed: true, asOf },
      });
    if (path === "/api/calendar")
      return route.fulfill({
        json: {
          status: "ready",
          stale: false,
          updatedAt: asOf,
          source: { id: "calendar", name: "ForexFactory", unofficial: true },
          events: [
            {
              id: "cpi",
              name: "CPI",
              nameEn: "CPI",
              source: "ForexFactory",
              impact: "high",
              time: new Date(Date.now() + 2 * 3600000).toISOString(),
              url: "https://www.forexfactory.com/calendar",
            },
          ],
        },
      });
    if (path === "/api/macro")
      return route.fulfill({
        json: {
          status: "ready",
          asOf: "2026-09",
          fetchedAt: asOf,
          source: { id: "bls", label: "BLS", url: "https://www.bls.gov/cpi/" },
          items: [
            { id: "cpi-yoy", value: 2.4, unit: "%", period: "2026-09" },
            { id: "unemployment", value: 4.1, unit: "%", period: "2026-09" },
          ],
        },
      });
    if (path === "/api/filings")
      return route.fulfill({
        json: {
          status: "ready",
          source: { id: "sec", label: "SEC" },
          items: [
            {
              id: "filing",
              form: "10-Q",
              date: "2026-10-15",
              url: "https://www.sec.gov/Archives/edgar/data/1045810/filing.htm",
            },
          ],
        },
      });
    if (path === "/api/news")
      return route.fulfill({
        json: {
          translationStatus: "translated",
          articles: [
            {
              id: "news",
              title: "科技股波动加大",
              description: "公司收入增长5%，价格表现仍需观察。",
              translation_status: "translated",
              sources: ["Reuters", "CNBC"],
              published_at: asOf,
              url: "https://www.reuters.com/markets/fixture",
            },
          ],
        },
      });
    if (path === "/api/market-heatmap")
      return route.fulfill({
        json: {
          market: "us",
          status: "ready",
          sectors: [
            {
              id: "technology",
              label: "科技",
              labelEn: "Technology",
              ticker: "XLK",
              price: 200,
              changePct: 1,
              asOf,
              status: "ready",
              provenance: { id: "yahoo", label: "Yahoo Finance" },
            },
          ],
        },
      });
    if (path === "/api/disclosures")
      return route.fulfill({
        json: {
          status: "ready",
          cached: true,
          source: {
            id: "quiver",
            name: "Quiver Quantitative",
            sourceUrl: "https://www.quiverquant.com/congresstrading/",
          },
          rows: [],
          fetchedAt: asOf,
          insights: {
            summary: { buyEvents: 0, sellEvents: 0 },
            window: {
              basis: "transaction_date",
              startDate: "2026-09-17",
              endDate: "2026-10-16",
            },
            cards: [],
            tickers: [],
            coverage: { eligibleRows: 0 },
            sources: [
              {
                label: "Quiver Quantitative",
                url: "https://www.quiverquant.com/congresstrading/",
              },
            ],
          },
        },
      });
    if (path === "/api/research/capabilities")
      return route.fulfill({
        json: {
          configured: true,
          provider: "kairo-low",
          model: "kairo-low",
          agents: [],
          connections: [
            {
              id: "model",
              name: "研究模型",
              status: "configured",
              detail: "DeepSeek 模型已配置。",
            },
            {
              id: "yahoo",
              name: "Yahoo Finance",
              status: "configured",
              detail: "Yahoo Finance 行情可能延迟。",
            },
            {
              id: "tradingview",
              name: "TradingView 数据服务",
              status: "available",
              detail: "本地数据服务连接正常。",
            },
          ],
        },
      });
    if (path === "/api/research/run")
      return route.fulfill({
        contentType: "text/event-stream",
        body:
          [
            {
              source: {
                id: "yahoo",
                label: "Yahoo Finance · NVDA",
                url: "https://finance.yahoo.com/quote/NVDA/",
                asOf,
                detail: "Yahoo Finance · 30 根日线，行情可能延迟。",
              },
            },
            {
              text: "监管机构于2026年发布相关规则。\n\n[财务摘要](https://finance.yahoo.com/quote/NVDA/)",
            },
          ]
            .map((value) => `data: ${JSON.stringify(value)}\n\n`)
            .join("") + "data: [DONE]\n\n",
      });
    return route.fulfill({ status: 503, json: { error: "Mock only" } });
  });
  return state;
}

async function noBrand(locator, pattern = brands) {
  expect(await locator.innerText()).not.toMatch(pattern);
  const labels = await locator
    .locator("[aria-label],[title]")
    .evaluateAll((elements) =>
      elements
        .map(
          (element) =>
            `${element.getAttribute("aria-label") || ""} ${element.getAttribute("title") || ""}`,
        )
        .join("\n"),
    );
  expect(labels).not.toMatch(pattern);
}

test.describe("数据状态与站内阅读", () => {
  for (const lang of ["zh", "en"]) {
    test(`Agent Watch ${lang} records stay readable without provider names or outbound links`, async ({ page }) => {
      await fixture(page);
      await page.addInitScript(value => localStorage.setItem("ab-lang", value), lang);
      const sourceRows = [
        ["kalshi-fed", "Kalshi 联储决议", "联储决议预测", "Fed decision odds", "https://kalshi.com/markets/kxfeddecision"],
        ["kalshi-cpi", "Kalshi CPI 环比", "CPI 环比预测", "CPI m/m odds", "https://kalshi.com/markets/kxcpi"],
        ["polymarket-fed", "Polymarket 利率", "利率路径预测", "Rate path odds", "https://polymarket.com/event/how-many-fed-rate-cuts-in-2026"],
        ["quiver-ai", "Quiver AI 策略", "AI 策略组合", "AI strategy portfolios", "https://www.quiverquant.com/strategies/"],
        ["stocktwits", "StockTwits 热门", "社区热门标的", "Community trending", "https://stocktwits.com/sentiment/trending"],
        ["ai4trade", "AI-Trader 榜单", "AI 交易排行", "AI trading leaderboard", "https://ai4trade.ai"],
      ];
      const sources = sourceRows.map(([source, label, , , sourceUrl]) => {
        const record = { id: source, source, agent: "Hold", symbol: "FED", direction: "yes", score: 0.71, text: "Fed decision in Dec 2026", since: "2026-12-10", url: sourceUrl, observedAt: asOf };
        return { source, label, sourceUrl, enabled: true, snapshotId: source, observedAt: asOf, stale: false, code: "", count: 1, top: [record], records: [record], nextRefreshAt: null };
      });
      // An unmapped label exercises the shared neutralLabel fallback rather than the stable-ID map.
      const unknown = { source: "new-source", label: "Kalshi Polymarket StockTwits AI-Trader", enabled: false, count: 0, top: [] };
      await page.route("**/api/agent-watch*", route => {
        const source = new URL(route.request().url()).searchParams.get("source");
        return route.fulfill({ json: source ? sources.find(item => item.source === source) : { sources: [...sources, unknown] } });
      });
      await page.goto(BASE + "/agent-watch");
      await expect(page.locator(".aw-card")).toHaveCount(7);
      for (const [source, , zh, en] of sourceRows) {
        const card = page.locator(`.aw-card[data-source="${source}"]`);
        await expect(card.getByRole("heading")).toHaveText(lang === "zh" ? zh : en);
        await expect(card.getByRole("link")).toHaveCount(0);
      }
      await expect(page.locator('.aw-card[data-source="new-source"] h2')).toHaveText(lang === "zh" ? "市场观察" : "Market watch");
      await expect(page.locator(".aw-odds-group")).toHaveCount(2);
      await noBrand(page.locator(".agent-watch"), sourceBrands);
      const trigger = page.locator('.aw-card[data-source="kalshi-fed"] .aw-quote-button');
      await trigger.click();
      const drawer = page.getByRole("dialog", { name: "Hold", exact: true });
      await expect(drawer).toContainText("Fed decision in Dec 2026");
      await expect(drawer.getByRole("link")).toHaveCount(0);
      await noBrand(drawer, sourceBrands);
      await page.keyboard.press("Escape");
      await expect(trigger).toBeFocused();
    });
  }

  test("市场和新闻不显示来源品牌，保留数值期间与新闻标题", async ({ page }) => {
    await fixture(page);
    await page.goto(BASE + "/");
    await expect(page.locator(".om-value").first()).toHaveText("2.4%");
    await expect(
      page.getByRole("heading", { name: "科技股波动加大", exact: true }),
    ).toBeVisible();
    await page.locator(".news-article > summary").click();
    await noBrand(page.locator(".market-home"));
    await expect(page.locator('.official-macro a[href^="http"]')).toHaveCount(0);
    await expect(page.locator('.news-article a[href^="http"]')).toHaveCount(0);
    await expect(page.locator(".official-macro time").first()).toHaveAttribute(
      "datetime",
      "2026-09",
    );
  });

  test("图表来源徽标中性化，内部缓存来源和必要版权保持原样", async ({
    page,
  }) => {
    const state = await fixture(page);
    await page.goto(BASE + "/desk");
    const footer = page.locator(".studio-chart-footer");
    await page.locator('.studio-periods').getByRole('button', { name: '5分钟', exact: true }).click();
    await expect(footer.locator(":scope > span").first()).toHaveText("历史行情");
    await expect(footer.locator(":scope > span").nth(1)).toHaveText("5分钟");
    expect(await footer.evaluate(element => element.textContent)).toContain("历史行情 5分钟");
    await expect(footer).not.toContainText("延迟日线");
    await expect(page.locator(".studio-status")).not.toContainText("延迟日线");
    await noBrand(footer);
    // The persisted snapshot remains the transport record, not the UI caption.
    const snapshotSource = (interval) =>
      page.evaluate(async (selectedInterval) => {
        const cache = await import("/src/lib/chartCache.ts");
        const initial = cache.readChartSnapshot(
          cache.chartInstrument("SPY", "AMEX", selectedInterval),
        );
        return initial?.source;
      }, interval);
    expect(await snapshotSource("5m")).toBe("Yahoo Finance");
    state.source = "Alpaca";
    await page.locator('.studio-periods').getByRole('button', { name: '15分钟' }).click();
    await expect.poll(() => snapshotSource("15m")).toBe("Alpaca");
    await noBrand(footer);
    await expect(page.locator(".desk-event-chip")).toContainText("非官方");
    await noBrand(page.locator(".studio-heading"));
    // The licence attribution lives in Settings > About, not on the canvas.
    await expect(page.locator('.studio-chart-canvas a[href*="tradingview"]')).toHaveCount(0);
  });

  test("披露与公司申报不显示供应商名称，保留官方文件日期", async ({
    page,
  }) => {
    await fixture(page);
    await page.goto(BASE + "/disclosures");
    await page
      .getByRole("textbox", { name: "美股代码", exact: true })
      .fill("NVDA");
    await page.getByRole("button", { name: "查询", exact: true }).click();
    await expect(page.locator(".official-filings time")).toHaveText(
      "2026-10-15",
    );
    await page.locator(".dr-source-details > summary").click();
    await noBrand(page.locator(".disclosure-research"));
    await expect(page.locator(".of-list a")).toHaveCount(0);
  });

  test("研究服务隐藏模型品牌，事实正文与券商品牌不被改写", async ({
    page,
  }) => {
    await fixture(page, true);
    await page.goto(BASE + "/research");
    await page
      .getByRole("textbox", { name: "研究问题", exact: true })
      .fill("研究 NVDA");
    await page.getByRole("button", { name: "开始研究", exact: true }).click();
    await expect(page.locator(".rw-answer-text")).toContainText(
      "监管机构于2026年发布相关规则。",
    );
    await expect(page.locator(".rw-sources")).toHaveCount(0);
    await expect(page.locator(".rw-answer-text")).toContainText("财务摘要");
    await expect(page.locator(".rw-answer-text").getByRole("link")).toHaveCount(0);
    await noBrand(page.locator(".rw-answer-text"), sourceBrands);
    await page.getByRole("link", { name: "连接中心", exact: true }).click();
    const connectionBrands = new RegExp(`${brands.source}|${modelBrands.source}`, "i");
    await noBrand(page.locator(".rw-connection-list"), connectionBrands);
    await expect(page.locator(".rw-model-label")).toHaveText("kairo-low");
    await expect(page.locator(".rw-connection").filter({ has: page.getByRole("heading", { name: "研究模型", exact: true }) }).locator(".rw-connection-status")).toHaveText("已配置");
    await expect(
      page.getByRole("heading", { name: "Webull", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Robinhood", exact: true }),
    ).toBeVisible();
    await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
    await page.reload();
    await expect(page.locator(".rw-model-label")).toHaveText("kairo-low");
    await expect(page.locator(".rw-connection").filter({ has: page.getByRole("heading", { name: "Research model", exact: true }) }).locator(".rw-connection-status")).toHaveText("Configured");
    await noBrand(page.locator(".rw-connection-list"), connectionBrands);
  });

  test("设置数据状态保留更新信息，隐藏来源链接", async ({ page }) => {
    await fixture(page);
    const at = new Date(Date.now() - 60000).toISOString();
    const row = (id, group, label, labelEn, sourceUrl) => ({ id, group, label, labelEn, sourceUrl, cadenceSeconds: 43200, updatedAt: at, stale: false, enabled: true });
    await page.route("**/api/data-sources*", (route) =>
      route.fulfill({
        json: {
          sources: [
            row("quote", "market", "报价", "Quotes", "https://finance.yahoo.com/"),
            row("official-cot", "official", "期货持仓报告", "Futures positioning report", "https://publicreporting.cftc.gov/resource/6dca-aqww.json"),
            row("congress", "disclosures", "国会交易", "Congress trades", "https://www.quiverquant.com/congresstrading/"),
            row("kalshi-fed", "agents", "联储决议预测", "Fed decision odds", "https://kalshi.com/markets/kxfeddecision"),
          ],
        },
      }),
    );
    await page.goto(BASE);
    const bypass = page.locator("button.login-bypass");
    await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    await expect(page.locator(".workspace-shell")).toBeVisible();
    const trigger = page.getByRole("button", { name: /^(设置|Settings)$/, exact: true });
    if (!(await trigger.isVisible())) await page.locator(".workspace-tabbar").getByRole("button", { name: /^(更多|More)$/ }).click();
    await trigger.click();
    const dialog = page.getByRole("dialog", { name: /^(设置|Settings)$/ });
    await dialog.locator(".settings-navigation").getByRole("button", { name: "数据状态", exact: true }).click();
    const section = dialog.locator(".settings-sources");
    await expect(section.locator('[data-source-id="kalshi-fed"]')).toBeVisible();
    await noBrand(section, sourceBrands);
    await expect(section.getByRole("link")).toHaveCount(0);
  });
});
