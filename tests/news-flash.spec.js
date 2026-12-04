const { test, expect } = require("@playwright/test");

const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const originalTitle = "Company revenue increases 5%";
const originalSummary = "Profit grew 5% in 2026.";
const article = {
  id: "test-news-1",
  title: "公司营收增长5%",
  description: "公司利润在2026年增长5%。",
  original_title: originalTitle,
  original_description: originalSummary,
  url: "https://example.com/news/company?ref=source",
  sources: ["Reuters"],
  published_at: new Date(Date.now() - 5 * 60 * 1000).toISOString(),
  translation_status: "translated",
  tickers: [],
};

// The heatmap view keeps the news panel at its sticky, internally scrolling height; the overview trims it per width.
async function openNews(page, english = false) {
  await page.goto(`${BASE}/?tab=sectors`);
  const bypass = page.locator("button.login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  const name = english ? "News flash" : "新闻速递";
  await expect(page.getByRole("region", { name, exact: true })).toBeVisible();
  return page.getByRole("region", { name, exact: true });
}

test.describe("中文新闻速递", () => {
  test.beforeEach(async ({ page }, testInfo) => {
    await page.addInitScript(
      (lang) => {
        localStorage.setItem("ab-theme", "light");
        localStorage.setItem("ab-lang", lang);
      },
      testInfo.title.includes("English controls") ? "en" : "zh",
    );
    await page.route("**/api/**", (route) =>
      route.fulfill({
        status: 503,
        json: { error: "Test API is not configured." },
      }),
    );
  });

  test.afterEach(async ({ page }, testInfo) => {
    const news = page.locator(".news-flash");
    await expect(news.getByText("中文译文", { exact: true })).toHaveCount(0);
    await expect(news.getByText("查看原文", { exact: true })).toHaveCount(0);
    await expect(news.locator(".news-original")).toHaveCount(0);
    // English mode reads the source headline and summary (UX-93); the Chinese UI never carries them on translated items.
    if (testInfo.title.includes("English controls")) return;
    await expect(news.locator(".news-item").getByText(originalTitle, { exact: true })).toHaveCount(0);
    await expect(news.getByText(originalSummary, { exact: true })).toHaveCount(
      0,
    );
  });

  test("忽略旧英文缓存，单次读取快照后只展示中文且不渲染原文入口或内容", async ({
    page,
  }) => {
    const mutations = [];
    page.on("request", (request) => {
      if (request.url().includes("/api/") && request.method() !== "GET")
        mutations.push(request.url());
    });
    await page.addInitScript(
      ({ originalTitle }) => {
        localStorage.setItem(
          "ab-news-cache",
          JSON.stringify([
            { title: originalTitle, url: "https://example.com/legacy" },
          ]),
        );
        localStorage.setItem("ab-news-cache-time", String(Date.now()));
      },
      { originalTitle },
    );
    let requests = 0;
    await page.route("**/api/news*", (route) => {
      requests += 1;
      return route.fulfill({
        json: {
          articles: [article],
          translationStatus: "translated",
        },
      });
    });
    const news = await openNews(page);
    await expect(news.getByText(originalTitle, { exact: true })).toBeHidden();
    await expect(
      news.getByRole("heading", { name: "公司营收增长5%" }),
    ).toBeVisible();
    await expect(news.getByText("公司利润在2026年增长5%。")).toBeHidden();
    await news
      .locator(".news-article > summary")
      .filter({ hasText: "公司营收增长5%" })
      .click();
    await expect(news.getByText("公司利润在2026年增长5%。")).toBeVisible();
    expect(requests).toBeGreaterThan(0);
    await expect(news.getByText("Reuters", { exact: true })).toHaveCount(0);
    await expect(news.locator(".news-meta")).toContainText("分钟前");
    await expect(news.locator('a[href^="http"]')).toHaveCount(0);
    await expect(news.getByText(originalSummary, { exact: true })).toBeHidden();
    await expect(news.getByText("中文译文", { exact: true })).toHaveCount(0);
    await expect(news.getByText("查看原文", { exact: true })).toHaveCount(0);
    await expect(news.getByText(originalTitle, { exact: true })).toHaveCount(0);
    await expect(news.getByText(originalSummary, { exact: true })).toHaveCount(
      0,
    );
    expect(mutations).toEqual([]);
    const cached = await page.evaluate(() =>
      JSON.parse(localStorage.getItem("ab-news-zh-v1") || "null"),
    );
    expect(cached.articles[0].translation_status).toBe("translated");
  });

  test("新闻条目的 summary 可用 Enter 和空格展开收起且标题不是外链", async ({
    page,
  }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({ json: { articles: [article], translationStatus: "translated" } }),
    );
    const news = await openNews(page);
    const summary = news.locator(".news-article > summary").first();
    const details = news.locator(".news-article").first();
    await summary.focus();
    await page.keyboard.press("Enter");
    await expect(details).toHaveAttribute("open", "");
    await expect(details.getByRole("heading")).toBeVisible();
    await expect(details.locator('a[href^="http"]')).toHaveCount(0);
    await page.keyboard.press("Space");
    await expect(details).not.toHaveAttribute("open", "");
  });

  test("股票标签跟在时间后面，链接到图表，空列表与无效代码不显示", async ({ page }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({
        json: {
          articles: [
            { ...article, tickers: ["NVDA", "BRK-B", "<b>", "nvda"] },
            { ...article, id: "no-tags", url: "https://example.com/no-tags", tickers: [] },
          ],
          translationStatus: "translated",
        },
      }),
    );
    const news = await openNews(page);
    const [tagged, plain] = [news.locator(".news-item").nth(0), news.locator(".news-item").nth(1)];
    const tags = tagged.locator(".news-meta .news-ticker");
    await expect(tags).toHaveText(["#NVDA", "#BRK-B"]);
    await expect(tagged.locator(".news-meta")).toContainText("分钟前");
    await expect(plain.locator(".news-ticker")).toHaveCount(0);
    await expect(tagged.getByRole("link", { name: "查看 NVDA 图表", exact: true })).toHaveAttribute("href", "/desk?symbol=NVDA");
    await expect(tags.nth(1)).toHaveAttribute("href", "/desk?symbol=BRK-B");
    // Focus moves from the headline to its tags, then to the next headline.
    await tagged.locator("summary").focus();
    await page.keyboard.press("Tab");
    await expect(tags.nth(0)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(tags.nth(1)).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(plain.locator("summary")).toBeFocused();
    await tags.nth(0).click();
    await expect(page).toHaveURL(/\/desk\?symbol=NVDA$/);
  });

  test("新闻加载失败以 role=alert 文本提示并可重试，5 分钟定时刷新", async ({
    page,
  }) => {
    await page.clock.install({ time: new Date() });
    let fail = true;
    let requests = 0;
    await page.route("**/api/news*", (route) => {
      requests += 1;
      return fail
        ? route.fulfill({ status: 503, json: { error: "Test API down." } })
        : route.fulfill({
            json: { articles: [article], translationStatus: "translated" },
          });
    });
    const news = await openNews(page);
    await expect(
      news.getByRole("alert").filter({ hasText: "新闻加载失败，请稍后重试。" }),
    ).toBeVisible();
    fail = false;
    await news.getByRole("button", { name: "重试", exact: true }).click();
    await expect(news.getByRole("heading", { name: article.title })).toBeVisible();
    await expect(news.getByText("新闻加载失败，请稍后重试。")).toHaveCount(0);
    const base = requests;
    await page.clock.fastForward(4 * 60 * 1000);
    expect(requests).toBe(base);
    await page.clock.fastForward(61 * 1000);
    await expect.poll(() => requests).toBe(base + 1);
  });

  test("English controls show the source headline and summary for translated articles too", async ({
    page,
  }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({
        json: { articles: [article], translationStatus: "translated" },
      }),
    );
    const news = await openNews(page, true);
    await expect(
      news.getByRole("heading", { name: originalTitle }),
    ).toBeVisible();
    await expect(news.getByText("公司营收增长5%")).toHaveCount(0);
    await expect(news.getByText(originalSummary)).toBeHidden();
    await news
      .locator(".news-article > summary")
      .filter({ hasText: originalTitle })
      .click();
    await expect(news.getByText(originalSummary)).toBeVisible();
    await expect(news.getByText("公司利润在2026年增长5%。")).toHaveCount(0);
    await expect(news.getByRole("button", { name: /Refresh/ })).toHaveCount(0);
    await expect(news.locator('a[href^="http"]')).toHaveCount(0);
    await expect(news.locator(".news-meta")).toContainText("min ago");
    await expect(news.locator("footer > span")).toHaveText("1 article");
    await expect(
      news.getByText("Updates every 5 min · Chinese news"),
    ).toHaveCount(0);
    await expect(news.getByRole("button", { name: /刷新/ })).toHaveCount(0);
  });

  test("English controls list the source headline for untranslated articles instead of Source N", async ({
    page,
  }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({
        json: {
          articles: [{ ...article, title: "中文翻译暂不可用", description: "", translation_status: "unavailable" }],
          translationStatus: "unavailable",
        },
      }),
    );
    const news = await openNews(page, true);
    await news.locator(".news-untranslated > summary", { hasText: "Untranslated news" }).filter({ has: page.locator(".ui-badge", { hasText: /^1$/ }) }).click();
    await expect(news.getByText(originalTitle, { exact: true })).toBeVisible();
    await expect(news.getByText(/^Source \d+$/)).toHaveCount(0);
  });

  test("翻译失败时保留未翻译标题且不提供手动重试", async ({
    page,
  }) => {
    const urls = [];
    await page.route("**/api/news*", (route) => {
      urls.push(route.request().url());
      return route.fulfill({
        json: {
          articles: [
            {
              ...article,
              title: "中文翻译暂不可用",
              description: "",
              translation_status: "unavailable",
            },
          ],
          translationStatus: "unavailable",
        },
      });
    });
    const news = await openNews(page);
    await expect(
      news.getByText("翻译暂不可用"),
    ).toBeVisible();
    await expect(news.getByText(originalTitle, { exact: true })).toBeHidden();
    await expect(news.getByText(originalSummary, { exact: true })).toBeHidden();
    await expect(news.locator(".news-untranslated > summary > svg")).toBeVisible();
    await news.locator(".news-untranslated > summary", { hasText: "未翻译新闻" }).filter({ has: page.locator(".ui-badge", { hasText: /^1$/ }) }).click();
    await expect(news.locator('a[href^="http"]')).toHaveCount(0);
    await expect(news.getByText(originalTitle, { exact: true })).toBeVisible();
    await expect(news.getByText(originalSummary, { exact: true })).toBeHidden();
    await expect(news.getByText(/^来源 \d+$/)).toHaveCount(0);
    await expect(news.getByRole("button", { name: /重试中文翻译/ })).toHaveCount(0);
    expect(urls.length).toBeGreaterThan(0);
    expect(urls.every(url => !new URL(url).searchParams.has("retryTranslation"))).toBe(true);
  });

  test("错误标记的英文响应仍被隐藏，手机端可阅读中文摘要且不横向溢出", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 375, height: 900 });
    await page.addInitScript(() =>
      localStorage.setItem("ab-news-zh-v1", "{broken-cache"),
    );
    await page.route("**/api/news*", (route) =>
      route.fulfill({
        json: {
          articles: [
            article,
            {
              ...article,
              id: "bad-response",
              title: "English financial markets update 中文",
              description: "Untranslated response",
              url: "https://example.com/other",
            },
          ],
          translationStatus: "translated",
        },
      }),
    );
    const news = await openNews(page);
    await expect(
      news.getByRole("heading", { name: "公司营收增长5%" }),
    ).toBeVisible();
    await expect(
      news.getByRole("heading", { name: "中文翻译暂不可用" }),
    ).toHaveCount(0);
    await expect(
      news.locator(".news-untranslated > summary", { hasText: "未翻译新闻" }).filter({ has: page.locator(".ui-badge", { hasText: /^1$/ }) }),
    ).toBeVisible();
    await expect(
      news.getByText("English financial markets update 中文", { exact: true }),
    ).toBeHidden();
    await expect(
      news.getByText("Untranslated response", { exact: true }),
    ).toBeHidden();
    await news.scrollIntoViewIfNeeded();
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBeLessThanOrEqual(376);
    await page.screenshot({
      path: "/tmp/kairo-news-chinese-mobile.png",
      fullPage: false,
      animations: "disabled",
    });
  });

  test("旧文章翻译失败时仍展示快照中已完成的中文结果", async ({
    page,
  }) => {
    let requests = 0;
    await page.route("**/api/news*", (route) =>
      { requests++; return route.fulfill({
        json: {
          articles: [
            {
              ...article,
              id: "cooldown",
              title: "中文翻译暂不可用",
              description: "",
              translation_status: "unavailable",
            },
            {
              ...article,
              id: "new-article",
              title: "新文章中文标题",
              description: "新文章的中文摘要。",
              url: "https://example.com/new",
              translation_status: "translated",
            },
          ],
          translationStatus: "unavailable",
        },
      }); },
    );
    const news = await openNews(page);
    await expect(
      news.getByRole("heading", { name: "新文章中文标题" }),
    ).toBeVisible();
    await expect(news.getByText("新文章的中文摘要。")).toBeHidden();
    await news
      .locator(".news-article > summary")
      .filter({ hasText: "新文章中文标题" })
      .click();
    await expect(news.getByText("新文章的中文摘要。")).toBeVisible();
    await expect(
      news.getByRole("heading", { name: "中文翻译暂不可用" }),
    ).toHaveCount(0);
    await expect(
      news.locator(".news-untranslated > summary", { hasText: "未翻译新闻" }).filter({ has: page.locator(".ui-badge", { hasText: /^1$/ }) }),
    ).toBeVisible();
    await expect(
      news.getByText(originalTitle, { exact: true }).first(),
    ).toBeHidden();
    expect(requests).toBeGreaterThan(0);
  });

  test("整批失败只显示一条原因，标题折叠且没有手动重试", async ({
    page,
  }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({
        json: {
          articles: Array.from({ length: 12 }, (_, index) => ({
            ...article,
            id: `unavailable-${index}`,
            title: "中文翻译暂不可用",
            description: "",
            url: `https://example.com/${index}`,
            translation_status: "unavailable",
          })),
          translationStatus: "unavailable",
          translationReason: "TRANSLATION_TIMEOUT",
          translationMessage: "中文翻译超时，请稍后重试。",
          retryAfterMs: 60000,
        },
      }),
    );
    const news = await openNews(page);
    await expect(news.getByText("中文翻译超时，请稍后重试。")).toHaveCount(1);
    await expect(news.locator(".news-feed").getByRole("heading")).toHaveCount(0);
    await expect(
      news.locator(".news-untranslated > summary", { hasText: "未翻译新闻" }).filter({ has: page.locator(".ui-badge", { hasText: /^12$/ }) }),
    ).toBeVisible();
    await expect(news.getByRole("button", { name: /重试|刷新/ })).toHaveCount(0);
    await expect(
      news.getByText(originalTitle, { exact: true }).first(),
    ).toBeHidden();
    await news.locator(".news-untranslated > summary", { hasText: "未翻译新闻" }).filter({ has: page.locator(".ui-badge", { hasText: /^12$/ }) }).click();
    await expect(news.locator('a[href^="http"]')).toHaveCount(0);
    await expect(news.getByText(originalTitle, { exact: true })).toHaveCount(12);
    await expect(news.getByText(originalTitle, { exact: true }).first()).toBeVisible();
    await expect(news.getByText(/^来源 \d+$/)).toHaveCount(0);
    await news.screenshot({
      path: "/tmp/kairo-news-failure-state.png",
      animations: "disabled",
    });
  });
  test("新闻配图使用来源图片，Logo与不安全地址不会变成头图，加载失败退回文字", async ({ page }) => {
    let newsRequests = 0;
    const imageRequests = [];
    await page.route("https://news-images.example/**", async route => {
      imageRequests.push(route.request().url());
      if (route.request().url().endsWith("broken.jpg")) return route.abort();
      return route.fulfill({ contentType: "image/png", body: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aMuoAAAAASUVORK5CYII=", "base64") });
    });
    await page.route("**/api/news*", route => {
      newsRequests++;
      return route.fulfill({ json: { articles: [
        { ...article, image_url: "https://news-images.example/lead.jpg" },
        { ...article, id: "photo", url: "https://example.com/photo", image_url: "https://news-images.example/story.jpg" },
        { ...article, id: "logo", url: "https://example.com/logo", image_url: "https://static2.finnhub.io/file/finnhub/logo/reuters_logo.jpeg" },
        { ...article, id: "unsafe", url: "https://example.com/unsafe", image_url: "javascript:alert(1)" },
        { ...article, id: "insecure", url: "https://example.com/insecure", image_url: "http://news-images.example/insecure.jpg" },
        { ...article, id: "broken", url: "https://example.com/broken", image_url: "https://news-images.example/broken.jpg" },
        { ...article, id: "publisher", url: "https://example.com/publisher", image_url: "https://data.bloomberglp.com/company/sites/2/2019/01/logobbg-wht.png" },
      ], translationStatus: "translated" } });
    });
    const news = await openNews(page);
    await expect(news.locator(".news-item")).toHaveCount(7);
    const photos = news.locator(".news-image");
    await expect(photos.first()).toHaveAttribute("src", "https://news-images.example/lead.jpg");
    await expect(photos.first()).toHaveAttribute("referrerpolicy", "no-referrer");
    await news.locator(".news-article").last().locator("summary").focus();
    await expect.poll(() => photos.count()).toBe(2);
    await expect.poll(() => photos.first().evaluate(img => img.complete && img.naturalWidth > 0)).toBe(true);
    expect(imageRequests).not.toContain("http://news-images.example/insecure.jpg");
    const calls = newsRequests;
    await page.reload();
    await expect(page.locator(".news-item")).toHaveCount(7);
    expect(newsRequests).toBe(calls);
  });

  test("部分翻译校验失败收进状态入口，仍能展开原因", async ({ page }) => {
    await page.route("**/api/news*", route => route.fulfill({ json: {
      articles: [article, { ...article, id: "failed", url: "https://example.com/failed", translation_status: "unavailable" }, { ...article, id: "running", url: "https://example.com/running", translation_status: "pending" }],
      translationStatus: "unavailable", translationMessage: "部分新闻暂无中文译文。", translationReason: "UNSUPPORTED_NUMBER", retryAfterMs: 60000,
    } }));
    const news = await openNews(page);
    await expect(news.getByRole("heading", { name: article.title })).toBeVisible();
    await expect(news.getByText("部分新闻暂无中文译文。")).toBeHidden();
    // The summary counts the same list as the 未翻译新闻 badge.
    await expect(news.locator(".news-status > summary")).toHaveText("2 条未翻译");
    await expect(news.locator(".news-untranslated .ui-badge")).toHaveText("2");
    await news.locator(".news-status > summary").click();
    await expect(news.getByText("部分新闻暂无中文译文。")).toBeVisible();
    await expect(news.getByRole("button", { name: /重试|刷新/ })).toHaveCount(0);
  });

  test("没有翻译失败时不显示未翻译入口", async ({ page }) => {
    await page.route("**/api/news*", route => route.fulfill({ json: {
      articles: [article, { ...article, id: "running", url: "https://example.com/running", translation_status: "pending" }],
      translationStatus: "unavailable",
    } }));
    const news = await openNews(page);
    await expect(news.getByRole("heading", { name: article.title })).toBeVisible();
    await expect(news.locator(".news-status")).toHaveCount(0);
  });

  for (const width of [1280, 320]) {
    test(`${width}px 长新闻列表固定高度且仅内部滚动，键盘可展开摘要`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      const articles = Array.from({ length: 30 }, (_, index) => ({
        ...article,
        id: `long-${index}`,
        title: `第${index + 1}条市场新闻：企业季度经营数据与行业变化需要持续核验来源和最新披露`,
        description:
          index === 1
            ? `第2条市场新闻：企业季度经营数据与行业变化需要持续核验来源和最新披露`
            : `第${index + 1}条的独立中文摘要。${"这是展开后可阅读的详细内容。".repeat(12)}`,
        url: `https://example.com/news/${index + 1}`,
      }));
      await page.route("**/api/news*", (route) =>
        route.fulfill({ json: { articles, translationStatus: "translated" } }),
      );
      const news = await openNews(page);
      await expect(news.locator(".news-article")).toHaveCount(30);
      const initial = await news.evaluate((element) => {
        const feed = element.querySelector(".news-feed");
        const box = element.getBoundingClientRect();
        const summaries = [
          ...element.querySelectorAll(".news-article > summary, .news-static"),
        ];
        const view = feed.getBoundingClientRect();
        return {
          height: box.height,
          scrollHeight: feed.scrollHeight,
          clientHeight: feed.clientHeight,
          overflow: getComputedStyle(feed).overflowY,
          workspaceHeight:
            document.querySelector(".workspace-content").scrollHeight,
          visible: summaries.filter((row) => {
            const r = row.getBoundingClientRect();
            return r.top < view.bottom && r.bottom > view.top;
          }).length,
        };
      });
      // Wide: the card sticks below the tape-and-bar header and ends 24px above the viewport bottom; narrow: 480px cap.
      expect(initial.height).toBe(width > 1100 ? 900 - 129 : 480);
      expect(initial.scrollHeight).toBeGreaterThan(initial.clientHeight);
      expect(initial.overflow).toBe("auto");
      expect(initial.visible).toBeGreaterThanOrEqual(3);
      expect(initial.visible).toBeLessThanOrEqual(width > 1100 ? 9 : 6);
      expect(initial.workspaceHeight).toBeLessThan(1800);
      await expect(news.locator(".news-description").first()).toBeHidden();
      const first = news.locator(".news-article > summary").first();
      await first.focus();
      await page.keyboard.press("Enter");
      await expect(news.locator(".news-description").first()).toBeVisible();
      expect(Math.round((await news.boundingBox()).height)).toBe(
        initial.height,
      );
      const second = news.locator(".news-article").nth(1);
      await expect(second.locator("summary")).toHaveCount(0);
      await expect(second.getByRole("heading")).toBeVisible();
      await expect(second.locator(".news-description")).toHaveCount(0);
      const last = news.locator(".news-article > summary").last();
      await last.focus();
      await expect(last).toBeFocused();
      expect(
        await news
          .locator(".news-feed")
          .evaluate((element) => element.scrollTop),
      ).toBeGreaterThan(0);
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
      await expect(
        news.getByText(/每 5 分钟刷新|Updates every 5 min/),
      ).toHaveCount(0);
      await news.screenshot({
        path: `/tmp/kairo-news-compact-${width}.png`,
        animations: "disabled",
      });
    });
  }

  const breaking = {
    ...article,
    id: "breaking-1",
    title: "美联储宣布维持利率不变",
    description: "声明称通胀仍高于目标。",
    original_title: "Fed holds rates steady",
    original_description: "The statement says inflation remains above target.",
    url: "https://example.com/news/fed-holds",
    published_at: new Date().toISOString(),
  };
  const sse = (...events) =>
    events.map(([event, data]) => `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`).join("");
  const streamBody = (body) => ({ status: 200, headers: { "content-type": "text/event-stream" }, body });

  test("实时推送的新快讯插到列表顶部并带「新」标记，断开后重连", async ({ page }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({ json: { articles: [article], translationStatus: "translated" } }),
    );
    let streams = 0;
    await page.route("**/api/news/stream", (route) => {
      streams += 1;
      return route.fulfill(streamBody(streams === 1
        ? sse(["snapshot", { articles: [article], translationStatus: "translated" }], ["news", { articles: [breaking] }])
        : sse(["snapshot", { articles: [breaking, article], translationStatus: "translated" }])));
    });
    const news = await openNews(page);
    const first = news.locator(".news-item").first();
    await expect(first.getByRole("heading", { name: breaking.title })).toBeVisible();
    await expect(first.locator(".news-new-mark")).toHaveText("新");
    await expect(news.locator(".news-item").nth(1).getByRole("heading", { name: article.title })).toBeVisible();
    await expect(news.locator(".news-item.is-new")).toHaveCount(1);
    await expect(first.locator("time")).toHaveText(/^\d\d:\d\d$/);
    await expect(first.locator(".news-meta")).toContainText("刚刚");
    await expect.poll(() => streams).toBeGreaterThan(1);
    await expect(news.locator(".news-item")).toHaveCount(2);
    if (process.env.NEWS_FEED_SHOT) await news.screenshot({ path: process.env.NEWS_FEED_SHOT });
  });

  test("已向下滚动时新快讯先显示提示，点击后插到顶部", async ({ page }) => {
    const articles = Array.from({ length: 30 }, (_, index) => ({
      ...article,
      id: `long-${index}`,
      title: `第${index + 1}条市场新闻：企业季度经营数据与行业变化`,
      url: `https://example.com/news/${index + 1}`,
    }));
    await page.route("**/api/news*", (route) =>
      route.fulfill({ json: { articles, translationStatus: "translated" } }),
    );
    let release;
    const scrolled = new Promise((resolve) => { release = resolve; });
    let streams = 0;
    await page.route("**/api/news/stream", async (route) => {
      streams += 1;
      if (streams === 1)
        return route.fulfill(streamBody(sse(["snapshot", { articles, translationStatus: "translated" }])));
      await scrolled;
      return route.fulfill(streamBody(sse(["snapshot", { articles, translationStatus: "translated" }], ["news", { articles: [breaking] }])));
    });
    const news = await openNews(page);
    await expect(news.locator(".news-article")).toHaveCount(30);
    const feed = news.locator(".news-feed");
    await feed.evaluate((element) => { element.scrollTop = 400; });
    release();
    const pill = news.getByRole("button", { name: "1 条新快讯" });
    await expect(pill).toBeVisible();
    await expect(news.locator(".news-item").first().getByRole("heading", { name: breaking.title })).toHaveCount(0);
    expect(await feed.evaluate((element) => element.scrollTop)).toBe(400);
    await pill.click();
    await expect(news.locator(".news-item").first().getByRole("heading", { name: breaking.title })).toBeVisible();
    await expect(news.locator(".news-item").first()).toBeFocused();
    await expect.poll(() => feed.evaluate((element) => element.scrollTop)).toBe(0);
    await expect(pill).toHaveCount(0);
  });

  test("手机概览整页滚动时新快讯也先显示提示，点击后回到列表顶部", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const articles = Array.from({ length: 12 }, (_, index) => ({
      ...article,
      id: `phone-${index}`,
      title: `第${index + 1}条市场新闻：企业季度经营数据与行业变化`,
      url: `https://example.com/news/${index + 1}`,
    }));
    await page.route("**/api/news*", (route) =>
      route.fulfill({ json: { articles, translationStatus: "translated" } }),
    );
    let release;
    const scrolled = new Promise((resolve) => { release = resolve; });
    let streams = 0;
    await page.route("**/api/news/stream", async (route) => {
      streams += 1;
      if (streams === 1)
        return route.fulfill(streamBody(sse(["snapshot", { articles, translationStatus: "translated" }])));
      await scrolled;
      return route.fulfill(streamBody(sse(["snapshot", { articles, translationStatus: "translated" }], ["news", { articles: [breaking] }])));
    });
    await page.goto(`${BASE}/`);
    const bypass = page.locator("button.login-bypass");
    await expect(page.locator(".market-home").or(bypass)).toBeVisible();
    if (await bypass.isVisible()) await bypass.click();
    const news = page.getByRole("region", { name: "新闻速递", exact: true });
    await expect(news.locator(".news-item:visible")).toHaveCount(6);
    expect(await news.locator(".news-feed").evaluate((el) => el.scrollHeight <= el.clientHeight + 1)).toBe(true);
    // Expand the feed so the page can scroll past its top before new stories arrive.
    await page.locator(".mh-news").getByRole("button", { name: "更多", exact: true }).click();
    await expect(news.locator(".news-item:visible")).toHaveCount(12);
    await news.locator(".news-item").nth(4).evaluate((element) => element.scrollIntoView({ block: "start" }));
    await expect.poll(() => news.locator(".news-feed").evaluate((el) => el.getBoundingClientRect().top)).toBeLessThan(-8);
    expect(await news.locator(".news-feed").evaluate((el) => el.scrollTop)).toBe(0);
    release();
    const pill = news.getByRole("button", { name: "1 条新快讯" });
    await expect(pill).toBeVisible();
    // The pill sticks under the whole header (bar and tape), never behind it.
    const header = await page.locator(".workspace-header").boundingBox();
    expect((await pill.boundingBox()).y).toBeGreaterThanOrEqual(header.y + header.height - 0.5);
    await expect(news.getByRole("heading", { name: breaking.title })).toHaveCount(0);
    await pill.click();
    await expect(news.locator(".news-item").first().getByRole("heading", { name: breaking.title })).toBeVisible();
    await expect(pill).toHaveCount(0);
  });

  test("流里的 stale 标记在标题旁显示截至时间，news 事件恢复后消失，status 事件再次出现", async ({ page }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({ json: { articles: [article], translationStatus: "translated" } }),
    );
    // Each reconnect waits for its gate, so the test sees one event at a time.
    const gates = [];
    const opens = [0, 1].map(() => new Promise((resolve) => gates.push(resolve)));
    const frames = [
      sse(["snapshot", { articles: [article], translationStatus: "translated", stale: true }]),
      sse(["news", { articles: [breaking], stale: false }]),
      sse(["status", { stale: true }]),
    ];
    let streams = 0;
    await page.route("**/api/news/stream", async (route) => {
      const index = streams++;
      if (index > 0) await opens[Math.min(index, 2) - 1];
      return route.fulfill(streamBody(frames[Math.min(index, 2)]));
    });
    const news = await openNews(page);
    const asOf = news.locator(".news-as-of");
    await expect(asOf).toHaveText(/^截至 \d{2}:\d{2}ET$/);
    await expect(news.locator(".news-status")).toHaveCount(0);
    await expect(news).not.toContainText("缓存快照");
    gates[0]();
    await expect(news.locator(".news-item").first().getByRole("heading", { name: breaking.title })).toBeVisible();
    await expect(asOf).toHaveCount(0);
    gates[1]();
    await expect(asOf).toHaveText(/^截至 \d{2}:\d{2}ET$/);
    await expect(news).not.toContainText("来源未更新");
  });

  test("新闻准备中先显示加载，重试用完显示暂无新闻并可重试，读取失败才是 alert", async ({ page }) => {
    await page.clock.install();
    let mode = "pending";
    await page.route("**/api/news*", (route) =>
      route.fulfill(mode === "pending"
        ? { status: 503, json: { code: "SNAPSHOT_PENDING", retryAfterSeconds: 2 } }
        : { status: 500, json: { error: "down" } }),
    );
    const news = await openNews(page);
    const line = news.locator(".ui-state-line");
    await expect(line).toHaveText("正在加载市场新闻…");
    await expect(line).toHaveClass(/ui-state-loading/);
    await expect(news.getByRole("alert")).toHaveCount(0);
    await expect(news.getByRole("button", { name: "重试", exact: true })).toHaveCount(0);
    await page.clock.fastForward(2000);
    await expect(line).toContainText("暂无新闻");
    await expect(line).not.toContainText("正在加载");
    await expect(line).toHaveClass(/ui-state-empty/);
    await expect(news.getByRole("alert")).toHaveCount(0);
    mode = "failed";
    await news.getByRole("button", { name: "重试", exact: true }).click();
    await expect(news.getByRole("alert")).toContainText("新闻加载失败");
  });

  test("后台标签页关闭实时连接，回到前台再连接", async ({ page }) => {
    await page.route("**/api/news*", (route) =>
      route.fulfill({ json: { articles: [article], translationStatus: "translated" } }),
    );
    let streams = 0;
    await page.route("**/api/news/stream", (route) => {
      streams += 1;
      return route.fulfill(streamBody(sse(["snapshot", { articles: [article], translationStatus: "translated" }])));
    });
    await openNews(page);
    await expect.poll(() => streams).toBeGreaterThan(0);
    const setHidden = (hidden) => page.evaluate((value) => {
      Object.defineProperty(document, "hidden", { configurable: true, get: () => value });
      document.dispatchEvent(new Event("visibilitychange"));
    }, hidden);
    await setHidden(true);
    const hiddenAt = streams;
    await page.waitForTimeout(2500);
    expect(streams).toBe(hiddenAt);
    await setHidden(false);
    await expect.poll(() => streams).toBeGreaterThan(hiddenAt);
  });
});
