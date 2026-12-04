const { test, expect } = require("@playwright/test");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";

const now = Date.now();
const sources = [
  { id: "spark-intraday", group: "market", label: "日内走势", labelEn: "Intraday sparklines", sourceUrl: "https://finance.yahoo.com/", cadenceSeconds: 150, updatedAt: new Date(now - 2 * 60000).toISOString(), stale: false, enabled: true },
  { id: "quote", group: "market", label: "报价", labelEn: "Quotes", sourceUrl: "https://finance.yahoo.com/", cadenceSeconds: 43200, updatedAt: new Date(now - 3 * 3600000).toISOString(), stale: false, enabled: true },
  { id: "news", group: "news", label: "新闻快讯", labelEn: "News", sourceUrl: "https://finnhub.io/", cadenceSeconds: 43200, updatedAt: null, stale: false, enabled: false },
  { id: "official-cot", group: "official", label: "期货持仓报告", labelEn: "Futures positioning report", sourceUrl: "https://publicreporting.cftc.gov/resource/6dca-aqww.json", cadenceSeconds: 43200, updatedAt: new Date(now - 30 * 3600000).toISOString(), stale: true, enabled: true },
  { id: "congress", group: "disclosures", label: "国会交易", labelEn: "Congress trades", sourceUrl: "https://www.quiverquant.com/congresstrading/", cadenceSeconds: 43200, updatedAt: new Date(now - 5 * 3600000).toISOString(), stale: false, enabled: true },
  { id: "kalshi-fed", group: "agents", label: "联储决议预测", labelEn: "Fed decision odds", sourceUrl: "https://kalshi.com/markets/kxfeddecision", cadenceSeconds: 43200, updatedAt: new Date(now - 60 * 60000).toISOString(), stale: false, enabled: true },
];

async function openDataSources(page) {
  await page.goto(BASE);
  const bypass = page.locator("button.login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.locator(".workspace-shell")).toBeVisible();
  const trigger = page.getByRole("button", { name: /^(设置|Settings)$/, exact: true });
  if (!(await trigger.isVisible())) await page.locator(".workspace-tabbar").getByRole("button", { name: /^(更多|More)$/ }).click();
  await trigger.click();
  const dialog = page.getByRole("dialog", { name: /^(设置|Settings)$/ });
  await expect(dialog).toBeVisible();
  await dialog.locator(".settings-navigation").getByRole("button", { name: "数据状态", exact: true }).click();
  await expect(dialog.getByRole("heading", { name: "数据状态", exact: true })).toBeVisible();
  return dialog;
}

test.describe("数据状态设置", () => {
  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-theme", "light");
    });
    await page.route("**/*", (route) =>
      new URL(route.request().url()).origin === new URL(BASE).origin ? route.continue() : route.abort(),
    );
    await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: { error: "测试未配置此接口。" } }));
    await page.route("**/api/research/capabilities*", (route) =>
      route.fulfill({ json: { configured: false, agents: [], connections: [], checkedAt: "2026-10-17T12:00:00Z" } }),
    );
    await page.route("**/api/data-sources*", (route) => route.fulfill({ json: { sources } }));
  });

  for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
    test(`${viewport.width}px 行情与披露分组显示刷新频率和更新时间`, async ({ page }) => {
      await page.setViewportSize(viewport);
      const dialog = await openDataSources(page);
      const market = dialog.locator('[data-group="market"]');
      await expect(market.getByRole("heading", { name: "行情", exact: true })).toBeVisible();
      const intraday = market.locator('[data-source-id="spark-intraday"]');
      await expect(intraday).toContainText("每 2.5 分钟");
      await expect(intraday.locator("time")).toHaveText("2 分钟前");
      await expect(dialog.locator(".settings-sources").getByRole("link")).toHaveCount(0);
      await expect(dialog.locator(".settings-sources")).not.toContainText(/Yahoo|Finnhub|CFTC|Quiver|Kalshi/i);
      await expect(dialog.getByRole("columnheader", { name: "来源", exact: true })).toHaveCount(0);
      await expect(market.locator('[data-source-id="quote"]').locator("time")).toHaveText("3 小时前");
      await expect(market.locator('[data-source-id="quote"]')).toContainText("每 12 小时");

      const disclosures = dialog.locator('[data-group="disclosures"]');
      await expect(disclosures.getByRole("heading", { name: "披露", exact: true })).toBeVisible();
      const congress = disclosures.locator('[data-source-id="congress"]');
      await expect(congress).toContainText("每 12 小时");
      await expect(congress.locator("time")).toHaveText("5 小时前");

      await expect(dialog.locator('[data-source-id="official-cot"]')).toContainText("已过期");
      await expect(dialog.locator('[data-source-id="news"]')).toContainText("未启用");
      await expect(dialog.locator(".settings-sources-group > h3 + p")).toHaveCount(0);

      const geometry = await page.evaluate(() => {
        const body = document.querySelector(".settings-content-body");
        return { viewport: innerWidth, document: document.documentElement.scrollWidth, bodyClient: body.clientWidth, bodyScroll: body.scrollWidth };
      });
      expect(geometry.document).toBeLessThanOrEqual(geometry.viewport);
      expect(geometry.bodyScroll).toBeLessThanOrEqual(geometry.bodyClient);
    });
  }

  test("接口失败时显示错误并可重试", async ({ page }) => {
    let healthy = false;
    await page.route("**/api/data-sources*", (route) =>
      healthy ? route.fulfill({ json: { sources } }) : route.fulfill({ status: 503, json: { error: "unavailable" } }),
    );
    const dialog = await openDataSources(page);
    await expect(dialog.getByRole("alert")).toContainText("暂时无法读取数据状态");
    healthy = true;
    await dialog.getByRole("button", { name: "重试", exact: true }).click();
    await expect(dialog.locator('[data-source-id="congress"]')).toBeVisible();
  });
});
