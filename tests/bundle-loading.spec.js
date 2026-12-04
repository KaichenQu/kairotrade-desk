const { test, expect } = require("@playwright/test");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";

test("研究页不加载交易台依赖，导航后图表和应用内菜单在生产资源中正常工作", async ({
  page,
}) => {
  const errors = [],
    assets = [],
    external = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("request", (request) => {
    if (/\.(?:js|tsx?)(?:\?|$)/.test(request.url())) assets.push(request.url());
  });
  await page.addInitScript(() => {
    localStorage.setItem("ab-lang", "zh");
    localStorage.setItem("ab-theme", "light");
    localStorage.setItem("ab-engine", "false");
    localStorage.setItem("ab-symbol", "NVDA");
    localStorage.setItem("ab-exchange", "NASDAQ");
    localStorage.setItem("ab-interval-v2","1d");
  });
  await page.context().route("**/*", (route) => {
    if (new URL(route.request().url()).origin === new URL(BASE).origin)
      return route.continue();
    external.push(route.request().url());
    return route.abort("blockedbyclient");
  });
  await page.route("**/api/**", (route) =>
    route.fulfill({ status: 503, json: { error: "仅使用本地模拟数据" } }),
  );
  await page.route("**/api/bars?*", (route) =>
    route.fulfill({
      json: {
        bars: Array.from({ length: 40 }, (_, i) => ({
          time: new Date(Date.UTC(2026, 7, 1 + i)).toISOString(),
          open: 100 + i,
          high: 103 + i,
          low: 99 + i,
          close: 102 + i,
          volume: 10000 + i * 100,
        })),
        source: "Yahoo",
        delayed: true,
        asOf: "2026-09-09T00:00:00Z",
      },
    }),
  );
  await page.goto(`${BASE}/research`);
  const bypass = page.locator(".login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(
    page.getByRole("heading", { name: "研究", exact: true }),
  ).toBeVisible();
  expect(
    assets.filter((url) =>
      /(?:\/src\/components\/(?:LivePane|JournalPage|MarketsPage|SettingsModal|DisclosureResearch|OptionsWorkbench|BrokerConnections)\.tsx|\/assets\/(?:LivePane|JournalPage|MarketsPage|SettingsModal|DisclosureResearch|OptionsWorkbench|BrokerConnections|vendor-market-chart)-)/.test(
        url,
      ),
    ),
  ).toEqual([]);
  await page.getByRole("navigation", { name: "主导航", exact: true }).getByRole("link", { name: "交易台", exact: true }).click();
  await expect(page.locator(".chart-studio")).toBeVisible();
  await page.getByRole("button", { name: "选择标的", exact: true }).click();
  await page.getByRole("button", { name: "加载K线", exact: true }).click();
  await expect(
    page.locator(".studio-chart-canvas canvas").first(),
  ).toBeVisible();
  await expect(page.locator(".studio-chart-footer")).not.toContainText(/\d\s*根/);
  expect(
    assets.some((url) =>
      /(?:\/src\/components\/LivePane\.tsx|\/assets\/LivePane-)/.test(url),
    ),
  ).toBe(true);
  expect(
    assets.some((url) => /(?:\/src\/components\/OptionsWorkbench\.tsx|\/assets\/OptionsWorkbench-)/.test(url)),
  ).toBe(false);
  await page.locator(".workspace-settings-entry").click();
  const settings = page.getByRole("dialog", { name: "设置", exact: true });
  await expect(settings).toBeVisible();
  await expect.poll(() => settings.evaluate((dialog) => dialog.contains(document.activeElement))).toBe(true);
  expect(
    assets.some((url) => /(?:\/src\/components\/SettingsModal\.tsx|\/assets\/SettingsModal-)/.test(url)),
  ).toBe(true);
  await settings.getByRole("button", { name: "模型", exact: true }).click();
  const paneAlpha = await settings
    .locator(".settings-content")
    .evaluate((element) => {
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = 1;
      const context = canvas.getContext("2d");
      context.fillStyle = getComputedStyle(element).backgroundColor;
      context.fillRect(0, 0, 1, 1);
      return context.getImageData(0, 0, 1, 1).data[3];
    });
  expect(paneAlpha).toBeGreaterThanOrEqual(240);
  // The model form is disabled for signed-out users in production, so exercise the shared select on the language page.
  await settings.getByRole("button", { name: "时间与语言", exact: true }).click();
  await settings
    .getByRole("combobox", { name: "显示语言", exact: true })
    .click();
  await expect(settings.getByRole("listbox")).toBeVisible();
  await page.screenshot({
    path: "/tmp/kairo-select-settings-light.png",
    animations: "disabled",
  });
  await page.keyboard.press("Escape");
  await page.keyboard.press("Escape");
  await expect(settings).toHaveCount(0);
  await page.getByRole("button", { name: "期权推演", exact: true }).click();
  const options = page.getByRole("dialog", { name: "期权推演", exact: true });
  await expect(options).toBeVisible();
  expect(
    assets.some((url) => /(?:\/src\/components\/OptionsWorkbench\.tsx|\/assets\/OptionsWorkbench-)/.test(url)),
  ).toBe(true);
  await options.getByRole("button", { name: "自定义", exact: true }).click();
  await options.getByRole("combobox", { name: "策略", exact: true }).click();
  await expect(options.getByRole("listbox")).toBeVisible();
  await page.screenshot({
    path: "/tmp/kairo-select-options-light.png",
    animations: "disabled",
  });
  const bounds = await options.boundingBox(),
    menu = await options.getByRole("listbox").boundingBox();
  expect(menu.y + menu.height).toBeLessThanOrEqual(bounds.y + bounds.height);
  const last = options.getByRole("option", { name: "自定义组合", exact: true });
  await options.getByRole("listbox").press("End");
  await expect(last).toBeFocused();
  await expect.poll(async () => {
    const currentMenu = await options.getByRole("listbox").boundingBox();
    const lastBounds = await last.boundingBox();
    return lastBounds.y >= currentMenu.y && lastBounds.y + lastBounds.height <= currentMenu.y + currentMenu.height;
  }).toBe(true);
  await last.click();
  await expect(
    options.getByRole("combobox", { name: "策略", exact: true }),
  ).toContainText("自定义组合");
  await page.keyboard.press("Escape");
  await page.keyboard.press("Escape");
  await expect(options).toHaveCount(0);
  await page.getByRole("link", { name: "连接中心", exact: true }).click();
  await page.getByRole("button", { name: "网页授权", exact: true }).click();
  await page.setViewportSize({ width: 320, height: 812 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.getByRole("button", { name: "切换深色模式", exact: true }).click();
  await page.getByRole("combobox", { name: "授权服务", exact: true }).click();
  await expect(page.getByRole("listbox")).toBeVisible();
  await page.screenshot({
    path: "/tmp/kairo-select-broker-dark320.png",
    animations: "disabled",
  });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    320,
  );
  expect(errors).toEqual([]);
  expect(external).toEqual([]);
});

async function openShell(page) {
  await page.addInitScript(() => {
    localStorage.setItem("ab-lang", "zh");
    localStorage.setItem("ab-engine", "false");
  });
  await page.route("**/api/**", (route) =>
    route.fulfill({ status: 503, json: { error: "仅使用本地模拟数据" } }),
  );
}

async function enterShell(page) {
  const bypass = page.locator(".login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator(".workspace-shell")).toBeVisible();
}

test("披露研究和连接中心的代码在进入对应页面时才加载", async ({ page }) => {
  const assets = [];
  page.on("request", (request) => {
    if (/\.(?:js|tsx?)(?:\?|$)/.test(request.url())) assets.push(request.url());
  });
  await openShell(page);
  await page.goto(`${BASE}/research`);
  await enterShell(page);
  const loaded = (name) =>
    assets.some((url) => new RegExp(`(?:/src/components/${name}\\.tsx|/assets/${name}-)`).test(url));
  expect(loaded("DisclosureResearch")).toBe(false);
  expect(loaded("BrokerConnections")).toBe(false);
  await page.getByRole("link", { name: "研究观察", exact: true }).click();
  await page.getByRole("tab", { name: "披露研究", exact: true }).click();
  await expect.poll(() => loaded("DisclosureResearch")).toBe(true);
  expect(loaded("BrokerConnections")).toBe(false);
  await page.getByRole("link", { name: "连接中心", exact: true }).click();
  await expect(page.getByRole("heading", { name: "连接中心", exact: true })).toBeVisible();
  await expect.poll(() => loaded("BrokerConnections")).toBe(true);
});

test("市场发现、交易复盘和价格行为的代码在进入对应页面时才加载，页面不出现空白", async ({ page }) => {
  const assets = [];
  page.on("request", (request) => {
    if (/\.(?:js|tsx?)(?:\?|$)/.test(request.url())) assets.push(request.url());
  });
  await openShell(page);
  await page.goto(`${BASE}/research`);
  await enterShell(page);
  const loaded = (name) =>
    assets.some((url) => new RegExp(`(?:/src/components/${name}\\.tsx|/assets/${name}-)`).test(url));
  for (const name of ["MarketsPage", "JournalPage", "PriceActionMethods"]) expect(loaded(name)).toBe(false);
  await page.getByRole("link", { name: "市场", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect.poll(() => loaded("MarketsPage")).toBe(true);
  expect(loaded("JournalPage")).toBe(false);
  await page.keyboard.press("ControlOrMeta+k");
  await page.getByRole("option", { name: "交易复盘", exact: true }).click();
  await expect.poll(() => loaded("JournalPage")).toBe(true);
  expect(loaded("PriceActionMethods")).toBe(false);
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox", { name: "搜索标的或页面", exact: true }).fill("价格行为");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/methods\/price-action$/);
  await expect.poll(() => loaded("PriceActionMethods")).toBe(true);
  await expect(page.locator(".workspace-content")).not.toBeEmpty();
  await expect(page.getByRole("heading", { name: /价格行为/ }).first()).toBeVisible();
});

test("路由渲染出错时显示重新加载提示，切换到其他页面后恢复", async ({ page }) => {
  await openShell(page);
  await page.route("**/api/news", route => route.fulfill({ json: { articles: [], translationStatus: "translated" } }));
  // A non-array record list makes the disclosures view throw while rendering.
  await page.route("**/api/disclosures?*", (route) => route.fulfill({ json: { rows: "invalid" } }));
  await page.goto(`${BASE}/research`);
  await enterShell(page);
  await page.getByRole("link", { name: "研究观察", exact: true }).click();
  await page.getByRole("tab", { name: "披露研究", exact: true }).click();
  const alert = page.getByRole("alert");
  await expect(alert).toContainText("页面加载失败");
  await expect(alert.getByRole("button", { name: "重新加载", exact: true })).toBeVisible();
  await page.getByRole("link", { name: "市场", exact: true }).click();
  await expect(page.getByRole("heading", { name: "市场", exact: true })).toBeVisible();
  await expect(alert).toHaveCount(0);
  await expect(page.locator(".workspace-shell")).toBeVisible();
});

test("交易台图表资源加载失败时只自动重新加载一次，随后显示重新加载提示而不是空白页", async ({ page }) => {
  const html = await (await page.request.get(BASE)).text();
  test.skip(!/\/assets\/[^"]+\.js/.test(html), "vite:preloadError only fires in a production build");
  await openShell(page);
  let chartRequests = 0;
  await page.route("**/assets/LivePane-*.js", (route) => {
    chartRequests++;
    return route.fulfill({ status: 404, contentType: "text/plain", body: "gone" });
  });
  await page.goto(`${BASE}/desk`);
  await enterShell(page);
  const alert = page.getByRole("alert");
  await expect(alert).toContainText("页面加载失败");
  await expect(alert.getByRole("button", { name: "重新加载", exact: true })).toBeVisible();
  // One request per page load: the first attempt and the single guarded reload.
  expect(chartRequests).toBe(2);
  expect(await page.evaluate(() => Object.keys(sessionStorage).filter((key) => key.startsWith("kairo-chunk-reload-")).length)).toBe(1);
});
