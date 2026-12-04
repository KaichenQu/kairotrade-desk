const { test, expect } = require("@playwright/test");
const { chooseSelect } = require("./helpers/select");
const { mockPreviewAccount } = require("./helpers/preview-account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const bars = Array.from({ length: 80 }, (_, i) => ({
  t: 1791800000 + i * 300,
  open: 100 + i,
  high: 103 + i,
  low: 99 + i,
  close: 102 + i,
  volume: 1000 + i,
}));
async function mount(page, { count = 1, emptyBars = false, lang = "zh", levels = false } = {}) {
  await page.addInitScript((lang) => {
    localStorage.setItem("ab-lang", lang);
    localStorage.setItem("ab-theme", "light");
  }, lang);
  await page.route("**/api/**", (route) =>
    route.fulfill({ status: 503, json: { error: "Mock only" } }),
  );
  await page
    .context()
    .route("**/*", (route) =>
      new URL(route.request().url()).origin === new URL(BASE).origin
        ? route.continue()
        : route.abort(),
    );
  await page.goto(`${BASE}/login`);
  await page.evaluate(
    async ({ bars, count, levels }) => {
      const reactModule = await import("/node_modules/.vite/deps/react.js");
      const React = reactModule.default || reactModule;
      const dom = await import("/node_modules/.vite/deps/react-dom_client.js");
      const createRoot = dom.createRoot || dom.default?.createRoot;
      const { default: Manager } = await import(
        "/src/components/IndicatorManager.tsx"
      );
      const { createIndicator } = await import("/src/lib/indicators.ts");
      const session = await import("/src/lib/sessionLevels.ts");
      document.querySelector("#root").style.display = "none";
      const host = document.createElement("div");
      host.style.cssText = "padding:20px";
      document.body.append(host);
      function Harness() {
        const [items, setItems] = React.useState(
          Array.from({ length: count }, () => createIndicator("ema")),
        );
        const [config, setConfig] = React.useState(session.readSessionLevels);
        const [interval, setInterval] = React.useState("5m");
        window.__setInterval = setInterval;
        return React.createElement(Manager, {
          indicators: items,
          bars,
          onChange: (next) => {
            window.__indicators = next;
            setItems(next);
          },
          ...(levels
            ? {
                interval,
                sessionLevels: config,
                onSessionLevelsChange: (next) => {
                  session.saveSessionLevels(next);
                  setConfig(next);
                },
              }
            : {}),
        });
      }
      createRoot(host).render(React.createElement(Harness));
    },
    { bars: emptyBars ? [] : bars, count, levels },
  );
  await page.getByRole("button", { name: lang === "en" ? /^Indicators/ : /^指标/ }).click();
  return page.getByRole("dialog", { name: lang === "en" ? "Technical indicators" : "技术指标" });
}
test.describe("指标管理", () => {
  test("八种指标可搜索，布林带参数调整使用实际K线计算", async ({ page }) => {
    const dialog = await mount(page);
    await expect(dialog.locator(".im-catalog-item")).toHaveCount(8);
    await dialog.getByRole("textbox", { name: "搜索指标" }).fill("布林");
    await expect(dialog.locator(".im-catalog-item")).toHaveCount(1);
    await dialog
      .getByRole("button", { name: "添加 布林带", exact: true })
      .click();
    await expect(dialog.getByRole("tab", { name: "已添加 2" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(dialog.getByLabel("周期", { exact: true })).toHaveValue("20");
    await dialog.getByLabel("周期", { exact: true }).fill("10");
    await dialog.getByLabel("标准差倍数", { exact: true }).fill("3");
    await chooseSelect(
      dialog.getByRole("combobox", { name: "价格来源" }),
      "hl2",
    );
    await dialog.getByLabel("颜色", { exact: true }).fill("#123456");
    await expect(dialog.locator(".im-preview-values > span")).toHaveCount(3);
    const state = await page.evaluate(() => window.__indicators[1]);
    expect(state.params).toEqual({ period: 10, multiplier: 3 });
    expect(state.source).toBe("hl2");
    expect(state.color).toBe("#123456");
    const values = await dialog
      .locator(".im-preview-values strong")
      .allTextContents();
    expect(values.every((value) => value !== "—")).toBe(true);
  });
  test("时段价位：5 分钟周期可勾选并保存，日线周期整组禁用", async ({ page }) => {
    const dialog = await mount(page, { levels: true });
    await dialog.getByRole("tab", { name: "时段价位" }).click();
    const group = dialog.getByRole("group", { name: "时段价位" });
    const priorHigh = group.getByRole("checkbox", { name: "前日高" });
    await expect(priorHigh).toBeEnabled();
    await priorHigh.check();
    await group.getByRole("checkbox", { name: "VWAP（K 线推算）" }).check();
    await chooseSelect(group.getByRole("combobox", { name: "开盘区间" }), "30");
    const saved = await page.evaluate(() => JSON.parse(localStorage.getItem("ab-session-levels")));
    expect(saved).toMatchObject({ priorHigh: true, vwap: true, priorLow: false, orMinutes: 30 });
    await page.evaluate(() => window.__setInterval("1d"));
    await expect(priorHigh).toBeDisabled();
    await expect(group.getByRole("status")).toContainText("1 小时");
    await expect(priorHigh).toBeChecked();
    await page.evaluate(() => window.__setInterval("15m"));
    await expect(priorHigh).toBeEnabled();
  });
  test("自定义公式支持名称和副图，无效或恶意表达式仅显示错误而不执行", async ({
    page,
  }) => {
    const dialog = await mount(page);
    await dialog
      .getByRole("button", { name: "添加 自定义公式", exact: true })
      .click();
    await dialog.getByLabel("名称", { exact: true }).fill("双均线差");
    await dialog
      .getByLabel("公式", { exact: true })
      .fill("ema(close,12)-ema(close,26)");
    await chooseSelect(
      dialog.getByRole("combobox", { name: "显示位置" }),
      "separate",
    );
    await expect(dialog.locator(".im-preview-values strong")).not.toHaveText(
      "—",
    );
    await page.evaluate(() => (window.__formulaExecuted = false));
    await dialog
      .getByLabel("公式", { exact: true })
      .fill("window.__formulaExecuted=true");
    await expect(dialog.getByRole("alert")).toBeVisible();
    expect(await page.evaluate(() => window.__formulaExecuted)).toBe(false);
    await dialog.getByLabel("公式", { exact: true }).fill("close * 2");
    await expect(dialog.getByRole("alert")).toHaveCount(0);
    await expect(dialog.locator(".im-preview-values strong")).toHaveText("362");
    expect((await page.evaluate(() => window.__indicators[1])).pane).toBe(
      "separate",
    );
  });
  test("数值输入保留输入中的草稿，只在失焦时按范围修正", async ({ page }) => {
    const dialog = await mount(page);
    await dialog.getByRole("button", { name: "添加 布林带", exact: true }).click();
    const multiplier = dialog.getByLabel("标准差倍数", { exact: true });
    await multiplier.fill("");
    await multiplier.pressSequentially("0");
    await expect(multiplier).toHaveValue("0");
    await multiplier.pressSequentially(".5");
    await expect(multiplier).toHaveValue("0.5");
    expect((await page.evaluate(() => window.__indicators[1])).params.multiplier).toBe(0.5);
    await multiplier.fill("0");
    await expect(multiplier).toHaveValue("0");
    await multiplier.blur();
    await expect(multiplier).toHaveValue("0.1");
    expect((await page.evaluate(() => window.__indicators[1])).params.multiplier).toBe(0.1);
    await multiplier.fill("99");
    await multiplier.blur();
    await expect(multiplier).toHaveValue("10");
  });
  test("图例线名按界面语言显示", async ({ page }) => {
    const dialog = await mount(page, { lang: "en" });
    await dialog.getByRole("button", { name: "Add Bollinger bands", exact: true }).click();
    await expect(dialog.locator(".im-preview-values small")).toHaveText(["Upper band", "Middle band", "Lower band"]);
  });
  test("公式错误按界面语言显示，不泄露内部代码", async ({ page }) => {
    const dialog = await mount(page, { lang: "en" });
    await dialog.getByRole("button", { name: "Add Custom formula", exact: true }).click();
    await dialog.getByLabel("Formula", { exact: true }).fill("foo(close)");
    await expect(dialog.getByRole("alert")).toHaveText("The formula uses an unsupported name");
    await dialog.getByLabel("Formula", { exact: true }).fill("sma(close,0)");
    await expect(dialog.getByRole("alert")).toHaveText("The period must be an integer from 1 to 500");
  });
  test("中文公式错误文案保持不变", async ({ page }) => {
    const dialog = await mount(page);
    await dialog.getByRole("button", { name: "添加 自定义公式", exact: true }).click();
    await dialog.getByLabel("公式", { exact: true }).fill("foo(close)");
    await expect(dialog.getByRole("alert")).toHaveText("公式中有不支持的函数或变量");
  });
  test("隐藏、删除和12项上限都修改实际受控指标列表", async ({ page }) => {
    const dialog = await mount(page, { count: 12 });
    await expect(
      dialog.getByRole("button", { name: "添加 简单移动平均", exact: true }),
    ).toBeDisabled();
    await expect(dialog.getByRole("status")).toHaveText("最多添加 12 个指标");
    await dialog.getByRole("tab", { name: "已添加 12" }).click();
    await dialog
      .getByRole("button", { name: "隐藏 指数移动平均", exact: true })
      .first()
      .click();
    expect((await page.evaluate(() => window.__indicators))[0].enabled).toBe(
      false,
    );
    await dialog
      .getByRole("button", { name: "删除 指数移动平均", exact: true })
      .first()
      .click();
    await expect(dialog.locator(".im-active-item")).toHaveCount(11);
    await dialog.getByRole("tab", { name: "指标库", exact: true }).click();
    await expect(
      dialog.getByRole("button", { name: "添加 简单移动平均", exact: true }),
    ).toBeEnabled();
  });
  test("Escape先关闭来源菜单再关闭dialog并恢复触发按钮焦点", async ({
    page,
  }) => {
    const dialog = await mount(page);
    await dialog.getByRole("tab", { name: "已添加 1" }).click();
    const source = dialog.getByRole("combobox", { name: "价格来源" });
    await source.click();
    await expect(dialog.getByRole("listbox")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("listbox")).toHaveCount(0);
    await expect(dialog).toBeVisible();
    await expect(source).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).not.toBeVisible();
    await expect(page.getByRole("button", { name: /^指标/ })).toBeFocused();
  });
  test("320px深色长配置保持内部滚动，缺少K线不伪造预览", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const dialog = await mount(page, { emptyBars: true });
    await page.evaluate(
      () => (document.documentElement.dataset.theme = "dark"),
    );
    await dialog
      .getByRole("button", { name: "添加 自定义公式", exact: true })
      .click();
    await expect(dialog).toContainText("加载 K 线后显示计算结果");
    const done = dialog.getByRole("button", { name: "完成", exact: true });
    await done.scrollIntoViewIfNeeded();
    await expect(done).toBeInViewport();
    expect(
      await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
    ).toBe(true);
    const bounds = await dialog.boundingBox();
    // Narrow screens show the shared Dialog as a full-width bottom sheet.
    expect(bounds.x).toBeGreaterThanOrEqual(0);
    expect(bounds.x + bounds.width).toBeLessThanOrEqual(320);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
    await page.screenshot({
      path: "/tmp/kairo-indicators-dark320.png",
      animations: "disabled",
    });
    await done.click();
    await expect(dialog).not.toBeVisible();
  });
});

test.describe("指标列表密度", () => {
  test("指标库行高不超过 48px，1440x900 下八项无需滚动", async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const dialog = await mount(page);
    const rows = dialog.locator(".im-catalog-item");
    await expect(rows).toHaveCount(8);
    for (const row of await rows.all()) {
      expect((await row.boundingBox()).height).toBeLessThanOrEqual(48);
      await expect(row).toBeInViewport({ ratio: 1 });
    }
    expect(await dialog.locator(".im-library").evaluate((el) => el.scrollHeight <= el.clientHeight)).toBe(true);
    expect(await dialog.locator(".ui-dialog-body").evaluate((el) => el.scrollHeight <= el.clientHeight)).toBe(true);
    expect((await dialog.boundingBox()).height).toBeLessThan(500);
  });
});

test.describe("指标窗格高度", () => {
  const PANE_KEY = "kairo-chart-pane-heights-v1";
  async function desk(page) {
    await mockPreviewAccount(page);
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.addInitScript(() => {
      localStorage.setItem("ab-theme", "light");
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-symbol", "NVDA");
      localStorage.setItem("ab-exchange", "NASDAQ");
      localStorage.setItem("ab-interval-v2","5m");
      localStorage.setItem("kairo-chart-indicators-v1", JSON.stringify([
        { id: "rsi-test", kind: "rsi", enabled: true, color: "#8d55dd", params: { period: 14 } },
        { id: "macd-test", kind: "macd", enabled: true, color: "#5588dd", params: { fast: 12, slow: 26, signal: 9 } },
      ]));
    });
    await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: { error: "Mock only" } }));
    await page.route(/\/api\/bars(?:\?|$)/, (route) =>
      route.fulfill({ json: { bars: Array.from({ length: 80 }, (_, index) => ({
        time: new Date(Date.parse("2026-10-12T13:30:00Z") + index * 300000).toISOString(),
        open: 200 + index, high: 201 + index, low: 199 + index, close: 200.5 + index, volume: 10000 + index * 100,
      })) } }),
    );
    await page.goto(`${BASE}/desk`);
    const bypass = page.locator("button.login-bypass");
    await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    await expect(page.locator(".studio-indicator-pane")).toHaveCount(2);
    await page.locator('[data-indicator-kind="rsi"]').scrollIntoViewIfNeeded();
    const rsi = page.locator('[data-indicator-kind="rsi"]');
    return {
      sep: rsi.getByRole("separator"),
      canvas: rsi.locator(".studio-indicator-canvas"),
      main: page.locator("#chart"),
    };
  }
  const height = async (locator) => Math.round((await locator.boundingBox()).height);
  async function drag(page, sep, dy) {
    const box = await sep.boundingBox();
    const x = box.x + box.width / 2, y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x, y + dy / 2, { steps: 4 });
    await page.mouse.move(x, y + dy, { steps: 4 });
    await page.mouse.up();
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  }

  test("动效样式加载失败时仍可通过点击和键盘切换指标管理标签", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.route("**/kit/0.1.0/motion.css", (route) => route.abort());
    const errors = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await desk(page);
    await page.getByRole("button", { name: /^指标/ }).click();
    const dialog = page.getByRole("dialog", { name: "技术指标" });
    const library = dialog.getByRole("tab", { name: "指标库" });
    const added = dialog.getByRole("tab", { name: "已添加 2" });
    await expect(library).toHaveAttribute("aria-selected", "true");
    expect(await library.evaluate((tab) => getComputedStyle(tab).getPropertyValue("--mk-dur-3"))).toBe("");

    await added.click();
    await expect(added).toHaveAttribute("aria-selected", "true");
    await expect(dialog.getByRole("tabpanel", { name: "已添加 2" })).toBeVisible();

    await added.press("ArrowLeft");
    await expect(library).toBeFocused();
    await expect(library).toHaveAttribute("aria-selected", "true");
    await expect(dialog.getByRole("tabpanel", { name: "指标库" })).toBeVisible();
    expect(errors).toEqual([]);
  });

  test("拖动分隔条改变窗格高度，主图补差，64 与 160 上下限生效", async ({ page }) => {
    const { sep, canvas, main } = await desk(page);
    await expect(sep).toHaveAttribute("aria-orientation", "horizontal");
    await expect(sep).toHaveAttribute("aria-valuemin", "64");
    expect((await sep.boundingBox()).height).toBeGreaterThanOrEqual(8);
    const pane0 = await height(canvas), main0 = await height(main);
    expect(pane0).toBe(170);
    await drag(page, sep, -60);
    expect(Math.abs((await height(canvas)) - (pane0 + 60))).toBeLessThanOrEqual(1);
    expect(Math.abs((await height(main)) - (main0 - 60))).toBeLessThanOrEqual(1);
    await expect(sep).toHaveAttribute("aria-valuenow", String(await height(canvas)));
    await drag(page, sep, -2000);
    expect(await height(main)).toBeGreaterThanOrEqual(160);
    expect(await height(main)).toBeLessThanOrEqual(161);
    await drag(page, sep, 2000);
    expect(await height(canvas)).toBe(64);
    await expect(sep).toHaveAttribute("aria-valuenow", "64");
    // Time scales stay aligned: the candle chart and the pane share the same plot width.
    expect(Math.abs((await main.boundingBox()).width - (await canvas.boundingBox()).width)).toBeLessThanOrEqual(1);
  });

  test("方向键每次调整 16px，双击恢复默认，刷新后恢复保存的高度", async ({ page }) => {
    const { sep, canvas } = await desk(page);
    await sep.focus();
    await page.keyboard.press("ArrowUp");
    await expect(sep).toHaveAttribute("aria-valuenow", "186");
    await page.keyboard.press("ArrowDown");
    await page.keyboard.press("ArrowDown");
    await expect(sep).toHaveAttribute("aria-valuenow", "154");
    expect(await height(canvas)).toBe(154);
    await page.reload();
    await expect(page.locator(".studio-indicator-pane")).toHaveCount(2);
    const reloaded = page.locator('[data-indicator-kind="rsi"]');
    await expect(reloaded.locator(".studio-indicator-canvas")).toHaveJSProperty("offsetHeight", 154);
    await expect(reloaded.getByRole("separator")).toHaveAttribute("aria-valuenow", "154");
    await reloaded.getByRole("separator").dblclick();
    await expect(reloaded.locator(".studio-indicator-canvas")).toHaveJSProperty("offsetHeight", 170);
    expect(await page.evaluate((key) => JSON.parse(localStorage.getItem(key) || "{}")["rsi-test"], PANE_KEY)).toBeUndefined();
  });
});

