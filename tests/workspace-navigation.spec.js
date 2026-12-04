const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const { expectCleanLayout } = require("./helpers/layout-guard");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
// Two bars are enough for the chart, and so for its right-click menu.
const stubBars = (page) =>
  page.route("**/api/bars?*", (route) =>
    route.fulfill({ json: { bars: [
      { time: "2026-10-15T00:00:00Z", open: 100, high: 103, low: 99, close: 102, volume: 1000 },
      { time: "2026-10-16T00:00:00Z", open: 102, high: 104, low: 101, close: 103, volume: 1200 },
    ] } }));
// The screenshot view opens from the chart's right-click menu.
const openShot = async (page, name = "截图分析") => {
  await page.locator("#chart").click({ button: "right" });
  await page.getByRole("menuitem", { name, exact: true }).click();
};
test.describe("工作台分段导航", () => {
  test.beforeEach(async ({ page }, info) => {
    await page.addInitScript(
      (lang) => {
        localStorage.setItem("ab-theme", "light");
        localStorage.setItem("ab-lang", lang);
        localStorage.setItem("ab-engine", "false");
      },
      info.title.includes("English") ? "en" : "zh",
    );
    await page
      .context()
      .route("**/*", (route) =>
        new URL(route.request().url()).origin === new URL(BASE).origin
          ? route.continue()
          : route.abort(),
      );
    await page.route("**/api/**", (route) =>
      route.fulfill({
        status: 503,
        json: { error: "No live API in navigation tests" },
      }),
    );
    await stubBars(page);
    await page.goto(`${BASE}/desk`);
    if (await page.locator("button.login-bypass").isVisible())
      await page.locator("button.login-bypass").click();
  });
  test("桌面分段控件按内容收窄，图表页只有 形态，截图页只有返回按钮", async ({ page }) => {
    const capsule = page.locator(".instrumentbar .mode-switch");
    await expect(capsule.getByRole("button")).toHaveText(["形态"]);
    await expect(capsule.locator(".desk-patterns-toggle")).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByRole("button", { name: "截图", exact: true })).toHaveCount(0);
    await expect(page.getByRole("navigation", { name: "交易页视图" })).toHaveCount(0);
    expect((await capsule.boundingBox()).width).toBeLessThan(440);
    await expect(page.getByRole("button", { name: /选股|热力图/ })).toHaveCount(0);
    await openShot(page);
    const nav = page.getByRole("navigation", { name: "交易页视图" });
    await expect(nav.locator("[data-tab]")).toHaveCount(1);
    await expect(nav.locator("[data-tab=live]")).toHaveText("K 线研究");
    await expect(nav.locator("[data-tab=live]")).not.toHaveAttribute("aria-pressed", /.*/);
    await expect(page.locator(".shot-canvas")).toBeVisible();
    await nav.locator("[data-tab=live]").focus();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(`${BASE}/desk`);
    await expect(page.locator(".chart-studio")).toBeVisible();
    await page.screenshot({
      path: "/tmp/kairo-navigation-desktop.png",
      animations: "disabled",
    });
  });
  test("交易台标签写入 ?tab=，刷新和后退保留，标签名称等于可见文字", async ({ page }) => {
    const nav = page.getByRole("navigation", { name: "交易页视图" });
    await openShot(page);
    await expect(page).toHaveURL(`${BASE}/desk?tab=shot`);
    await expect(nav.getByRole("button")).toHaveText(["K 线研究"]);
    for (const button of await nav.getByRole("button").all()) {
      expect(await button.getAttribute("aria-label")).toBeNull();
      expect(await button.getAttribute("title")).toBeNull();
    }
    await expect(page.locator(".shot-canvas")).toBeVisible();
    await expect(page.locator(".screenshot-panel")).not.toHaveAttribute("aria-label", /.+/);
    await page.reload();
    if (await page.locator("button.login-bypass").isVisible())
      await page.locator("button.login-bypass").click();
    await expect(nav.getByRole("button", { name: "K 线研究", exact: true })).toBeVisible();
    await expect(page.locator(".shot-canvas")).toBeVisible();
    await nav.getByRole("button", { name: "K 线研究", exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/desk`);
    await page.goBack();
    await expect(page).toHaveURL(`${BASE}/desk?tab=shot`);
    await expect(nav.getByRole("button", { name: "K 线研究", exact: true })).toBeVisible();
    await expect(page.locator(".shot-canvas")).toBeVisible();
  });
  test("English desk capsule reads Patterns, and the screenshot view's way back reads Chart", async ({ page }) => {
    await expect(page.locator(".instrumentbar .mode-switch").getByRole("button")).toHaveText(["Patterns"]);
    await expect(page.getByRole("button", { name: "Live TV" })).toHaveCount(0);
    await openShot(page, "Screenshot analysis");
    const nav = page.getByRole("navigation", { name: "Desk views" });
    await expect(nav.getByRole("button")).toHaveText(["Chart"]);
    await expect(nav.getByRole("button", { name: "Chart", exact: true })).toBeVisible();
  });
  test("浏览器后退和前进逐步回到每一个历史页面，标签切换与重复点击不制造多余记录", async ({ page }) => {
    const url = (path) => `${BASE}${path}`;
    const link = (to) => page.locator(`.workspace-nav a[href="${to}"]`);
    const tab = (name) => page.getByRole("navigation", { name: "交易页视图" }).getByRole("button", { name, exact: true });
    await expect(page).toHaveURL(url("/desk"));
    await link("/watch").click();
    await expect(page).toHaveURL(url("/watch"));
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("option", { name: "市场研究", exact: true }).click();
    await expect(page).toHaveURL(url("/research"));
    await link("/desk").click();
    await expect(page).toHaveURL(url("/desk"));
    await openShot(page);
    await expect(page).toHaveURL(url("/desk?tab=shot"));
    await tab("K 线研究").click();
    await expect(page).toHaveURL(url("/desk"));
    await openShot(page);
    await expect(page).toHaveURL(url("/desk?tab=shot"));
    for (const expected of ["/desk", "/desk?tab=shot", "/desk", "/research", "/watch", "/desk"]) {
      await page.goBack();
      await expect(page).toHaveURL(url(expected));
    }
    for (const expected of ["/watch", "/research", "/desk", "/desk?tab=shot"]) {
      await page.goForward();
      await expect(page).toHaveURL(url(expected));
    }
    await expect(tab("K 线研究")).toBeVisible();
    await expect(page.locator(".shot-canvas")).toBeVisible();
  });
  test("从首页出发：研究观察、市场研究、交易台标签，逐次后退逐页返回", async ({ page }) => {
    const url = (path) => `${BASE}${path}`;
    const link = (to) => page.locator(`.workspace-nav a[href="${to}"]`);
    await page.goto(url("/"));
    if (await page.locator("button.login-bypass").isVisible())
      await page.locator("button.login-bypass").click();
    await expect(page).toHaveURL(url("/"));
    await link("/watch").click();
    await expect(page).toHaveURL(url("/watch"));
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("option", { name: "市场研究", exact: true }).click();
    await expect(page).toHaveURL(url("/research"));
    await link("/desk").click();
    await expect(page).toHaveURL(url("/desk"));
    await openShot(page);
    await expect(page).toHaveURL(url("/desk?tab=shot"));
    for (const expected of ["/desk", "/research", "/watch", "/"]) {
      await page.goBack();
      await expect(page).toHaveURL(url(expected));
    }
  });
  test("打开关闭设置和命令面板不产生历史记录，市场子视图写入 ?tab= 且后退返回", async ({ page }) => {
    await page.locator('.workspace-nav a[href="/"]').click();
    await expect(page).toHaveURL(`${BASE}/`);
    const length = await page.evaluate(() => history.length);
    await page.locator(".workspace-settings-entry").click();
    await expect(page.getByRole("dialog", { name: "设置", exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await page.keyboard.press("Control+k");
    await expect(page.getByRole("dialog", { name: "搜索标的或页面" })).toBeVisible();
    await page.keyboard.press("Escape");
    expect(await page.evaluate(() => history.length)).toBe(length);
    await page.getByRole("button", { name: "个股筛选", exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/?tab=screener`);
    await page.goBack();
    await expect(page).toHaveURL(`${BASE}/`);
    await expect(page.getByRole("group", { name: "市场视图", exact: true }).getByRole("button", { name: "概览", exact: true })).toHaveAttribute("aria-pressed", "true");
  });
  test("支付回跳只清除 credits 参数，保留 tab 且不新增历史记录", async ({ page }) => {
    await page.goto(`${BASE}/desk?tab=shot&credits=success`);
    await expect(page).toHaveURL(`${BASE}/desk?tab=shot`);
    await expect(page.getByRole("navigation", { name: "交易页视图" }).getByRole("button")).toHaveText(["K 线研究"]);
    await page.goBack();
    await expect(page).toHaveURL(`${BASE}/desk`);
  });
  test("状态栏显示实时推送开关和当前模型来源，随语言切换", async ({ page }) => {
    const bar = page.locator("footer.statusbar");
    await expect(bar).toContainText("实时推送：关");
    await expect(bar).toContainText("市场：AMEX");
    await expect(bar).toContainText("kairo-low");
    await expect(bar).not.toContainText("行情数据");
    await expect(bar).not.toContainText("DeepSeek");
    await page.evaluate(async () =>
      (await import("/src/lib/localModel.ts")).setResearchProvider("byok"),
    );
    await expect(bar).toContainText("自带 API");
  });
  test("English status bar uses English labels", async ({ page }) => {
    const bar = page.locator("footer.statusbar");
    await expect(bar).toContainText("Live updates: Off");
    await expect(bar).toContainText("Market: AMEX");
    await expect(bar).toContainText("kairo-low");
  });
  for (const [name, lang, titles] of [
    ["各路由标题随页面和语言变化", "zh", [["/desk", "交易台"], ["/", "市场"], ["/research", "市场研究"], ["/watch", "研究观察"], ["/plan", "交易计划"], ["/disclosures", "研究观察"], ["/journal", "交易复盘"], ["/connections", "连接中心"], ["/methods/price-action", "价格行为"], ["/login", "登录"]]],
    ["English route titles follow the page and language", "en", [["/desk", "Trading desk"], ["/", "Markets"], ["/research", "Market research"], ["/watch", "Research watch"], ["/plan", "Trade plan"], ["/disclosures", "Research watch"], ["/journal", "Journal"], ["/connections", "Connections"], ["/methods/price-action", "Price action"], ["/login", "Sign in"]]],
  ]) {
    test(name, async ({ page }) => {
      expect(lang).toBe((await page.evaluate(() => localStorage.getItem("ab-lang"))));
      for (const [path, label] of titles) {
        await page.goto(`${BASE}${path}`);
        if (await page.locator("button.login-bypass").isVisible() && path !== "/login")
          await page.locator("button.login-bypass").click();
        await expect(page).toHaveTitle(`${label} · KairoTrade`);
      }
    });
  }
  test("顶栏导航、命令面板、布局和页脚都来自同一张路由表，未登记路径回到首页", async ({ page }) => {
    const nav = page.getByRole("navigation", { name: "主导航", exact: true });
    await expect(nav.locator("a")).toHaveText(["市场", "交易台", "研究观察", "策略", "研究", "交易计划", "交易复盘"]);
    await expect(page.locator(".workspace-sidebar-bottom > .workspace-nav-link")).toHaveAttribute("href", "/connections");
    // /desk keeps the legacy desk layout and the status footer; every other registered page uses the research layout without it.
    await expect(page.locator(".workspace-legacy.workspace-desk-route")).toBeVisible();
    await expect(page.locator("footer.statusbar")).toBeVisible();
    for (const path of ["/", "/research", "/watch", "/plan", "/disclosures", "/journal", "/connections", "/methods/price-action"]) {
      await page.goto(`${BASE}${path}`);
      if (await page.locator("button.login-bypass").isVisible()) await page.locator("button.login-bypass").click();
      await expect(page.locator(".workspace-research-route")).toBeVisible();
      await expect(page.locator(".workspace-legacy")).toHaveCount(0);
      await expect(page.locator("footer.statusbar")).toHaveCount(0);
    }
    await page.keyboard.press("Control+k");
    const palette = page.getByRole("dialog", { name: "搜索标的或页面" });
    await expect(palette.getByRole("option")).toHaveText(["市场", "策略", "市场研究", "交易计划", "研究观察", "交易台", "交易复盘", "连接中心", "价格行为"]);
    await palette.getByRole("combobox").fill("价格");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(`${BASE}/methods/price-action`);
    await page.goto(`${BASE}/nowhere`);
    if (await page.locator("button.login-bypass").isVisible()) await page.locator("button.login-bypass").click();
    await expect(page).toHaveURL(`${BASE}/`);
  });
  test("首页是市场发现，导航第一项为市场发现，顶栏第二行是行情跑马灯，品牌回到这里", async ({ page }) => {
    await page.goto(`${BASE}/`);
    if (await page.locator("button.login-bypass").isVisible()) await page.locator("button.login-bypass").click();
    await expect(page).toHaveTitle("市场 · KairoTrade");
    await expect(page.locator(".market-home")).toBeVisible();
    const first = page.locator(".workspace-nav a").first();
    await expect(first).toHaveAttribute("href", "/");
    await expect(first).toHaveAttribute("aria-label", "市场");
    await expect(first).toHaveClass(/\bactive\b/);
    // Like /research, the home header carries the ticker tape as its second row.
    await expect(page.locator(".workspace-header > .ticker-tape")).toBeVisible();
    await page.goto(`${BASE}/watch`);
    await expect(page.locator(".workspace-header .ticker-tape")).toHaveCount(0);
    await page.locator(".workspace-sidebar .workspace-brand").click();
    await expect(page).toHaveURL(`${BASE}/`);
    await expect(page.locator(".market-home")).toBeVisible();
  });
  test("旧链接仍可用：/markets 带参数回到首页，带研究参数的首页链接转到 /research", async ({ page }) => {
    await page.goto(`${BASE}/markets?tab=screener`);
    await expect(page).toHaveURL(`${BASE}/?tab=screener`);
    await expect(page.getByRole("button", { name: "个股筛选", exact: true })).toHaveAttribute("aria-pressed", "true");
    await page.goto(`${BASE}/?question=x&symbol=NVDA`);
    await expect(page).toHaveURL(`${BASE}/research?question=x&symbol=NVDA`);
    await expect(page).toHaveTitle("市场研究 · KairoTrade");
    await page.goto(`${BASE}/?r=abc`);
    await expect(page).toHaveURL(new RegExp(`^${BASE.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}/research(\\?r=abc)?$`));
  });
  test("320px主视图无需横向滚动，笔记按钮保留名称与状态", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    const nav = page.locator(".instrumentbar .mode-switch");
    await expect(nav).toBeVisible();
    await expect(nav.locator(".desk-patterns-toggle")).toBeInViewport();
    const notes = page.getByRole("button", {
      name: "参考交易笔记",
      exact: true,
    });
    await expect(notes).toHaveAttribute("aria-pressed", "false");
    await expect(notes).toBeEnabled();
    expect(
      await page
        .locator(".instrumentbar")
        .evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
    ).toBe(true);
    await page.screenshot({
      path: "/tmp/kairo-navigation-mobile320.png",
      animations: "disabled",
    });
    await notes.click();
    await expect(
      page.getByRole("status").filter({ hasText: "预览模式不支持此功能" }),
    ).toBeVisible();
    await expect(page).toHaveURL(`${BASE}/desk`);
  });
  // The bar's width depends on the text face, not the clock; the UI uses the platform face only.
  test("English 320px nav and notes remain inside the toolbar without document overflow", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    const nav = page.locator(".instrumentbar .mode-switch");
    await expect(nav).toBeVisible();
    for (const button of await nav.getByRole("button").all()) {
      await expect(button).toBeInViewport();
      const bounds = await button.boundingBox();
      expect(bounds.width).toBeGreaterThanOrEqual(44);
      expect(bounds.x + bounds.width).toBeLessThanOrEqual(320);
    }
    const notes = page.getByRole("button", {
      name: "Use trade notes",
      exact: true,
    });
    await expect(notes).toBeInViewport();
    expect(
      (await notes.boundingBox()).x + (await notes.boundingBox()).width,
    ).toBeLessThanOrEqual(320);
    expect(
      await page
        .locator(".instrumentbar")
        .evaluate((el) => el.scrollWidth <= el.clientWidth),
    ).toBe(true);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
    await expectCleanLayout(page, "desk-320-en");
  });
});

test.describe("交易笔记开关", () => {
  async function openDesk(page, account) {
    await page.addInitScript(() => {
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-theme", "light");
    });
    await page.context().route("**/*", (route) =>
      new URL(route.request().url()).origin === new URL(BASE).origin
        ? route.continue()
        : route.abort(),
    );
    await page.route("**/api/**", (route) =>
      route.fulfill({ status: 503, json: { error: "No live API in navigation tests" } }),
    );
    await mockAccount(page, account);
    await page.route("**/api/bars?*", (route) => route.fulfill({ json: {
      bars: [
        { time: "2026-10-15T00:00:00Z", open: 100, high: 103, low: 99, close: 102, volume: 1000 },
        { time: "2026-10-16T00:00:00Z", open: 102, high: 104, low: 101, close: 103, volume: 1200 },
      ],
    } }));
    await page.goto(`${BASE}/desk`);
    return page.getByRole("button", { name: "参考交易笔记", exact: true });
  }
  test("保存成功后保持开启", async ({ page }) => {
    const notes = await openDesk(page, {});
    await expect(notes).toBeEnabled();
    await notes.click();
    await expect(notes).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByRole("alert")).toHaveCount(0);
  });
  test("保存失败时开关回滚并显示提示", async ({ page }) => {
    const notes = await openDesk(page, { settingsError: "write" });
    await expect(notes).toBeEnabled();
    await notes.click();
    await expect(page.getByRole("alert")).toContainText("保存失败");
    await expect(notes).toHaveAttribute("aria-pressed", "false");
    await expect(notes).toBeEnabled();
  });
  test("读取失败时开关保持禁用并提示", async ({ page }) => {
    const notes = await openDesk(page, { settingsError: "read" });
    await expect(page.getByRole("alert")).toContainText("读取失败");
    await expect(notes).toBeDisabled();
  });
  test("未登录提示登录，且只在图表标签显示", async ({ page }) => {
    const notes = await openDesk(page, { signedIn: false });
    await expect(notes).toHaveAttribute("title", "登录后可使用交易笔记");
    await openShot(page);
    await expect(notes).toHaveCount(0);
    await page.locator("[data-tab=live]").click();
    await expect(notes).toBeVisible();
  });
});

test.describe("公开登录页", () => {
  async function openLogin(page) {
    await page.addInitScript(() => {
      localStorage.setItem("ab-theme-v2", "dark");
      localStorage.setItem("ab-lang", "zh");
    });
    await page.route("**/src/lib/supabase.ts*", (route) =>
      route.fulfill({
        contentType: "application/javascript",
        body: "export const supabase=null;export const supabaseEnabled=false;",
      }),
    );
    await page.route("**/api/**", (route) =>
      route.fulfill({ status: 503, json: { error: "Mock only" } }),
    );
    await page.goto(`${BASE}/login`);
  }
  async function expectLoginControlHeights(page, min) {
    for (const control of [
      page.getByLabel("邮箱地址", { exact: true }),
      page.getByLabel("密码", { exact: true }),
      page.getByRole("button", { name: "使用 Google 继续", exact: true }),
    ]) {
      expect((await control.boundingBox()).height).toBeGreaterThanOrEqual(min);
    }
  }
  for (const width of [320, 1280])
    test(`${width}px深色登录表单保留输入标签和安全状态`, async ({ page, browser }) => {
      await page.setViewportSize({ width, height: 812 });
      await openLogin(page);
      await expect(
        page.getByRole("heading", { name: "登录工作台", exact: true }),
      ).toBeVisible();
      await expect(page.getByRole("alert")).toHaveText("登录服务未配置");
      await expect(
        page.getByLabel("邮箱地址", { exact: true }),
      ).toHaveAttribute("autocomplete", "email");
      await expect(
        page.getByRole("button", { name: "登录工作台", exact: true }),
      ).toBeDisabled();
      // Spec I1: controls are >= 32px under a fine pointer and >= 44px under a coarse one.
      await expectLoginControlHeights(page, 32);
      const touch = await browser.newContext({
        viewport: { width, height: 812 },
        isMobile: true,
        hasTouch: true,
      });
      const touchPage = await touch.newPage();
      await openLogin(touchPage);
      await expectLoginControlHeights(touchPage, 44);
      await touch.close();
      expect(
        await page
          .getByLabel("邮箱地址", { exact: true })
          .evaluate((el) => parseFloat(getComputedStyle(el).fontSize)),
      ).toBeGreaterThanOrEqual(15);
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBe(width);
      await page.screenshot({
        path: `/tmp/kairo-login-dark${width}.png`,
        animations: "disabled",
      });
    });
});


test.describe('首页壳层材质与布局', () => {
  test.beforeEach(async ({ page }) => {
    await require('./helpers/preview-account').mockPreviewAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem('ab-theme', 'light');
      localStorage.setItem('ab-lang', 'zh');
    });
    await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Fixture only' } }));
  });

  test('1440px 侧栏默认展开，顶栏为 52px，换页保持当前项和滚动位置', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`${BASE}/research`);
    await expect(page.getByRole('complementary', { name: '主导航', exact: true })).toBeVisible();
    const nav = page.getByRole('navigation', { name: '主导航', exact: true });
    const header = page.locator('.workspace-content > .workspace-header');
    await expect(header).toHaveCSS('position', 'sticky');
    await expect(page.locator('.workspace-bar')).toHaveCSS('height', '52px');
    expect(await page.locator('.workspace-body').boundingBox()).toMatchObject({ x: 232, width: 1208 });
    await expect(page.locator('.workspace-breadcrumb')).toHaveCount(0);
    await expect(page.locator('.workspace-tabbar')).toHaveCount(0);
    await expect(nav.locator('a[aria-current]')).toHaveText('研究');
    await expect(nav.locator('a[aria-current]')).toHaveAttribute('href', '/research');
    await nav.getByRole('link', { name: '研究观察', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/watch`);
    await expect(nav.getByRole('link', { name: '研究观察', exact: true })).toHaveClass(/\bactive\b/);
    await expect(page.locator('.workspace-header .workspace-title')).toHaveText('研究观察');
    await page.locator('.workspace-content').evaluate(element => { element.scrollTop = 120; });
    await expect.poll(async () => (await header.boundingBox()).y).toBeCloseTo(0, 1);
  });

  test('1024px 侧栏默认是窄栏：展开后浮在内容上不推开页面，Esc 收起并回到展开按钮', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 900 });
    await page.goto(`${BASE}/research`);
    const body = page.locator('.workspace-body');
    expect((await body.boundingBox()).x).toBeCloseTo(56, 1);
    await expect(page.locator('.workspace-header .workspace-title')).toHaveText('市场研究');
    const sidebar = page.getByRole('complementary', { name: '主导航', exact: true });
    expect((await sidebar.boundingBox()).width).toBeCloseTo(56, 1);
    const expand = sidebar.getByRole('button', { name: '展开侧栏', exact: true });
    await expand.click();
    await expect(page.locator('.workspace-shell.is-rail-floating')).toHaveCount(1);
    await expect.poll(async () => (await sidebar.boundingBox()).width).toBeCloseTo(232, 1);
    expect((await body.boundingBox()).x).toBeCloseTo(56, 1);
    await page.keyboard.press('Escape');
    await expect(page.locator('.workspace-shell.is-rail-floating')).toHaveCount(0);
    await expect(sidebar.getByRole('button', { name: '展开侧栏', exact: true })).toBeFocused();
  });

  test('减少动态效果时宽屏跳转与手机导航都不产生空间动画', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.setViewportSize({ width: 1440, height: 852 });
    await page.goto(`${BASE}/research`);
    await page.getByRole('navigation', { name: '主导航', exact: true }).getByRole('link', { name: '研究观察', exact: true }).click();
    await expect(page).toHaveURL(`${BASE}/watch`);
    expect(await page.evaluate(() => document.getAnimations().some(animation => animation.effect?.pseudoElement?.startsWith('::view-transition')))).toBe(false);
    await page.setViewportSize({ width: 393, height: 852 });
    const sidebar = page.locator('.workspace-sidebar');
    await expect(sidebar).toHaveCSS('transform', 'none');
    await expect(sidebar).toHaveJSProperty('inert', true);
    const more = page.locator('.workspace-tabbar').getByRole('button', { name: '更多', exact: true });
    await more.click();
    await expect(sidebar).toHaveCSS('opacity', '1');
    await expect(sidebar).toHaveJSProperty('inert', false);
    await page.keyboard.press('Escape');
    await expect(sidebar).toHaveCSS('opacity', '0');
    await expect(more).toBeFocused();
  });
});

test.describe("壳层交互验收", () => {
  const { collectOverlaps, collectClippedText } = require("./helpers/layout-guard");
  const shellRoutes = ["/", "/research", "/watch", "/plan", "/disclosures", "/agent-watch", "/desk", "/journal", "/connections", "/methods/price-action"];
  async function enter(page, path) {
    await page.goto(`${BASE}${path}`);
    if (await page.locator("button.login-bypass").isVisible()) await page.locator("button.login-bypass").click();
    await expect(page.locator(".workspace-shell")).toBeVisible();
  }
  test.beforeEach(async ({ page }) => {
    await require("./helpers/preview-account").mockPreviewAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem("ab-theme", "light");
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-engine", "false");
    });
    await page.context().route("**/*", (route) => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
    await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: { error: "Fixture only" } }));
    await stubBars(page);
  });

  test("命令面板：⌘K 打开，方向键加回车跳转并关闭，Esc 关闭后回到搜索按钮，切换主题不移动顶栏", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await enter(page, "/watch");
    const search = page.locator(".workspace-header .workspace-search");
    const palette = page.getByRole("dialog", { name: "搜索标的或页面" });
    const input = palette.getByRole("combobox");
    await page.keyboard.press("ControlOrMeta+k");
    await expect(palette).toBeVisible();
    await expect(input).toBeFocused();
    await expect(input).toHaveAttribute("aria-activedescendant", "workspace-command-option-0");
    await page.keyboard.press("ArrowDown");
    await expect(input).toHaveAttribute("aria-activedescendant", "workspace-command-option-1");
    await expect(palette.getByRole("option", { name: "策略" })).toHaveAttribute("aria-selected", "true");
    await page.keyboard.press("ArrowDown");
    await expect(palette.getByRole("option", { name: "市场研究" })).toHaveAttribute("aria-selected", "true");
    for (let i = 0; i < 3; i++) await page.keyboard.press("ArrowUp");
    await expect(palette.getByRole("option", { name: "价格行为" })).toHaveAttribute("aria-selected", "true");
    for (let i = 0; i < 3; i++) await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(`${BASE}/research`);
    await expect(palette).toBeHidden();
    await expect(search).toBeFocused();
    await search.click();
    await expect(palette).toBeVisible();
    await page.keyboard.press("ControlOrMeta+k");
    await expect(palette).toBeHidden();
    await page.locator(".workspace-content").click({ position: { x: 600, y: 300 } });
    await page.keyboard.press("ControlOrMeta+k");
    await expect(palette).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(palette).toBeHidden();
    await expect(search).toBeFocused();
    const actions = page.locator(".workspace-header-actions");
    const before = await actions.boundingBox();
    await page.getByRole("button", { name: "切换深色模式" }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    expect(await actions.boundingBox()).toEqual(before);
  });

  test("命令面板打开时 Esc 只关闭面板，打开的导航抽屉留到下一次 Esc", async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await enter(page, "/watch");
    const drawer = page.locator(".workspace-sidebar");
    const open = page.locator(".workspace-shell.is-menu-open");
    await page.locator(".workspace-tabbar").getByRole("button", { name: "更多", exact: true }).click();
    await expect(open).toHaveCount(1);
    await drawer.locator(".workspace-search").click();
    const palette = page.getByRole("dialog", { name: "搜索标的或页面" });
    await expect(palette).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(palette).toBeHidden();
    await expect(open).toHaveCount(1);
    await expect(drawer.locator(".workspace-search")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(open).toHaveCount(0);
  });

  // Every visible nav label: no word split across lines, one-word labels on one line, nothing clipped, a space-1 (4 px, half a pixel of rounding) inset from the drawer or bar edge.
  async function navLabelLayout(page) {
    return page.evaluate(() => [...document.querySelectorAll(".workspace-nav-link > span:first-of-type")]
      .filter((label) => label.checkVisibility())
      .map((label) => {
        const text = label.firstChild.data;
        const lines = (start, end) => { const range = document.createRange(); range.setStart(label.firstChild, start); range.setEnd(label.firstChild, end); return new Set([...range.getClientRects()].map((rect) => Math.round(rect.top))).size; };
        let from = 0;
        const splitWord = text.split(" ").find((word) => { const start = text.indexOf(word, from); from = start + word.length; return lines(start, start + word.length) > 1; });
        const rail = label.closest(".workspace-sidebar, .workspace-nav-link").getBoundingClientRect();
        const box = label.getBoundingClientRect();
        return { text, splitWord: splitWord || null, oneLine: !text.includes(" ") ? lines(0, text.length) === 1 : true, clipped: label.scrollWidth > label.clientWidth + 1, inset: Math.min(box.left - rail.left, rail.right - box.right) >= 3.5 };
      }));
  }
  for (const view of [{ width: 1000, height: 800, lang: "en" }, { width: 1180, height: 800, lang: "en" }, { width: 1440, height: 900, lang: "en" }, { width: 390, height: 844, lang: "zh" }])
    test(`${view.width} ${view.lang} 导航标签不在词中折行、单词标签一行、不截断`, async ({ page }) => {
      await page.addInitScript((lang) => localStorage.setItem("ab-lang", lang), view.lang);
      // The ≥ 1024 rail shows labels only when expanded.
      await page.addInitScript(() => localStorage.setItem("kairo:sidebar", "expanded"));
      await page.setViewportSize(view);
      await enter(page, "/watch");
      if (view.width < 1024) await page.locator(".workspace-tabbar").getByRole("button", { name: view.lang === "en" ? "More" : "更多", exact: true }).click();
      const labels = await navLabelLayout(page);
      // The drawer lists Connections as a labelled link; the wide bar keeps it as an icon button.
      expect(labels.map((label) => label.text)).toContain(view.lang === "en" ? "Connections" : "连接中心");
      for (const label of labels) expect(label, label.text).toEqual({ text: label.text, splitWord: null, oneLine: true, clipped: false, inset: true });
    });

  for (const view of [{ width: 390, height: 844 }, { width: 1440, height: 900 }])
    test(`${view.width} 预览提示浮在顶栏下方：内容不移位，不挡交易台工具栏和研究按钮条`, async ({ page }) => {
      test.setTimeout(60000);
      await page.setViewportSize(view);
      for (const path of ["/desk", "/research", "/"]) {
        await enter(page, path);
        const content = page.locator(".route-view");
        const top = (await content.boundingBox()).y;
        await page.evaluate(() => window.dispatchEvent(new CustomEvent("kairo:sign-in-required")));
        const toast = page.getByRole("status").filter({ hasText: "预览模式不支持此功能" });
        await expect(toast).toBeVisible();
        await expect(toast).toHaveAttribute("data-overlay-ok");
        expect((await content.boundingBox()).y, `${path} shown`).toBe(top);
        const box = await toast.boundingBox();
        const header = await page.locator(".workspace-header").boundingBox();
        expect(box.y, `${path} under the header`).toBeGreaterThanOrEqual(header.y + header.height);
        for (const covered of [".studio-toolbar", ".mh-ask", ".workspace-header button"]) {
          for (const target of await page.locator(covered).all()) {
            const other = await target.boundingBox();
            if (!other || !(await target.isVisible())) continue;
            const overlaps = box.x < other.x + other.width && other.x < box.x + box.width && box.y < other.y + other.height && other.y < box.y + box.height;
            expect(overlaps, `${path} toast over ${covered}`).toBe(false);
          }
        }
        await expect(toast).toHaveCount(0, { timeout: 7000 });
        expect((await content.boundingBox()).y, `${path} hidden`).toBe(top);
      }
    });

  test.describe("手机导航", () => {
    test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
    test("Esc 和遮罩都关闭导航并回到菜单按钮，Tab 在导航内循环", async ({ page }) => {
      await enter(page, "/watch");
      const menu = page.locator(".workspace-tabbar").getByRole("button", { name: "更多", exact: true });
      const nav = page.getByRole("complementary", { name: "主导航", exact: true });
      const inside = () => nav.evaluate((el) => el.contains(document.activeElement));
      await menu.click();
      await expect(nav).toBeVisible();
      await expect.poll(inside).toBe(true);
      await page.keyboard.press("Escape");
      await expect(page.locator(".workspace-shell.is-menu-open")).toHaveCount(0);
      await expect(menu).toBeFocused();
      await menu.click();
      await page.locator(".workspace-scrim").click({ position: { x: 360, y: 120 } });
      await expect(page.locator(".workspace-shell.is-menu-open")).toHaveCount(0);
      await expect(menu).toBeFocused();
      await menu.click();
      await expect.poll(inside).toBe(true);
      const count = await nav.evaluate((el) => [...el.querySelectorAll("button, a")].filter((item) => item.getClientRects().length).length);
      for (let i = 0; i < count + 2; i++) {
        await page.keyboard.press("Tab");
        expect(await inside()).toBe(true);
      }
      await page.keyboard.press("Shift+Tab");
      expect(await inside()).toBe(true);
    });
  });

  for (const [width, height] of [[1280, 680], [1440, 900]])
    test(`${width}×${height} 侧栏放下七个导航项，不滚动，每项至少 36 px 高`, async ({ page }) => {
      await page.setViewportSize({ width, height });
      await enter(page, "/watch");
      const nav = page.getByRole("navigation", { name: "主导航", exact: true });
      const links = await nav.locator(".workspace-nav-link").evaluateAll((items) => items.map((item) => {
        const box = item.getBoundingClientRect();
        return { text: item.textContent, height: box.height, right: box.right };
      }));
      expect(links).toHaveLength(7);
      for (const link of links) expect(link.height, link.text).toBeGreaterThanOrEqual(36);
      expect(await nav.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
      const actions = await page.locator(".workspace-header-actions").boundingBox();
      expect(Math.max(...links.map((link) => link.right))).toBeLessThanOrEqual(actions.x);
    });
  test("1000×680 更多按钮至少 32×32，更多面板列出标签栏之外的导航项", async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 680 });
    await enter(page, "/watch");
    const more = page.locator(".workspace-tabbar").getByRole("button", { name: "更多", exact: true });
    const menu = await more.boundingBox();
    expect(menu.width).toBeGreaterThanOrEqual(32);
    expect(menu.height).toBeGreaterThanOrEqual(32);
    await more.click();
    await expect(page.getByRole("complementary", { name: "主导航", exact: true }).locator(".workspace-nav-link:visible")).toHaveCount(4);
  });

  test("换页时路由视图淡入，?tab= 切换不重新挂载页面", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await enter(page, "/desk");
    await expect(page.locator(".chart-studio")).toBeVisible();
    await page.evaluate(async () => {
      await Promise.all(document.querySelector(".route-view").getAnimations().map((animation) => animation.finished));
      window.routeEnters = [];
      document.addEventListener("animationstart", (event) => {
        if (event.pseudoElement === "::view-transition-new(route-page)") window.routeEnters.push(event.animationName);
      });
    });
    const handle = await page.locator(".instrumentbar").elementHandle();
    await openShot(page);
    await expect(page).toHaveURL(`${BASE}/desk?tab=shot`);
    await expect(page.locator(".shot-canvas")).toBeVisible();
    expect(await handle.evaluate((el) => el.isConnected)).toBe(true);
    expect(await page.evaluate(() => window.routeEnters)).toEqual([]);
    await page.locator('.workspace-nav a[href="/watch"]').click();
    await expect(page).toHaveURL(`${BASE}/watch`);
    await expect.poll(() => page.evaluate(() => window.routeEnters)).toEqual([expect.stringMatching(/^route-enter/)]);
    expect(await handle.evaluate((el) => el.isConnected)).toBe(false);
  });

  for (const view of [
    { name: "390", viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true },
    { name: "1000", viewport: { width: 1000, height: 800 } },
    { name: "1440", viewport: { width: 1440, height: 900 } },
  ])
    test.describe(`${view.name} 壳层布局`, () => {
      test.use({ viewport: view.viewport, hasTouch: !!view.hasTouch, isMobile: !!view.isMobile });
      test("顶栏和侧栏在每个路由都没有重叠或截断", async ({ page }) => {
        test.setTimeout(120000);
        for (const path of shellRoutes) {
          await enter(page, path);
          await page.waitForLoadState("networkidle");
          await page.evaluate(() => document.fonts.ready);
          // Scope the guard to the shell chrome; page content belongs to other packages.
          await page.evaluate(() => {
            for (const el of document.querySelectorAll(".workspace-content > :not(.workspace-header, .workspace-notice)")) el.setAttribute("data-overlay-ok", "");
          });
          expect(await collectOverlaps(page), `${view.name} ${path} overlaps`).toEqual([]);
          expect(await collectClippedText(page), `${view.name} ${path} clipped text`).toEqual([]);
          expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${view.name} ${path} width`).toBe(true);
          expect(await page.locator(".workspace-bar").boundingBox(), `${view.name} ${path} bar`).toMatchObject({ y: 0, height: 52 });
          if (path === "/" || path === "/research") {
            // The quote pages carry the tape on a second 36 px header row under the 52 px bar, at every width.
            expect(await page.locator(".workspace-header > .ticker-tape").boundingBox(), `${view.name} ${path} tape row`).toMatchObject({ y: 52, height: 36 });
          } else {
            await expect(page.locator(".workspace-header .ticker-tape"), `${view.name} ${path} no tape`).toHaveCount(0);
          }
        }
      });
    });
});

// Widest signed-in header: plan badge with both quotas, theme, settings and avatar beside the nav.
test.describe("顶栏导航与操作区不重叠", () => {
  const max = {
    enabled: true, balance: 0, balanceUnits: 1234567890, reservedUnits: 0, currency: "CNY", unitsPerYuan: 100000000,
    freeQuestionsRemaining: 5, dailyFreeQuestionsLimit: 5, plan: "max", planExpiresAt: "2026-11-20T12:00:00Z",
    planFlashRemaining: 12, planFlashLimit: 30, planStrongRemaining: 3, planStrongLimit: 20,
  };
  for (const lang of ["zh", "en"])
    for (const signedIn of [false, true])
      for (const width of [1100, 1280, 1440])
        test(`${lang} ${signedIn ? "已登录" : "访客"} ${width}px 最后一个导航项不压到操作区`, async ({ page }) => {
          await page.setViewportSize({ width, height: 800 });
          await page.addInitScript((lang) => { localStorage.setItem("ab-theme-v2", "light"); localStorage.setItem("ab-lang", lang); localStorage.setItem("ab-engine", "false"); }, lang);
          await page.context().route("**/*", (route) => new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort());
          await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: { error: "No live API in navigation tests" } }));
          if (signedIn) {
            await mockAccount(page, { email: "trader@example.test" });
            await page.route("**/api/credits", (route) => route.fulfill({ json: max }));
          } else await require("./helpers/preview-account").mockPreviewAccount(page);
          await page.goto(`${BASE}/watch`);
          if (await page.locator("button.login-bypass").isVisible()) await page.locator("button.login-bypass").click();
          if (width < 1024) {
            // Under 1024 px the nav lives in the bottom tab bar, so nothing in the top bar can collide with it.
            await expect(page.locator(".workspace-tabbar").getByRole("button", { name: lang === "en" ? "More" : "更多", exact: true })).toBeVisible();
            await expect(page.locator(".workspace-topnav")).toHaveCount(0);
            expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
            return;
          }
          const nav = page.locator(".workspace-sidebar .workspace-nav");
          await expect(nav).toBeVisible();
          if (signedIn) await expect(page.locator(".credits-badge")).toBeVisible();
          await page.evaluate(() => document.fonts.ready);
          const m = await page.evaluate(() => {
            const rect = (el) => el.getBoundingClientRect();
            const links = [...document.querySelectorAll(".workspace-sidebar .workspace-nav .workspace-nav-link")];
            const brand = rect(document.querySelector(".workspace-sidebar .workspace-brand"));
            const actions = rect(document.querySelector(".workspace-header-actions"));
            const nav = document.querySelector(".workspace-sidebar .workspace-nav");
            return { brandRight: brand.right, firstLeft: rect(links[0]).left, lastRight: Math.max(...links.map((l) => rect(l).right)), actionsLeft: actions.left, actionsRight: actions.right, scrollable: nav.scrollWidth > nav.clientWidth, page: document.documentElement.scrollWidth <= innerWidth };
          });
          console.log(`NAVMEASURE ${lang} ${signedIn ? "in" : "guest"} ${width}`, JSON.stringify(m));
          expect(m.firstLeft).toBeGreaterThanOrEqual(0);
          expect(m.lastRight).toBeLessThanOrEqual(m.actionsLeft);
          expect(m.actionsRight).toBeLessThanOrEqual(width);
          expect(m.scrollable).toBe(false);
          expect(m.page).toBe(true);
        });
});
