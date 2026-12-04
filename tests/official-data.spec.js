const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const macro = (overrides = {}) => ({
  status: "ready",
  asOf: "2026-09",
  fetchedAt: "2026-10-16T12:00:00Z",
  cached: true,
  stale: false,
  source: { id: "bls", label: "BLS", url: "https://www.bls.gov/cpi/" },
  items: [
    {
      id: "cpi-yoy",
      value: 2.4,
      unit: "%",
      period: "2026-09",
      sourceSeries: "CUUR0000SA0",
    },
    {
      id: "unemployment",
      value: 4.1,
      unit: "%",
      period: "2026-08",
      sourceSeries: "LNS14000000",
    },
  ],
  ...overrides,
});
const filings = (symbol, overrides = {}) => ({
  status: "ready",
  symbol,
  cik: "0001045810",
  asOf: "2026-10-15",
  fetchedAt: "2026-10-16T12:00:00Z",
  cached: true,
  stale: false,
  source: { id: "sec", label: "SEC", url: "https://www.sec.gov/edgar/search/" },
  items: Array.from({ length: 7 }, (_, i) => ({
    id: `${symbol}-${i}`,
    form: i === 0 ? "10-Q" : "8-K",
    title: "Source English text need not replace the local label",
    date: `2026-10-${String(15 - i).padStart(2, "0")}`,
    url: `https://www.sec.gov/Archives/edgar/data/1045810/${symbol}-${i}.htm`,
  })),
  ...overrides,
});
async function fixture(page, handlers = {}) {
  const calls = [];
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
  await mockAccount(page, { signedIn: false });
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    calls.push(url.pathname + url.search);
    if (url.pathname === "/api/macro")
      return route.fulfill({ json: handlers.macro || macro() });
    if (url.pathname === "/api/filings") {
      if (handlers.filings)
        return handlers.filings(route, url.searchParams.get("symbol"));
      return route.fulfill({ json: filings(url.searchParams.get("symbol")) });
    }
    if (url.pathname === "/api/disclosures")
      return route.fulfill({
        json: {
          status: "ready",
          configured: true,
          rows: [],
          cached: true,
          fetchedAt: "2026-10-16T12:00:00Z",
          source: { id: "quiver", name: "Quiver", mode: "public-web" },
        },
      });
    return route.fulfill({
      json: { status: "unavailable", sectors: [], articles: [], quotes: {} },
    });
  });
  return calls;
}
async function query(page, symbol) {
  await page
    .getByRole("textbox", { name: "美股代码", exact: true })
    .fill(symbol);
  await page.getByRole("button", { name: "查询", exact: true }).click();
}

test.describe("官方宏观与公司申报", () => {
  test("宏观卡片保留各自实际期间、数值且无来源链接，不定时重取", async ({
    page,
  }) => {
    await page.clock.install();
    const calls = await fixture(page);
    await page.goto(BASE + "/");
    const cpi = page.getByRole("article", { name: "CPI 同比", exact: true });
    const jobs = page.getByRole("article", { name: "失业率", exact: true });
    await expect(cpi.locator(".om-value")).toHaveText("2.4%");
    await expect(jobs.locator(".om-value")).toHaveText("4.1%");
    await expect(cpi.locator("time")).toHaveAttribute("datetime", "2026-09");
    await expect(jobs.locator("time")).toHaveAttribute("datetime", "2026-08");
    await expect(page.locator('.official-macro a[href^="http"]')).toHaveCount(0);
    const initial = calls.filter((path) => path === "/api/macro").length;
    await page.clock.fastForward(180000);
    expect(calls.filter((path) => path === "/api/macro")).toHaveLength(initial);
    expect(
      calls.some((path) => /credits|connections|capabilities/.test(path)),
    ).toBe(false);
    await page.screenshot({
      path: "/tmp/kairo-official-macro.png",
      animations: "disabled",
    });
    const research = cpi.getByRole("link", { name: "研究影响", exact: true });
    const target = new URL(await research.getAttribute("href"), BASE);
    expect(target.pathname).toBe("/research");
    const question = target.searchParams.get("question");
    expect(question).toContain("2.4%");
    expect(question).toContain("2026-09");
    expect(question).not.toMatch(/https?:|来源：/);
    await research.click();
    await expect(
      page.getByRole("textbox", { name: "研究问题", exact: true }),
    ).toHaveValue(question);
    expect(
      calls.some(
        (path) => path === "/api/research/run" || path === "/api/chat",
      ),
    ).toBe(false);
  });

  test("宏观读取失败可重试，5 分钟定时刷新保留已显示数值", async ({ page }) => {
    await page.clock.install();
    let mode = "fail";
    let reads = 0;
    await fixture(page);
    await page.route("**/api/macro", (route) => {
      reads += 1;
      return mode === "ok"
        ? route.fulfill({ json: macro() })
        : route.fulfill({ status: 503, json: { error: "down" } });
    });
    await page.goto(BASE + "/");
    const cpi = page.getByRole("article", { name: "CPI 同比", exact: true });
    await expect(cpi.locator(".om-value")).toHaveText("—");
    // "—" also shows while the first read is loading; the button appears only once that read has failed.
    const retry = page.locator(".official-macro").getByRole("button", { name: "重试", exact: true });
    await expect(retry).toBeVisible();
    mode = "ok";
    await retry.click();
    await expect(cpi.locator(".om-value")).toHaveText("2.4%");
    const initial = reads;
    await page.clock.fastForward(4 * 60000);
    expect(reads).toBe(initial);
    mode = "fail";
    await page.clock.fastForward(61000);
    await expect.poll(() => reads).toBe(initial + 1);
    await expect(cpi.locator(".om-value")).toHaveText("2.4%");
  });

  test("缺失值显示破折号，旧期间不被采集时间覆盖，危险来源不生成链接", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    await fixture(page, {
      macro: macro({
        status: "stale",
        stale: true,
        source: { id: "bls", label: "BLS", url: "javascript:alert(1)" },
        items: [
          {
            id: "cpi-yoy",
            value: 2.4,
            unit: "%",
            period: "2026-07",
            sourceSeries: "CUUR0000SA0",
          },
        ],
      }),
    });
    await page.addInitScript(() => localStorage.setItem("ab-theme-v2", "dark"));
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto(BASE + "/");
    const section = page.getByRole("region", { name: "宏观", exact: true });
    await expect(
      section
        .getByRole("article", { name: "失业率", exact: true })
        .locator(".om-value"),
    ).toHaveText("—");
    await expect(section.locator(".om-head")).toContainText("数据已过期");
    await expect(section.locator("time").first()).toHaveAttribute(
      "datetime",
      "2026-07",
    );
    await expect(section.getByRole("link", { name: "研究影响" })).toHaveAttribute("href", /^\/research\?/);
    await expect(section.locator('a:not([href^="/research?"])')).toHaveCount(0);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
    await page.screenshot({
      path: "/tmp/kairo-official-macro-dark320.png",
      animations: "disabled",
    });
  });

  // The six series /api/macro returns once the extra BLS series land; one is missing.
  const sixSeries = () => macro({
    status: "partial",
    partial: true,
    items: [
      { id: "cpi-yoy", label: "CPI 同比", value: 2.4, unit: "%", period: "2026-09", status: "ready" },
      { id: "core-cpi-yoy", label: "核心 CPI 同比", value: 3.12, unit: "%", period: "2026-09", status: "ready" },
      { id: "unemployment", label: "失业率", value: 4.1, unit: "%", period: "2026-09", status: "ready" },
      { id: "payrolls", label: "非农新增", value: -1.5, unit: "万人", period: "2026-09", status: "ready" },
      { id: "wages-yoy", label: "时薪同比", value: null, unit: "%", period: "2026-09", status: "unavailable" },
      { id: "ppi-yoy", label: "PPI 同比", value: 2.6, unit: "%", period: "2026-09", status: "ready" },
    ],
  });
  for (const [width, height] of [[1440, 900], [1024, 768], [390, 844]]) {
    test(`${width}px 首页宏观数据一行小格列出返回的每一项，缺一项不让整行变成错误`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await fixture(page, { macro: sixSeries() });
      await page.goto(BASE + "/");
      const strip = page.getByRole("region", { name: "宏观", exact: true });
      const cells = strip.getByRole("article");
      await expect(cells).toHaveCount(6);
      await expect(cells.locator("h3")).toHaveText(["CPI 同比", "核心 CPI 同比", "失业率", "非农新增", "时薪同比", "PPI 同比"]);
      await expect(cells.locator(".om-value")).toHaveText(["2.4%", "3.12%", "4.1%", "−1.5万人", "—", "2.6%"]);
      await expect(strip.getByRole("button", { name: "重试", exact: true })).toHaveCount(0);
      await expect(strip.locator(".om-status")).toHaveCount(0);
      await expect(strip.getByRole("article", { name: "时薪同比", exact: true }).getByRole("link")).toHaveCount(0);
      await expect(strip.getByRole("article", { name: "CPI 同比", exact: true }).getByRole("link", { name: "研究影响", exact: true })).toBeVisible();
      // One row of small cells: every cell starts on the same line and the strip stays compact.
      const tops = await cells.evaluateAll((nodes) => nodes.map((node) => Math.round(node.getBoundingClientRect().top)));
      expect(new Set(tops).size).toBe(1);
      expect((await strip.locator(".om-cells").boundingBox()).height).toBeLessThanOrEqual(120);
      // Phones scroll the row sideways instead of widening the page.
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      expect(await cells.locator("h3").evaluateAll((nodes) => nodes.filter((node) => node.scrollWidth > node.clientWidth).map((node) => node.textContent))).toEqual([]);
      await page.screenshot({ path: `/tmp/kairo-market-overview-${width}.png`, animations: "disabled" });
    });

    test(`${width}px 英文宏观标签完整显示，不被省略号截断`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await fixture(page, { macro: sixSeries() });
      await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
      await page.goto(BASE + "/");
      const labels = page.getByRole("region", { name: "Macro", exact: true }).getByRole("article").locator("h3");
      await expect(labels).toHaveText(["CPI YoY", "Core CPI YoY", "Unemployment", "Payrolls", "Wages YoY", "PPI YoY"]);
      expect(await labels.evaluateAll((nodes) => nodes.filter((node) => node.scrollWidth > node.clientWidth).map((node) => node.textContent))).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    });
  }

  test("申报仅在应用股票筛选后载入，最多五条且不链接外部文件", async ({
    page,
  }) => {
    const rows = filings("NVDA");
    rows.items[0].url = "https://sec.gov.evil.invalid/filing";
    const calls = await fixture(page, {
      filings: (route) => route.fulfill({ json: rows }),
    });
    await page.goto(BASE + "/disclosures");
    await expect(page.locator(".official-filings")).toHaveCount(0);
    expect(calls.some((path) => path.startsWith("/api/filings"))).toBe(false);
    await query(page, "NVDA");
    const section = page.getByRole("region", {
      name: "NVDA 公司申报",
      exact: true,
    });
    await expect(section.locator("li")).toHaveCount(5);
    await expect(section.locator("li").first()).toContainText("季度报告");
    await expect(section.locator("li").first()).toContainText("10-Q");
    await expect(section.locator("li").first().locator("time")).toHaveText(
      "2026-10-15",
    );
    await expect(section.locator("li").first().getByRole("link")).toHaveCount(
      0,
    );
    await expect(section.locator(".of-list").getByRole("link")).toHaveCount(0);
    expect(calls.filter((path) => path.startsWith("/api/filings"))).toEqual([
      "/api/filings?symbol=NVDA",
    ]);
    const research = section.getByRole("link", {
      name: "研究披露",
      exact: true,
    });
    const url = new URL(await research.getAttribute("href"), BASE);
    expect(url.pathname).toBe("/research");
    expect(url.searchParams.get("symbol")).toBe("NVDA");
    expect(url.searchParams.get("question")).toContain(
      "10-Q，申报日期 2026-10-15",
    );
    expect(url.searchParams.get("question")).toContain("未读取全文");
    expect(url.searchParams.get("question")).not.toMatch(/https?:|\bSEC\b/);
    expect(url.searchParams.get("question")).not.toContain("evil.invalid");
    await page.screenshot({
      path: "/tmp/kairo-official-filings.png",
      animations: "disabled",
    });
    await page.setViewportSize({ width: 320, height: 812 });
    await page
      .getByRole("button", { name: "切换深色模式", exact: true })
      .click();
    await section.scrollIntoViewIfNeeded();
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
    for (const row of await section.locator("li").all()) {
      const rect = await row.boundingBox();
      expect(rect.x).toBeGreaterThanOrEqual(0);
      expect(rect.x + rect.width).toBeLessThanOrEqual(320);
    }
    await page.screenshot({
      path: "/tmp/kairo-official-filings-dark320.png",
      animations: "disabled",
    });
  });

  test("切换股票立即清除旧申报，迟到响应不能覆盖新股票；不可用状态不展示原始错误", async ({
    page,
  }) => {
    let release;
    const oldPending = new Promise((resolve) => {
      release = resolve;
    });
    let oldStarted = false;
    const calls = await fixture(page, {
      filings: async (route, symbol) => {
        if (symbol === "NVDA") {
          oldStarted = true;
          await oldPending;
          return route.fulfill({ json: filings(symbol) }).catch(() => {});
        }
        return route.fulfill({
          status: 503,
          json: {
            status: "unavailable",
            items: [],
            error: "SECRET_CONFIG_AND_RAW_UPSTREAM_DETAIL",
          },
        });
      },
    });
    await page.goto(BASE + "/disclosures");
    await query(page, "NVDA");
    await expect.poll(() => oldStarted).toBe(true);
    await query(page, "MSFT");
    const section = page.getByRole("region", {
      name: "MSFT 公司申报",
      exact: true,
    });
    await expect(section).toContainText("申报暂不可用");
    release();
    await expect(page.locator(".official-filings")).toContainText("MSFT");
    await expect(page.locator(".official-filings")).not.toContainText("NVDA");
    await expect(
      page.getByText("SECRET_CONFIG_AND_RAW_UPSTREAM_DETAIL", { exact: true }),
    ).toHaveCount(0);
    expect(calls.filter((path) => path.startsWith("/api/filings"))).toEqual([
      "/api/filings?symbol=NVDA",
      "/api/filings?symbol=MSFT",
    ]);
    await page.setViewportSize({ width: 320, height: 812 });
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
  });
});

test.describe("宏观数值格式", () => {
  test.use({ locale: "de-DE" });
  test("数值按界面语言而不是浏览器区域格式化", async ({ page }) => {
    const values = macro();
    values.items[0].value = 3.737684729064039;
    await fixture(page, { macro: values });
    await page.goto(BASE + "/");
    await expect(
      page.getByRole("article", { name: "CPI 同比", exact: true }).locator(".om-value"),
    ).toHaveText("3.74%");
    const research = page.getByRole("article", { name: "CPI 同比", exact: true }).getByRole("link", { name: "研究影响", exact: true });
    const target = new URL(await research.getAttribute("href"), BASE);
    expect(target.pathname).toBe("/research");
    const question = target.searchParams.get("question");
    expect(question).toContain("3.74%");
    expect(question).not.toContain("3.737684729064039");
  });
});
