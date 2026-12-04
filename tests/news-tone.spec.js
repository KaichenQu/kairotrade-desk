const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";

const at = new Date(Date.now() - 5 * 60 * 1000).toISOString();
const article = (id, title, extra) => ({
  id,
  title,
  description: "",
  original_title: `Original ${id}`,
  url: `https://example.com/news/${id}`,
  published_at: at,
  translation_status: "translated",
  tickers: [],
  ...extra,
});
const news = {
  translationStatus: "translated",
  articles: [
    article("up", "英伟达营收超出预期", { tickers: ["NVDA"], tone: "bullish", subject: "NVDA" }),
    article("down", "美股三大指数集体下跌", { tone: "bearish", subject: "market" }),
    article("flat", "油价小幅波动", { tone: "neutral", subject: "market" }),
    article("bogus", "公司召开年度股东大会", { tone: "moon", subject: "market" }),
  ],
};

async function open(page, { colors, theme, width = 1440, payload = news }) {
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
    if (url.pathname === "/api/news") return route.fulfill({ json: payload });
    if (url.pathname === "/api/news/stream") return route.fulfill({ status: 503, json: {} });
    return route.fulfill({
      json: { status: "unavailable", sectors: [], articles: [], quotes: {} },
    });
  });
  await page.setViewportSize({ width, height: 900 });
  await page.goto(BASE + "/");
  await expect(page.locator("html")).toHaveAttribute("data-market-colors", colors);
  await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
  return page.getByRole("region", { name: "新闻速递", exact: true });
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
    test(`新闻利好用涨色、利空用跌色（${colors === "cn" ? "红涨绿跌" : "绿涨红跌"}，${theme}）`, async ({ page }) => {
      const region = await open(page, { colors, theme });
      const item = (title) => region.locator(".news-item").filter({ hasText: title });
      const tag = (title) => item(title).locator(".news-tone");
      await expect(tag("英伟达营收超出预期")).toHaveText("利好 NVDA");
      await expect(tag("美股三大指数集体下跌")).toHaveText("利空 大盘");
      // The tag sits before the headline text.
      await expect(item("英伟达营收超出预期").getByRole("heading")).toHaveText("利好 NVDA英伟达营收超出预期");
      const up = await resolve(page, "var(--up)");
      const down = await resolve(page, "var(--dn)");
      expect(up).toBe(await resolve(page, `var(${upToken})`));
      expect(down).toBe(await resolve(page, `var(${downToken})`));
      expect(up).not.toBe(down);
      expect(await colorOf(tag("英伟达营收超出预期"))).toBe(up);
      expect(await colorOf(tag("美股三大指数集体下跌"))).toBe(down);
      // Neutral and unknown tones carry no tag.
      await expect(item("油价小幅波动")).toBeVisible();
      await expect(tag("油价小幅波动")).toHaveCount(0);
      await expect(tag("公司召开年度股东大会")).toHaveCount(0);
      await expect(region.locator(".news-tone")).toHaveCount(2);
      if (process.env.KAIRO_SHOT_DIR && colors === "cn")
        await region.screenshot({ path: `${process.env.KAIRO_SHOT_DIR}/news-1440-${theme}.png`, animations: "disabled" });
    });
  }
}

test("390 宽度下标签和标题同行显示且不撑出横向滚动", async ({ page }) => {
  const region = await open(page, { colors: "cn", theme: "light", width: 390 });
  const tag = region.locator(".news-item").filter({ hasText: "英伟达营收超出预期" }).locator(".news-tone");
  await expect(tag).toBeVisible();
  const box = await tag.boundingBox();
  expect(box.height).toBeLessThan(24);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});

test("识别出标的的新闻可跳转到工作台，大盘标签不含链接", async ({ page }) => {
  const region = await open(page, {
    colors: "cn",
    theme: "light",
    payload: {
      translationStatus: "translated",
      articles: [
        article("bp", "英国石油上调股息", { tone: "bullish", subject: "BP" }),
        article("mkt", "美股三大指数集体下跌", { tone: "bearish", subject: "market" }),
        article("flat", "苹果发布新品", { tone: "neutral", subject: "market", tickers: ["AAPL"] }),
      ],
    },
  });
  const item = (title) => region.locator(".news-item").filter({ hasText: title });
  const chip = item("英国石油上调股息").locator("a.news-tone");
  await expect(chip).toHaveAttribute("href", "/desk?symbol=BP");
  // The subject is missing from tickers, so the meta row still links it.
  await expect(item("英国石油上调股息").locator(".news-meta a.news-ticker")).toHaveAttribute("href", "/desk?symbol=BP");
  await expect(item("美股三大指数集体下跌").locator(".news-tone")).toHaveText("利空 大盘");
  await expect(item("美股三大指数集体下跌").locator("summary a")).toHaveCount(0);
  await expect(item("苹果发布新品").locator("a.news-ticker")).toHaveAttribute("href", "/desk?symbol=AAPL");
  // Clicking the chip navigates without toggling the article.
  await chip.click();
  await expect(page).toHaveURL(/\/desk\?symbol=BP$/);
});
