const { mockAccount } = require("./helpers/account");
const { expectBundledLogoOrText } = require('./helpers/local-logos');
const { chooseSelect } = require("./helpers/select");
const { test, expect } = require("@playwright/test");

const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const BROKERS = [
  "robinhood",
  "webull",
  "fidelity",
  "schwab",
  "ibkr",
  "etrade",
  "vanguard",
  "tastytrade",
  "alpaca",
];
const NAMES = [
  "Robinhood",
  "Webull",
  "Fidelity",
  "Charles Schwab",
  "Interactive Brokers",
  "E*TRADE",
  "Vanguard",
  "tastytrade",
  "Alpaca",
];
const json = (route, body, status = 200) =>
  route.fulfill({ status, json: body });

function providerStatus(provider, configured = false, connectedBroker) {
  return {
    provider,
    configured,
    status: connectedBroker
      ? "connected"
      : configured
        ? "disconnected"
        : "unconfigured",
    checkedAt: "2026-10-17T20:00:00Z",
    brokers: BROKERS.map((id) => ({
      id,
      status:
        id === connectedBroker
          ? "connected"
          : configured
            ? "disconnected"
            : "unconfigured",
    })),
  };
}

async function mockConnections(page, options = {}) {
  await mockAccount(page, { signedIn: options.signedIn !== false });
  const requests = [];
  const external = [];
  const configured = { snaptrade: false, plaid: false, ...options.configured };
  const statuses = {
    snaptrade: providerStatus("snaptrade", configured.snaptrade),
    plaid: providerStatus("plaid", configured.plaid),
  };
  const mcp = { ...options.mcp };
  await page.addInitScript(() => localStorage.setItem("ab-theme", "light"));
  // No provider request can leave this isolated browser, including OAuth and Link.
  await page.context().route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== new URL(BASE).origin) {
      external.push(url.href);
      return route.abort("blockedbyclient");
    }
    return route.continue();
  });
  await page.route("**/api/**", async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    requests.push({
      path,
      method: req.method(),
      body: req.postData() ? req.postDataJSON() : null,
    });
    if (path === "/api/connections/providers") {
      if (options.metadataFailure)
        return json(route, { error: "测试服务状态检查失败。" }, 503);
      return json(route, {
        storage: "process-memory",
        providers: ["snaptrade", "plaid"].map((id) => ({
          id,
          name: id === "plaid" ? "Plaid Investments" : "SnapTrade",
          configured: configured[id],
          mode: "read-only",
          status: configured[id] ? "configured" : "unconfigured",
          brokers: BROKERS,
        })),
      });
    }
    const match = path.match(
      /^\/api\/connections\/mcp\/([^/]+)\/(status|start|disconnect)$/,
    );
    if (match) {
      const [, broker, action] = match;
      if (action === "status" && options.failedMcp?.includes(broker))
        return json(route, { error: "测试 MCP 状态检查失败。" }, 503);
      if (action === "start") {
        if (options.mcpStart) return options.mcpStart(route, broker);
        return json(route, { error: "测试 MCP 授权服务暂时不可用。" }, 502);
      }
      if (action === "disconnect")
        mcp[broker] = {
          broker,
          status: "disconnected",
          configured: true,
          mode: broker === "binance" ? "public-data" : "read-only",
          tools: [],
          toolCount: 0,
        };
      return json(
        route,
        mcp[broker] || {
          broker,
          status: broker === "binance" ? "unconfigured" : "disconnected",
          configured: broker !== "binance",
          mode: broker === "binance" ? "public-data" : "read-only",
          detail:
            broker === "binance"
              ? "官方 MCP 网关需要登录。"
              : undefined,
          tools: [],
          toolCount: 0,
        },
      );
    }
    for (const id of ["snaptrade", "plaid"]) {
      if (path === `/api/connections/${id}/status`) {
        if (options.failedStatuses?.includes(id))
          return json(route, { error: "测试单个服务检查失败。" }, 503);
        return json(route, statuses[id]);
      }
      if (path === `/api/connections/${id}/start`) {
        if (options.providerStart) return options.providerStart(route, id);
        return json(route, { error: "测试服务尚未配置。" }, 503);
      }
      if (path === `/api/connections/${id}/disconnect`) {
        statuses[id] = providerStatus(id, configured[id]);
        return json(route, statuses[id]);
      }
    }
    if (path === "/api/connections/plaid/cancel")
      return json(route, providerStatus("plaid", configured.plaid));
    if (path === "/api/connections/plaid/resume" && options.plaidResume)
      return options.plaidResume(route);
    if (path === "/api/connections/plaid/complete" && options.plaidComplete)
      return options.plaidComplete(route);
    if (path === "/api/research/capabilities")
      return json(route, {
        configured: false,
        provider: null,
        model: null,
        agents: [],
        connections: [],
        checkedAt: "2026-10-17T20:00:00Z",
      });
    return json(route, { error: "测试不允许访问此接口。" }, 503);
  });
  return { requests, external, statuses };
}

async function openConnections(page) {
  await page.goto(`${BASE}/connections`);
  await expect(
    page.locator(".workspace-shell").or(page.locator("button.login-bypass")),
  ).toBeVisible();
  if (await page.locator("button.login-bypass").isVisible())
    await page.locator("button.login-bypass").click();
  await expect(
    page.getByRole("region", { name: "券商连接", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "刷新券商连接状态" })).toHaveCount(0);
}

async function confirmDisconnect(page) {
  await page.getByRole("alertdialog").getByRole("button", { name: "断开", exact: true }).click();
}

function brokerCard(page, name) {
  return page
    .locator(".broker-connections .bc-card")
    .filter({ has: page.getByRole("heading", { name, exact: true }) });
}

test.describe("券商授权与官方 MCP", () => {
  test("状态检查失败不会展示伪造的已连接状态", async ({ page }) => {
    const mock = await mockConnections(page, { metadataFailure: true });
    await openConnections(page);
    await expect(page.locator(".bc-grid .bc-card")).toHaveCount(9);
    await expect(page.locator(".bc-status.is-connected")).toHaveCount(0);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await expect(page.getByRole("alert")).toContainText("部分连接状态检查失败");
    await expect(page.locator(".bc-provider-state")).toContainText("状态未知");
    expect(mock.requests.filter((req) => req.method !== "GET")).toEqual([]);
    expect(mock.external).toEqual([]);
  });

  test("重新进入连接中心时单个服务失败不会保留过时连接或丢弃其他最新结果", async ({
    page,
  }) => {
    const options = {
      configured: { snaptrade: true, plaid: true },
      mcp: {
        robinhood: {
          broker: "robinhood",
          status: "connected",
          tools: ["get_equity_quotes"],
          toolCount: 1,
        },
        webull: {
          broker: "webull",
          status: "connected",
          tools: ["get_stock_snapshot"],
          toolCount: 1,
        },
      },
      metadataFailure: false,
      failedStatuses: [],
    };
    const mock = await mockConnections(page, options);
    await openConnections(page);
    await expect(
      brokerCard(page, "Robinhood").locator(".bc-status"),
    ).toContainText("已连接");
    options.mcp.robinhood.status = "disconnected";
    options.metadataFailure = true;
    options.failedStatuses = ["plaid"];
    await openConnections(page);
    await expect(
      brokerCard(page, "Robinhood").locator(".bc-status"),
    ).toContainText("未连接");
    await expect(
      brokerCard(page, "Webull").locator(".bc-status"),
    ).toContainText("已连接");
    await expect(page.getByRole("alert")).toHaveCount(0);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await expect(page.getByRole("alert")).toContainText("部分连接状态检查失败");
    options.metadataFailure = false;
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(
      page.getByRole("combobox", { name: "授权服务" }),
      "plaid",
    );
    await expect(
      brokerCard(page, "Fidelity").locator(".bc-status"),
    ).toContainText("检查失败");
    expect(mock.external).toEqual([]);
  });

  test("只检查当前标签：官方 MCP 只读六个券商状态，网页授权只读服务状态，切换时才读取另一边", async ({ page }) => {
    const mock = await mockConnections(page);
    await openConnections(page);
    await expect(page.locator(".bc-overview")).toHaveText("已核验 0 个连接");
    // The dev server runs effects twice, so compare the distinct paths.
    const statusPaths = () => [...new Set(mock.requests.filter((request) => request.method === "GET" && request.path.startsWith("/api/connections/")).map((request) => request.path))].sort();
    expect(statusPaths().every((path) => /^\/api\/connections\/mcp\/[^/]+\/status$/.test(path))).toBe(true);
    const mcpCount = statusPaths().length;
    expect(mcpCount).toBe(6);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await expect.poll(statusPaths).toEqual(expect.arrayContaining(["/api/connections/providers", "/api/connections/snaptrade/status", "/api/connections/plaid/status"]));
    expect(statusPaths().filter((path) => path.startsWith("/api/connections/mcp/"))).toHaveLength(mcpCount);
    expect(statusPaths()).toHaveLength(mcpCount + 3);
  });

  test("官方 MCP 卡片和弹窗显示本地图标或文字", async ({ page }) => {
    const mock = await mockConnections(page);
    await openConnections(page);
    for (const [name, file] of [["OKX", "okx.png"], ["Bybit", "bybit.svg"], ["富途", "futu.png"], ["Binance", "binance.png"], ["SnapTrade", "snaptrade.png"]]) {
      const card = brokerCard(page, name);
      const monogram = file.slice(0, 2).toUpperCase();
      await expectBundledLogoOrText(card.locator(".bc-emblem"), "brands", file, monogram);
      await card.getByRole("button", { name: `查看 ${name} 接入方案`, exact: true }).click();
      const dialog = page.getByRole("dialog", { name: `${name} 接入方案`, exact: true });
      await expectBundledLogoOrText(dialog.locator(".bc-emblem"), "brands", file, monogram);
      await page.keyboard.press("Escape");
    }
    expect(mock.external).toEqual([]);
  });

  test("网页授权展示本地图标或文字，未配置时显示服务端错误", async ({
    page,
  }) => {
    const mock = await mockConnections(page);
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await expect(page.locator(".bc-grid .bc-card")).toHaveCount(9);
    for (let i = 0; i < BROKERS.length; i++) {
      const card = brokerCard(page, NAMES[i]);
      const broker = BROKERS[i];
      const file = `${broker}.${broker === "vanguard" ? "ico" : "png"}`;
      await expectBundledLogoOrText(card.locator(".bc-emblem"), "brands", file, broker.slice(0, 2).toUpperCase());
    }
    const trigger = page.getByRole("button", {
      name: "连接 Fidelity",
      exact: true,
    });
    await trigger.click();
    await expect(page.getByRole("alert")).toContainText("测试服务尚未配置。");
    expect(mock.requests.filter((req) => req.method !== "GET")).toEqual([
      { path: "/api/connections/snaptrade/start", method: "POST", body: { broker: "fidelity" } },
    ]);
    expect(mock.external).toEqual([]);
  });

  test("官方 MCP 授权地址会被测试拦截且没有真实供应商导航", async ({
    page,
  }) => {
    const target =
      "https://passport.webull.com/oauth2/ai-mcp-new/login?state=test-state&code_challenge=test";
    const mock = await mockConnections(page, {
      mcpStart: (route, broker) =>
        json(route, {
          broker,
          status: "authorization_required",
          authorizationUrl: target,
          toolCount: 0,
          tools: [],
        }),
    });
    await openConnections(page);
    await page
      .getByRole("button", { name: "连接 Webull MCP", exact: true })
      .click();
    await expect.poll(() => mock.external).toContain(target);
    expect(
      mock.requests.find(
        (req) => req.path === "/api/connections/mcp/webull/start",
      ),
    ).toMatchObject({ method: "POST", body: {} });
    expect(mock.external).toHaveLength(1);
  });

  test("已验证 MCP 显示读取工具数且断开只调用当前券商", async ({ page }) => {
    const mock = await mockConnections(page, {
      mcp: {
        robinhood: {
          broker: "robinhood",
          status: "connected",
          tools: ["get_equity_quotes", "get_equity_historicals"],
          toolCount: 2,
        },
      },
    });
    await openConnections(page);
    const robinhood = brokerCard(page, "Robinhood");
    await expect(robinhood.locator(".bc-status")).toContainText("已连接");
    // Connected stays green when up/down colours swap to the red-up convention.
    await page.evaluate(() => { document.documentElement.dataset.marketColors = "cn"; });
    const tones = await robinhood.locator(".bc-status").evaluate((badge) => {
      const probe = document.createElement("span");
      document.body.append(probe);
      const resolve = (value) => { probe.style.color = value; return getComputedStyle(probe).color; };
      const result = { badge: getComputedStyle(badge).color, success: resolve("var(--success)"), danger: resolve("var(--danger)") };
      probe.remove();
      return result;
    });
    expect(tones.badge).toBe(tones.success);
    expect(tones.badge).not.toBe(tones.danger);
    // The method switch keeps its own width at desktop size.
    await page.setViewportSize({ width: 1440, height: 900 });
    const section = page.getByRole("region", { name: "券商连接", exact: true });
    const switchBox = await section.locator(".ui-segmented").first().boundingBox();
    const sectionBox = await section.boundingBox();
    expect(switchBox.width).toBeLessThan(sectionBox.width / 2);
    await expect(robinhood).toContainText("可用读取工具 2 个");
    const authorizationOnly = "仅验证授权，未用于研究";
    await expect(robinhood).not.toContainText(authorizationOnly);
    await expect(brokerCard(page, "Webull")).not.toContainText(authorizationOnly);
    await robinhood.getByRole("button", { name: "查看 Robinhood 接入方案", exact: true }).click();
    await expect(page.getByRole("dialog")).not.toContainText(authorizationOnly);
    await page.keyboard.press("Escape");
    await page
      .getByRole("button", { name: "断开 Robinhood MCP", exact: true })
      .click();
    await confirmDisconnect(page);
    await expect(robinhood.locator(".bc-status")).toContainText("未连接");
    await expect(robinhood).not.toContainText(authorizationOnly);
    await expect(robinhood.locator(".bc-tool-count")).toHaveCount(0);
    await expect(page.locator(".bc-notice")).toContainText(
      "已清除工作台的 MCP 会话",
    );
    expect(mock.requests.filter((req) => req.method === "POST")).toEqual([
      {
        path: "/api/connections/mcp/robinhood/disconnect",
        method: "POST",
        body: {},
      },
    ]);
    expect(mock.external).toEqual([]);
  });

  test("SnapTrade MCP 使用自己的连接端点并根据核验结果更新状态", async ({
    page,
  }) => {
    const mock = await mockConnections(page, {
      mcpStart: (route, broker) =>
        json(route, {
          broker,
          status: "connected",
          tools: ["Connections_listBrokerageAuthorizations"],
          toolCount: 1,
          mode: "read-only",
        }),
    });
    await openConnections(page);
    const snaptrade = brokerCard(page, "SnapTrade");
    await snaptrade
      .getByRole("button", { name: "连接 SnapTrade MCP", exact: true })
      .click();
    await expect(snaptrade.locator(".bc-status")).toContainText("已连接");
    await expect(snaptrade).toContainText("可用读取工具 1 个");
    expect(
      mock.requests
        .filter((req) => req.method === "POST")
        .map((req) => req.path),
    ).toEqual(["/api/connections/mcp/snaptrade/start"]);
    expect(mock.external).toEqual([]);
  });

  test("MCP 拒绝授权和无效重定向不会伪装成连接成功", async ({ page }) => {
    let attempt = 0;
    const mock = await mockConnections(page, {
      mcpStart: (route) => {
        attempt++;
        return attempt === 1
          ? json(route, { error: "测试券商拒绝授权。" }, 502)
          : json(route, {
              status: "authorization_required",
              authorizationUrl: "http://api.webull.com/oauth",
            });
      },
    });
    await openConnections(page);
    const card = brokerCard(page, "Webull");
    await card
      .getByRole("button", { name: "连接 Webull MCP", exact: true })
      .click();
    await expect(page.getByRole("alert")).toContainText("测试券商拒绝授权。");
    await expect(card.locator(".bc-status")).toContainText("未连接");
    await card
      .getByRole("button", { name: "连接 Webull MCP", exact: true })
      .click();
    await expect(page.getByRole("alert")).toContainText(
      "授权地址无效，未离开工作台。",
    );
    await expect(card.locator(".bc-status")).toContainText("未连接");
    expect(mock.external).toEqual([]);
  });

  test("服务未开通时接入方案只说明暂未开通，不展示服务端环境变量", async ({ page }) => {
    await mockConnections(page);
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await page.getByRole("button", { name: "查看 Fidelity 接入方案", exact: true }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("该连接方式暂未开通");
    await expect(dialog).not.toContainText(/SNAPTRADE|PLAID_|服务端|重启/);
  });

  test("IBKR 接入方案先给出准备事项，没有准备事项的券商不渲染说明", async ({ page }) => {
    await mockConnections(page);
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await page.getByRole("button", { name: "查看 Interactive Brokers 接入方案", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Interactive Brokers 接入方案", exact: true });
    await expect(dialog.locator("#bc-dialog-description")).toHaveText("先在 IBKR 页面准备查询 ID 和 Token");
    await expect(dialog).toHaveAttribute("aria-describedby", "bc-dialog-description");
    await dialog.getByRole("button", { name: /关闭/ }).first().click();
    await page.getByRole("button", { name: "查看 Fidelity 接入方案", exact: true }).click();
    await expect(page.getByRole("dialog", { name: "Fidelity 接入方案", exact: true }).locator("#bc-dialog-description")).toHaveCount(0);
  });

  test("未登录时没有读取服务状态，弹窗不显示未开通", async ({ page }) => {
    await mockConnections(page, { signedIn: false });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await page.getByRole("button", { name: "查看 Fidelity 接入方案", exact: true }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("接入方案");
    await expect(dialog).not.toContainText("暂未开通");
  });

  test("英文界面下券商连接区、接入方案弹窗和目录没有中文", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
    await mockConnections(page, { mcp: { robinhood: { broker: "robinhood", status: "connected", configured: true, mode: "read-only", tools: ["a"], toolCount: 1 } } });
    await page.goto(`${BASE}/connections`);
    const section = page.getByRole("region", { name: "Broker connections", exact: true });
    await expect(section).toBeVisible();
    const han = /[\u4e00-\u9fff]/;
    // The server-provided status detail is the only text the client cannot translate.
    const check = async () => expect(await section.evaluate((element) => {
      const copy = element.cloneNode(true);
      copy.querySelectorAll(".bc-status-detail").forEach((node) => node.remove());
      return copy.textContent;
    })).not.toMatch(han);
    await expect(section.getByText("1 verified connection", { exact: true })).toBeVisible();
    await expect(section).not.toContainText("Authorization verified only; not used in research");
    await check();
    await expect(section.getByRole("button", { name: "Official MCP" })).toBeVisible();
    for (const name of ["Futu", "Alpaca"]) {
      await section.getByRole("button", { name: `View ${name} connection plan`, exact: true }).click();
      const dialog = page.getByRole("dialog");
      await expect(dialog.getByRole("heading", { name: `${name} connection plan` })).toBeVisible();
      expect((await dialog.textContent()) || "").not.toMatch(han);
      await dialog.getByRole("button", { name: "Close", exact: true }).click();
    }
    await section.getByRole("button", { name: "Web authorization" }).click();
    await check();
    await section.getByRole("button", { name: "View Fidelity connection plan", exact: true }).click();
    expect((await page.getByRole("dialog").textContent()) || "").not.toMatch(han);
    await page.getByRole("dialog").getByRole("button", { name: "Close", exact: true }).click();
  });

  test("Plaid 未配置时显示服务端错误且不加载 Link", async ({ page }) => {
    const mock = await mockConnections(page);
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(
      page.getByRole("combobox", { name: "授权服务" }),
      "plaid",
    );
    await page
      .getByRole("button", { name: "连接 Robinhood", exact: true })
      .click();
    await expect(page.getByRole("alert")).toContainText("测试服务尚未配置。");
    expect(mock.requests.filter((req) => req.method !== "GET")).toEqual([
      { path: "/api/connections/plaid/start", method: "POST", body: { broker: "robinhood" } },
    ]);
    expect(mock.external).toEqual([]);
    await page.getByRole("button", { name: "查看 Robinhood 接入方案", exact: true }).click();
    await expect(page.getByRole("dialog", { name: "Robinhood 接入方案", exact: true }).locator(".bc-status-detail")).toHaveCount(0);
  });

  test("SnapTrade 直接预留弹窗并进入服务端生成的官方授权地址", async ({ page }) => {
    let release;
    const gate = new Promise((resolve) => { release = resolve; });
    const mock = await mockConnections(page, {
      configured: { snaptrade: true },
      providerStart: async (route) => {
        await gate;
        return json(route, {
          provider: "snaptrade", broker: "fidelity", attemptId: "fixture-attempt",
          authorizationUrl: "https://dashboard.snaptrade.com/oauth/authorize?scope=read&state=fixture",
        });
      },
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    const popupPromise = page.waitForEvent("popup");
    await brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" }).click();
    const popup = await popupPromise;
    expect(popup.isClosed()).toBe(false);
    expect(mock.external).toEqual([]);
    release();
    await expect.poll(() => mock.external).toContain("https://dashboard.snaptrade.com/oauth/authorize?scope=read&state=fixture");
    mock.statuses.snaptrade = providerStatus("snaptrade", true, "fidelity");
    await popup.goto(`${BASE}/connections?provider=snaptrade&connection=verified&extra=1`);
    await page.waitForTimeout(650);
    expect(popup.isClosed()).toBe(false);
    await expect(brokerCard(page, "Fidelity").locator(".bc-status")).toContainText("未连接");
    await popup.goto(`${BASE}/connections?provider=snaptrade&connection=verified`).catch(() => {});
    await expect(brokerCard(page, "Fidelity").locator(".bc-status")).toContainText("已连接");
    if (!popup.isClosed()) await popup.close();
  });

  test("SnapTrade 弹窗打开期间按钮保持忙碌，不会再开第二个弹窗，关闭弹窗后恢复", async ({ page }) => {
    const mock = await mockConnections(page, {
      configured: { snaptrade: true },
      providerStart: (route) => json(route, {
        provider: "snaptrade", broker: "fidelity", attemptId: "fixture-attempt",
        authorizationUrl: "https://dashboard.snaptrade.com/oauth/authorize?scope=read&state=fixture",
      }),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    const connect = brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" });
    const popupPromise = page.waitForEvent("popup");
    await connect.click();
    const popup = await popupPromise;
    await expect.poll(() => mock.external).toContain("https://dashboard.snaptrade.com/oauth/authorize?scope=read&state=fixture");
    await expect(connect).toBeDisabled();
    await expect(connect.locator(".ui-spinner")).toBeVisible();
    await expect(brokerCard(page, "Webull").getByRole("button", { name: "连接 Webull" })).toBeDisabled();
    await popup.close();
    await expect(connect).toBeEnabled();
    expect(mock.requests.filter((request) => request.path === "/api/connections/snaptrade/start")).toHaveLength(1);
  });

  test("断开前先确认：取消不调用接口；整个服务断开时转圈的是服务按钮而不是 Robinhood 卡片", async ({ page }) => {
    const mock = await mockConnections(page, {
      configured: { snaptrade: true },
      mcp: { robinhood: { broker: "robinhood", status: "connected", tools: ["get_equity_quotes"], toolCount: 1 } },
    });
    mock.statuses.snaptrade = providerStatus("snaptrade", true, "fidelity");
    let release;
    const gate = new Promise((resolve) => { release = resolve; });
    await page.route("**/api/connections/snaptrade/disconnect", async (route) => {
      await gate;
      await route.fallback();
    });
    await openConnections(page);
    const disconnects = () => mock.requests.filter((request) => request.method === "POST");
    const mcpButton = page.getByRole("button", { name: "断开 Robinhood MCP", exact: true });
    await mcpButton.click();
    const dialog = page.getByRole("alertdialog", { name: "断开 Robinhood MCP" });
    await expect(dialog).toContainText("清除工作台的 MCP 会话");
    await dialog.getByRole("button", { name: "取消", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    await expect(mcpButton).toBeFocused();
    expect(disconnects()).toEqual([]);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    const provider = page.getByRole("button", { name: "断开 SnapTrade", exact: true });
    await provider.click();
    await expect(page.getByRole("alertdialog", { name: "断开 SnapTrade" })).toContainText("所有券商都会断开");
    await confirmDisconnect(page);
    await expect(provider.locator(".ui-spinner")).toBeVisible();
    await expect(brokerCard(page, "Robinhood").locator(".ui-spinner")).toHaveCount(0);
    release();
    await expect(page.locator(".bc-notice")).toContainText("已撤销数据授权");
    expect(disconnects().map((request) => request.path)).toEqual(["/api/connections/snaptrade/disconnect"]);
  });

  test("SnapTrade 弹窗拦截和初始化失败均保留真实错误", async ({ page }) => {
    let fail = false;
    const mock = await mockConnections(page, {
      configured: { snaptrade: true },
      providerStart: (route) => fail
        ? json(route, { error: "测试初始化失败。" }, 502)
        : json(route, { authorizationUrl: "https://dashboard.snaptrade.com/oauth/authorize?state=fixture" }),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await page.addInitScript(() => { window.open = () => null; });
    await page.reload();
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" }).click();
    await expect(page.getByRole("alert")).toContainText("浏览器拦截了授权窗口");
    fail = true;
    await brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" }).click();
    await expect(page.getByRole("alert")).toContainText("测试初始化失败。");
    await expect(brokerCard(page, "Fidelity").locator(".bc-status")).toContainText("未连接");
    expect(mock.requests.filter((request) => request.path === "/api/connections/snaptrade/start")).toHaveLength(2);
  });

  test("主屏模式从当前窗口进入 SnapTrade 官方授权地址", async ({ page }) => {
    await page.addInitScript(() => {
      const original = window.matchMedia.bind(window);
      window.matchMedia = (query) => query === "(display-mode: standalone)"
        ? { matches: true, media: query, addEventListener() {}, removeEventListener() {} }
        : original(query);
    });
    const mock = await mockConnections(page, {
      configured: { snaptrade: true },
      providerStart: (route) => json(route, {
        authorizationUrl: "https://dashboard.snaptrade.com/oauth/authorize?scope=read&state=fixture",
      }),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    const popups = [];
    page.on("popup", (popup) => popups.push(popup));
    await brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" }).click();
    await expect.poll(() => mock.external).toContain("https://dashboard.snaptrade.com/oauth/authorize?scope=read&state=fixture");
    expect(popups).toHaveLength(0);
  });

  test("主屏模式缺少 Plaid 返回地址时取消待授权尝试", async ({ page }) => {
    await page.addInitScript(() => {
      const original = window.matchMedia.bind(window);
      window.matchMedia = (query) => query === "(display-mode: standalone)"
        ? { matches: true, media: query, addEventListener() {}, removeEventListener() {} }
        : original(query);
      window.Plaid = { create() { throw new Error("Link must not open"); } };
    });
    const mock = await mockConnections(page, {
      configured: { plaid: true },
      providerStart: (route) => json(route, {
        provider: "plaid", broker: "fidelity", attemptId: "mobile-attempt",
        linkToken: "fixture-link", redirectSupported: false,
      }),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(page.getByRole("combobox", { name: "授权服务" }), "plaid");
    await brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" }).click();
    await expect(page.getByRole("alert")).toContainText("移动端暂不支持此授权，请在电脑上连接。");
    expect(mock.requests.find((request) => request.path === "/api/connections/plaid/cancel").body)
      .toEqual({ broker: "fidelity", attemptId: "mobile-attempt" });
    await expect(brokerCard(page, "Fidelity").locator(".bc-status")).toContainText("未连接");
    expect(mock.external).toEqual([]);
  });

  test("Plaid Link 初始化失败时清理待授权尝试", async ({ page }) => {
    await page.addInitScript(() => {
      window.Plaid = { create() { throw new Error("测试 Link 初始化失败。"); } };
    });
    const mock = await mockConnections(page, {
      configured: { plaid: true },
      providerStart: (route) => json(route, {
        provider: "plaid", broker: "fidelity", attemptId: "failed-link",
        linkToken: "fixture-link", redirectSupported: false,
      }),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(page.getByRole("combobox", { name: "授权服务" }), "plaid");
    await brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" }).click();
    await expect(page.getByRole("alert")).toContainText("测试 Link 初始化失败。");
    expect(mock.requests.find((request) => request.path === "/api/connections/plaid/cancel").body)
      .toEqual({ broker: "fidelity", attemptId: "failed-link" });
    await expect(brokerCard(page, "Fidelity").locator(".bc-status")).toContainText("未连接");
  });

  test("Plaid OAuth 返回只恢复当前尝试，失败时不展示连接", async ({ page }) => {
    await page.addInitScript(() => {
      window.Plaid = { create(options) {
        window.__plaidReturn = { token: options.token, redirect: options.receivedRedirectUri };
        return { open() {}, destroy() {} };
      } };
    });
    let resumeFails = false;
    const mock = await mockConnections(page, {
      configured: { plaid: true },
      providerStart: (route) => json(route, {
        provider: "plaid", broker: "fidelity", attemptId: "a".repeat(64),
        linkToken: "fixture-link", redirectSupported: true,
      }),
      plaidResume: (route) => resumeFails
        ? json(route, { error: "授权会话已失效，请重新连接。" }, 400)
        : json(route, { linkToken: "fixture-link" }),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(page.getByRole("combobox", { name: "授权服务" }), "plaid");
    await brokerCard(page, "Fidelity").getByRole("button", { name: "连接 Fidelity" }).click();
    await expect.poll(() => page.evaluate(() => window.__plaidReturn?.token)).toBe("fixture-link");
    await page.goto(`${BASE}/connections?oauth_state_id=fixture-state`);
    await expect.poll(() => page.evaluate(() => window.__plaidReturn?.redirect)).toBe(`${BASE}/connections?oauth_state_id=fixture-state`);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(page.getByRole("combobox", { name: "授权服务" }), "plaid");
    expect(mock.requests.find((request) => request.path === "/api/connections/plaid/resume").body)
      .toEqual({ broker: "fidelity", attemptId: "a".repeat(64) });
    await expect(brokerCard(page, "Fidelity").locator(".bc-status")).toContainText("未连接");
    resumeFails = true;
    await page.evaluate(() => {
      sessionStorage.setItem("kairo-test-account-id", "other-fixture-account");
      sessionStorage.setItem("kairo-plaid-link-attempt", JSON.stringify({ broker: "fidelity", attemptId: "b".repeat(64) }));
    });
    await page.goto(`${BASE}/connections?oauth_state_id=other-state`);
    await expect(page.getByRole("alert")).toContainText("授权会话已失效");
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(page.getByRole("combobox", { name: "授权服务" }), "plaid");
    await expect(brokerCard(page, "Fidelity").locator(".bc-status")).toContainText("未连接");
  });

  test("Plaid Link 模拟成功后仍等待服务端核对 public token 才连接", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      window.__plaidEvents = [];
      window.Plaid = {
        create(options) {
          window.__plaidEvents.push({ event: "create", token: options.token });
          window.__finishPlaid = () => options.onSuccess("public-test-token");
          return {
            open() {
              window.__plaidEvents.push({ event: "open" });
            },
            destroy() {
              window.__plaidEvents.push({ event: "destroy" });
            },
          };
        },
      };
    });
    const mock = await mockConnections(page, {
      configured: { plaid: true },
      providerStart: (route, provider) =>
        json(route, {
          provider,
          broker: "webull",
          attemptId: "test-attempt",
          linkToken: "link-test-token",
        }),
      plaidComplete: (route) =>
        json(route, providerStatus("plaid", true, "webull")),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(
      page.getByRole("combobox", { name: "授权服务" }),
      "plaid",
    );
    const card = brokerCard(page, "Webull");
    await card
      .getByRole("button", { name: "连接 Webull", exact: true })
      .click();
    await expect
      .poll(() => page.evaluate(() => window.__plaidEvents))
      .toEqual([
        { event: "create", token: "link-test-token" },
        { event: "open" },
      ]);
    await expect(card.locator(".bc-status")).toContainText("未连接");
    await page.evaluate(() => window.__finishPlaid());
    await expect(card.locator(".bc-status")).toContainText("已连接");
    await expect(page.locator(".bc-notice")).toContainText(
      "服务端已核对 Plaid 授权结果。",
    );
    expect(
      mock.requests.find(
        (req) => req.path === "/api/connections/plaid/complete",
      ),
    ).toMatchObject({
      method: "POST",
      body: {
        broker: "webull",
        publicToken: "public-test-token",
        attemptId: "test-attempt",
      },
    });
    await expect
      .poll(() => page.evaluate(() => window.__plaidEvents.at(-1).event))
      .toBe("destroy");
    expect(mock.external).toEqual([]);
  });

  test("Plaid Link 取消会结束服务端尝试且不提交 public token", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      window.Plaid = {
        create(options) {
          window.__cancelPlaid = () => options.onExit(null);
          return { open() {}, destroy() {} };
        },
      };
    });
    const mock = await mockConnections(page, {
      configured: { plaid: true },
      providerStart: (route, provider) =>
        json(route, {
          provider,
          broker: "fidelity",
          attemptId: "cancel-test-attempt",
          linkToken: "link-test-token",
        }),
    });
    await openConnections(page);
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await chooseSelect(
      page.getByRole("combobox", { name: "授权服务" }),
      "plaid",
    );
    await page
      .getByRole("button", { name: "连接 Fidelity", exact: true })
      .click();
    await expect
      .poll(() => page.evaluate(() => typeof window.__cancelPlaid))
      .toBe("function");
    await page.evaluate(() => window.__cancelPlaid());
    await expect(page.locator(".bc-notice")).toContainText("已取消授权");
    await expect(
      brokerCard(page, "Fidelity").locator(".bc-status"),
    ).toContainText("未连接");
    expect(
      mock.requests.find((req) => req.path === "/api/connections/plaid/cancel"),
    ).toMatchObject({
      method: "POST",
      body: { broker: "fidelity", attemptId: "cancel-test-attempt" },
    });
    expect(
      mock.requests.some(
        (req) => req.path === "/api/connections/plaid/complete",
      ),
    ).toBe(false);
    expect(mock.external).toEqual([]);
  });

  test("官方 MCP 说明支持 Escape 和焦点恢复，本地 Alpaca 不启动进程", async ({
    page,
  }) => {
    const mock = await mockConnections(page);
    await openConnections(page);
    const trigger = page.getByRole("button", {
      name: "查看 Webull 接入方案",
      exact: true,
    });
    await trigger.click();
    const dialog = page.getByRole("dialog", {
      name: "Webull 接入方案",
      exact: true,
    });
    await expect(dialog).toContainText("https://api.webull.com/mcp");
    await expect(dialog.locator('a[href*="developer.webull.com"]')).toHaveCount(
      0,
    );
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(trigger).toBeFocused();
    const alpaca = brokerCard(page, "Alpaca");
    await expect(alpaca).toContainText("本地 MCP");
    await expect(
      alpaca.getByRole("button", { name: "本地配置" }),
    ).toBeVisible();
    await expect(alpaca.getByRole("button", { name: /连接账户/ })).toHaveCount(
      0,
    );
    expect(mock.requests.filter((req) => req.method !== "GET")).toEqual([]);
    expect(mock.external).toEqual([]);
  });

  for (const local of [
    {
      id: "alpaca",
      name: "Alpaca",
      command: "uvx alpaca-mcp-server",
      docs: "https://github.com/alpacahq/alpaca-mcp-server",
      capability: "本机 API 授权",
    },
    {
      id: "okx",
      name: "OKX",
      command: "okx-trade-mcp --modules market --read-only",
      docs: "https://github.com/okx/agent-trade-kit",
      capability: "无需密钥",
    },
    {
      id: "bybit",
      name: "Bybit",
      command: "npx bybit-official-trading-server@latest",
      docs: "https://github.com/bybit-exchange/trading-mcp",
      capability: "无需密钥",
    },
  ]) {
    test(`${local.name} 本地 MCP 展示独立配置且无外链，不调用云端接口`, async ({
      page,
    }) => {
      const mock = await mockConnections(page);
      await openConnections(page);
      const card = brokerCard(page, local.name);
      await expect(card.locator(".bc-status")).toHaveAttribute(
        "data-status",
        "local",
      );
      await expect(card.locator(".bc-status")).toHaveText("本地 MCP");
      await expect(card.locator(".bc-identity")).not.toContainText(local.capability);
      await expect(
        card.getByRole("button", { name: /连接账户|断开/ }),
      ).toHaveCount(0);
      const trigger = card.getByRole("button", {
        name: "本地配置",
        exact: true,
      });
      await trigger.click();
      const dialog = page.getByRole("dialog", {
        name: `${local.name} 接入方案`,
        exact: true,
      });
      await expect(dialog.locator("#bc-dialog-description")).toHaveCount(0);
      await expect(dialog).not.toContainText("工作台尚未接入本地进程");
      await expect(dialog.locator(".bc-endpoint code")).toHaveText(
        local.command,
      );
      await expect(dialog.locator('a[href^="http"]')).toHaveCount(0);
      await expect(dialog.locator("input,textarea,iframe")).toHaveCount(0);
      await expect(
        dialog.getByRole("button", { name: /安装|启动|连接账户/ }),
      ).toHaveCount(0);
      if (local.id === "bybit")
        await expect(dialog).toContainText("官方服务也包含交易工具");
      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
      await expect(trigger).toBeFocused();
      expect(
        mock.requests.some((request) =>
          request.path.includes(`/mcp/${local.id}/`),
        ),
      ).toBe(false);
      expect(
        mock.requests.filter((request) => request.method !== "GET"),
      ).toEqual([]);
      expect(mock.external).toEqual([]);
    });
  }

  for (const item of [
    {
      id: "ibkr",
      name: "Interactive Brokers",
      endpoint: "https://api.ibkr.com/v1/api/mcp-public",
      docs: "https://www.interactivebrokers.com/cn/trading/ai-integrations.php?menu=A",
    },
    {
      id: "futu",
      name: "富途",
      endpoint: "https://mcp.futunn.com/mcp",
      docs: "https://open.futunn.com/mcp-docs/quick-start",
    },
  ]) {
    test(`${item.name} 仅点击后发起只读授权，跳转被测试拦截`, async ({
      page,
    }) => {
      const target = `https://readonly-auth.test.invalid/${item.id}?state=test`;
      const mock = await mockConnections(page, {
        mcpStart: (route, broker) =>
          json(route, {
            broker,
            configured: true,
            mode: "read-only",
            status: "authorization_required",
            authorizationUrl: target,
          }),
      });
      await openConnections(page);
      const card = brokerCard(page, item.name);
      await expect(card.locator(".bc-identity")).not.toContainText("只读访问");
      await expect(card.locator(".bc-status")).toHaveText("未连接");
      expect(
        mock.requests.filter((request) => request.method !== "GET"),
      ).toEqual([]);
      await card
        .getByRole("button", {
          name: `查看 ${item.name} 接入方案`,
          exact: true,
        })
        .click();
      const dialog = page.getByRole("dialog", {
        name: `${item.name} 接入方案`,
        exact: true,
      });
      await expect(dialog.locator(".bc-endpoint code")).toHaveText(
        item.endpoint,
      );
      await expect(dialog.locator('a[href^="http"]')).toHaveCount(0);
      await expect(dialog).not.toContainText("只读授权，返回后自动核对");
      await page.keyboard.press("Escape");
      await card
        .getByRole("button", { name: `连接 ${item.name} MCP`, exact: true })
        .click();
      await expect.poll(() => mock.external).toContain(target);
      expect(
        mock.requests.filter((request) => request.method !== "GET"),
      ).toEqual([
        {
          path: `/api/connections/mcp/${item.id}/start`,
          method: "POST",
          body: {},
        },
      ]);
    });
    test(`${item.name} 握手核验后才显示已连接，断开只针对当前会话`, async ({
      page,
    }) => {
      const mock = await mockConnections(page, {
        mcpStart: (route, broker) =>
          json(route, {
            broker,
            configured: true,
            status: "connected",
            mode: "read-only",
            tools: ["read_account_summary"],
            toolCount: 1,
          }),
      });
      await openConnections(page);
      const card = brokerCard(page, item.name);
      await card
        .getByRole("button", { name: `连接 ${item.name} MCP`, exact: true })
        .click();
      await expect(card.locator(".bc-status")).toHaveText("已连接");
      await expect(card).toContainText("可用读取工具 1 个");
      await card
        .getByRole("button", { name: `断开 ${item.name} MCP`, exact: true })
        .click();
      await confirmDisconnect(page);
      await expect(card.locator(".bc-status")).toHaveText("未连接");
      expect(
        mock.requests
          .filter((request) => request.method !== "GET")
          .map((request) => request.path),
      ).toEqual([
        `/api/connections/mcp/${item.id}/start`,
        `/api/connections/mcp/${item.id}/disconnect`,
      ]);
      expect(mock.external).toEqual([]);
    });
    test(`${item.name} 未核验配置时显示真实状态而不发起账户授权`, async ({
      page,
    }) => {
      const mock = await mockConnections(page, {
        mcp: {
          [item.id]: {
            broker: item.id,
            configured: false,
            status: "unconfigured",
            mode: "read-only",
            detail: `${item.name} 服务配置暂不可用。`,
          },
        },
      });
      await openConnections(page);
      const card = brokerCard(page, item.name);
      await expect(card.locator(".bc-status")).toHaveText("待配置");
      await expect(card.locator(".bc-status-detail")).toContainText("暂不可用");
      await card
        .getByRole("button", {
          name: `查看 ${item.name} MCP 配置`,
          exact: true,
        })
        .click();
      const dialog = page.getByRole("dialog", {
        name: `${item.name} 接入方案`,
        exact: true,
      });
      await expect(dialog).toContainText("服务配置暂不可用");
      expect(
        mock.requests.some(
          (request) =>
            request.path === `/api/connections/mcp/${item.id}/status`,
        ),
      ).toBe(true);
      expect(
        mock.requests.filter((request) => request.method !== "GET"),
      ).toEqual([]);
      expect(mock.external).toEqual([]);
    });
  }

  test("IBKR 授权完成但工具未核对时保持中性，可撤销授权且不计入连接数", async ({
    page,
  }) => {
    const detail = "授权已完成，读取工具尚未核对。";
    const mock = await mockConnections(page, {
      mcpStart: (route, broker) =>
        json(route, {
          broker,
          configured: true,
          mode: "read-only",
          status: "tools_unverified",
          tools: [],
          toolCount: 0,
          discoveredTools: ["unverified_tool"],
          detail,
        }),
    });
    await openConnections(page);
    const card = brokerCard(page, "Interactive Brokers");
    await card
      .getByRole("button", {
        name: "连接 Interactive Brokers MCP",
        exact: true,
      })
      .click();
    await expect(card.locator(".bc-status")).toHaveText("工具待核对");
    await expect(card.locator(".bc-status")).not.toHaveClass(/is-connected/);
    await expect(card).toContainText(detail);
    await expect(page.locator(".bc-overview")).toHaveText("已核验 0 个连接");
    await expect(page.locator(".bc-notice")).toHaveText(
      "授权完成，读取工具待核对。",
    );
    await expect(page.getByRole("alert")).toHaveCount(0);
    await card
      .getByRole("button", {
        name: "断开 Interactive Brokers MCP 授权",
        exact: true,
      })
      .click();
    await confirmDisconnect(page);
    await expect(card.locator(".bc-status")).toHaveText("未连接");
    expect(
      mock.requests
        .filter((request) => request.method !== "GET")
        .map((request) => request.path),
    ).toEqual([
      "/api/connections/mcp/ibkr/start",
      "/api/connections/mcp/ibkr/disconnect",
    ]);
    expect(mock.external).toEqual([]);
  });

  test("IBKR 工具待核对回调显示授权完成，而不是授权失败", async ({ page }) => {
    const mock = await mockConnections(page, {
      mcp: {
        ibkr: {
          broker: "ibkr",
          configured: true,
          status: "tools_unverified",
          toolCount: 0,
          discoveredTools: ["unverified_tool"],
        },
      },
    });
    await page.goto(`${BASE}/connections?mcp=tools_unverified`);
    if (await page.locator("button.login-bypass").isVisible())
      await page.locator("button.login-bypass").click();
    await expect(page.locator(".bc-notice")).toHaveText(
      "授权完成，读取工具待核对。",
    );
    await expect(
      brokerCard(page, "Interactive Brokers").locator(".bc-status"),
    ).toHaveText("工具待核对");
    await expect(page.getByRole("alert")).toHaveCount(0);
    expect(mock.requests.filter((request) => request.method !== "GET")).toEqual(
      [],
    );
  });

  test("授权返回的提示只出现一次：地址里的回调参数被清除，刷新后不再出现，部分失败不覆盖回调错误", async ({ page }) => {
    await mockConnections(page, { failedMcp: ["webull"] });
    await page.goto(`${BASE}/connections?mcp=authorization_denied&broker=robinhood&utm=1`);
    if (await page.locator("button.login-bypass").isVisible())
      await page.locator("button.login-bypass").click();
    await expect(page.getByRole("alert")).toHaveText("券商授权已取消，可重新连接。");
    await expect(page).toHaveURL(`${BASE}/connections?utm=1`);
    await page.waitForTimeout(400);
    await expect(page.getByRole("alert")).toHaveText("券商授权已取消，可重新连接。");
    await page.reload();
    await expect(page.getByRole("region", { name: "券商连接", exact: true })).toBeVisible();
    await expect(page.getByRole("alert")).toHaveText("部分连接状态检查失败。");
    await page.goto(`${BASE}/connections?provider=snaptrade&connection=cancelled`);
    await expect(page.getByRole("alert")).toHaveText("授权已取消，可重新连接。");
    await expect(page).toHaveURL(`${BASE}/connections`);
  });

  test("Binance 网关要求登录时仅显示接入限制，不调用连接或账户授权", async ({
    page,
  }) => {
    const mock = await mockConnections(page);
    await openConnections(page);
    const card = brokerCard(page, "Binance");
    await expect(card.locator(".bc-status")).toHaveText("公共行情暂不可用");
    await expect(card.locator(".bc-status-detail")).toContainText(
      "官方 MCP 网关需要登录",
    );
    await expect(card.locator(".bc-identity")).not.toContainText("不连接账户");
    await expect(
      card.getByRole("button", { name: "连接 Binance 行情", exact: true }),
    ).toHaveCount(0);
    await card
      .getByRole("button", { name: "查看 Binance MCP 限制", exact: true })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Binance 接入方案",
      exact: true,
    });
    await expect(dialog).not.toContainText("官方网关要求登录");
    await expect(dialog).toContainText("工作台不会转为账户登录");
    await expect(dialog).toContainText("官方 MCP 网关需要登录");
    expect(mock.requests.filter((request) => request.method !== "GET")).toEqual(
      [],
    );
    expect(mock.external).toEqual([]);
  });

  test("公共行情流程拒绝服务端意外返回的账户授权地址", async ({ page }) => {
    const mock = await mockConnections(page, {
      mcp: {
        binance: {
          broker: "binance",
          configured: true,
          mode: "public-data",
          status: "disconnected",
        },
      },
      mcpStart: (route) =>
        json(route, {
          broker: "binance",
          status: "authorization_required",
          mode: "public-data",
          authorizationUrl: "https://account-auth.test.invalid/binance",
        }),
    });
    await openConnections(page);
    const card = brokerCard(page, "Binance");
    await card
      .getByRole("button", { name: "连接 Binance 行情", exact: true })
      .click();
    await expect(page.getByRole("alert")).toContainText("未打开授权页面，请重试");
    await expect(card.locator(".bc-status")).not.toHaveText("已连接");
    expect(mock.external).toEqual([]);
    expect(
      mock.requests.filter((request) => request.method !== "GET"),
    ).toHaveLength(1);
  });

  test("新增 MCP 卡片不会混入网页券商列表，只有已核验云端会话计入连接数", async ({
    page,
  }) => {
    const mock = await mockConnections(page, {
      mcp: {
        robinhood: {
          broker: "robinhood",
          status: "connected",
          toolCount: 1,
          tools: ["get_equity_quotes"],
        },
      },
    });
    await openConnections(page);
    await expect(page.locator(".bc-grid .bc-card")).toHaveCount(9);
    await expect(page.locator(".bc-overview")).toHaveText("已核验 1 个连接");
    await expect(page.locator('.bc-status[data-status="catalog"]')).toHaveCount(
      0,
    );
    await expect(page.locator('.bc-status[data-status="local"]')).toHaveCount(
      3,
    );
    await page.getByRole("button", { name: "网页授权", exact: true }).click();
    await expect(page.locator(".bc-grid .bc-card")).toHaveCount(9);
    for (const name of ["OKX", "Bybit", "富途", "Binance"])
      await expect(brokerCard(page, name)).toHaveCount(0);
    await expect(brokerCard(page, "Interactive Brokers")).toHaveCount(1);
    expect(mock.external).toEqual([]);
  });

  test("320px 深色本地与云端方案可完整滚动，命令和来源不会横向溢出", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const mock = await mockConnections(page);
    await openConnections(page);
    await page
      .getByRole("button", { name: "切换深色模式", exact: true })
      .click();
    for (const name of [
      "OKX",
      "Bybit",
      "富途",
      "Binance",
      "Interactive Brokers",
    ]) {
      const card = brokerCard(page, name);
      await card
        .getByRole("button", { name: `查看 ${name} 接入方案`, exact: true })
        .click();
      const dialog = page.getByRole("dialog", {
        name: `${name} 接入方案`,
        exact: true,
      });
      await expect(dialog).toBeVisible();
      const close = dialog.getByRole("button", { name: "关闭", exact: true });
      await close.scrollIntoViewIfNeeded();
      await expect(close).toBeInViewport();
      const geometry = await dialog.evaluate((el) => ({
        width: el.clientWidth,
        scroll: el.scrollWidth,
        right: el.getBoundingClientRect().right,
      }));
      expect(geometry.scroll).toBeLessThanOrEqual(geometry.width + 1);
      expect(geometry.right).toBeLessThanOrEqual(320);
      if (name === "Bybit" || name === "富途")
        await page.screenshot({
          path:
            name === "Bybit"
              ? "/tmp/kairo-mcp-bybit-dark320.png"
              : "/tmp/kairo-mcp-futu-dark320.png",
          animations: "disabled",
        });
      await page.keyboard.press("Escape");
    }
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
    expect(mock.requests.filter((request) => request.method !== "GET")).toEqual(
      [],
    );
    expect(mock.external).toEqual([]);
  });

  for (const width of [320, 375, 768, 1440]) {
    test(`${width}px 下两种连接方式的卡片按钮没有重叠或横向溢出`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      const mock = await mockConnections(page);
      await openConnections(page);
      for (const method of ["官方 MCP", "网页授权"]) {
        await page.getByRole("button", { name: method, exact: true }).click();
        await expect(page.locator(".bc-grid .bc-card")).toHaveCount(9);
        const issues = await page
          .locator(".bc-grid .bc-card")
          .evaluateAll((cards) =>
            cards.flatMap((card) => {
              const controls = [
                ...card.querySelectorAll(
                  ".bc-card-bottom > button,.bc-card-bottom > a",
                ),
              ];
              const rects = controls.map((button) =>
                button.getBoundingClientRect(),
              );
              const overlaps =
                rects.length === 2 &&
                Math.min(rects[0].right, rects[1].right) -
                  Math.max(rects[0].left, rects[1].left) >
                  1 &&
                Math.min(rects[0].bottom, rects[1].bottom) -
                  Math.max(rects[0].top, rects[1].top) >
                  1;
              return card.scrollWidth > card.clientWidth + 1 || overlaps
                ? [
                    {
                      broker: card.querySelector("h3").textContent,
                      overflow: card.scrollWidth - card.clientWidth,
                      overlaps,
                    },
                  ]
                : [];
            }),
          );
        expect(issues, `${method} at ${width}px`).toEqual([]);
        expect(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth + 1,
          ),
        ).toBe(true);
      }
      await expect
        .poll(() =>
          page
            .locator(".bc-emblem img")
            .evaluateAll((images) =>
              images.every((image) => image.complete && image.naturalWidth > 0),
            ),
        )
        .toBe(true);
      await page.screenshot({
        path: `/tmp/kairo-connections-${width}.png`,
        fullPage: true,
        animations: "disabled",
      });
      expect(mock.external).toEqual([]);
    });
  }
  test("连接方式只在真实溢出时淡出右缘，键盘聚焦显示边框", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await mockConnections(page);
    await openConnections(page);
    const tabs = page.getByRole("group", { name: "连接方式", exact: true });
    const official = tabs.getByRole("button", { name: "官方 MCP", exact: true });
    const browser = tabs.getByRole("button", { name: "网页授权", exact: true });
    const scroller = tabs.locator("..");
    await expect(official).toHaveAttribute("aria-pressed", "true");
    await expect(scroller).not.toHaveAttribute("data-more-end", "");
    expect(await scroller.evaluate(element => element.scrollWidth)).toBe(await scroller.evaluate(element => element.clientWidth));

    await scroller.evaluate(element => { element.style.maxWidth = "70px"; });
    await expect(scroller).toHaveAttribute("data-more-end", "");
    await expect(scroller).not.toHaveCSS("mask-image", "none");
    await official.focus();
    await page.keyboard.press("Home");
    await expect(browser).toBeFocused();
    await expect(scroller).toHaveAttribute("data-more-end", "");
    await expect(scroller).toHaveCSS("mask-image", "none");
    await expect(browser).toHaveCSS("outline-style", "solid");
    expect(await browser.evaluate(element => parseFloat(getComputedStyle(element).outlineOffset))).toBeLessThan(0);
    await page.keyboard.press("End");
    await expect(official).toBeFocused();
    await expect(scroller).not.toHaveAttribute("data-more-end", "");
  });

  test("深色连接卡片保持实底与官方图标，减少动态且切换方式支持键盘", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const mock = await mockConnections(page);
    await openConnections(page);
    const tabs = page.getByRole("group", { name: "连接方式", exact: true });
    await tabs.getByRole("button", { name: "官方 MCP", exact: true }).focus();
    await page.keyboard.press("Home");
    await expect(
      tabs.getByRole("button", { name: "网页授权", exact: true }),
    ).toHaveAttribute("aria-pressed", "true");
    await page.keyboard.press("End");
    await expect(
      tabs.getByRole("button", { name: "官方 MCP", exact: true }),
    ).toBeFocused();
    await expect(page.locator(".bc-overview")).toHaveText("已核验 0 个连接");
    await expect(page.locator(".bc-connection-note")).toHaveCount(0);
    await page
      .getByRole("button", { name: "切换深色模式", exact: true })
      .click();
    const style = await brokerCard(page, "Webull").evaluate((card) => {
      // Rows sit on the canvas with no fill of their own; the first painted ancestor is solid and dark.
      let backing = card;
      while (backing.parentElement && getComputedStyle(backing).backgroundColor === "rgba(0, 0, 0, 0)")
        backing = backing.parentElement;
      const rgb = getComputedStyle(backing)
        .backgroundColor.match(/[\d.]+/g)
        .map(Number);
      return {
        own: getComputedStyle(card).backgroundColor,
        rgb,
        animation: getComputedStyle(card).animationName,
        motion: getComputedStyle(card).transitionDuration,
        logo: getComputedStyle(card.querySelector(".bc-emblem"))
          .backgroundColor,
      };
    });
    expect(style.own).toBe("rgba(0, 0, 0, 0)");
    expect(Math.max(...style.rgb.slice(0, 3))).toBeLessThan(110);
    expect(style.rgb.length === 3 || style.rgb[3] === 1).toBe(true);
    expect(style.logo).toBe("rgb(255, 255, 255)");
    expect(style.animation).toBe("none");
    expect(Number.parseFloat(style.motion)).toBeLessThanOrEqual(0.001);
    await page.screenshot({
      path: "/tmp/kairo-connections-dark.png",
      fullPage: true,
    });
    await page
      .getByRole("button", { name: "查看 Webull 接入方案", exact: true })
      .click();
    const dialog = page.getByRole("dialog", {
      name: "Webull 接入方案",
      exact: true,
    });
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("https://api.webull.com/mcp");
    await expect(dialog.locator("input,textarea,iframe")).toHaveCount(0);
    await page.screenshot({
      path: "/tmp/kairo-connections-dialog.png",
      fullPage: true,
    });
    await page.keyboard.press("Escape");
    expect(mock.requests.filter((request) => request.method !== "GET")).toEqual(
      [],
    );
    expect(mock.external).toEqual([]);
  });
});

test("券商接入方案弹窗遵守弹窗约定", async ({ page }) => {
  const { expectDialogContract } = require("./helpers/layout-guard");
  await page.setViewportSize({ width: 1280, height: 800 });
  await mockConnections(page);
  await openConnections(page);
  await expectDialogContract(page, {
    trigger: page.getByRole("button", { name: "查看 Robinhood 接入方案", exact: true }),
    dialog: page.getByRole("dialog", { name: "Robinhood 接入方案", exact: true }),
    firstFocus: "[data-dialog-close]",
  });
});
