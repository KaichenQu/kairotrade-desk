const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";

const macro = {
  status: "ready",
  asOf: "2026-09",
  fetchedAt: "2026-10-16T12:00:00Z",
  cached: true,
  stale: false,
  source: { id: "bls", label: "BLS", url: "https://www.bls.gov/cpi/" },
  items: [
    { id: "cpi-yoy", value: 3.1, unit: "%", period: "2026-09", status: "ready", tone: "bearish" },
    { id: "core-cpi-yoy", value: 2.9, unit: "%", period: "2026-09", status: "ready", tone: "neutral" },
    { id: "unemployment", value: 4.1, unit: "%", period: "2026-09", status: "ready" },
    { id: "payrolls", value: 18.5, unit: "万人", period: "2026-09", status: "ready", tone: "bullish" },
    { id: "wages-yoy", value: 3.8, unit: "%", period: "2026-09", status: "ready", tone: "neutral" },
    { id: "ppi-yoy", value: 2.2, unit: "%", period: "2026-09", status: "ready", tone: "bogus" },
  ],
};

async function open(page, { colors, theme }) {
  await page.addInitScript(
    ([colors, theme]) => {
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-theme-v2", theme);
      localStorage.setItem("ab-market-colors", colors);
    },
    [colors, theme],
  );
  await page
    .context()
    .route("**/*", (route) =>
      new URL(route.request().url()).origin === new URL(BASE).origin
        ? route.continue()
        : route.abort(),
    );
  await mockAccount(page, { signedIn: false });
  await page.route("**/api/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/macro") return route.fulfill({ json: macro });
    return route.fulfill({
      json: { status: "unavailable", sectors: [], articles: [], quotes: {} },
    });
  });
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(BASE + "/");
  await expect(page.locator("html")).toHaveAttribute("data-market-colors", colors);
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
}

// Resolves a CSS color expression the same way the page does.
const resolve = (page, expression) =>
  page.evaluate((expression) => {
    const probe = document.createElement("span");
    probe.style.color = expression;
    document.body.append(probe);
    const color = getComputedStyle(probe).color;
    probe.remove();
    return color;
  }, expression);
const colorOf = (locator) => locator.evaluate((node) => getComputedStyle(node).color);

for (const theme of ["light", "dark"]) {
  for (const [colors, upToken, downToken] of [
    ["us", "--market-green", "--market-red"],
    ["cn", "--market-red", "--market-green"],
  ]) {
    test(`宏观利好用涨色、利空用跌色（${colors === "cn" ? "红涨绿跌" : "绿涨红跌"}，${theme}）`, async ({ page }) => {
      await open(page, { colors, theme });
      const value = (name) => page.getByRole("article", { name, exact: true }).locator(".om-value");
      await expect(value("非农新增")).toContainText("+18.5");
      const up = await resolve(page, "var(--up)");
      const down = await resolve(page, "var(--dn)");
      expect(up).toBe(await resolve(page, `var(${upToken})`));
      expect(down).toBe(await resolve(page, `var(${downToken})`));
      expect(up).not.toBe(down);
      expect(await colorOf(value("非农新增"))).toBe(up);
      expect(await colorOf(value("CPI 同比"))).toBe(down);
      // Neutral, unjudged and unknown tones keep the plain value color.
      const plain = await colorOf(value("失业率"));
      expect([up, down]).not.toContain(plain);
      for (const name of ["核心 CPI 同比", "时薪同比", "PPI 同比"]) expect(await colorOf(value(name))).toBe(plain);
      // No visible caption or legend: the tone is only in the color and in screen-reader text.
      const visible = await page.locator(".official-macro").evaluate((root) => {
        const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
        let text = "";
        while (walker.nextNode()) if (!walker.currentNode.parentElement.closest(".ui-visually-hidden")) text += walker.currentNode.data;
        return text;
      });
      expect(visible).not.toMatch(/利好|利空/);
      await expect(value("非农新增").locator(".ui-visually-hidden")).toHaveText("利好");
      await expect(value("CPI 同比").locator(".ui-visually-hidden")).toHaveText("利空");
      if (process.env.KAIRO_SHOT_DIR && colors === "cn")
        await page.locator(".official-macro").screenshot({ path: `${process.env.KAIRO_SHOT_DIR}/macro-1440-${theme}.png`, animations: "disabled" });
    });
  }
}
