const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const publicPaths = new Set([
  "/api/config",
  "/api/bars",
  "/api/news",
  "/api/news/stream",
  "/api/disclosures",
  "/api/agent-watch",
  "/api/picks",
  "/api/quotes",
  "/api/hot",
  "/api/watch-picks",
  "/api/spark",
  "/api/market-heatmap",
  "/api/calendar",
  "/api/cot",
  "/api/macro",
  "/api/filings",
  "/api/data-sources",
  "/api/form4",
  "/api/analyst",
  "/api/sentiment",
  "/api/price-action/evaluate",
  "/api/price-action/structures",
]);

async function fixture(page, signedIn = false) {
  const calls = [];
  await page.addInitScript(() => {
    localStorage.setItem("ab-lang", "zh");
    localStorage.setItem("ab-theme", "light");
    sessionStorage.setItem("sb-access-token", "stale-token-is-not-a-session");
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
    const request = route.request();
    const path = new URL(request.url()).pathname;
    calls.push({
      path,
      method: request.method(),
      token: request.headers().authorization,
    });
    if (path === "/api/sentiment") return route.fulfill({ json: { items: [] } });
    if (path === "/api/bars")
      return route.fulfill({
        json: {
          source: "fixture",
          delayed: true,
          bars: Array.from({ length: 30 }, (_, i) => ({
            time: 1700000000 + i * 300,
            open: 100 + i,
            high: 102 + i,
            low: 99 + i,
            close: 101 + i,
            volume: 1000,
          })),
        },
      });
    if (path === "/api/chat" || path === "/api/research/run")
      return route.fulfill({
        contentType: "text/event-stream",
        body: 'data: {"text":"测试研究结论"}\n\ndata: [DONE]\n\n',
      });
    if (path === "/api/research/capabilities")
      return route.fulfill({
        json: {
          configured: true,
          provider: "kairo-low",
          model: "kairo-low",
          agents: [],
          connections: [],
          checkedAt: new Date().toISOString(),
        },
      });
    if (path === "/api/connections/providers")
      return route.fulfill({
        json: { providers: [], storage: "process-memory" },
      });
    if (path.endsWith("/status"))
      return route.fulfill({
        json: { status: "unconfigured", configured: false, brokers: [] },
      });
    if (path.endsWith("/start"))
      return route.fulfill({ status: 503, json: { error: "模拟连接未配置" } });
    return route.fulfill({
      json: {
        articles: [],
        quotes: {},
        rows: [],
        entries: [],
        notes: [],
        sectors: [],
        status: "ready",
        balance: 0,
        enabled: true,
        freeDeepseekRemaining: 3,
      },
    });
  });
  return calls;
}

async function open(page, path = "/research") {
  await page.goto(BASE + path);
  await expect(page.locator(".workspace-shell")).toBeVisible();
}

async function expectLogin(page, next) {
  await expect(page).toHaveURL(
    `${BASE}/login?next=${encodeURIComponent(next)}`,
  );
  await expect(
    page.getByRole("heading", { name: "登录工作台", exact: true }),
  ).toBeVisible();
}

test.describe("访客与账户边界", () => {
  test("访客头部有登录按钮，导航抽屉账户区标注未登录并打开账户设置且不折行", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await fixture(page);
    await open(page, "/research");
    await page.getByRole("banner").getByRole("button", { name: "登录", exact: true }).click();
    await expectLogin(page, "/research");
    await page.goBack();
    await expect(page.locator(".workspace-shell")).toBeVisible();
    // Below 1024 px the account area lives in the 更多 sheet.
    await page.setViewportSize({ width: 1000, height: 900 });
    await page.locator(".workspace-tabbar").getByRole("button", { name: "更多", exact: true }).click();
    await expect(page.locator(".workspace-shell.is-menu-open")).toHaveCount(1);
    const account = page.getByRole("button", { name: "账户设置", exact: true });
    await expect(account).toContainText("未登录");
    await expect(account).not.toContainText("本地研究模式");
    const status = account.locator(".workspace-account-text > span");
    expect((await status.boundingBox()).height).toBeLessThanOrEqual(20);
    expect((await account.locator(".workspace-account-text > b").boundingBox()).height).toBeLessThanOrEqual(22);
    await account.click();
    const dialog = page.getByRole("dialog", { name: "设置", exact: true });
    await expect(dialog.getByRole("heading", { name: "未登录", exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(account).toBeFocused();
  });

  test("英文抽屉账户区名称完整显示，不被省略号截断", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await fixture(page);
    await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
    await open(page);
    await page.locator(".workspace-tabbar").getByRole("button", { name: "More", exact: true }).click();
    const name = page.getByRole("button", { name: "Account settings", exact: true }).locator(".workspace-account-text > b");
    await expect(name).toHaveText("Workspace");
    expect(await name.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true);
  });

  test("320px 访客头部登录按钮可点击且无横向溢出", async ({ browser }) => {
    // Touch hit areas (44 px) follow the coarse pointer, so emulate a phone rather than a narrow desktop window.
    const context = await browser.newContext({ viewport: { width: 320, height: 800 }, hasTouch: true, isMobile: true });
    const page = await context.newPage();
    await fixture(page);
    await open(page, "/research");
    const signIn = page.getByRole("banner").getByRole("button", { name: "登录", exact: true });
    await expect(signIn).toBeInViewport();
    expect((await signIn.boundingBox()).height).toBeGreaterThanOrEqual(44);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    await context.close();
  });

  test("已登录头部隐藏登录按钮，侧栏账户入口打开账户设置", async ({ page }) => {
    await fixture(page, true);
    await open(page, "/research");
    const header = page.getByRole("banner");
    await expect(header.getByRole("button", { name: "登录", exact: true })).toHaveCount(0);
    const account = page.locator(".workspace-sidebar").getByRole("button", { name: "账户设置", exact: true });
    await expect(account).toContainText("fixture-account");
    await account.click();
    await expect(
      page.getByRole("dialog", { name: "设置", exact: true }).getByRole("heading", { name: "fixture-account@example.test" }),
    ).toBeVisible();
  });

  test("已配置认证的首页和行情仍可匿名浏览，不读取账户或模型状态", async ({
    page,
  }) => {
    const calls = await fixture(page);
    await open(page, "/");
    await expect(page.locator(".market-home")).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "行情", exact: true }),
    ).toBeVisible();
    expect(calls.every((call) => publicPaths.has(call.path))).toBe(true);
    expect(calls.every((call) => !call.token)).toBe(true);
    expect(await page.evaluate(() => window.__accountReads || 0)).toBe(0);
  });

  test("访客发送研究问题后登录，问题和标的随返回地址恢复，不产生多余历史", async ({
    page,
  }) => {
    const calls = await fixture(page);
    await open(page);
    await page.getByRole("textbox", { name: "研究问题", exact: true }).fill("TSLA 近期有哪些风险？");
    await page.getByRole("button", { name: "开始研究", exact: true }).click();
    const next = `/research?${new URLSearchParams({ question: "TSLA 近期有哪些风险？", symbol: "TSLA" })}`;
    await expectLogin(page, next);
    expect(calls.some((call) => call.path === "/api/research/run")).toBe(false);
    await page.evaluate(() => window.__changeAccount(true));
    await expect(page).toHaveURL(`${BASE}${next}`);
    await expect(page.getByRole("textbox", { name: "研究问题", exact: true })).toHaveValue("TSLA 近期有哪些风险？");
    await expect(page.getByRole("textbox", { name: "股票代码（可选）" })).toHaveValue("TSLA");
  });

  test("访客在已有查询参数下发送，返回地址保留不属于草稿的参数", async ({
    page,
  }) => {
    await fixture(page);
    await open(page, "/research?keep=1");
    await page.getByRole("textbox", { name: "研究问题", exact: true }).fill("AAPL 价格结构");
    await page.getByRole("textbox", { name: "股票代码（可选）" }).fill("nasdaq:aapl");
    await page.getByRole("button", { name: "开始研究", exact: true }).click();
    await expect(page).toHaveURL(/\/login\?next=/);
    const target = new URL(page.url());
    const returned = new URL(target.searchParams.get("next"), BASE);
    expect(returned.pathname).toBe("/research");
    expect(returned.searchParams.get("keep")).toBe("1");
    expect(returned.searchParams.has("agent")).toBe(false);
    expect(returned.searchParams.get("symbol")).toBe("NASDAQ:AAPL");
    expect(returned.searchParams.get("question")).toContain("价格结构");
  });

  test("访客可加载K线、指标和本地期权推演，实时行情需要登录", async ({
    page,
  }) => {
    const calls = await fixture(page);
    await open(page, "/desk?symbol=NVDA");
    await expect
      .poll(() => calls.some((call) => call.path === "/api/bars"))
      .toBe(true);
    await page.locator(".indicator-manager-trigger").click();
    await expect(
      page.getByRole("dialog", { name: "技术指标", exact: true }),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "期权推演", exact: true }).click();
    await expect(
      page.getByRole("dialog", { name: "期权推演", exact: true }),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "实时更新", exact: true }).click();
    await expectLogin(page, "/desk");
    expect(calls.every((call) => publicPaths.has(call.path))).toBe(true);
    expect(await page.evaluate(() => window.__accountReads || 0)).toBe(0);
  });

  test("研究提交保留安全回跳且不会发送模型请求", async ({ page }) => {
    const calls = await fixture(page);
    await open(page, "/research?symbol=NVDA");
    await page
      .getByRole("textbox", { name: "研究问题", exact: true })
      .fill("分析 NVDA");
    await page.getByRole("button", { name: "开始研究", exact: true }).click();
    await expectLogin(page, `/research?${new URLSearchParams({ symbol: "NVDA", question: "分析 NVDA" })}`);
    expect(calls.every((call) => publicPaths.has(call.path))).toBe(true);
  });



  test("图表AI分析在点击时要求登录，不影响公开历史行情", async ({ page }) => {
    const calls = await fixture(page);
    await open(page, "/desk");
    await page.locator(".studio-ai-disclosure > summary").click();
    await expect(page.locator(".instant-btn")).toBeEnabled();
    await expect(page.locator(".instant-btn")).toHaveAttribute("title", "登录后可使用");
    await expect(page.locator(".instant-btn")).toHaveAccessibleDescription("登录后可使用");
    await expect(page.locator(".studio-live-button")).toHaveAttribute("title", "登录后可使用");
    await expect(page.locator(".studio-live-button")).toHaveAccessibleDescription("登录后可使用");
    await page.locator(".instant-btn").click();
    await expectLogin(page, "/desk");
    expect(calls.some((call) => call.path === "/api/bars")).toBe(true);
    expect(calls.every((call) => publicPaths.has(call.path))).toBe(true);
  });

  test("截图输入可以本地准备，发送分析需要真实会话", async ({ page }) => {
    const calls = await fixture(page);
    await open(page, "/desk");
    await page.locator("#chart").click({ button: "right" });
    await page.getByRole("menuitem", { name: "截图分析", exact: true }).click();
    await page
      .getByRole("textbox", { name: "研究问题", exact: true })
      .fill("分析这张图表");
    await expect(page.getByRole("button", { name: "开始分析", exact: true })).toHaveCount(0);
    await page.getByRole("button", { name: "登录后分析", exact: true }).click();
    await expectLogin(page, "/desk?tab=shot");
    expect(calls.every((call) => publicPaths.has(call.path))).toBe(true);
    await page.evaluate(() => window.__changeAccount(true));
    await expect(page).toHaveURL(`${BASE}/desk?tab=shot`);
    await expect(page.getByRole("textbox", { name: "研究问题", exact: true })).toHaveValue("分析这张图表");
    await expect(page.getByRole("button", { name: "开始分析", exact: true })).toBeVisible();
  });

  test("本地开发预览仍不是账户，无法检查或启动券商连接", async ({ page }) => {
    const calls = await fixture(page);
    await page.route("**/src/lib/supabase.ts*", (route) =>
      route.fulfill({
        contentType: "application/javascript",
        body: "export const supabase=null;export const supabaseEnabled=false;",
      }),
    );
    await open(page, "/connections");
    await expect(
      page.getByText("登录后管理连接", { exact: true }),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "登录后连接 Webull", exact: true })
      .click();
    await expect(
      page.getByRole("status").filter({ hasText: "预览模式不支持此功能" }),
    ).toBeVisible();
    await expect(page).toHaveURL(`${BASE}/connections`);
    expect(
      calls.filter(
        (call) =>
          call.path.startsWith("/api/connections/") ||
          call.path === "/api/credits",
      ),
    ).toHaveLength(0);
  });

  test("已登录会话的私有接口返回 401 时请求登录", async ({ page }) => {
    await fixture(page, true);
    await page.addInitScript(() => {
      window.__signInRequests = 0;
      window.addEventListener("kairo:sign-in-required", () => window.__signInRequests++);
    });
    await page.route("**/api/journal?*", (route) =>
      route.fulfill({ status: 401, json: { error: "unauthorized" } }),
    );
    await page.goto(BASE + "/journal");
    await expect.poll(() => page.evaluate(() => window.__signInRequests)).toBeGreaterThan(0);
  });

  test("本地开发预览中的 401 只显示预览提示，不跳转登录页", async ({ page }) => {
    await fixture(page);
    await page.route("**/src/lib/supabase.ts*", (route) =>
      route.fulfill({
        contentType: "application/javascript",
        body: "export const supabase=null;export const supabaseEnabled=false;",
      }),
    );
    await page.route("**/api/research/capabilities*", (route) =>
      route.fulfill({ status: 401, json: { error: "unauthorized" } }),
    );
    await open(page);
    await expect(
      page.getByRole("status").filter({ hasText: "预览模式不支持此功能" }),
    ).toBeVisible();
    await expect(page).toHaveURL(`${BASE}/research`);
  });

  test("连接目录公开但不读取任何连接状态，点击授权先登录", async ({ page }) => {
    const calls = await fixture(page);
    await open(page, "/connections");
    await expect(page.locator(".bc-card").first()).toBeVisible();
    await expect(
      page.getByText("登录后管理连接", { exact: true }),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "登录后连接 Webull", exact: true })
      .click();
    await expectLogin(page, "/connections");
    expect(calls.every((call) => publicPaths.has(call.path))).toBe(true);
  });

  test("日志仅显示登录入口，过期token不能打开私有API", async ({ page }) => {
    const calls = await fixture(page);
    await open(page, "/journal");
    await expect(page.locator(".journal-signin")).toBeVisible();
    const result = await page.evaluate(async () => {
      sessionStorage.setItem("sb-access-token", "forged-storage-only-token");
      const { fetchWithAuth } = await import("/src/lib/apiOrigin.ts");
      const paths = [
        "/api/journal",
        "/api/credits",
        "/api/packs",
        "/api/connections/providers",
        "/api/research/capabilities",
      ];
      return Promise.all(
        paths.map(async (path) => {
          try {
            await fetchWithAuth(path);
            return false;
          } catch (error) {
            return error.name === "LoginRequiredError";
          }
        }),
      );
    });
    expect(result.every(Boolean)).toBe(true);
    expect(calls.every((call) => publicPaths.has(call.path))).toBe(true);
  });

  test("真实会话加载私有状态并可运行研究，登出后立即取消私有权限", async ({
    page,
  }) => {
    const calls = await fixture(page, true);
    await open(page, "/connections");
    await expect
      .poll(() =>
        calls.some((call) => call.path.startsWith("/api/connections/mcp/")),
      )
      .toBe(true);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await expect
      .poll(() =>
        calls.some((call) => call.path === "/api/connections/providers"),
      )
      .toBe(true);
    expect(
      calls
        .filter((call) => call.path.startsWith("/api/connections/"))
        .every((call) => call.token === "Bearer fixture-account-token"),
    ).toBe(true);
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("option", { name: "市场研究", exact: true }).click();
    await page
      .getByRole("textbox", { name: "研究问题", exact: true })
      .fill("测试问题");
    await page.getByRole("button", { name: "开始研究", exact: true }).click();
    await expect(page.getByText("测试研究结论", { exact: true })).toBeVisible();
    await page.evaluate(() => window.__changeAccount(false));
    const before = calls.length;
    await page
      .getByRole("textbox", { name: "研究问题", exact: true })
      .fill("登出后测试");
    await page.getByRole("button", { name: "开始研究", exact: true }).click();
    await expectLogin(page, `/research?${new URLSearchParams({ question: "登出后测试" })}`);
    expect(
      calls.slice(before).filter((call) => !publicPaths.has(call.path)),
    ).toHaveLength(0);
  });
});
