const { mockAccount } = require("./helpers/account");
const { test, expect } = require("@playwright/test");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
async function open(page, path = "/research") {
  await page.goto(BASE + path);
  const bypass = page.locator("button.login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator(".workspace-shell")).toBeVisible();
}
async function settings(page) {
  const entry = page.locator(".workspace-settings-entry");
  if (!(await entry.isVisible()))
    await page.locator(".workspace-tabbar").getByRole("button", { name: "更多", exact: true }).click();
  await entry.click();
  return page.getByRole("dialog", { name: "设置", exact: true });
}
async function openMenu(page, control) {
  await control.click();
  await expect
    .poll(() =>
      page.evaluate(() => document.activeElement?.getAttribute("role")),
    )
    .toBe("option");
}
async function harness(page, kind = "select") {
  await open(page);
  await page.evaluate(async (kind) => {
    const react = await import("/node_modules/.vite/deps/react.js");
    const dom = await import("/node_modules/.vite/deps/react-dom_client.js");
    const h = react.createElement || react.default.createElement,
      createRoot = dom.createRoot || dom.default.createRoot;
    const { Select, SelectOption } = await import(
      "/src/components/ui/Select.tsx"
    );
    const host = document.createElement("div");
    host.id = "select-harness";
    host.style.cssText =
      "position:fixed;inset:20px;z-index:2000;padding:20px;background:var(--panel);overflow:auto;border-radius:20px";
    document.body.append(host);
    if (kind === "journal") {
      const { default: Journal } = await import(
        "/src/components/JournalPage.tsx"
      );
      createRoot(host).render(h(Journal, { lang: "zh", authenticated: true }));
      return;
    }
    const form = h(
      "form",
      {
        id: "select-form",
        onSubmit: (event) => {
          event.preventDefault();
          window.__selectData = Object.fromEntries(
            new FormData(event.currentTarget),
          );
        },
      },
      h("button", { type: "submit" }, "提交表单"),
    );
    createRoot(host).render(
      h(
        react.Fragment || react.default.Fragment,
        null,
        form,
        h("label", { htmlFor: "required-select" }, "选择项目"),
        h(
          Select,
          {
            id: "required-select",
            name: "project",
            form: "select-form",
            required: true,
            placeholder: "请选择",
          },
          Array.from({ length: 45 }, (_, i) =>
            h(
              SelectOption,
              { key: i, value: `value-${i}`, disabled: i === 2 },
              i === 44 ? "Zebra 最后项目" : `项目 ${i}`,
            ),
          ),
        ),
        h(
          Select,
          {
            "aria-label": "停用选择",
            disabled: true,
            name: "disabled",
            form: "select-form",
            defaultValue: "blocked",
          },
          h(SelectOption, { value: "blocked" }, "不能操作"),
        ),
        h("button", { type: "button" }, "后续操作"),
      ),
    );
  }, kind);
}
test.describe("共享应用内选择菜单", () => {
  test.beforeEach(async ({ page }) => {
    await mockAccount(page);
    await page.addInitScript(() => {
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-theme", "light");
      localStorage.setItem("ab-engine", "false");
    });
    await page
      .context()
      .route("**/*", (route) =>
        new URL(route.request().url()).origin === new URL(BASE).origin
          ? route.continue()
          : route.abort(),
      );
    await page.route("**/api/**", (route) =>
      route.fulfill({ status: 503, json: { error: "本地隔离测试" } }),
    );
    await page.route("**/api/journal*", (route) =>
      route.fulfill({
        json: {
          entries: [
            {
              id: "j1",
              symbol: "NVDA",
              entry_type: "review",
              note: "研究复盘",
              created_at: "2026-10-16T10:00:00Z",
            },
            {
              id: "j2",
              symbol: "MES",
              entry_type: "observation",
              note: "区间观察",
              created_at: "2026-10-16T10:00:00Z",
            },
          ],
        },
      }),
    );
    await page.route("**/api/notes?*", (route) =>
      route.fulfill({ json: { notes: [] } }),
    );
  });
  test("券商菜单鼠标选择与44px触摸目标，深色320px没有原生弹窗或溢出", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    await open(page, "/connections");
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    const control = page.getByRole("combobox", {
      name: "授权服务",
      exact: true,
    });
    expect((await control.boundingBox()).height).toBeGreaterThanOrEqual(44);
    await control.click();
    const menu = page.getByRole("listbox");
    await expect(menu).toBeVisible();
    const rect = await menu.boundingBox();
    expect(rect.x).toBeGreaterThanOrEqual(0);
    expect(rect.x + rect.width).toBeLessThanOrEqual(320);
    await page
      .getByRole("option", { name: "Plaid Investments", exact: true })
      .click();
    await expect(control).toContainText("Plaid Investments");
    await expect(control).toBeFocused();
    await page
      .getByRole("button", { name: "切换深色模式", exact: true })
      .click();
    await control.click();
    await expect(menu).toBeVisible();
    expect(
      await menu.evaluate((el) => getComputedStyle(el).animationName),
    ).toBe("none");
    await page.screenshot({
      path: "/tmp/kairo-select-broker-dark320.png",
      animations: "disabled",
    });
    await page.keyboard.press("Escape");
    await expect(control).toBeFocused();
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
  });
  test("设置菜单Escape先关闭菜单，Tab进入下一字段，设置面板保持打开", async ({
    page,
  }) => {
    await open(page);
    const dialog = await settings(page);
    await dialog.getByRole("button", { name: "模型", exact: true }).click();
    const control = dialog.getByRole("combobox", {
      name: "服务商预设",
      exact: true,
    });
    await openMenu(page, control);
    await page.keyboard.press("End");
    await expect(page.getByRole("option").last()).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(control).toContainText("自定义");
    await expect(dialog).toBeVisible();
    await openMenu(page, control);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("listbox")).toHaveCount(0);
    await expect(dialog).toBeVisible();
    await expect(control).toBeFocused();
    await openMenu(page, control);
    await page.keyboard.press("Tab");
    await expect(
      dialog.getByRole("textbox", { name: "服务地址", exact: true }),
    ).toBeFocused();
    await expect(dialog).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
  });
  test("原生期权dialog的菜单位于顶层内部，点击不会被遮挡且Escape返回触发器", async ({
    page,
  }) => {
    await open(page, "/desk");
    await page.getByRole("button", { name: "期权推演", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "期权推演", exact: true });
    await dialog.getByRole("button", { name: "自定义", exact: true }).click();
    const control = dialog.getByRole("combobox", { name: "策略", exact: true });
    await openMenu(page, control);
    const menu = dialog.getByRole("listbox");
    await expect(menu).toBeVisible();
    expect(await menu.evaluate((el) => el.closest("dialog")?.open)).toBe(true);
    const last = page.getByRole("option", { name: "自定义组合", exact: true });
    await page.keyboard.press("End");
    await expect(last).toBeFocused();
    await expect
      .poll(() =>
        last.evaluate((el) => {
          const option = el.getBoundingClientRect();
          const menu = el.closest('[role="listbox"]').getBoundingClientRect();
          const dialog = el.closest("dialog").getBoundingClientRect();
          return {
            menuInsideDialog:
              menu.top >= dialog.top && menu.bottom <= dialog.bottom,
            optionInsideMenu:
              option.top >= menu.top && option.bottom <= menu.bottom,
            clickable: el.contains(
              document.elementFromPoint(
                option.x + option.width / 2,
                option.y + option.height / 2,
              ),
            ),
          };
        }),
      )
      .toEqual({
        menuInsideDialog: true,
        optionInsideMenu: true,
        clickable: true,
      });
    await last.click();
    await expect(control).toContainText("自定义组合");
    await control.click();
    const option = page.getByRole("option", { name: "铁鹰", exact: true });
    await option.scrollIntoViewIfNeeded();
    await expect
      .poll(() =>
        option.evaluate((el) => {
          const r = el.getBoundingClientRect();
          return el.contains(
            document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2),
          );
        }),
      )
      .toBe(true);
    await option.click();
    await expect(control).toContainText("铁鹰");
    await expect(dialog.getByRole("group", { name: /合约/ })).toHaveCount(4);
    await openMenu(page, control);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeVisible();
    await expect(control).toBeFocused();
    await page.screenshot({
      path: "/tmp/kairo-select-options.png",
      animations: "disabled",
    });
  });
  test("离场动画释放焦点和指针，快速再次打开只保留一个可操作列表", async ({ page }) => {
    await harness(page);
    const control = page.getByRole("combobox", { name: "选择项目", exact: true });
    await openMenu(page, control);
    const menu = page.getByRole("listbox");
    expect(await menu.evaluate(el => getComputedStyle(el).animationDuration)).toBe("0.2s");
    const duringExit = await menu.evaluate(el => new Promise(resolve => {
      const watch = new MutationObserver(() => {
        const copy = document.querySelector(".app-select-content[data-leaving]");
        if (!copy || el.isConnected) return;
        watch.disconnect();
        resolve({
          duration: getComputedStyle(copy).animationDuration,
          inert: copy.parentElement.inert,
          popupOpen: el.isConnected,
          outsidePointer: document.body.style.pointerEvents,
        });
      });
      watch.observe(document.body, { childList: true, subtree: true });
      el.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    }));
    expect(duringExit).toEqual({ duration: "0.12s", inert: true, popupOpen: false, outsidePointer: "" });
    await expect(control).toBeFocused();
    await control.press("Enter");
    await expect(menu).toHaveCount(1);
    await expect(page.locator(".app-select-content[data-leaving]")).toHaveCount(0);
    await expect(menu.getByRole("option").first()).toBeFocused();
    await page.mouse.click(10, 10);
    await expect(menu).toHaveCount(0);
    await expect(control).toBeFocused();
  });
  test("日志筛选使用可见菜单且Home/End/Enter改变真实过滤结果", async ({
    page,
  }) => {
    await harness(page, "journal");
    const host = page.locator("#select-harness");
    await expect(host.locator(".journal-entry")).toHaveCount(2);
    const control = host.getByRole("combobox", { name: "筛选日志类型" });
    await openMenu(page, control);
    await page.keyboard.press("End");
    await expect(page.getByRole("option").last()).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(host.locator(".journal-entry")).toHaveCount(1);
    await expect(host.locator(".journal-entry")).toContainText("NVDA");
    await openMenu(page, control);
    await page.keyboard.press("Home");
    await expect(page.getByRole("option").first()).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(host.locator(".journal-entry")).toHaveCount(2);
  });
  test("长列表有边界滚动、typeahead与停用选项，必填和form/name提交保持原生语义", async ({
    page,
  }) => {
    await harness(page);
    const host = page.locator("#select-harness"),
      control = host.getByRole("combobox", { name: "选择项目", exact: true });
    await host.getByRole("button", { name: "提交表单" }).click();
    expect(await page.evaluate(() => window.__selectData)).toBeUndefined();
    await expect(control).toHaveAttribute("aria-invalid", "true");
    await expect(control).toBeFocused();
    await expect(
      host.getByRole("combobox", { name: "停用选择" }),
    ).toBeDisabled();
    await openMenu(page, control);
    const menu = page.getByRole("listbox");
    expect((await menu.boundingBox()).height).toBeLessThanOrEqual(372);
    await page.keyboard.press("Home");
    await expect(
      page.getByRole("option", { name: "项目 0", exact: true }),
    ).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(
      page.getByRole("option", { name: "项目 1", exact: true }),
    ).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(
      page.getByRole("option", { name: "项目 3", exact: true }),
    ).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(control).toContainText("项目 3");
    await openMenu(page, control);
    await page.keyboard.press("z");
    await expect(
      page.getByRole("option", { name: "Zebra 最后项目", exact: true }),
    ).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(control).toContainText("Zebra 最后项目");
    await host.getByRole("button", { name: "提交表单" }).click();
    expect(await page.evaluate(() => window.__selectData)).toEqual({
      project: "value-44",
    });
    await openMenu(page, control);
    await page.keyboard.press("Shift+Tab");
    await expect(host.getByRole("button", { name: "提交表单" })).toBeFocused();
  });
});
