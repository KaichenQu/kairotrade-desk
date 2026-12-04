const { test, expect } = require("@playwright/test");
const http = require("node:http");
const fs = require("node:fs");
const path = require("node:path");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
let server,
  origin,
  forced = {},
  reads = [],
  pending = [];
const json = (res, data) => {
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(data));
};
test.beforeAll(async () => {
  server = http.createServer((req, res) => {
    res.setHeader("Access-Control-Allow-Origin", new URL(BASE).origin);
    res.setHeader("Access-Control-Allow-Credentials", "true");
    res.setHeader(
      "Access-Control-Allow-Headers",
      "Authorization,Content-Type,Accept",
    );
    res.setHeader("Access-Control-Allow-Methods", "GET,POST,DELETE,OPTIONS");
    res.setHeader("Access-Control-Expose-Headers", "X-Request-Id");
    if (req.method === "OPTIONS") {
      res.statusCode = 204;
      res.end();
      return;
    }
    const url = new URL(req.url, "http://local");
    let bytes = 0;
    req.on("data", (chunk) => (bytes += chunk.length));
    req.on("end", () => {
      reads.push({
        path: url.pathname,
        method: req.method,
        authorization: req.headers.authorization,
        cookie: req.headers.cookie,
        bytes,
        query: Object.fromEntries(url.searchParams),
      });
      const failure = forced[url.pathname];
      if (failure) {
        res.setHeader("X-Request-Id", "fixture-request-7");
        res.writeHead(failure.status || 200, { "Content-Type": failure.type || "application/json" });
        if (failure.hang) return pending.push({ res, closed: false });
        res.write(failure.body || "");
        if (failure.hold) return pending.push({ res, closed: false });
        return res.end();
      }
      if (url.pathname === "/api/config")
        return json(res, {
          auth: {
            configured: false,
            url: null,
            publishableKey: null,
            providers: { google: false, apple: false, email: false },
            reason: "missing_configuration",
          },
        });
      if (
        url.pathname === "/api/chat" ||
        url.pathname === "/api/research/run"
      ) {
        res.writeHead(200, {
          "Content-Type": "text/event-stream",
          "Cache-Control": "no-store",
        });
        res.write('data: {"text":"第一段"}\n\n');
        const entry = { res, closed: false };
        res.on("close", () => (entry.closed = true));
        pending.push(entry);
        return;
      }
      if (url.pathname === "/api/live/ticket")
        return json(res, { ticket: "fixture-ticket-1", expires_in: 30 });
      if (url.pathname === "/api/live") {
        res.writeHead(200, {
          "Content-Type": "text/event-stream",
          "Cache-Control": "no-store",
        });
        res.write('event: bar\ndata: {"price":123}\n\n');
        res.on("close", () => res.end());
        return;
      }
      if (url.pathname === "/api/market-heatmap")
        return json(res, { market: "us", sectors: [], status: "ready" });
      if (url.pathname === "/api/connections/providers")
        return json(res, { providers: [], storage: "process-memory" });
      if (url.pathname === "/api/research/capabilities")
        return json(res, {
          configured: false,
          provider: null,
          model: null,
          agents: [],
          connections: [],
        });
      return json(res, {
        bars: [],
        articles: [],
        rows: [],
        notes: [],
        imported: [],
        skipped: [],
        errors: [],
        charged: 0,
        quotes: {},
        balance: 0,
        enabled: false,
        freeDeepseekRemaining: 0,
      });
    });
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  origin = `http://127.0.0.1:${server.address().port}`;
});
test.afterAll(async () => {
  server.closeAllConnections();
  await new Promise((resolve) => server.close(resolve));
});
test.beforeEach(() => {
  reads = [];
  pending = [];
  forced = {};
});
async function open(page, apiOrigin = origin) {
  await page.addInitScript(() => {
    localStorage.setItem("ab-lang", "zh");
    localStorage.setItem("ab-theme", "light");
  });
  await page.route("**/src/lib/apiOrigin.ts*", async (route) => {
    const response = await route.fetch();
    const source = await response.text();
    if (!/const configuredApiBase = [\s\S]*?;/.test(source) || !/const accessToken = .*;/.test(source))
      throw new Error("API origin build fixture point missing");
    // The bearer comes from window.__accessToken here; where the real one comes from is covered by tests/unit/api-json.test.js.
    return route.fulfill({
      contentType: "application/javascript",
      body: source
        .replace(
          /const configuredApiBase = [\s\S]*?;/,
          `const configuredApiBase = ${JSON.stringify(apiOrigin)};`,
        )
        .replace(
          /const accessToken = .*;/,
          "const accessToken = async () => { window.__tokenReads = (window.__tokenReads || 0) + 1; return window.__accessToken; };",
        ),
    });
  });
  await page.context().route("**/*", (route) => {
    const url = new URL(route.request().url());
    if (url.origin === new URL(BASE).origin || url.origin === origin)
      return route.continue();
    return route.abort("blockedbyclient");
  });
  await page.route(`${BASE}/api/**`, (route) =>
    route.fulfill({
      status: 503,
      json: { error: "No frontend API proxy in fixture" },
    }),
  );
  await page.goto(`${BASE}/login`);
  await expect(
    page.getByRole("heading", { name: "登录工作台", exact: true }),
  ).toBeVisible();
  await page.evaluate(async () => {
    const { setAccountAccess } = await import("/src/lib/accountAccess.ts");
    window.__accessToken = "owned-api-test-token";
    setAccountAccess(true);
  });
  // An account starts the credits poll at once; let that first read land so tests see only their own calls.
  if (apiOrigin === origin)
    await expect.poll(() => reads.some((row) => row.path === "/api/credits")).toBe(true);
}
test.describe("独立API传输", () => {
  test("所有调用模块使用同一API源，公开配置不发送token，连接保留跨域凭据", async ({
    page,
  }) => {
    await open(page);
    await page
      .context()
      .addCookies([
        {
          name: "connection-fixture",
          value: "owned-test-cookie",
          url: origin,
          sameSite: "Lax",
        },
      ]);
    const result = await page.evaluate(async () => {
      window.__accessToken = "owned-api-test-token";
      const api = await import("/src/lib/api.ts");
      const research = await import("/src/lib/research.ts");
      const connections = await import("/src/lib/connections.ts");
      const disclosures = await import("/src/lib/disclosures.ts");
      const pa = await import("/src/lib/priceAction.ts");
      const heatmap = await import("/src/lib/marketHeatmap.ts");
      const boundary = await import("/src/lib/apiOrigin.ts");
      await Promise.all([
        api.fetchBars("NVDA", "NASDAQ", "1d", 20),
        api.fetchNews(),
        api.fetchQuoteSnapshot(["NVDA"]),
        api.fetchSparkSnapshot(["NVDA"]),
        research.fetchResearchCapabilities(),
        connections.fetchConnectionProviders(),
        disclosures.fetchDisclosures(
          "congress",
          "NVDA",
          new AbortController().signal,
        ),
        pa.evaluatePriceAction([], "NVDA", "1d", new AbortController().signal),
        heatmap.fetchMarketHeatmap("us", new AbortController().signal),
      ]);
      return boundary.apiURL("/api/bars?symbol=NVDA");
    });
    expect(result).toBe(`${origin}/api/bars?symbol=NVDA`);
    const paths = reads.map((row) => row.path);
    for (const item of [
      "/api/config",
      "/api/bars",
      "/api/research/capabilities",
      "/api/connections/providers",
      "/api/disclosures",
      "/api/price-action/evaluate",
      "/api/market-heatmap",
    ])
      expect(paths).toContain(item);
    expect(
      reads.find((row) => row.path === "/api/config").authorization,
    ).toBeUndefined();
    expect(
      reads.find((row) => row.path === "/api/config").cookie,
    ).toBeUndefined();
    for (const row of reads.filter((row) => row.path !== "/api/config"))
      expect(row.authorization).toBe("Bearer owned-api-test-token");
    expect(
      reads.find((row) => row.path === "/api/connections/providers").cookie,
    ).toContain("connection-fixture=owned-test-cookie");
    expect(
      reads.find((row) => row.path === "/api/bars").cookie,
    ).toBeUndefined();
  });
  test("实际跨域SSE分段到达且支持中止，不经过前端代理", async ({ page }) => {
    await open(page);
    await page.evaluate(async () => {
      window.__accessToken = "owned-stream-token";
      const api = await import("/src/lib/api.ts");
      window.__streamText = "";
      window.__streamDone = false;
      window.__streamAbort = new AbortController();
      window.__streamPromise = api
        .streamChatAPI(
          {
            messages: [{ role: "user", content: "fixture" }],
            model: "kairo-low",
          },
          (text) => (window.__streamText += text),
          window.__streamAbort.signal,
        )
        .then(() => (window.__streamDone = true))
        .catch((error) => (window.__streamError = error.name));
    });
    await expect
      .poll(() => page.evaluate(() => window.__streamText))
      .toBe("第一段");
    expect(await page.evaluate(() => window.__streamDone)).toBe(false);
    expect(pending).toHaveLength(1);
    pending[0].res.end('data: {"text":"第二段"}\n\ndata: [DONE]\n\n');
    await expect
      .poll(() => page.evaluate(() => window.__streamDone))
      .toBe(true);
    expect(await page.evaluate(() => window.__streamText)).toBe("第一段第二段");
    await page.evaluate(async () => {
      const api = await import("/src/lib/api.ts");
      window.__streamText = "";
      window.__streamAbort = new AbortController();
      window.__streamPromise = api
        .streamChatAPI(
          { messages: [], model: "kairo-low" },
          (text) => (window.__streamText += text),
          window.__streamAbort.signal,
        )
        .catch((error) => (window.__streamError = error.name));
    });
    await expect
      .poll(() => page.evaluate(() => window.__streamText))
      .toBe("第一段");
    await page.evaluate(() => window.__streamAbort.abort());
    await expect
      .poll(() => page.evaluate(() => window.__streamError))
      .toBe("AbortError");
    await expect.poll(() => pending[1].closed).toBe(true);
    expect(reads.filter((row) => row.path === "/api/chat")).toHaveLength(2);
  });
  test("HTML 502 在跨域下显示服务无法连接和错误编号，不出现 JSON 解析错误", async ({ page }) => {
    await open(page);
    forced["/api/news"] = { status: 502, type: "text/html", body: "<html>Bad Gateway</html>" };
    const failure = await page.evaluate(async () => {
      const api = await import("/src/lib/api.ts");
      return api.fetchNews().then(() => null, (error) => ({ name: error.name, message: error.message, status: error.status, requestId: error.requestId }));
    });
    expect(failure).toEqual({ name: "ApiError", message: "服务暂时无法连接", status: 502, requestId: "fixture-request-7" });
  });
  test("挂起的请求在 20 秒后以超时错误结束，调用方中止仍是 AbortError", async ({ page }) => {
    await open(page);
    await page.clock.install();
    forced["/api/news"] = { hang: true };
    forced["/api/bars"] = { hang: true };
    await page.evaluate(async () => {
      const api = await import("/src/lib/api.ts");
      window.__outcome = null;
      api.fetchNews().then(() => (window.__outcome = "ok"), (error) => (window.__outcome = { name: error.name, message: error.message }));
      window.__abortController = new AbortController();
      api.fetchBars("NVDA", "NASDAQ", "1d", 20, window.__abortController.signal).catch((error) => (window.__aborted = error.name));
    });
    await expect.poll(() => reads.filter((row) => ["/api/news", "/api/bars"].includes(row.path)).length).toBe(2);
    await page.clock.fastForward(19000);
    expect(await page.evaluate(() => window.__outcome)).toBe(null);
    await page.evaluate(() => window.__abortController.abort());
    await expect.poll(() => page.evaluate(() => window.__aborted)).toBe("AbortError");
    await page.clock.fastForward(1500);
    await expect.poll(() => page.evaluate(() => window.__outcome)).toEqual({ name: "ApiTimeoutError", message: "服务暂时无法连接" });
  });
  test("401 让外壳请求登录，错误文案为会话失效", async ({ page }) => {
    await open(page);
    forced["/api/credits"] = { status: 401, body: '{"error":"unauthorized"}' };
    const result = await page.evaluate(async () => {
      const api = await import("/src/lib/api.ts");
      let signIn = 0;
      window.addEventListener("kairo:sign-in-required", () => signIn++);
      const credits = await api.fetchCredits().then(() => null, (error) => error.message);
      return { credits, signIn };
    });
    expect(result).toEqual({ credits: "登录已失效，请重新登录后继续。", signIn: 1 });
  });
  test("聊天流缺少 DONE 或静默超过 45 秒都以中断结束", async ({ page }) => {
    await open(page);
    await page.clock.install();
    forced["/api/chat"] = { body: 'data: {"text":"半截"}\n\n' };
    const result = await page.evaluate(async () => {
      window.__accessToken = "owned-stream-token";
      const api = await import("/src/lib/api.ts");
      let text = "";
      const stream = await api.streamChatAPI({ messages: [], model: "kairo-low" }, (chunk) => (text += chunk)).then(() => null, (error) => error.name);
      return { text, stream };
    });
    expect(result).toEqual({ text: "半截", stream: "StreamInterruptedError" });
    forced["/api/chat"] = { body: 'data: {"text":"保活"}\n\n', hold: true };
    await page.evaluate(async () => {
      const api = await import("/src/lib/api.ts");
      window.__idle = null;
      api.streamChatAPI({ messages: [], model: "kairo-low" }, (chunk) => (window.__idleText = chunk)).then(() => (window.__idle = "done"), (error) => (window.__idle = error.name));
    });
    // The server counts the request before its frame reaches the page; the idle timer restarts only once the frame is read.
    await expect.poll(() => page.evaluate(() => window.__idleText)).toBe("保活");
    await page.clock.fastForward(30000);
    expect(await page.evaluate(() => window.__idle)).toBe(null);
    await page.clock.fastForward(16000);
    await expect.poll(() => page.evaluate(() => window.__idle)).toBe("StreamInterruptedError");
  });
  test("超过4.5MiB的图像请求直接到API，EventSource只带一次性ticket而不带access token", async ({
    page,
  }) => {
    await open(page);
    await page.evaluate(async () => {
      window.__accessToken = "owned-upload-token";
      const api = await import("/src/lib/api.ts");
      window.__uploadText = "";
      window.__uploadPromise = api.streamChatAPI(
        {
          messages: [
            {
              role: "user",
              content: [
                {
                  type: "image",
                  source: {
                    type: "base64",
                    media_type: "image/png",
                    data: "A".repeat(6 * 1024 * 1024),
                  },
                },
              ],
            },
          ],
          model: "kairo-low",
        },
        (text) => (window.__uploadText += text),
      );
    });
    await expect
      .poll(() => page.evaluate(() => window.__uploadText))
      .toBe("第一段");
    const upload = reads.find((row) => row.path === "/api/chat");
    expect(upload.bytes).toBeGreaterThan(4.5 * 1024 * 1024);
    expect(upload.authorization).toBe("Bearer owned-upload-token");
    pending[0].res.end("data: [DONE]\n\n");
    const tick = await page.evaluate(async () => {
      const api = await import("/src/lib/api.ts");
      return new Promise((resolve, reject) => {
        api.createLiveEventSource("NVDA", "NASDAQ", "5m").then((source) => {
          source.addEventListener("bar", (event) => {
            source.close();
            resolve(JSON.parse(event.data));
          });
          source.onerror = () => {
            source.close();
            reject(new Error("Live fixture failed"));
          };
        }, reject);
      });
    });
    expect(tick).toEqual({ price: 123 });
    const ticketCall = reads.find((row) => row.path === "/api/live/ticket");
    expect(ticketCall.method).toBe("POST");
    expect(ticketCall.authorization).toBe("Bearer owned-upload-token");
    const live = reads.find((row) => row.path === "/api/live");
    expect(live.query.ticket).toBe("fixture-ticket-1");
    expect(live.query.token).toBeUndefined();
    expect(live.authorization).toBeUndefined();
    for (const row of reads) expect(row.query.token).toBeUndefined();
  });
  test("withProvider 统一聊天和研究的请求体：自带 API 带完整 llm，网站模型省略 provider，配置不完整时拒绝", async ({ page }) => {
    await open(page);
    const result = await page.evaluate(async () => {
      const { withProvider, saveLlmSettings } = await import("/src/lib/api.ts");
      const server = withProvider({ question: "q" }, "server");
      const codex = withProvider({ question: "q" }, "local-browser");
      let incomplete = "";
      try { withProvider({ question: "q" }, "byok"); } catch (error) { incomplete = error.message; }
      saveLlmSettings({ baseUrl: "https://llm.example/v1", apiKey: "k", model: "m" });
      const byok = withProvider({ question: "q" }, "byok");
      return { server, codex, incomplete, byok };
    });
    expect(result.server).toEqual({ question: "q", lang: "zh" });
    expect(result.codex).toEqual({ question: "q", lang: "zh", provider: "local-browser" });
    expect(result.incomplete).toBe("请先在设置中填写完整的自带 API 配置。");
    expect(result.byok).toEqual({ question: "q", lang: "zh", provider: "byok", llm: { baseUrl: "https://llm.example/v1", apiKey: "k", model: "m" } });
  });
  test("恶意路径和非安全API源在读取token前被拒绝", async ({ page }) => {
    await open(page, "https://user:password@api.invalid");
    const result = await page.evaluate(async () => {
      const boundary = await import("/src/lib/apiOrigin.ts");
      window.__tokenReads = 0;
      const errors = [];
      for (const target of [
        "https://elsewhere.invalid/api/notes",
        "//elsewhere.invalid/api/notes",
        "/api/../private",
        "/api/%2e%2e/private",
        "/api/config#token",
        "/api/config",
      ]) {
        try {
          await boundary.fetchWithAuth(target);
        } catch (error) {
          errors.push(error.message);
        }
      }
      return { tokenReads: window.__tokenReads, errors };
    });
    expect(result.tokenReads).toBe(0);
    expect(result.errors).toHaveLength(6);
    expect(reads).toEqual([]);
  });
  test("无显式API源时保留本地相对路径，拒绝外部跳转", async ({ page }) => {
    await open(page, "");
    const result = await page.evaluate(async () => {
      const boundary = await import("/src/lib/apiOrigin.ts");
      return boundary.apiURL("/api/bars?symbol=NVDA");
    });
    expect(result).toBe("/api/bars?symbol=NVDA");
    await page.route(`${BASE}/api/redirect-fixture`, (route) =>
      route.fulfill({
        status: 302,
        headers: { location: "https://elsewhere.invalid/collect" },
      }),
    );
    const error = await page.evaluate(async () => {
      const boundary = await import("/src/lib/apiOrigin.ts");
      try {
        await boundary.fetchWithAuth("/api/redirect-fixture");
        return false;
      } catch {
        return true;
      }
    });
    expect(error).toBe(true);
  });
  test("Vercel仅发布静态SPA，上传白名单排除环境文件与后端", async () => {
    const root = path.resolve(__dirname, "..");
    const config = JSON.parse(
      fs.readFileSync(path.join(root, "vercel.json"), "utf8"),
    );
    expect(config.outputDirectory).toBe("web/dist");
    expect(config.framework).toBe("vite");
    expect(config.functions).toBeUndefined();
    const route = new RegExp(`^${config.rewrites[0].source}$`);
    for (const url of [
      "/login",
      "/auth/callback",
      "/desk",
      "/research",
      "/connections",
    ])
      expect(route.test(url)).toBe(true);
    for (const url of ["/api", "/api/chat", "/api/live"])
      expect(route.test(url)).toBe(false);
    const ignore = fs.readFileSync(path.join(root, ".vercelignore"), "utf8");
    expect(ignore).toContain("**/.env*");
    expect(ignore).toContain("**/.vercel\n");
    expect(ignore).toContain("web/node_modules\n");
    expect(ignore).toContain("web/dist\n");
    expect(ignore.trim().startsWith("*\n!/web\n!/web/**\n")).toBe(true);
    expect(fs.readFileSync(path.join(root, ".gitignore"), "utf8")).toContain(
      ".vercel/",
    );
  });
});
