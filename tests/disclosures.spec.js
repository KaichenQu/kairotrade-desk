const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const { chooseSelect } = require("./helpers/select");
const { disclosureInsights } = require("./helpers/disclosure-insights");

const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const sources = {
  congress: {
    name: "Quiver Quantitative",
    sourceUrl: "https://www.quiverquant.com/congresstrading/",
    mode: "public-web",
  },
  insiders: {
    name: "Quiver Quantitative",
    sourceUrl: "https://www.quiverquant.com/insiders/",
    mode: "public-web",
  },
  offexchange: {
    name: "Quiver Quantitative",
    sourceUrl: "https://www.quiverquant.com/darkpool/",
    mode: "public-web",
    periodLabel: "昨日",
  },
};
const trade = {
  id: "test-congress-1",
  ticker: "NVDA",
  actor: "Test Representative",
  role: "House",
  action: "buy",
  rawAction: "Purchase",
  transactionDate: "2026-10-01",
  disclosureDate: "2026-10-15",
  amountRange: "$1,001 - $15,000",
  shares: null,
  pricePerShare: null,
};
function payload(dataset = "congress", overrides = {}) {
  const result = {
    dataset,
    symbol: "",
    configured: true,
    source: sources[dataset],
    status: "ready",
    message: "",
    cached: true,
    fetchedAt: "2026-10-17T12:00:00Z",
    checkedAt: "2026-10-17T12:00:00Z",
    cacheMinutes: 5,
    coverage: {
      sourceRows: 300,
      matchedRows: 1,
      displayedRows: 1,
      pageOnly: true,
    },
    rows: [{ ...trade, sourceUrl: sources[dataset].sourceUrl }],
    ...overrides,
  };
  if (["ready", "stale"].includes(result.status))
    result.insights = disclosureInsights(dataset, result.rows, result.symbol);
  return result;
}
async function openRecords(page) {
  if (!(await page.locator(".dr-records").evaluate((element) => element.open)))
    await page.locator(".dr-records > summary").click();
}
async function open(page, path = "/disclosures") {
  await page.goto(`${BASE}${path}`);
  const bypass = page.locator(".login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator(".workspace-shell")).toBeVisible();
}
async function mockRows(page, build = (dataset) => payload(dataset)) {
  await page.route(/\/api\/form4\?/, route => route.fulfill({ status: 503, json: {} }));
  await page.route(/\/api\/disclosures(?:\/refresh)?\?/, (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({ json: build(url.searchParams.get("dataset"), url) });
  });
}

for (const [role, account] of [
  ["guest", { signedIn: false }],
  ["member", {}],
  ["owner", { email: "user@example.com" }],
]) {
  test(`${role} reads cached disclosures without a manual refresh`, async ({ page }) => {
    await mockAccount(page, account);
    await page.route("**/api/**", route => route.fulfill({ status: 503, json: {} }));
    const requests = [];
    await page.route(/\/api\/disclosures(?:\/refresh)?\?/, route => {
      requests.push({ method: route.request().method(), url: new URL(route.request().url()), authorization: route.request().headers().authorization });
      return route.fulfill({ json: payload() });
    });
    await open(page);
    // The update cadence lives in the source details, not as a footer caption.
    await expect(page.locator(".dr-data-footer")).toContainText("采集时间：");
    await expect(page.locator(".dr-data-footer")).not.toContainText("每日自动更新两次");
    await expect(page.getByRole("button", { name: "刷新数据", exact: true })).toHaveCount(0);
    expect(requests.every(request => request.method === "GET" && !request.url.searchParams.has("refresh"))).toBe(true);
    expect(requests.every(request => request.url.searchParams.get("lang") === "zh")).toBe(true);
  });
}

test.describe("披露与日度成交研究", () => {
  test.beforeEach(async ({ page }) => {
    await page.route("**/api/**", (route) =>
      route.fulfill({ status: 503, json: { error: "测试未配置此接口。" } }),
    );
    await page.route("**/api/research/capabilities*", (route) =>
      route.fulfill({
        json: {
          configured: false,
          agents: [],
          connections: [],
          checkedAt: "2026-10-17T12:00:00Z",
        },
      }),
    );
  });

  test("初次访问读取公开页，数据不可用时显示原因", async ({ page }) => {
    const requests = [];
    await mockRows(page, (dataset, url) => {
      requests.push(url);
      return payload(dataset, {
        status: "unavailable",
        message: "公开页面暂时无法访问。",
        rows: [],
        fetchedAt: null,
      });
    });
    await open(page);
    await expect(
      page.getByRole("heading", { level: 1, name: "研究观察" }),
    ).toBeVisible();
    await expect(page.getByText("暂不可用", { exact: true })).toBeVisible();
    await expect(page.locator(".dr-notice .ui-state-error")).toContainText("公开页面暂时无法访问");
    await expect(
      page.getByRole("link", { name: "查看数据源", exact: true }),
    ).toHaveCount(0);
    expect(requests.every((url) => !url.searchParams.has("refresh"))).toBe(
      true,
    );
    await page.getByRole("button", { name: "内部人交易", exact: true }).click();
    await expect(
      page.getByRole("link", { name: "查看数据源", exact: true }),
    ).toHaveCount(0);
    expect(requests.every((url) => !url.searchParams.has("refresh"))).toBe(
      true,
    );
  });

  test("交易日和披露日分别显示，金额保留区间且可在站内研究", async ({
    page,
  }) => {
    await mockRows(page);
    await open(page);
    await openRecords(page);
    const row = page
      .getByRole("row")
      .filter({ hasText: "Test Representative" });
    await expect(row.locator("td").nth(3)).toHaveText("$1,001 - $15,000");
    await expect(row.locator("td").nth(4)).toHaveText("2026-10-01");
    await expect(row.locator("td").nth(5)).toHaveText("2026-10-15");
    await expect(
      row.getByRole("link", { name: "查看 NVDA 的数据源" }),
    ).toHaveCount(0);
    await page.locator(".dr-source-details > summary").click();
    await expect(page.locator(".dr-source-details")).toContainText("每日更新 2 次");
    await expect(page.locator(".dr-source-details")).not.toContainText("非精确成交金额");
  });

  test("公开页范围和匹配数量可见，无匹配项不被表述为完整历史为空", async ({
    page,
  }) => {
    await mockRows(page, (dataset) =>
      payload(dataset, {
        rows: [],
        coverage: {
          sourceRows: 300,
          matchedRows: 0,
          displayedRows: 0,
          pageOnly: true,
        },
      }),
    );
    await open(page);
    await expect(page.getByText("网页采集", { exact: true })).toHaveCount(0);
    for (const part of ["匹配 0 条", "已载入 0 条"])
      await expect(page.locator(".dr-data-footer > span", { hasText: part })).toHaveCount(1);
    await openRecords(page);
    await expect(
      page.getByText(
        "近期样本无匹配记录，可更换标的",
        { exact: true },
      ),
    ).toBeVisible();
    await page.locator(".dr-source-details > summary").click();
    await expect(page.locator(".dr-source-details")).toContainText(
      "每日更新 2 次",
    );
    await expect(page.locator(".dr-source-details")).not.toContainText(
      "QUIVER_API_KEY",
    );
    await expect(page.locator(".dr-source-details")).not.toContainText(
      "Hobbyist",
    );
    await expect(page.locator(".dr-source-details")).not.toContainText(
      "Trader",
    );
    await expect(page.locator('.dr-source-details a')).toHaveCount(0);
  });

  test("内部人交易使用独立披露时间和股数", async ({ page }) => {
    await mockRows(page, (dataset) =>
      payload(dataset, {
        rows:
          dataset === "insiders"
            ? [
                {
                  ...trade,
                  id: "insider-1",
                  actor: "Test Officer",
                  role: "CEO",
                  action: "sell",
                  rawAction: "S",
                  shares: 1250,
                  amountRange: null,
                  transactionDate: "2026-10-02",
                  disclosureDate: "2026-10-04",
                  disclosureTimeLabel: "Oct 04, 2026 (09:30 PM) EST",
                  sourceUrl: sources.insiders.sourceUrl,
                },
              ]
            : [trade],
      }),
    );
    await open(page);
    await page.getByRole("button", { name: "内部人交易", exact: true }).click();
    await openRecords(page);
    const row = page.getByRole("row").filter({ hasText: "Test Officer" });
    await expect(row).toContainText("1,250 股");
    await expect(row.locator("td").nth(4)).toHaveText("2026-10-02");
    await expect(row.locator("td").nth(5)).toContainText("2026-10-04");
    await expect(row.locator("td").nth(5)).toContainText(
      "Oct 04, 2026 (09:30 PM) EST",
    );
  });

  test("标的查询只读取共享缓存，文字筛选只作用于已读取结果", async ({ page }) => {
    const requests = [];
    await mockRows(page, (dataset, url) => {
      requests.push(url);
      return payload(dataset, {
        symbol: url.searchParams.get("symbol") || "",
        rows: url.searchParams.get("symbol")
          ? [trade]
          : [
              trade,
              {
                ...trade,
                id: "second",
                ticker: "AAPL",
                actor: "Another Person",
              },
            ],
      });
    });
    await open(page);
    await openRecords(page);
    await page
      .getByRole("textbox", { name: "在结果中筛选" })
      .fill("Another Person");
    await expect(page.locator("tbody tr")).toHaveCount(1);
    await expect(page.locator("tbody")).toContainText("AAPL");
    const before = requests.length;
    await page.getByRole("textbox", { name: "在结果中筛选" }).fill("");
    expect(requests.length).toBe(before);
    await page.getByRole("textbox", { name: "美股代码" }).fill("nvda");
    await page.getByRole("button", { name: "查询", exact: true }).click();
    await expect(page.locator("tbody tr")).toHaveCount(1);
    expect(requests.at(-1).searchParams.get("symbol")).toBe("NVDA");
    expect(requests.at(-1).searchParams.has("refresh")).toBe(false);
  });

  test("陈旧记录保留原读取时间并显示刷新失败原因", async ({ page }) => {
    await mockRows(page, (dataset) =>
      payload(dataset, {
        status: "stale",
        code: "SOURCE_TIMEOUT",
        message: "数据源响应超时，请稍后重试。",
      }),
    );
    await open(page);
    await expect(page.getByText("数据已过期", { exact: true })).toBeVisible();
    await expect(page.getByText("显示的是缓存数据")).toHaveCount(0);
    await expect(page.getByText("数据源响应超时，请稍后重试。")).toBeVisible();
    await expect(page.locator("tbody")).toContainText("Test Representative");
  });

  test("场外成交保留昨日原文、不编造日期或缺分母时的百分比", async ({
    page,
  }) => {
    await mockRows(page, (dataset) =>
      payload(dataset, {
        rows:
          dataset === "offexchange"
            ? [
                {
                  ...trade,
                  id: "volume-1",
                  actor: "",
                  transactionDate: null,
                  disclosureDate: null,
                  sourcePeriod: "昨日",
                  offexchangeShortVolume: 40,
                  offexchangeTotalVolume: 100,
                  shortVolumePercent: 40,
                },
                {
                  ...trade,
                  id: "volume-2",
                  ticker: "AAPL",
                  actor: "",
                  transactionDate: null,
                  disclosureDate: null,
                  sourcePeriod: "昨日",
                  offexchangeShortVolume: 10,
                  offexchangeTotalVolume: null,
                  shortVolumePercent: null,
                },
              ]
            : [trade],
      }),
    );
    await open(page);
    await page.getByRole("button", { name: "场外成交", exact: true }).click();
    await openRecords(page);
    await expect(
      page.getByRole("columnheader", { name: "场外卖空成交量" }),
    ).toBeVisible();
    await expect(
      page.getByRole("columnheader", { name: "场外总成交量" }),
    ).toBeVisible();
    await expect(
      page.getByRole("columnheader", { name: "披露日期" }),
    ).toHaveCount(0);
    await expect(
      page.getByText("昨日", { exact: true }),
    ).toBeVisible();
    await expect(
      page.locator("tbody tr").first().locator("td").nth(1),
    ).toHaveText("未提供");
    await expect(page.locator("tbody")).not.toContainText("2026-10-16");
    await expect(
      page.locator("tbody tr").filter({ hasText: "NVDA" }),
    ).toContainText("40.00%");
    await expect(
      page.locator("tbody tr").filter({ hasText: "AAPL" }),
    ).toContainText("不可计算");
    await page.locator(".dr-source-details > summary").click();
    await expect(page.locator(".dr-source-details")).toContainText("每日更新 2 次");
    await expect(page.getByText(/不是实时资金流/)).toHaveCount(0);
    await expect(page.getByText(/不是未平仓空头数量/)).toHaveCount(0);
  });

  test("研究入口预填标的与问题但不自动运行模型", async ({ page }) => {
    let modelCalls = 0;
    await page.route("**/api/research/capabilities*", (route) =>
      route.fulfill({
        json: { configured: true, provider: "kairo-low", model: "kairo-low", agents: [], connections: [], checkedAt: "2026-10-17T12:00:00Z" },
      }),
    );
    await page.route("**/api/research/run", (route) => {
      modelCalls++;
      return route.fulfill({
        status: 503,
        json: { error: "禁止测试调用模型" },
      });
    });
    await mockRows(page);
    await open(page);
    const link = page.getByRole("link", { name: "研究标的 NVDA", exact: true });
    const question = new URL(
      await link.getAttribute("href"),
      BASE,
    ).searchParams.get("question");
    expect(question).toContain("买入 1 笔、卖出 0 笔");
    expect(question).toContain("2026-09-18 至 2026-10-17");
    expect(question).not.toMatch(/https?:|来源：/);
    expect(question.length).toBeLessThanOrEqual(2000);
    await link.click();
    await expect(
      page.getByRole("textbox", { name: "研究问题", exact: true }),
    ).toHaveValue(question);
    await expect(
      page.getByRole("textbox", { name: "股票代码（可选）" }),
    ).toHaveValue("NVDA");
    await expect(page.getByRole("button", { name: "开始研究" })).toBeEnabled();
    expect(modelCalls).toBe(0);
  });

  test("标的入口按板块解析交易所并加载日线", async ({ page }) => {
    let barRequest;
    await page.route("**/api/bars?**", (route) => {
      barRequest = new URL(route.request().url());
      return route.fulfill({
        json: {
          bars: [
            {
              time: "2026-10-15T00:00:00Z",
              open: 100,
              high: 103,
              low: 99,
              close: 102,
              volume: 1000,
            },
            {
              time: "2026-10-16T00:00:00Z",
              open: 102,
              high: 104,
              low: 101,
              close: 103,
              volume: 1200,
            },
          ],
          source: "Mock daily data",
          delayed: true,
        },
      });
    });
    await mockRows(page);
    await open(page);
    await page
      .getByRole("link", { name: "查看 NVDA 图表", exact: true })
      .click();
    await page.getByRole("button", { name: "选择标的", exact: true }).click();
    await expect(
      page.getByRole("textbox", { name: "股票代码", exact: true }),
    ).toHaveValue("NVDA");
    await expect
      .poll(() => barRequest?.searchParams.get("exchange"))
      .toBe("NASDAQ");
    expect(barRequest.searchParams.get("interval")).toBe("1d");
  });

  test("暗色与 320px 宽度保持可读，表格改为两行行且不横向滚动", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 760 });
    await page.addInitScript(() => localStorage.setItem("ab-theme-v2", "dark"));
    await mockRows(page);
    await open(page);
    await expect(page.locator(".disclosure-research")).toBeVisible();
    await page.screenshot({
      path: "/tmp/kairo-disclosures-insights-320.png",
      fullPage: true,
    });
    await openRecords(page);
    const geometry = await page.evaluate(() => ({
      document: document.documentElement.scrollWidth,
      viewport: innerWidth,
      table: document.querySelector(".dr-table-wrap").scrollWidth,
      tableClient: document.querySelector(".dr-table-wrap").clientWidth,
    }));
    expect(geometry.document).toBeLessThanOrEqual(geometry.viewport);
    // Below 760 each record is a two-line row that keeps every column, so nothing scrolls sideways.
    expect(geometry.table).toBeLessThanOrEqual(geometry.tableClient);
    const record = page.locator("tbody tr").filter({ hasText: "Test Representative" });
    for (const text of ["NVDA", "$1,001 - $15,000", "2026-10-01", "2026-10-15"]) await expect(record).toContainText(text);
    const brightness = await page
      .locator(".disclosure-research")
      .evaluate((element) => {
        const canvas = document.createElement("canvas");
        canvas.width = canvas.height = 1;
        const context = canvas.getContext("2d");
        let backdrop = element;
        while (backdrop && /rgba\(0, 0, 0, 0\)|transparent/.test(getComputedStyle(backdrop).backgroundColor)) backdrop = backdrop.parentElement;
        context.fillStyle = getComputedStyle(backdrop || document.body).backgroundColor;
        context.fillRect(0, 0, 1, 1);
        return Math.max(...context.getImageData(0, 0, 1, 1).data.slice(0, 3));
      });
    expect(brightness).toBeLessThan(110);
  });

  test("研究页没有装饰标语且站点标志与 favicon 使用 SVG", async ({ page }) => {
    await open(page, "/research");
    await expect(
      page.getByText("从一个问题出发，把市场线索整理成有依据的判断。"),
    ).toHaveCount(0);
    await expect(page.locator(".workspace-brand svg.brand-mark:visible")).toBeVisible();
    expect(
      await page.locator(".workspace-brand svg.brand-mark rect").count(),
    ).toBe(0);
    await expect(page.locator('link[rel="icon"]')).toHaveAttribute(
      "href",
      "/brand.svg",
    );
    const favicon = await page.request.get(`${BASE}/brand.svg`);
    expect(favicon.ok()).toBe(true);
    expect(await favicon.text()).toContain("<svg");
  });
  test("解读卡片优先展示真实统计与边界，原始表格可用键盘展开", async ({
    page,
  }) => {
    await mockRows(page);
    await open(page);
    await expect(page.locator(".dr-insight-card")).toHaveCount(3);
    await expect(page.locator(".dr-insight-card .ui-stat-value").first()).toHaveText(
      "买入笔数较多",
    );
    await expect(page.locator(".dr-event-balance")).toHaveAttribute(
      "aria-label",
      "按申报笔数，买入 1 笔，卖出 0 笔",
    );
    await expect(page.locator('.dr-card-boundary')).toHaveCount(0);
    await expect(page.locator(".dr-insight-card").first()).not.toContainText('不等于金额净流入');
    await expect(page.locator(".dr-overview-window")).toContainText(
      "2026-09-18 — 2026-10-17",
    );
    await expect(page.locator(".dr-records")).not.toHaveAttribute("open", "");
    await expect(page.locator(".dr-table-wrap")).not.toBeVisible();
    const summary = page.locator(".dr-records > summary");
    await summary.focus();
    await page.keyboard.press("Enter");
    await expect(page.locator(".dr-table-wrap")).toBeVisible();
    await page.locator(".dr-source-details > summary").click();
    await expect(page.locator('.disclosure-research a[href^="http"]')).toHaveCount(0);
    await expect(page.locator('.disclosure-research')).not.toContainText(/Quiver|Yahoo|Finnhub|\bSEC\b|\bBLS\b/i);
    await expect(page.locator(".dr-insight-caveats")).toHaveCount(0);
    await page.screenshot({
      path: "/tmp/kairo-disclosures-insights-desktop.png",
      fullPage: true,
    });
  });

  test("原始记录本地筛选不会把整体解读误改成筛选后的结论", async ({ page }) => {
    await mockRows(page, (dataset) =>
      payload(dataset, {
        rows: [
          trade,
          {
            ...trade,
            id: "second",
            ticker: "AAPL",
            actor: "Second Person",
            action: "sell",
          },
        ],
      }),
    );
    await open(page);
    await expect(page.locator(".dr-insight-card .ui-stat-value").first()).toHaveText(
      "买卖笔数相同",
    );
    await openRecords(page);
    await page
      .getByRole("textbox", { name: "在结果中筛选" })
      .fill("Second Person");
    await expect(page.locator("tbody tr")).toHaveCount(1);
    await expect(page.locator(".dr-insight-card .ui-stat-value").first()).toHaveText(
      "买卖笔数相同",
    );
  });

  test("采集冷却期间仍可查询缓存，页面不提供采集入口", async ({
    page,
  }) => {
    await mockAccount(page, { email: "user@example.com" });
    await page.clock.install({ time: new Date("2026-10-17T12:00:00Z") });
    let calls = 0;
    await mockRows(page, (dataset, url) => {
      calls++;
      return payload(dataset, {
        symbol: url.searchParams.get("symbol") || "",
        nextRefreshAt: "2026-10-17T12:01:00Z",
        retryAfterSeconds: 60,
        cacheMinutes: 30,
      });
    });
    await open(page);
    await expect(page.getByRole("button", { name: "刷新数据", exact: true })).toHaveCount(0);
    // The first load must have landed before it is counted, or it is mistaken for the symbol query.
    await expect.poll(() => calls).toBeGreaterThan(0);
    // The update cadence lives in the source details, not as a footer caption.
    await expect(page.locator(".dr-data-footer")).toContainText("采集时间：");
    await expect(page.locator(".dr-data-footer")).not.toContainText("每日自动更新两次");
    const initialCalls = calls;
    await page.getByRole("textbox", { name: "美股代码" }).fill("NVDA");
    await page.getByRole("button", { name: "查询", exact: true }).click();
    await expect.poll(() => calls).toBe(initialCalls + 1);
    await page.clock.fastForward(60050);
    expect(calls).toBe(initialCalls + 1);
  });
});

test("旧披露资料中的链接与来源名称均不显示", async ({ page }) => {
  await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: {} }));
  await mockRows(page, (dataset) => {
    const result = payload(dataset);
    result.insights.sources = [{ label: "危险链接", url: "javascript:alert(1)" }, { label: "安全链接", url: "https://example.com/doc" }];
    return result;
  });
  await open(page);
  await page.getByText("数据口径与采集", { exact: true }).click();
  await expect(page.locator('.disclosure-research a[href^="http"]')).toHaveCount(0);
  await expect(page.locator(".disclosure-research")).not.toContainText(/危险链接|安全链接/);
});

test("English mode translates the page chrome, headers, statuses and dates", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
  await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: {} }));
  await mockRows(page);
  await open(page);
  await expect(page.getByRole("heading", { level: 1, name: "Research watch" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Congress trades", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "View sources", exact: true })).toHaveCount(0);
  await expect(page.getByText("Updated", { exact: true })).toBeVisible();
  await expect(page.getByRole("textbox", { name: "US ticker" })).toBeVisible();
  await openRecords(page);
  for (const name of ["Ticker", "Filer", "Trade type", "Disclosed amount range", "Trade date", "Disclosure date"])
    await expect(page.getByRole("columnheader", { name })).toBeVisible();
  const row = page.getByRole("row").filter({ hasText: "Test Representative" });
  await expect(row).toContainText("House");
  await expect(row).toContainText("Buy");
  await expect(page.locator(".dr-data-footer")).toContainText("Collected: ");
  for (const part of ["Matched 1", "Loaded 1"])
    await expect(page.locator(".dr-data-footer > span", { hasText: part })).toHaveCount(1);
  await expect(page.locator(".dr-data-footer")).not.toContainText(/[\u4e00-\u9fff]/);
  const chrome = await page.locator(".dr-tabs, .dr-source-bar, .dr-filters, .dr-records > summary, .dr-results-heading, thead").allInnerTexts();
  expect(chrome.join(" ")).not.toMatch(/[\u4e00-\u9fff]/);
  await page.getByRole("button", { name: "Off-exchange volume", exact: true }).click();
  await expect(page.getByRole("columnheader", { name: "Off-exchange short volume" })).toBeVisible();
});

test("requests carry lang and English insights render as the server sent them (round-4 contract: query lang=zh|en)", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
  await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: {} }));
  const langs = [];
  await mockRows(page, (dataset, url) => {
    langs.push(url.searchParams.get("lang"));
    const result = payload(dataset);
    result.insights.cards[0] = { ...result.insights.cards[0], title: "Filings by count", value: "More buys", detail: "1 buy · 0 sells" };
    return result;
  });
  await open(page);
  const insights = page.locator('[aria-labelledby="disclosure-insights-title"]');
  await expect(insights).toContainText("Filings by count");
  await expect(insights).toContainText("More buys");
  expect(langs.every((lang) => lang === "en")).toBe(true);
});

test("English ticker cards count one record and one filer in the singular", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
  await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: {} }));
  const second = { ...trade, id: "test-congress-2", ticker: "AMZN", actor: "Second Representative" };
  await mockRows(page, (dataset) => payload(dataset, { rows: [trade, second, { ...second, id: "test-congress-3", actor: "Third Representative" }].map((row) => ({ ...row, sourceUrl: sources[dataset].sourceUrl })) }));
  await open(page);
  const nvda = page.locator(".dr-ticker-card").filter({ has: page.getByRole("heading", { name: "NVDA" }) });
  await expect(nvda.locator(".ui-stat-value")).toHaveText("1 record");
  await expect(nvda.locator(".dr-ticker-card-footer")).toContainText("1 filer");
  await expect(nvda.locator(".dr-ticker-card-footer")).not.toContainText("filers");
  expect(new URL(await nvda.getByRole("link", { name: "Research NVDA" }).getAttribute("href"), BASE).searchParams.get("question")).toContain("1 buy and 0 sells, 1 record in total from 1 filer.");
  const amzn = page.locator(".dr-ticker-card").filter({ has: page.getByRole("heading", { name: "AMZN" }) });
  await expect(amzn.locator(".ui-stat-value")).toHaveText("2 records");
  await expect(amzn.locator(".dr-ticker-card-footer")).toContainText("2 filers");
});

test("switching language during a pending disclosure request replaces its localized result", async ({ page }) => {
  await mockAccount(page, { signedIn: false });
  await page.route("**/api/**", route => route.fulfill({ status: 503, json: {} }));
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const langs = [];
  await page.route(/\/api\/disclosures\?/, async route => {
    const lang = new URL(route.request().url()).searchParams.get("lang");
    langs.push(lang);
    if (lang === "zh") await pending;
    const result = payload();
    result.insights.cards[0].title = lang === "en" ? "Current English insight" : "Previous Chinese insight";
    await route.fulfill({ json: result });
  });
  await open(page);
  await expect.poll(() => langs.includes("zh")).toBe(true);
  await page.getByRole("button", { name: "设置", exact: true }).click();
  const settings = page.getByRole("dialog", { name: "设置", exact: true });
  await settings.getByRole("button", { name: "时间与语言", exact: true }).click();
  await chooseSelect(settings.getByRole("combobox", { name: "显示语言", exact: true }), "en");
  await expect.poll(() => langs.includes("en")).toBe(true);
  await page.keyboard.press("Escape");
  await expect(page.locator(".dr-insight-card").first()).toContainText("Current English insight");
  release();
  await expect(page.locator(".dr-insight-card").first()).not.toContainText("Previous Chinese insight");
});

test("invalid symbol is a field error that leaves rows and status alone, server failures read as plain copy", async ({ page }) => {
  await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: {} }));
  const requests = [];
  let fail = 0;
  await page.route(/\/api\/disclosures(?:\/refresh)?\?/, (route) => {
    requests.push(route.request().url());
    return fail ? route.fulfill({ status: fail, contentType: "text/html", body: "<html>boom</html>" }) : route.fulfill({ json: payload() });
  });
  await open(page);
  await openRecords(page);
  const input = page.getByRole("textbox", { name: "美股代码" });
  const before = requests.length;
  await input.fill("bad symbol!");
  await page.getByRole("button", { name: "查询", exact: true }).click();
  await expect(input).toHaveAttribute("aria-invalid", "true");
  await expect(page.locator("#disclosure-symbol-error")).toContainText("请输入有效美股代码");
  await expect(input).toHaveAttribute("aria-describedby", "disclosure-symbol-error");
  await expect(page.getByText("已更新", { exact: true })).toBeVisible();
  await expect(page.getByText("请求失败", { exact: true })).toHaveCount(0);
  await expect(page.locator("tbody")).toContainText("Test Representative");
  expect(requests.length).toBe(before);
  await input.fill("nvda");
  await expect(input).toHaveAttribute("aria-invalid", "false");
  fail = 500;
  await page.getByRole("button", { name: "查询", exact: true }).click();
  await expect(page.locator(".dr-notice").getByRole("alert")).toContainText("披露数据服务暂时不可用");
  await expect(page.locator(".dr-notice").getByRole("alert")).not.toContainText("HTTP");
  fail = 429;
  await page.getByRole("button", { name: "查询", exact: true }).click();
  await expect(page.locator(".dr-notice").getByRole("alert")).toContainText("请求过于频繁");
});

test.describe("phone disclosure filters", () => {
  test.use({ hasTouch: true, isMobile: true });
test("table scroller is a focusable labelled region and filters are 16px on phones", async ({ page }) => {
  await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: {} }));
  await page.setViewportSize({ width: 320, height: 760 });
  await mockRows(page);
  await open(page);
  await openRecords(page);
  const region = page.getByRole("region", { name: "国会交易记录表" });
  await expect(region).toHaveAttribute("tabindex", "0");
  await region.focus();
  await expect(region).toBeFocused();
  // Two-line rows at 320: the region holds the whole table without a sideways scroll.
  expect(await region.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  for (const id of ["disclosure-symbol", "disclosure-search"])
    expect(await page.locator(`#${id}`).evaluate((element) => getComputedStyle(element).fontSize)).toBe("16px");
  await expect(page.locator('.disclosure-research a[href^="http"]')).toHaveCount(0);
  expect(await page.locator(".disclosure-research").evaluate((element) => getComputedStyle(element).backgroundColor)).toBe("rgba(0, 0, 0, 0)");
});
});

test("应用代码后显示 Form 4 交易及非买卖代码，不显示原始链接", async ({ page }) => {
  await page.route("**/api/**", route => route.fulfill({ status: 503, json: {} }));
  await mockRows(page);
  const filingURL = "https://www.sec.gov/Archives/edgar/data/1045810/000119764726000011/xslF345X06/wk-form4_1791579847.xml";
  const transaction = {
    id: "real-form4:0", owners: [{ name: "COXE TENCH", isDirector: true, isOfficer: false, isTenPercentOwner: false, isOther: false, officerTitle: "", otherText: "" }],
    securityTitle: "Common", transactionDate: "2026-10-07", filingDate: "2026-10-09", code: "G", action: "other", shares: 500000,
    pricePerShare: 0, acquiredDisposed: "D", sharesOwnedAfter: 23671360, ownership: "D", url: filingURL,
  };
  const symbols = [];
  await page.route(/\/api\/form4\?/, route => {
    const symbol = new URL(route.request().url()).searchParams.get("symbol");
    symbols.push(symbol);
    return route.fulfill({ json: { status: "ready", items: symbol === "NVDA" ? [transaction] : [], filingCount: 1, failedFilings: 0 } });
  });
  await open(page);
  await expect(page.locator(".dr-form4")).toHaveCount(0);
  await page.getByRole("textbox", { name: "美股代码" }).fill("NVDA");
  await page.getByRole("button", { name: "查询", exact: true }).click();
  const table = page.getByRole("region", { name: "Form 4 交易记录表" });
  await expect(table).toBeVisible();
  await expect(table).toHaveAttribute("tabindex", "0");
  await expect(table).toContainText("COXE TENCH");
  await expect(table).toContainText("董事");
  await expect(table.getByRole("cell", { name: "G", exact: true })).toBeVisible();
  await expect(table.locator(".dr-action-buy, .dr-action-sell")).toHaveCount(0);
  await expect(table.getByRole("link")).toHaveCount(0);
  await page.getByRole("textbox", { name: "美股代码" }).fill("AAPL");
  await page.getByRole("button", { name: "查询", exact: true }).click();
  await expect(page.locator(".dr-form4")).toContainText("近期无非衍生品交易记录，可更换标的");
  await expect(page.locator(".dr-form4")).not.toContainText("COXE TENCH");
  expect(new Set(symbols)).toEqual(new Set(["NVDA", "AAPL"]));
});

test("Form 4 快照准备中按服务端间隔重试，切换代码取消旧计时器", async ({ page }) => {
  await page.route("**/api/**", route => route.fulfill({ status: 503, json: {} }));
  await page.clock.install();
  await mockRows(page);
  const calls = [];
  let phase = "pending";
  await page.route(/\/api\/form4\?/, route => {
    const symbol = new URL(route.request().url()).searchParams.get("symbol");
    calls.push(symbol);
    if (symbol === "NVDA" && phase === "ready")
      return route.fulfill({ json: { status: "ready", stale: false, partial: false, items: [], filingCount: 2, failedFilings: 0, fetchedAt: "2026-10-28T12:01:00Z" } });
    if (symbol === "NVDA" && phase === "partial")
      return route.fulfill({ json: { status: "stale", stale: true, partial: true, items: [], filingCount: 2, failedFilings: 1, fetchedAt: "2026-10-28T12:00:00Z" } });
    return route.fulfill({ status: 503, json: { code: "SNAPSHOT_PENDING", retryAfterSeconds: 3 } });
  });
  await open(page);
  await page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000));
  await page.getByRole("textbox", { name: "美股代码" }).fill("NVDA");
  await page.getByRole("button", { name: "查询", exact: true }).click();
  await expect(page.locator(".dr-form4")).toContainText("正在加载 Form 4");
  await expect(page.locator(".dr-form4")).not.toContainText("暂不可用");
  phase = "partial";
  await page.clock.runFor(3100);
  await expect(page.locator(".dr-form4")).not.toContainText("缓存待刷新");
  await expect(page.locator(".dr-form4")).toContainText("部分申报待补齐");
  await expect(page.locator(".dr-form4")).toContainText("申报记录未完整读取，稍后重试");
  phase = "ready";
  const beforeRefresh = calls.length;
  await page.clock.runFor(299000);
  expect(calls).toHaveLength(beforeRefresh);
  await page.clock.runFor(1100);
  await expect(page.locator(".dr-form4")).not.toContainText("部分申报待补齐");
  await expect(page.locator(".dr-form4")).toContainText("近期无非衍生品交易记录，可更换标的");
  await expect(page.locator(".dr-source-details > summary")).toHaveCount(1);
  await expect(page.locator(".dr-form4-basis > summary > svg")).toBeVisible();
  await page.locator(".dr-form4-basis > summary").click();
  expect(await page.locator(".dr-form4").innerText()).not.toMatch(/\bSEC\b|EDGAR|Finnhub|Quiver/i);
  await page.getByRole("textbox", { name: "美股代码" }).fill("AAPL");
  await page.getByRole("button", { name: "查询", exact: true }).click();
  await expect(page.locator(".dr-form4")).toContainText("正在加载 Form 4");
  const beforeClear = calls.length;
  await page.getByRole("textbox", { name: "美股代码" }).fill("");
  await page.getByRole("button", { name: "查询", exact: true }).click();
  await expect(page.locator(".dr-form4")).toHaveCount(0);
  await page.clock.runFor(3100);
  expect(calls).toHaveLength(beforeClear);
});

test('ticker Enter submits once while busy and disclosure filters replace URL history', async ({ page }) => {
  await mockAccount(page, { signedIn: false });
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: {} }));
  let release, sent = 0;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route(/\/api\/disclosures\?/, async route => {
    const url = new URL(route.request().url());
    if (url.searchParams.get('symbol') === 'NVDA') { sent++; await gate; }
    await route.fulfill({ json: payload(url.searchParams.get('dataset')) });
  });
  await open(page);
  const query = page.getByRole('button', { name: '查询', exact: true });
  await expect(query).toBeEnabled();
  const history = await page.evaluate(() => window.history.length);
  const ticker = page.getByRole('textbox', { name: '美股代码', exact: true });
  await ticker.fill('NVDA'); await ticker.press('Enter');
  await expect.poll(() => sent).toBe(1);
  await expect(query).toBeDisabled();
  await expect(query).toHaveAttribute('aria-busy', 'true');
  await ticker.press('Enter');
  expect(sent).toBe(1);
  release(); await expect(query).toBeEnabled();
  await expect(page).toHaveURL(/symbol=NVDA/);
  await page.locator('.dr-tabs').getByRole('button').nth(1).click();
  await expect(page).toHaveURL(/dataset=insiders/);
  await expect(query).toBeEnabled();
  await openRecords(page);
  await page.getByRole('textbox', { name: '在结果中筛选', exact: true }).fill('NVDA');
  await expect(page).toHaveURL(/q=NVDA/);
  expect(await page.evaluate(() => window.history.length)).toBe(history);
});

test.describe('disclosure touch controls', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  test('query, research links and basis summaries have 44px targets', async ({ page }) => {
    await mockAccount(page, { signedIn: false });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: {} }));
    await mockRows(page);
    await open(page);
    await expect(page.locator('.dr-insight-card')).toHaveCount(3);
    // Measure after the route-enter slide: mid-transform the box reads 43.99998 for a 44px control.
    await page.locator('.route-view').evaluate(view => Promise.all(view.getAnimations().map(animation => animation.finished)));
    for (const control of await page.locator('.dr-query .ui-button, .dr-ticker-card-footer a, .dr-card-boundary summary').all()) {
      const box = await control.boundingBox();
      expect(box.height).toBeGreaterThanOrEqual(44);
      expect(box.width).toBeGreaterThanOrEqual(44);
    }
  });
});

test('681px collection inspector opens above the bottom navigation', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 681, height: 900 });
  await mockRows(page);
  await open(page);
  const inspector = page.getByRole('complementary', { name: '数据口径与采集' });
  const grabber = inspector.getByRole('button', { name: '数据口径与采集', exact: true });
  await expect(grabber).toHaveAttribute('aria-expanded', 'false');
  await grabber.click();
  await expect(grabber).toHaveAttribute('aria-expanded', 'true');
  await inspector.locator('.dr-source-details > summary').click();
  await expect(inspector.locator('#disclosure-source-details')).toHaveAttribute('open', '');
  await expect(inspector.getByRole('link')).toHaveCount(0);
  const navigationTop = await page.locator('.workspace-tabbar').evaluate(element => element.getBoundingClientRect().top);
  await expect.poll(() => inspector.evaluate(element => Math.round(element.getBoundingClientRect().bottom))).toBeLessThanOrEqual(navigationTop);
  await grabber.focus();
  await page.keyboard.press('Enter');
  await expect(grabber).toHaveAttribute('aria-expanded', 'false');
  await inspector.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  await grabber.click();
  await expect(grabber).toHaveAttribute('aria-expanded', 'true');
});
