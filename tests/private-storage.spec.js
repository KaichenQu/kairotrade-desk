const { test, expect } = require("@playwright/test");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const HISTORY = "kairo-research-history-v1";
const TASKS = "kairo-research-tasks-v1";
const LLM = "ab-llm-custom";
const tasks = (id) => [
  {
    id,
    name: `${id} 私有任务`,
    question: `研究 ${id} 的测试问题`,
    symbol: "NVDA",
    agent: "market",
  },
];
const history = (id) => [
  {
    id,
    question: `${id} 私有研究`,
    answer: `${id} 测试答案`,
    agent: "market",
    sources: [],
    createdAt: "2026-10-17T20:00:00Z",
  },
];
async function mock(page, configured = true) {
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
      json: { error: "Private storage fixture only" },
    }),
  );
  await page.route("**/src/lib/supabase.ts*", (route) =>
    route.fulfill({
      contentType: "application/javascript",
      body: configured
        ? `
    let session={access_token:'test-token-A',user:{id:'A',email:'A@example.test'}};
    const callbacks=new Set();
    window.__authSwitch=id=>{session=id?{access_token:'test-token-'+id,user:{id,email:id+'@example.test'}}:null;for(const callback of callbacks)callback(session?'SIGNED_IN':'SIGNED_OUT',session)};
    export const supabaseEnabled=true;
    export const supabase={auth:{
      getSession:async()=>({data:{session}}),
      onAuthStateChange:callback=>{callbacks.add(callback);return{data:{subscription:{unsubscribe:()=>callbacks.delete(callback)}}}},
      getUser:async()=>({data:{user:session?.user||null}}),
      signOut:async()=>{window.__authSwitch(null);return{error:null}},
    },from:()=>({select:()=>({eq:()=>({maybeSingle:async()=>({data:{use_trade_notes:false},error:null})})})})};
  `
        : "export const supabase=null; export const supabaseEnabled=false;",
    }),
  );
  await page.addInitScript(
    ({ HISTORY, TASKS, LLM, histories, taskRows }) => {
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-theme", "light");
      if (!sessionStorage.getItem("private-fixture-seeded")) {
        sessionStorage.setItem("private-fixture-seeded", "true");
        sessionStorage.setItem("kairo-private-owner", "user-A");
        sessionStorage.setItem(
          `${LLM}:user-A`,
          JSON.stringify({
            baseUrl: "https://model.test.invalid",
            model: "test-model",
            apiKey: "fake-key-for-browser-test",
          }),
        );
        localStorage.setItem(
          LLM,
          JSON.stringify({
            baseUrl: "https://legacy.test.invalid",
            model: "legacy",
            apiKey: "fake-legacy-test",
          }),
        );
        for (const id of ["A", "B"]) {
          localStorage.setItem(
            `${HISTORY}:user-${id}`,
            JSON.stringify(histories[id]),
          );
          localStorage.setItem(
            `${TASKS}:user-${id}`,
            JSON.stringify(taskRows[id]),
          );
        }
        localStorage.setItem(HISTORY, JSON.stringify(histories.legacy));
        localStorage.setItem(TASKS, JSON.stringify(taskRows.legacy));
      }
    },
    {
      HISTORY,
      TASKS,
      LLM,
      histories: {
        A: history("A"),
        B: history("B"),
        legacy: history("legacy"),
      },
      taskRows: { A: tasks("A"), B: tasks("B"), legacy: tasks("legacy") },
    },
  );
}
async function llmModel(page) {
  return page.evaluate(async () => {
    const api = await import("/src/lib/api.ts");
    return api.loadLlmSettings().model;
  });
}
test.describe("账户私有浏览器存储", () => {
  test("实际App账户切换重挂研究记录，旧模型密钥清除但原记录保留", async ({
    page,
  }) => {
    await mock(page);
    await page.goto(`${BASE}/research`);
    await expect(
      page.getByRole("button", { name: /A 私有研究/ }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: /B 私有研究/ }),
    ).toHaveCount(0);
    expect(await llmModel(page)).toBe("test-model");
    await page.evaluate(() => window.__authSwitch("B"));
    await expect(
      page.getByRole("button", { name: /B 私有研究/ }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: /A 私有研究/ }),
    ).toHaveCount(0);
    await expect(page.locator(".workspace-shell")).toHaveCount(1);
    expect(await llmModel(page)).toBe("");
    expect(
      await page.evaluate(() => sessionStorage.getItem("kairo-private-owner")),
    ).toBe("user-B");
    const research = await page.evaluate(async () => {
      const research = await import("/src/lib/research.ts");
      return research.loadResearchHistory().map((row) => row.question);
    });
    expect(research).toEqual(["B 私有研究"]);
    expect(
      await page.evaluate(
        (key) => JSON.parse(localStorage.getItem(key))[0].name,
        `${TASKS}:user-A`,
      ),
    ).toBe("A 私有任务");
    expect(
      await page.evaluate(
        (key) => JSON.parse(localStorage.getItem(key))[0].question,
        `${HISTORY}:user-A`,
      ),
    ).toBe("A 私有研究");
    await page.evaluate(() => window.__authSwitch(null));
    await expect(page.locator(".workspace-shell")).toBeVisible();
    await expect(page.getByRole("heading", { name: "研究", exact: true })).toBeVisible();
    expect(
      await page.evaluate(() => sessionStorage.getItem("kairo-private-owner")),
    ).toBe("signed-out");
    await expect(
      page.getByRole("button", { name: /B 私有研究/ }),
    ).toHaveCount(0);
  });
  test("账户切换时进行中的热力图和新闻请求被中止，旧账户的迟到数据不会进入新账户", async ({
    page,
  }) => {
    await mock(page);
    const sector = (changePct) => ({ id: "technology", label: "科技", labelEn: "Technology", ticker: "XLK", price: 100, previousClose: 100, changePct, asOf: "2026-10-16T20:00:00Z", currency: "USD", status: "ready", delayed: true, provenance: { id: "yahoo", label: "Yahoo Finance" } });
    const heatmap = (changePct) => ({ market: "us", currency: "USD", timezone: "America/New_York", session: "regular", universe: "us-sector-etfs", metric: "regular_market_change_pct", status: "ready", checkedAt: "2026-10-17T22:20:34Z", fetchedAt: "2026-10-17T22:20:34Z", cached: false, stale: false, coverage: { available: 1, total: 11 }, sectors: [sector(changePct)] });
    const news = (title) => ({ articles: [{ id: title, title, description: `${title}摘要`, url: "https://example.com/news", sources: ["Reuters"], published_at: new Date().toISOString(), translation_status: "translated" }], translationStatus: "translated" });
    const held = [];
    const aborted = [];
    page.on("requestfailed", (request) => aborted.push(new URL(request.url()).pathname));
    const answer = (route, key, a, b) => {
      if (route.request().headers().authorization === "Bearer test-token-A") {
        held.push({ route, body: a });
        return;
      }
      return route.fulfill({ json: b });
    };
    await page.route("**/api/market-heatmap?**", (route) => answer(route, "heatmap", heatmap(1), heatmap(2)));
    await page.route("**/api/news", (route) => answer(route, "news", news("A 新闻"), news("B 新闻")));
    // The heatmap is the ?tab=sectors view of the markets home.
    await page.goto(`${BASE}/?tab=sectors`);
    await expect.poll(() => new Set(held.map(({ route }) => new URL(route.request().url()).pathname)).size).toBe(2);
    await page.evaluate(() => window.__authSwitch("B"));
    await expect(page.locator('[data-ticker="XLK"] strong')).toHaveText("+2.00%");
    await expect(page.locator(".news-flash")).toContainText("B 新闻");
    // The remounted shell's old requests were aborted, not left to answer later.
    await expect.poll(() => aborted.filter((path) => /\/api\/(news|market-heatmap)$/.test(path)).length).toBeGreaterThanOrEqual(2);
    for (const { route, body } of held) await route.fulfill({ json: body }).catch(() => {});
    await page.waitForTimeout(300);
    await expect(page.locator('[data-ticker="XLK"] strong')).toHaveText("+2.00%");
    await expect(page.locator(".news-flash")).toContainText("B 新闻");
    await expect(page.locator(".news-flash")).not.toContainText("A 新闻");
  });
  test("账户切换时进行中的K线请求被中止，新账户的交易台不显示旧账户迟到的K线", async ({
    page,
  }) => {
    await mock(page);
    await page.addInitScript(() => {
      localStorage.setItem("ab-engine", "false");
      localStorage.setItem("ab-symbol", "NVDA");
      localStorage.setItem("ab-exchange", "NASDAQ");
      localStorage.setItem("ab-interval-v2","1d");
    });
    const bars = {
      bars: Array.from({ length: 40 }, (_, i) => ({ time: new Date(Date.UTC(2026, 7, 1 + i)).toISOString(), open: 100 + i, high: 103 + i, low: 99 + i, close: 102 + i, volume: 10000 + i * 100 })),
      source: "Yahoo", delayed: true, asOf: "2026-09-09T00:00:00Z",
    };
    const held = [];
    const pending = [];
    const aborted = [];
    page.on("requestfailed", (request) => aborted.push(new URL(request.url()).pathname));
    // Only the first owner's requests are collected and released late; the second owner's stay pending.
    await page.route("**/api/bars?*", (route) => {
      (route.request().headers().authorization === "Bearer test-token-A" ? held : pending).push(route);
    });
    await page.goto(`${BASE}/desk`);
    // The desk loads its chart on open, so the first owner's request is already in flight.
    await expect.poll(() => held.length).toBeGreaterThanOrEqual(1);
    const requested = held.length;
    await page.evaluate(() => window.__authSwitch("B"));
    await expect.poll(() => aborted.filter((path) => path === "/api/bars").length).toBeGreaterThanOrEqual(requested);
    for (const route of held) await route.fulfill({ json: bars }).catch(() => {});
    await page.waitForTimeout(300);
    await expect(page.locator(".chart-studio")).toBeVisible();
    await expect(page.locator(".studio-chart-footer")).toContainText("尚未加载");
    for (const route of pending) await route.abort().catch(() => {});
  });
  test("同一账户刷新保留会话模型配置，不重新采用旧全局存储", async ({
    page,
  }) => {
    await mock(page);
    await page.goto(`${BASE}/research`);
    await expect(
      page.getByRole("button", { name: /A 私有研究/ }),
    ).toBeVisible();
    expect(await llmModel(page)).toBe("test-model");
    await page.reload();
    await expect(
      page.getByRole("button", { name: /A 私有研究/ }),
    ).toBeVisible();
    expect(await llmModel(page)).toBe("test-model");
    expect(await page.evaluate((key) => localStorage.getItem(key), LLM)).toBe(
      null,
    );
    await expect(
      page.getByRole("button", { name: /legacy 私有研究/ }),
    ).toHaveCount(0);
  });
  test("无认证配置的开发预览显式切回preview，不继承上个账户或旧全局记录", async ({
    page,
  }) => {
    await mock(page, false);
    await page.goto(`${BASE}/research`);
    await expect(
      page.getByRole("heading", { name: "研究", exact: true }),
    ).toBeVisible();
    expect(
      await page.evaluate(() => sessionStorage.getItem("kairo-private-owner")),
    ).toBe("preview");
    for (const id of ["A", "B", "legacy"])
      await expect(
        page.getByRole("button", { name: new RegExp(`${id} 私有研究`) }),
      ).toHaveCount(0);
    const values = await page.evaluate(async () => {
      const research = await import("/src/lib/research.ts");
      const api = await import("/src/lib/api.ts");
      return {
        history: research.loadResearchHistory(),
        model: api.loadLlmSettings().model,
      };
    });
    expect(values).toEqual({ history: [], model: "" });
  });
});
