const { chooseSelect } = require('./helpers/select');
const { mockAccount } = require('./helpers/account');
const { expectDialogContract } = require('./helpers/layout-guard');
const { test, expect } = require("@playwright/test");
const { version } = require("../web/package.json");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";

async function openWorkspace(page) {
  await page.goto(`${BASE}/research`);
  await readyWorkspace(page);
}
async function openPreviewWorkspace(page) {
  await page.goto(`${BASE}/login`);
  await page.locator("button.login-bypass").click();
  await expect(page.locator(".workspace-shell")).toBeVisible();
  expect(await page.evaluate(async () => {
    const { accountAccess } = await import("/src/lib/accountAccess.ts");
    return accountAccess().preview;
  })).toBe(true);
}
async function readyWorkspace(page) {
  const bypass = page.locator("button.login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator(".workspace-shell")).toBeVisible();
}
async function openSettings(page) {
  const trigger = page.getByRole("button", { name: /^(设置|Settings)$/, exact: true });
  if (!(await trigger.isVisible()))
    await page
      .locator(".workspace-tabbar")
      .getByRole("button", { name: /^(更多|More)$/ })
      .click();
  await trigger.click();
  const dialog = page.getByRole("dialog", { name: /^(设置|Settings)$/ });
  await expect(dialog).toBeVisible();
  return dialog;
}
function category(dialog, name) {
  return dialog
    .locator(".settings-navigation")
    .getByRole("button", { name, exact: true });
}

test.describe("分类设置面板", () => {
  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      if (!sessionStorage.getItem("settings-test-started")) {
        localStorage.setItem("ab-lang", "zh");
        localStorage.setItem("ab-theme", "light");
        sessionStorage.setItem("settings-test-started", "1");
      }
    });
    // Block every external request and mock every application API; model tests are explicit fixtures.
    await page.route("**/*", (route) =>
      new URL(route.request().url()).origin === new URL(BASE).origin
        ? route.continue()
        : route.abort(),
    );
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

  test("左侧分类和大面板默认显示外观，关于使用实际版本", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await openWorkspace(page);
    const settings = page.locator(".workspace-settings-entry");
    await expect(settings).toHaveCount(1);
    // Desktop settings stay in the sidebar profile.
    await expect(page.locator(".workspace-profile > .workspace-settings-entry")).toBeVisible();
    await expect(settings.locator("svg.lucide-settings")).toHaveCount(1);
    await expect(page.locator(".workspace-avatar")).toHaveCount(0);
    const barBounds = await page.locator(".workspace-bar").boundingBox();
    const settingsBounds = await settings.boundingBox();
    expect(settingsBounds.height).toBeGreaterThanOrEqual(32); // spec I1: 32 px with a fine pointer
    expect(settingsBounds.y).toBeGreaterThanOrEqual(barBounds.y);
    expect(settingsBounds.y + settingsBounds.height).toBeLessThanOrEqual(800);
    const dialog = await openSettings(page);
    // The sheet is glass and its rail shows it; the form pane stays opaque so inputs stay readable.
    const surfaces = await dialog.evaluate((element) => {
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = 1;
      const context = canvas.getContext("2d");
      context.fillStyle = getComputedStyle(element.querySelector(".settings-content")).backgroundColor;
      context.fillRect(0, 0, 1, 1);
      return {
        filter: getComputedStyle(element).backdropFilter,
        rail: getComputedStyle(element.querySelector(".settings-rail")).backgroundColor,
        content: context.getImageData(0, 0, 1, 1).data[3],
      };
    });
    expect(surfaces.filter).toContain("blur");
    expect(surfaces.rail).toBe("rgba(0, 0, 0, 0)");
    expect(surfaces.content).toBe(255);
    await expect(
      dialog.getByRole("heading", { name: "外观", exact: true }),
    ).toBeVisible();
    await expect(dialog.locator(".settings-navigation button")).toHaveCount(7);
    await expect(
      dialog.getByRole("button", { name: "跟随系统", exact: true }),
    ).toHaveAttribute("aria-pressed", "true");
    // The entry transform scales the rendered bounds while the dialog is already visible.
    await dialog.evaluate(async (element) => {
      const entry = element.getAnimations().find((animation) =>
        animation.transitionProperty === "transform" || animation.animationName === "ui-dialog-enter",
      );
      await entry?.finished;
    });
    const bounds = await dialog.boundingBox();
    expect(bounds.width).toBeGreaterThanOrEqual(860);
    expect(Math.round(bounds.height)).toBe(620);
    await page.screenshot({
      path: "/tmp/kairo-settings-appearance.png",
      animations: "disabled",
    });
    await category(dialog, "关于").click();
    await expect(dialog.locator(".settings-row-value").first()).toContainText(version);
    await expect(dialog.locator(".settings-row", { hasText: "构建" }).locator(".settings-row-value")).toHaveText(/^(dev|[0-9a-f]{7})$/);
    await expect(dialog.getByText("KairoTrade", { exact: true })).toBeVisible();
    await expect(dialog.getByText(/生产环境|已部署|Production/)).toHaveCount(0);
    const attribution = dialog.getByRole("link", { name: "tradingview.com" });
    await expect(attribution).toHaveAttribute("href", "https://www.tradingview.com/");
    await expect(attribution).toHaveAttribute("rel", "noopener noreferrer");
    // The pinned 4.2.3 NOTICE uses the Cyrillic letter in its copyright line.
    await expect(dialog.getByText("TradingView Lightweight Charts™ Copyright (\u0441) 2024 TradingView, Inc.")).toBeVisible();
  });

  test("主题点击即时应用并持久化，关闭和刷新后保留深色", async ({ page }) => {
    await openWorkspace(page);
    let dialog = await openSettings(page);
    await dialog.getByRole("button", { name: "深色", exact: true }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    expect(await page.evaluate(() => localStorage.getItem("ab-theme-v2"))).toBe(
      "dark",
    );
    await page.keyboard.press("Escape");
    await page.reload();
    await readyWorkspace(page);
    dialog = await openSettings(page);
    await expect(
      dialog.getByRole("button", { name: "深色", exact: true }),
    ).toHaveAttribute("aria-pressed", "true");
    const background = await dialog.evaluate((element) => {
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = 1;
      const context = canvas.getContext("2d");
      context.fillStyle = getComputedStyle(element).backgroundColor;
      context.fillRect(0, 0, 1, 1);
      return Math.max(...context.getImageData(0, 0, 1, 1).data.slice(0, 3));
    });
    expect(background).toBeLessThan(110);
    await page.screenshot({
      path: "/tmp/kairo-settings-dark.png",
      animations: "disabled",
    });
  });

  test("首次访问跟随系统深色偏好，已保存的选择优先，存储被禁用时仍能渲染", async ({ page }) => {
    await page.addInitScript(() => {
      if (!sessionStorage.getItem("theme-clean")) {
        sessionStorage.setItem("theme-clean", "1");
        localStorage.removeItem("ab-theme-v2");
      }
    });
    await page.emulateMedia({ colorScheme: "dark" });
    await openWorkspace(page);
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await page.evaluate(() => localStorage.setItem("ab-theme-v2", "light"));
    await page.reload();
    await readyWorkspace(page);
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    await page.addInitScript(() => {
      const blocked = () => { throw new DOMException("blocked", "SecurityError"); };
      Storage.prototype.getItem = blocked;
      Storage.prototype.setItem = blocked;
    });
    const errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.reload();
    await expect(page.locator(".workspace-shell").or(page.locator("button.login-bypass"))).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    expect(errors.filter((message) => /ab-theme|blocked/.test(message))).toEqual([]);
  });

  test("选择“跟随系统”存为 system，并随系统明暗实时切换", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "light" });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await dialog.getByRole("button", { name: "深色", exact: true }).click();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await dialog.getByRole("button", { name: "跟随系统", exact: true }).click();
    expect(await page.evaluate(() => localStorage.getItem("ab-theme-v2"))).toBe("system");
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    await page.emulateMedia({ colorScheme: "dark" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", "#0d0d0f");
    // Native scrollbars and controls inside the dialog follow the app theme.
    await expect(page.locator("html")).toHaveCSS("color-scheme", "dark");
    await page.emulateMedia({ colorScheme: "light" });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", "#f5f5f7");
    await expect(page.locator("html")).toHaveCSS("color-scheme", "light");
    await dialog.getByRole("button", { name: "深色", exact: true }).click();
    await expect(page.locator("html")).toHaveCSS("color-scheme", "dark");
  });

  test("旧版 ab-theme 不算用户选择：回访用户改为跟随系统，并清掉旧键", async ({ page }) => {
    await page.addInitScript(() => {
      if (!sessionStorage.getItem("legacy-seeded")) {
        sessionStorage.setItem("legacy-seeded", "1");
        localStorage.setItem("ab-theme", "light");
      }
    });
    await page.emulateMedia({ colorScheme: "dark" });
    await openWorkspace(page);
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    expect(await page.evaluate(() => localStorage.getItem("ab-theme"))).toBeNull();
    expect(await page.evaluate(() => localStorage.getItem("ab-theme-v2"))).toBeNull();
    const dialog = await openSettings(page);
    await expect(dialog.getByRole("button", { name: "跟随系统", exact: true })).toHaveAttribute("aria-pressed", "true");
  });

  for (const [stored, scheme, expected] of [[null, "dark", "dark"], [null, "light", "light"], ["light", "dark", "light"], ["dark", "light", "dark"], ["system", "dark", "dark"]])
    test(`首屏前就设好主题：存储 ${stored} 系统 ${scheme} 得 ${expected}`, async ({ page }) => {
      await page.addInitScript((stored) => { if (stored) localStorage.setItem("ab-theme-v2", stored); }, stored);
      await page.emulateMedia({ colorScheme: scheme });
      // Hold the app bundle back: only the head script can have set the theme.
      await page.route("**/src/main.tsx*", (route) => route.abort());
      await page.goto(`${BASE}/research`);
      await expect(page.locator("html")).toHaveAttribute("data-theme", expected);
      await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", expected === "dark" ? "#0d0d0f" : "#f5f5f7");
    });

  test("显示语言立即切换设置及导航，刷新后仍为 English", async ({ page }) => {
    await openWorkspace(page);
    let dialog = await openSettings(page);
    await category(dialog, "时间与语言").click();
    await chooseSelect(dialog
      .getByRole("combobox", { name: "显示语言", exact: true }), "en");
    await expect(
      dialog.getByRole("heading", { name: "Time & language", exact: true }),
    ).toBeVisible();
    await expect(category(dialog, "Appearance")).toBeVisible();
    expect(await page.evaluate(() => localStorage.getItem("ab-lang"))).toBe(
      "en",
    );
    await page.keyboard.press("Escape");
    await expect(
      page
        .getByRole("navigation", { name: "Main navigation", exact: true })
        .getByRole("link", { name: "Research watch", exact: true }),
    ).toBeVisible();
    await page.reload();
    await readyWorkspace(page);
    dialog = await openSettings(page);
    await expect(
      dialog.getByRole("heading", { name: "Appearance", exact: true }),
    ).toBeVisible();
    await category(dialog, "Time & language").click();
    await expect(
      dialog.getByRole("combobox", { name: "Display language", exact: true }),
    ).toContainText("English");
  });

  test("时间页显示实际时区且没有未实现的时间设置开关", async ({ page }) => {
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "时间与语言").click();
    const zone = await page.evaluate(
      () => Intl.DateTimeFormat().resolvedOptions().timeZone,
    );
    await expect(dialog).toContainText(zone);
    await expect(dialog).toContainText("纽约");
    await expect(dialog).toContainText("洛杉矶");
    await expect(dialog.getByRole("combobox")).toHaveCount(1);
    await expect(dialog.locator(".settings-fixed-tag")).toHaveCount(0);
  });

  test("模型只在测试按钮点击后请求，并保留保存和密钥显隐功能", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    let calls = 0,
      body;
    await page.route("**/api/llm-test", (route) => {
      calls++;
      body = route.request().postDataJSON();
      return route.fulfill({ json: { ok: true, model: "test-model" } });
    });
    await openPreviewWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await expect(dialog.locator(".settings-model-summary")).not.toContainText("不消耗网站额度");
    // The sheet scales in; boxes read one after another mid-entrance land at different scales.
    await expect(dialog).toHaveCSS("transform", "none");
    const baseUrlBounds = await dialog.locator("#settings-base-url").boundingBox();
    const modelBounds = await dialog.locator("#settings-model-name").boundingBox();
    const keyRowBounds = await dialog.locator(".settings-key-row").boundingBox();
    // One label | field row each: the fields share a start and an end.
    expect(modelBounds.y).toBeGreaterThan(baseUrlBounds.y + baseUrlBounds.height);
    expect(Math.abs(modelBounds.x - baseUrlBounds.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(keyRowBounds.x - baseUrlBounds.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(keyRowBounds.x + keyRowBounds.width - (baseUrlBounds.x + baseUrlBounds.width))).toBeLessThanOrEqual(1);
    expect(calls).toBe(0);
    await dialog
      .getByRole("textbox", { name: "服务地址", exact: true })
      .fill("https://example.test/v1");
    await dialog.locator("#settings-api-key").fill("test-not-a-real-key");
    await dialog
      .getByRole("textbox", { name: "模型名称", exact: true })
      .fill("test-model");
    await expect(dialog.locator("#settings-api-key")).toHaveAttribute(
      "type",
      "password",
    );
    await dialog.getByRole("button", { name: "显示密钥", exact: true }).click();
    await expect(dialog.locator("#settings-api-key")).toHaveAttribute(
      "type",
      "text",
    );
    await dialog.getByRole("button", { name: "隐藏密钥", exact: true }).click();
    await dialog.getByRole("button", { name: "测试连接", exact: true }).click();
    await expect(dialog.getByRole("status")).toContainText("连接成功");
    expect(calls).toBe(1);
    expect(body).toEqual({
      baseUrl: "https://example.test/v1",
      apiKey: "test-not-a-real-key",
      model: "test-model",
    });
    await dialog.getByRole("button", { name: "保存", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect(
      JSON.parse(
        await page.evaluate(() => sessionStorage.getItem("ab-llm-custom:preview")),
      ),
    ).toEqual(body);
  });

  test("Qwen 地区入口切换清除旧密钥，填写 API 后才允许保存", async ({ page }) => {
    await openPreviewWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    const provider = dialog.getByRole('combobox', { name: '服务商预设', exact: true });
    await dialog.locator('#settings-api-key').fill('fixture-old-provider-key');
    await chooseSelect(provider, 'qwen-cn');
    await expect(dialog.locator('#settings-base-url')).toHaveValue('https://dashscope.aliyuncs.com/compatible-mode/v1');
    await expect(dialog.locator('#settings-api-key')).toHaveValue('');
    await expect(dialog.getByLabel('通用 API 密钥', { exact: true })).toBeVisible();
    await dialog.locator('#settings-api-key').fill('fixture-china-key');
    await chooseSelect(provider, 'qwen-intl');
    await expect(dialog.locator('#settings-base-url')).toHaveValue('https://dashscope-intl.aliyuncs.com/compatible-mode/v1');
    await expect(dialog.locator('#settings-api-key')).toHaveValue('');
    await dialog.locator('#settings-model-name').fill('qwen-test-fixture');
    await dialog.getByRole('button', { name: '保存', exact: true }).click();
    await expect(dialog.getByRole('alert')).toContainText('填写完整配置');
    await page.route('**/api/llm-test', async route => {
      expect(route.request().postDataJSON()).toMatchObject({
        baseUrl: 'https://dashscope-intl.aliyuncs.com/compatible-mode/v1',
        apiKey: 'fixture-coding-plan-key',
      });
      await route.fulfill({ json: { ok: false, error: '编程套餐的密钥不可用于此地址。请输入通用 API 密钥。' } });
    });
    await dialog.locator('#settings-api-key').fill('fixture-coding-plan-key');
    await dialog.getByRole('button', { name: '测试连接', exact: true }).click();
    await expect(dialog.getByRole('alert')).toHaveText('编程套餐的密钥不可用于此地址。请输入通用 API 密钥。');
    await dialog.locator('#settings-api-key').fill('fixture-international-key');
    await expect(dialog.getByRole('alert')).toHaveCount(0);
    await dialog.getByRole('button', { name: '保存', exact: true }).click();
    expect(await page.evaluate(async () => (await import('/src/lib/api.ts')).loadLlmSettings())).toEqual({ baseUrl: 'https://dashscope-intl.aliyuncs.com/compatible-mode/v1', apiKey: 'fixture-international-key', model: 'qwen-test-fixture' });
  });

  test("修改服务地址不清除已填写的 API 密钥", async ({ page }) => {
    await openPreviewWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await dialog.locator('#settings-api-key').fill('fixture-kept-key');
    await dialog.getByRole('button', { name: '显示密钥', exact: true }).click();
    await dialog.locator('#settings-base-url').fill('https://example.test/v');
    await dialog.locator('#settings-base-url').press('1');
    await expect(dialog.locator('#settings-api-key')).toHaveValue('fixture-kept-key');
    await expect(dialog.locator('#settings-api-key')).toHaveAttribute('type', 'text');
  });

  test("未登录时模型页先说明需要登录，并禁用自带 API 表单", async ({ page }) => {
    await mockAccount(page, { signedIn: false });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await expect(dialog.getByRole("status").filter({ hasText: "登录后可保存自带 API" })).toBeVisible();
    for (const control of ["#settings-base-url", "#settings-model-name", "#settings-api-key"])
      await expect(dialog.locator(control)).toBeDisabled();
    await expect(dialog.getByRole("button", { name: "保存", exact: true })).toBeDisabled();
    await expect(dialog.getByRole("button", { name: "测试连接", exact: true })).toBeDisabled();
    await expect(page).not.toHaveURL(/\/login/);
  });

  test("已登录和本地预览的模型页没有登录提示，表单可编辑", async ({ page }) => {
    await mockAccount(page);
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await expect(dialog.locator(".settings-model-notice")).toHaveCount(0);
    await expect(dialog.locator("#settings-api-key")).toBeEnabled();
  });

  test("模型表单有未保存修改时，Escape 和遮罩不关闭，关闭按钮先询问", async ({ page }) => {
    await openPreviewWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await dialog.locator("#settings-base-url").fill("https://example.test/v1");
    await page.keyboard.press("Escape");
    await page.keyboard.press("Escape");
    await page.mouse.click(3, 3);
    await expect(dialog).toBeVisible();
    const confirm = dialog.getByRole("alertdialog", { name: "放弃未保存的修改？" });
    await expect(confirm).toHaveCount(0);
    await dialog.getByRole("button", { name: "关闭设置", exact: true }).click();
    await expect(confirm).toBeVisible();
    await expect(confirm.getByRole("button", { name: "继续编辑", exact: true })).toBeFocused();
    await confirm.getByRole("button", { name: "继续编辑", exact: true }).click();
    await expect(confirm).toHaveCount(0);
    await expect(dialog.locator("#settings-base-url")).toHaveValue("https://example.test/v1");
    await dialog.getByRole("button", { name: "关闭设置", exact: true }).click();
    await confirm.getByRole("button", { name: "放弃修改", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect(await page.evaluate(() => sessionStorage.getItem("ab-llm-custom:preview"))).toBeNull();
  });

  test("设置对话框：焦点困在框内，Esc 先关语言下拉再关设置，焦点回到打开它的按钮", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await openWorkspace(page);
    const trigger = page.locator(".workspace-settings-entry");
    const dialog = page.getByRole("dialog", { name: "设置", exact: true });
    await expectDialogContract(page, { trigger, dialog, firstFocus: '[data-settings-nav][aria-current="page"]' });
    await trigger.click();
    await category(dialog, "时间与语言").click();
    await dialog.getByRole("combobox", { name: "显示语言", exact: true }).click();
    await expect(page.locator("[data-app-select-content]")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.locator("[data-app-select-content]")).toHaveCount(0);
    await expect(dialog).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
    // Below 1024 px the account button lives in the 更多 sheet.
    await page.setViewportSize({ width: 1000, height: 800 });
    await page.locator(".workspace-tabbar").getByRole("button", { name: "更多", exact: true }).click();
    const account = page.getByRole("button", { name: "账户设置", exact: true });
    await account.click();
    await expect(dialog.getByRole("heading", { name: "账户", exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(account).toBeFocused();
  });

  test("手机宽度设置铺满屏幕，先列分类，进入详情后可返回", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await expect.poll(() => dialog.boundingBox()).toMatchObject({ x: 0, y: 0, width: 390, height: 844 });
    const back = dialog.getByRole("button", { name: "返回设置分类", exact: true });
    await expect(dialog.locator(".settings-content")).toBeHidden();
    await category(dialog, "时间与语言").click();
    await expect(dialog.getByRole("heading", { name: "时间与语言", exact: true })).toBeVisible();
    await expect(dialog.locator(".settings-navigation")).toBeHidden();
    await expect(back).toBeFocused();
    await back.click();
    await expect(dialog.locator(".settings-content")).toBeHidden();
    await expect(category(dialog, "时间与语言")).toBeFocused();
    await page.setViewportSize({ width: 1000, height: 800 });
    await expect(dialog.locator(".settings-content")).toBeVisible();
    await expect(back).toBeHidden();
  });

  test("手机宽度在分类详情按 Escape 回到分类列表，在列表再按 Escape 关闭设置", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "时间与语言").click();
    await dialog.getByRole("combobox", { name: "显示语言", exact: true }).click();
    await expect(page.locator("[data-app-select-content]")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.locator("[data-app-select-content]")).toHaveCount(0);
    await expect(dialog.getByRole("heading", { name: "时间与语言", exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog.locator(".settings-content")).toBeHidden();
    await expect(category(dialog, "时间与语言")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
  });

  test("手机宽度在分类详情焦点离开对话框时，Escape 仍回到分类列表", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "时间与语言").click();
    await expect(dialog.getByRole("heading", { name: "时间与语言", exact: true })).toBeVisible();
    // A closing select restores focus a tick after it unmounts; until then the keydown lands on body.
    await page.evaluate(() => document.activeElement.blur());
    await page.keyboard.press("Escape");
    await expect(dialog).toBeVisible();
    await expect(dialog.locator(".settings-content")).toBeHidden();
    await expect(category(dialog, "时间与语言")).toBeFocused();
  });

  test("手机宽度模型表单有未保存修改时，Escape 回到列表并保留草稿，列表上 Escape 不关闭", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await openPreviewWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await dialog.locator("#settings-base-url").fill("https://example.test/v1");
    await page.keyboard.press("Escape");
    await expect(dialog.locator(".settings-content")).toBeHidden();
    await expect(category(dialog, "模型")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeVisible();
    await category(dialog, "模型").click();
    await expect(dialog.locator("#settings-base-url")).toHaveValue("https://example.test/v1");
  });

  test("自带 API 已选但没有完整保存的配置时，开关下方给出警告", async ({ page }) => {
    await openPreviewWorkspace(page);
    let dialog = await openSettings(page);
    await category(dialog, "模型").click();
    const warning = dialog.getByRole("status").filter({ hasText: "还没有保存完整配置" });
    await expect(warning).toHaveCount(0);
    await expect(dialog.getByText("仅限本机")).toHaveCount(0);
    await dialog.getByRole("group", { name: "模型额度" }).getByRole("button", { name: "自带 API", exact: true }).click();
    await expect(warning).toBeVisible();
    await dialog.locator("#settings-base-url").fill("https://example.test/v1");
    await dialog.locator("#settings-api-key").fill("fixture-key");
    await dialog.locator("#settings-model-name").fill("fixture-model");
    await dialog.getByRole("button", { name: "保存", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await expect(dialog.getByRole("status").filter({ hasText: "还没有保存完整配置" })).toHaveCount(0);
  });

  test("不完整模型配置不覆盖原设置，恢复默认只重置表单、保存后才清除模型配置且不清除记录或会话", async ({
    page,
  }) => {
    const settings = {
      baseUrl: "https://example.test/v1",
      apiKey: "test-key",
      model: "test-model",
    };
    await page.addInitScript(() => {
      localStorage.setItem("kairo-research-history-v1:preview", "[]");
      localStorage.setItem("kairo-research-tasks-v1:preview", "[]");
    });
    await openPreviewWorkspace(page);
    await page.evaluate((settings) => {
      sessionStorage.setItem("ab-llm-custom:preview", JSON.stringify(settings));
      localStorage.setItem("sb-test-auth-token", "settings-test-session");
    }, settings);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    await dialog
      .getByRole("textbox", { name: "模型名称", exact: true })
      .fill("");
    await dialog.getByRole("button", { name: "保存", exact: true }).click();
    await expect(dialog.getByRole("alert")).toContainText("填写完整配置");
    expect(
      JSON.parse(
        await page.evaluate(() => sessionStorage.getItem("ab-llm-custom:preview")),
      ),
    ).toEqual(settings);
    await dialog.getByRole("button", { name: "恢复默认", exact: true }).click();
    await expect(dialog.locator("#settings-api-key")).toHaveValue("");
    expect(
      JSON.parse(await page.evaluate(() => sessionStorage.getItem("ab-llm-custom:preview"))),
    ).toEqual(settings);
    await dialog.getByRole("button", { name: "保存", exact: true }).click();
    const stored = await page.evaluate(() => ({
      model: sessionStorage.getItem("ab-llm-custom:preview"),
      history: localStorage.getItem("kairo-research-history-v1:preview"),
      tasks: localStorage.getItem("kairo-research-tasks-v1:preview"),
      token: localStorage.getItem("sb-test-auth-token"),
    }));
    expect(stored).toEqual({
      model: null,
      history: "[]",
      tasks: "[]",
      token: "settings-test-session",
    });
  });

  test("数据页只提供清除本机研究数据，账户仅显示真实未登录状态", async ({
    page,
  }) => {
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "数据").click();
    await expect(dialog).not.toContainText("本账户的研究记录和自选收藏");
    await expect(
      dialog.getByRole("button", { name: /清空|清除|删除|Clear|Delete/ }),
    ).toHaveCount(1);
    await expect(
      dialog.getByRole("button", { name: "清除本机研究数据", exact: true }),
    ).toBeVisible();
    await category(dialog, "账户").click();
    await expect(dialog.getByRole("button", { name: /修改密码|删除账户/ })).toHaveCount(0);
    await category(dialog, "账户").click();
    await expect(
      dialog.getByRole("heading", { name: "未登录", exact: true }),
    ).toBeVisible();
    await expect(
      dialog.getByRole("button", { name: "退出登录", exact: true }),
    ).toHaveCount(0);
    await dialog.getByRole("button", { name: "登录", exact: true }).click();
    await expect(page).toHaveURL(/\/login(?:\?|$)/);
    await expect(
      page.getByRole("dialog", { name: "设置", exact: true }),
    ).toHaveCount(0);
  });

  test("清除本机研究数据需要确认，只清除当前账户范围内的六类数据", async ({ page }) => {
    await page.addInitScript(() => {
      if (sessionStorage.getItem("clear-seeded")) return;
      sessionStorage.setItem("clear-seeded", "1");
      const history = JSON.stringify([{ id: "h1" }]);
      for (const key of ["kairo-research-history-v1", "kairo-research-tasks-v1", "kairo-custom-research-agent-v1", "ab-watchlist-favs", "kairo-trade-plan-text-v1", "kairo-trade-plan-risk-v1"])
        localStorage.setItem(`${key}:preview`, key.includes("history") ? history : key.includes("tasks") ? JSON.stringify([{ id: "t1" }]) : '["AAPL"]');
      localStorage.setItem("kairo-research-history-v1:user-other", history);
      localStorage.setItem("ab-market-colors", "cn");
    });
    await openPreviewWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "数据").click();
    await expect(dialog.locator(".settings-row-value").first()).toHaveText("1 条");
    await expect(dialog.getByRole("heading", { name: "研究任务", exact: true })).toHaveCount(0);
    await expect(dialog).not.toContainText("自建研究员");
    await expect(dialog).not.toContainText("本账户的研究记录和自选收藏");
    await dialog.getByRole("button", { name: "清除本机研究数据", exact: true }).click();
    const confirm = dialog.getByRole("alertdialog", { name: "清除本机研究数据？" });
    await expect(confirm.getByRole("button", { name: "取消", exact: true })).toBeFocused();
    await confirm.getByRole("button", { name: "取消", exact: true }).click();
    await expect(confirm).toHaveCount(0);
    expect(await page.evaluate(() => localStorage.getItem("ab-watchlist-favs:preview"))).toBe('["AAPL"]');
    await dialog.getByRole("button", { name: "清除本机研究数据", exact: true }).click();
    await confirm.getByRole("button", { name: "确认清除", exact: true }).click();
    await expect(dialog.getByRole("status").filter({ hasText: "已清除" })).toBeVisible();
    await expect(dialog.locator(".settings-row-value").first()).toHaveText("0 条");
    expect(await page.evaluate(() => ({
      cleared: ["kairo-research-history-v1", "kairo-research-tasks-v1", "kairo-custom-research-agent-v1", "ab-watchlist-favs", "kairo-trade-plan-text-v1", "kairo-trade-plan-risk-v1"].map((key) => localStorage.getItem(`${key}:preview`)),
      other: localStorage.getItem("kairo-research-history-v1:user-other"),
      colors: localStorage.getItem("ab-market-colors"),
    }))).toEqual({ cleared: [null, null, null, null, null, null], other: JSON.stringify([{ id: "h1" }]), colors: "cn" });
  });

  test("账户页修改密码向当前邮箱发送重置邮件，失败时显示原因并可重试", async ({ page }) => {
    await mockAccount(page, { email: "user@example.test", resetFailures: 1 });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "账户").click();
    await expect(dialog.getByRole("button", { name: /删除账户|Delete account/ })).toHaveCount(0);
    const change = dialog.getByRole("button", { name: "修改密码", exact: true });
    await change.click();
    await expect(dialog.getByRole("alert")).toContainText("请求过于频繁");
    await change.click();
    await expect(dialog.getByRole("status")).toContainText("重置邮件已发送至 user@example.test");
    const requests = await page.evaluate(() => window.__resetRequests);
    expect(requests.map((request) => request.email)).toEqual(["user@example.test", "user@example.test"]);
    expect(requests[1].redirectTo).toMatch(/\/auth\/callback\?recovery=1$/);
  });

  test("分组卡片里的标题、行和控件四边都离卡片边缘至少 12px，标题完整显示在面板内", async ({ page }) => {
    await mockAccount(page, { email: "user@example.test" });
    // The data-sources section is measured with its tables drawn, as in production, not its error line.
    const updatedAt = new Date(Date.now() - 60_000).toISOString();
    const source = (id, group, label) => ({ id, group, label, labelEn: label, sourceUrl: "https://example.test/source", cadenceSeconds: 300, updatedAt, stale: false, enabled: true });
    await page.route("**/api/data-sources*", (route) => route.fulfill({ json: { sources: [source("bars", "market", "K 线"), source("quotes", "market", "报价"), source("flash", "news", "新闻快讯")] } }));
    // Every text run and control in the category's card, measured against the card's edges.
    const contentBoxes = (dialog) => dialog.locator(".settings-content-body").evaluate((body) => {
      const card = body.firstElementChild.getBoundingClientRect();
      // A visually hidden block (1 px, clipped) is for screen readers and is not drawn near any edge.
      const drawn = (element) => {
        for (let at = element; at && at !== body; at = at.parentElement) {
          const box = at.getBoundingClientRect();
          if (box.width <= 1 || box.height <= 1) return false;
        }
        return element.checkVisibility();
      };
      const items = [];
      const walker = document.createTreeWalker(body.firstElementChild, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        if (!node.textContent.trim() || !drawn(node.parentElement)) continue;
        const range = document.createRange();
        range.selectNodeContents(node);
        for (const rect of range.getClientRects()) items.push({ text: node.textContent.trim().slice(0, 20), left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom });
      }
      for (const element of body.firstElementChild.querySelectorAll("svg, input, select, [data-app-select], button")) {
        if (!drawn(element)) continue;
        const rect = element.getBoundingClientRect();
        items.push({ text: element.outerHTML.slice(0, 40), left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom });
      }
      return { card: { left: card.left, right: card.right, top: card.top, bottom: card.bottom }, items };
    });
    for (const [width, height] of [[1440, 900], [864, 534], [390, 844]]) {
      await page.setViewportSize({ width, height });
      await openWorkspace(page);
      if (width < 768) {
        // The iOS app draws under the status bar; the sheet must keep its header below it.
        await page.evaluate(() => {
          document.documentElement.dataset.platform = "ios";
          document.documentElement.style.setProperty("--safe-top", "47px");
        });
      }
      const dialog = await openSettings(page);
      for (const name of ["外观", "时间与语言", "账户", "模型", "数据", "数据状态", "关于"]) {
        if (width < 768 && await dialog.locator(".settings-back").isVisible()) await dialog.locator(".settings-back").click();
        await category(dialog, name).click();
        const heading = dialog.locator(".settings-content-header h2");
        await expect(heading).toHaveText(name);
        const [box, panel] = await Promise.all([heading.boundingBox(), dialog.locator(".settings-content").boundingBox()]);
        const top = width < 768 ? 47 : 0;
        expect(box.y, `${name} heading top at ${width}`).toBeGreaterThanOrEqual(Math.max(panel.y, top));
        expect(box.y + box.height).toBeLessThanOrEqual(panel.y + panel.height);
        expect(box.x).toBeGreaterThanOrEqual(panel.x);
        expect(box.x + box.width).toBeLessThanOrEqual(panel.x + panel.width);
        if (name === "数据状态") await expect(dialog.locator(".settings-sources")).not.toHaveAttribute("aria-busy", "true");
        const { card, items } = await contentBoxes(dialog);
        expect(items.length, name).toBeGreaterThan(0);
        // Soft, so one run names every section and side that is too close.
        for (const item of items) {
          for (const [side, gap] of [["left", item.left - card.left], ["right", card.right - item.right], ["top", item.top - card.top], ["bottom", card.bottom - item.bottom]])
            expect.soft(gap, `${name} ${width}x${height} ${side}: ${item.text}`).toBeGreaterThanOrEqual(12);
        }
      }
      await page.keyboard.press("Escape");
      if (width < 768) await page.keyboard.press("Escape");
    }
  });

  test("全局退出失败时仍退出本机会话", async ({ page }) => {
    await mockAccount(page, { signOutFailures: 1 });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "账户").click();
    await dialog.getByRole("button", { name: "退出登录", exact: true }).click();
    await expect(page).toHaveURL(/\/login(?:\?|$)/);
    expect(await page.evaluate(() => window.__signOutScopes)).toEqual(["global", "local"]);
    expect(await page.evaluate(() => sessionStorage.getItem("kairo-private-owner"))).toBe("signed-out");
  });

  test("两种范围的退出都失败时仍清除本机会话，刷新后保持未登录", async ({ page }) => {
    await mockAccount(page, { signOutFailures: 2, persisted: true });
    await openWorkspace(page);
    expect(await page.evaluate(() => localStorage.getItem("sb-fixture-auth-token"))).toBe("1");
    const dialog = await openSettings(page);
    await category(dialog, "账户").click();
    await dialog.getByRole("button", { name: "退出登录", exact: true }).click();
    await expect(page).toHaveURL(/\/login(?:\?|$)/);
    expect(await page.evaluate(() => window.__signOutScopes)).toEqual(["global", "local"]);
    expect(await page.evaluate(() => window.__autoRefreshStopped)).toBe(true);
    await page.reload();
    await expect(page).toHaveURL(/\/login(?:\?|$)/);
    await expect(page.getByRole("heading", { name: "登录工作台", exact: true })).toBeVisible();
    expect(await page.evaluate(() => localStorage.getItem("sb-fixture-auth-token"))).toBeNull();
    expect(await page.evaluate(() => /^user-/.test(sessionStorage.getItem("kairo-private-owner") || ""))).toBe(false);
  });

  test("键盘焦点在按钮输入框和选择器之间循环，Escape 后返回入口", async ({
    page,
  }) => {
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await category(dialog, "模型").click();
    const first = category(dialog, "外观"),
      last = dialog.getByRole("button", { name: "保存", exact: true });
    await first.focus();
    await page.keyboard.press("Shift+Tab");
    await expect(last).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(first).toBeFocused();
    await dialog.locator("#settings-api-key").focus();
    await page.keyboard.press("Tab");
    await expect(
      dialog.getByRole("button", { name: "显示密钥", exact: true }),
    ).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(page.locator(".workspace-settings-entry")).toBeFocused();
  });

  test("点击遮罩关闭，减少动态模式停用入场动画", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    expect(
      await dialog.evaluate(
        (element) => getComputedStyle(element).animationName,
      ),
    ).toBe("none");
    await page.mouse.click(3, 3);
    await expect(dialog).toHaveCount(0);
  });

  test("390px 宽度下七个分类标签全部可见且不需要横向滚动", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    const box = await dialog.boundingBox();
    for (const name of ["外观", "时间与语言", "账户", "模型", "数据", "数据状态", "关于"]) {
      const bounds = await category(dialog, name).boundingBox();
      expect(bounds.x, name).toBeGreaterThanOrEqual(box.x);
      expect(bounds.x + bounds.width, name).toBeLessThanOrEqual(box.x + box.width);
      await expect(category(dialog, name)).toBeInViewport();
    }
    const nav = dialog.locator(".settings-navigation");
    expect(await nav.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  });

  test("320px 面板内部滚动且没有页面横向溢出，模型操作可到达", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 760 });
    await openWorkspace(page);
    const dialog = await openSettings(page);
    await expect(category(dialog, "外观")).toBeVisible();
    await page.screenshot({
      path: "/tmp/kairo-settings-320.png",
      animations: "disabled",
    });
    await category(dialog, "模型").scrollIntoViewIfNeeded();
    await category(dialog, "模型").click();
    const mobileBaseUrl = await dialog.locator("#settings-base-url").boundingBox();
    const mobileModel = await dialog.locator("#settings-model-name").boundingBox();
    expect(mobileModel.y).toBeGreaterThan(mobileBaseUrl.y);
    await dialog
      .getByRole("button", { name: "保存", exact: true })
      .scrollIntoViewIfNeeded();
    const geometry = await page.evaluate(() => {
      const dialog = document.querySelector(".settings-dialog"),
        body = document.querySelector(".settings-content-body");
      return {
        viewport: innerWidth,
        document: document.documentElement.scrollWidth,
        dialog: dialog.getBoundingClientRect().toJSON(),
        bodyClient: body.clientWidth,
        bodyScroll: body.scrollWidth,
      };
    });
    expect(geometry.document).toBeLessThanOrEqual(geometry.viewport);
    expect(geometry.dialog.x).toBeGreaterThanOrEqual(0);
    expect(geometry.dialog.right).toBeLessThanOrEqual(320);
    expect(geometry.bodyScroll).toBeLessThanOrEqual(geometry.bodyClient);
    await expect(
      dialog.getByRole("button", { name: "保存", exact: true }),
    ).toBeInViewport();
    await page.screenshot({
      path: "/tmp/kairo-settings-model-320.png",
      animations: "disabled",
    });
    // Phones step back to the category list first, then close.
    await page.keyboard.press("Escape");
    await expect(category(dialog, "模型")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
  });
  test("涨跌配色默认跟随界面语言，未手动选择前不写入存储", async ({ page }) => {
    await page.addInitScript(() => localStorage.removeItem("ab-market-colors"));
    await openWorkspace(page);
    await expect(page.locator("html")).toHaveAttribute("data-market-colors", "cn");
    expect(await page.evaluate(() => localStorage.getItem("ab-market-colors"))).toBeNull();
    const dialog = await openSettings(page);
    await expect(dialog.getByRole("radio", { name: "红涨绿跌", exact: true })).toBeChecked();
    await dialog.getByRole("radio", { name: "绿涨红跌", exact: true }).check();
    await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
    await page.reload();
    await readyWorkspace(page);
    await expect(page.locator("html")).toHaveAttribute("data-market-colors", "us");
  });

  test("英文界面默认绿涨红跌", async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem("ab-lang", "en");
      localStorage.removeItem("ab-market-colors");
    });
    await openWorkspace(page);
    await expect(page.locator("html")).toHaveAttribute("data-market-colors", "us");
  });

  test("涨跌配色立即切换全局行情颜色并在刷新后保留", async ({ page }) => {
    await page.addInitScript(() => {
      if (!sessionStorage.getItem("colors-baseline")) {
        sessionStorage.setItem("colors-baseline", "1");
        localStorage.setItem("ab-market-colors", "us");
      }
    });
    await openWorkspace(page);
    let dialog = await openSettings(page);
    const swatches = await dialog
      .locator(".settings-market-swatch")
      .evaluateAll((elements) =>
        elements.map((element) => getComputedStyle(element).backgroundColor),
      );
    const [green, red] = await page.evaluate(() => {
      const sample = document.createElement("span");
      document.body.append(sample);
      const color = (token) => {
        sample.style.backgroundColor = `var(${token})`;
        return getComputedStyle(sample).backgroundColor;
      };
      const palette = [color("--market-green"), color("--market-red")];
      sample.remove();
      return palette;
    });
    expect(swatches).toEqual([green, red, red, green]);
    const before = await page.evaluate(() => {
      const style = getComputedStyle(document.documentElement);
      return {
        up: style.getPropertyValue("--up").trim(),
        down: style.getPropertyValue("--dn").trim(),
      };
    });
    await dialog
      .getByRole("radio", { name: "红涨绿跌", exact: true })
      .check();
    await expect(page.locator("html")).toHaveAttribute(
      "data-market-colors",
      "cn",
    );
    expect(
      await page.evaluate(() => localStorage.getItem("ab-market-colors")),
    ).toBe("cn");
    const after = await page.evaluate(() => {
      const style = getComputedStyle(document.documentElement);
      return {
        up: style.getPropertyValue("--up").trim(),
        down: style.getPropertyValue("--dn").trim(),
      };
    });
    expect(after.up).toBe(before.down);
    expect(after.down).toBe(before.up);
    await page.keyboard.press("Escape");
    await page.reload();
    await readyWorkspace(page);
    dialog = await openSettings(page);
    await expect(
      dialog.getByRole("radio", { name: "红涨绿跌", exact: true }),
    ).toBeChecked();
    await dialog
      .getByRole("radio", { name: "绿涨红跌", exact: true })
      .check();
    await expect(page.locator("html")).toHaveAttribute(
      "data-market-colors",
      "us",
    );
  });
});
