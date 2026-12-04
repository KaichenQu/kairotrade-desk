const { chooseSelect } = require('./helpers/select');
const { test, expect } = require("@playwright/test");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const AUTH = "https://auth.test.invalid";
const USER = {
  id: "00000000-0000-4000-8000-000000000001",
  aud: "authenticated",
  role: "authenticated",
  email: "journal@example.com",
  app_metadata: { provider: "email" },
  user_metadata: {},
  created_at: "2026-10-01T00:00:00Z",
};
const ENTRIES = [
  {
    id: "entry-1",
    symbol: "NVDA",
    entry_type: "review",
    note: "回踩确认后入场，止损执行符合计划。",
    created_at: "2026-10-16T15:30:00Z",
  },
  {
    id: "entry-2",
    symbol: "MES",
    entry_type: "observation",
    note: "开盘区间仍未突破，等待确认。",
    created_at: "2026-10-15T14:00:00Z",
  },
];
const NOTES = [
  {
    id: "note-1",
    symbol_base: "NVDA",
    symbol_raw: "NASDAQ:NVDA",
    note_date: "2026-10-16",
    direction: "long",
    entry_price: 180,
    stop_loss: 174,
    take_profit: 192,
    risk_reward: 2,
    outcome: "win",
    confidence: 4,
    analysis_type: "价格行为",
    source: "md_upload",
    created_at: "2026-10-16T18:00:00Z",
  },
  {
    id: "note-2",
    symbol_base: "SPY",
    symbol_raw: "SPY",
    note_date: "2026-10-15",
    direction: "short",
    entry_price: 600,
    stop_loss: 605,
    take_profit: 590,
    risk_reward: 2,
    outcome: "open",
    confidence: null,
    analysis_type: null,
    source: "csv",
    created_at: "2026-10-15T18:00:00Z",
  },
];
// Mirrors GET /api/journal/stats for NOTES: one closed win, one open short.
const STATS = {
  total: 2,
  closed: 1,
  winRate: 1,
  avgRR: 2,
  expectancyPlanned: 2,
  byWeekday: [
    { key: "thu", count: 1, winRate: null, avgRR: null },
    { key: "fri", count: 1, winRate: 1, avgRR: 2 },
  ],
  byDirection: [
    { key: "long", count: 1, winRate: 1, avgRR: 2 },
    { key: "short", count: 1, winRate: null, avgRR: null },
  ],
  byAnalysisType: [
    { key: "unknown", count: 1, winRate: null, avgRR: null },
    { key: "价格行为", count: 1, winRate: 1, avgRR: 2 },
  ],
  bySymbol: [
    { key: "NVDA", count: 1, winRate: 1, avgRR: 2 },
    { key: "SPY", count: 1, winRate: null, avgRR: null },
  ],
  confidenceCalibration: [{ bucket: "4", count: 1, winRate: 1 }],
  generatedAt: "2026-10-17T10:00:00.000Z",
};
async function setup(page, options = {}) {
  const state = {
    entries: structuredClone(ENTRIES),
    notes: structuredClone(NOTES),
    calls: [],
    blocked: [],
    ...options,
  };
  const encode = (value) =>
    Buffer.from(JSON.stringify(value)).toString("base64url");
  const token = `${encode({ alg: "HS256", typ: "JWT" })}.${encode({ sub: USER.id, aud: "authenticated", exp: Math.floor(Date.now() / 1000) + 3600 })}.test`;
  const session = {
    access_token: token,
    refresh_token: "test-only",
    token_type: "bearer",
    expires_in: 3600,
    expires_at: Math.floor(Date.now() / 1000) + 3600,
    user: USER,
  };
  await page.addInitScript(
    ({ session, theme }) => {
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-theme-v2", theme);
      if (session)
        localStorage.setItem("sb-auth-auth-token", JSON.stringify(session));
    },
    {
      session: options.signedOut ? null : session,
      theme: options.dark ? "dark" : "light",
    },
  );
  await page.context().route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.origin === new URL(BASE).origin) return route.continue();
    if (url.origin === AUTH)
      return route.fulfill({
        json: url.pathname.endsWith("/user") ? USER : null,
        headers: {
          "access-control-allow-origin": new URL(BASE).origin,
          "access-control-allow-headers": "*",
        },
      });
    state.blocked.push(url.origin + url.pathname);
    return route.abort("blockedbyclient");
  });
  await page.route("**/src/lib/supabase.ts*", async (route) => {
    // The real module (same client factory as production) is loaded under ?real; this page replaces only its wiring.
    if (route.request().url().includes("?real")) return route.continue();
    return route.fulfill({
      contentType: "application/javascript",
      body: `import {createClient} from "/src/lib/supabase.ts?real";export const supabase=createClient('${AUTH}','test-only-public-key');export const supabaseEnabled=true;`,
    });
  });
  await page.route("**/api/**", async (route) => {
    const request = route.request(),
      path = new URL(request.url()).pathname,
      method = request.method();
    const body = request.postData() ? request.postDataJSON() : null;
    state.calls.push({
      search: new URL(request.url()).search,
      path,
      method,
      body,
      auth: request.headers().authorization,
    });
    const reply = (json, status = 200) => route.fulfill({ status, json });
    // Mirrors internal/accounts: limit clamped to 1..200, offset honoured, has_more from a limit+1 probe.
    const page = (rows, key) => {
      const query = new URL(request.url()).searchParams;
      const limit = Math.max(1, Math.min(200, Number.parseInt(query.get("limit"), 10) || 50));
      const offset = Number.parseInt(query.get("offset"), 10) || 0;
      return { [key]: rows.slice(offset, offset + limit), has_more: rows.length > offset + limit };
    };
    if (path === "/api/journal" && method === "GET")
      return state.journalFail ? route.fulfill({ status: 502, contentType: "text/html", body: "<html>Bad Gateway</html>" }) : reply(page(state.entries, "entries"));
    if (path === "/api/notes" && method === "GET")
      return state.notesFail ? route.fulfill({ status: 502, contentType: "text/html", body: "<html>Bad Gateway</html>" }) : reply(page(state.notes, "notes"));
    if (path === "/api/journal/stats" && method === "GET")
      return reply(state.stats || STATS);
    if (path === "/api/chat" && method === "POST")
      return route.fulfill({ contentType: "text/event-stream", body: 'data: {"text":"样本量仍偏小。"}\n\ndata: [DONE]\n\n' });
    if (path === "/api/journal" && method === "POST") {
      if (state.createError) return reply({ error: state.createError }, 500);
      if (state.createHold) await state.createHold;
      const entry = {
        id: "entry-created",
        ...body,
        created_at: "2026-10-17T10:00:00Z",
      };
      state.entries.unshift(entry);
      return reply({ entry });
    }
    if (method === "DELETE" && /^\/api\/(journal|notes)\//.test(path)) {
      if (state.deleteError) return reply({ error: state.deleteError }, 500);
      if (path.includes("/journal/"))
        state.entries = state.entries.filter(
          (item) => item.id !== path.split("/").pop(),
        );
      else
        state.notes = state.notes.filter(
          (item) => item.id !== path.split("/").pop(),
        );
      return reply({ deleted: true });
    }
    if (path === "/api/notes/import") {
      if (state.noCredits)
        return reply({ needCredits: true, error: "need_credits", balance: 0, need: 2 }, 402);
      return reply(
        state.importResult || {
          imported: [
            {
              id: "imported-note",
              symbol: body.symbol || "NVDA",
              date: "2026-10-16",
              r2_key: "test-owner/canonical.md",
            },
          ],
          skipped: [],
          errors: [],
          charged: body.type === "freetext" ? 2 : 0,
        },
        state.importStatus || 200,
      );
    }
    if (path === "/api/credits") return reply({ balance: 20 });
    return reply({ error: "No live API in journal tests" }, 503);
  });
  await page.goto(BASE + "/journal");
  const bypass = page.locator("button.login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(
    page.getByRole("heading", { name: "交易复盘", exact: true }),
  ).toBeVisible();
  if (!options.signedOut && !options.journalFail)
    await expect(page.locator(".journal-record-list > article")).toHaveCount(
      Math.min(state.entries.length, 50),
    );
  return state;
}
async function notesEditor(page, tab) {
  await page.getByRole("button", { name: /^交易笔记/ }).click();
  await page
    .locator(".ui-page-header")
    .getByRole("button", { name: "导入笔记" })
    .click();
  if (tab) await page.getByRole("button", { name: tab, exact: true }).click();
}
const writes = (state) => state.calls.filter((call) => call.method !== "GET");

test.describe("统一复盘工作区", () => {
  test("未登录仅有一个紧凑入口，页签支持键盘且不发私有数据请求", async ({
    page,
  }) => {
    const state = await setup(page, { signedOut: true });
    await expect(page.locator(".journal-signin")).toHaveCount(1);
    await expect(
      page.locator(".journal-signin").getByRole("button", { name: "登录", exact: true }),
    ).toHaveCount(1);
    await expect(page.locator(".journal-records, .journal-editor")).toHaveCount(
      0,
    );
    const tab = page.getByRole("button", { name: "日志", exact: true });
    await tab.focus();
    await page.keyboard.press("ArrowRight");
    await expect(
      page.getByRole("button", { name: "交易笔记", exact: true }),
    ).toBeFocused();
    await expect(page.locator("#journal-content")).toHaveCount(1);
    const rect = await page.locator(".journal-signin").boundingBox();
    expect(rect.height).toBeLessThan(220);
    expect(
      state.calls.filter((call) =>
        ["/api/journal", "/api/notes"].includes(call.path),
      ),
    ).toEqual([]);
    await page.screenshot({
      path: "/tmp/kairo-journal-signedout.png",
      fullPage: true,
      animations: "disabled",
    });
    await page.locator(".journal-signin").getByRole("button", { name: "登录", exact: true }).click();
    await expect(page).toHaveURL(/\/login\?next=%2Fjournal(?:%3Ftab%3Dnotes)?$/);
    expect(state.blocked).toEqual([]);
  });
  test("英文命名统一，日期有机器可读属性，窄屏登录按钮没有左偏移", async ({ page }) => {
    await setup(page);
    await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
    await page.reload();
    await expect(page.getByRole("heading", { level: 1, name: "Journal", exact: true })).toBeVisible();
    await expect(page.getByRole("navigation", { name: "Main navigation", exact: true }).getByRole("link", { name: "Journal", exact: true })).toBeVisible();
    await expect(page.locator(".journal-entry time").first()).toHaveAttribute("datetime", /^2026-10-16T/);
    await page.getByRole("button", { name: /^Trade notes/ }).click();
    await expect(page.locator(".journal-note time").first()).toHaveAttribute("datetime", "2026-10-16");
  });
  test("320px 未登录时登录按钮没有 68px 左偏移", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 760 });
    await setup(page, { signedOut: true });
    const margin = await page.locator(".journal-signin .journal-primary").evaluate(element => getComputedStyle(element).marginLeft);
    expect(margin).toBe("0px");
  });
  test("本地预览没有登录服务时，复盘登录按钮显示预览提示而不是跳到登录页", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("ab-lang", "zh"));
    await page.route("**/src/lib/supabase.ts*", (route) => route.fulfill({ contentType: "application/javascript", body: "export const supabase=null;export const supabaseEnabled=false;" }));
    await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: {} }));
    await page.goto(BASE + "/journal");
    await expect(page.getByRole("heading", { name: "交易复盘", exact: true })).toBeVisible();
    await page.locator(".journal-signin").getByRole("button", { name: "登录", exact: true }).click();
    await expect(page.getByRole("status").filter({ hasText: "预览模式不支持此功能" })).toBeVisible();
    await expect(page).toHaveURL(BASE + "/journal");
  });
  test("真实账户入口加载记录，搜索和类型过滤不会写数据", async ({ page }) => {
    const state = await setup(page);
    await page.screenshot({
      path: "/tmp/kairo-journal-desktop.png",
      animations: "disabled",
    });
    await page.getByLabel("搜索当前记录").fill("NVDA");
    await expect(page.locator(".journal-record-list > article")).toHaveCount(1);
    await chooseSelect(page.getByLabel("筛选日志类型"), "observation");
    await expect(page.getByText("未找到匹配记录")).toBeVisible();
    await page.getByLabel("搜索当前记录").clear();
    await expect(page.locator(".journal-record-list > article")).toHaveCount(1);
    await expect(page.locator(".journal-record-list")).toContainText("MES");
    expect(writes(state)).toEqual([]);
    expect(
      state.calls.find((call) => call.path === "/api/journal").auth,
    ).toMatch(/^Bearer /);
  });
  test("日志新增保留标的类型和正文，服务器失败恢复草稿", async ({ page }) => {
    const state = await setup(page, { createError: "保存暂时失败" });
    await page.getByRole("button", { name: "写日志", exact: true }).click();
    const editor = page.locator(".journal-editor:visible");
    await editor.getByLabel("标的", { exact: true }).fill("nvda");
    await chooseSelect(editor.getByLabel("类型", { exact: true }), "review");
    await editor.getByLabel("日志内容").fill("先确认突破，再记录无效条件。");
    await editor.getByRole("button", { name: "添加日志" }).click();
    await expect(editor.getByRole("alert")).toHaveText("保存暂时失败");
    await expect(editor.getByLabel("日志内容")).toHaveValue(
      "先确认突破，再记录无效条件。",
    );
    await expect(page.locator(".journal-record-list > article")).toHaveCount(2);
    state.createError = null;
    await editor.getByLabel("日志内容").press("Control+Enter");
    await expect(page.locator(".journal-record-list > article")).toHaveCount(3);
    await expect(editor.getByLabel("日志内容")).toHaveValue("");
    expect(writes(state).at(-1).body).toEqual({
      symbol: "NVDA",
      entry_type: "review",
      note: "先确认突破，再记录无效条件。",
    });
    await page.screenshot({
      path: "/tmp/kairo-journal-saved.png",
      fullPage: false,
      animations: "disabled",
    });
  });
  test("加载失败显示可读文案和重试，不暴露 JSON 解析错误", async ({ page }) => {
    const state = await setup(page, { journalFail: true, notesFail: true });
    const alert = page.locator(".journal-load-error");
    await expect(alert).toContainText("无法加载日志");
    await expect(page.getByRole("alert")).not.toContainText(/Unexpected|JSON|HTTP/);
    await expect(page.getByText("暂无日志")).toHaveCount(0);
    state.journalFail = false;
    await alert.getByRole("button", { name: "重试", exact: true }).click();
    await expect(page.locator(".journal-record-list > article")).toHaveCount(2);
    await expect(alert).toHaveCount(0);
    await page.getByRole("button", { name: /^交易笔记/ }).click();
    await expect(page.locator(".journal-load-error")).toContainText("无法加载交易笔记");
    state.notesFail = false;
    await page.locator(".journal-load-error").getByRole("button", { name: "重试", exact: true }).click();
    await expect(page.locator(".journal-note")).toHaveCount(2);
  });
  // The dev server runs StrictMode, which mounts the first-page effect twice; a Set keeps the request order and drops that repeat.
  const searches = (state, path) => [...new Set(state.calls.filter(call => call.path === path && call.method === "GET").map(call => call.search))];
  test("计数在还有更多时带加号，加载更多按 offset 取下一页直到按钮消失", async ({ page }) => {
    const many = Array.from({ length: 120 }, (_, index) => ({ id: `bulk-${index}`, symbol: "SPY", entry_type: "observation", note: `记录 ${index}`, created_at: "2026-10-14T14:00:00Z" }));
    const state = await setup(page, { entries: many });
    await expect(page.getByRole("button", { name: /^日志/ })).toContainText("50+");
    await expect(page.locator(".journal-list-footer")).toContainText("已加载 50 条");
    const more = page.getByRole("button", { name: "加载更多", exact: true });
    await more.click();
    await expect(page.locator(".journal-list-footer")).toContainText("已加载 100 条");
    await more.click();
    await expect(more).toHaveCount(0);
    await expect(page.locator(".journal-list-footer")).toContainText("已加载 120 条");
    await expect(page.getByRole("button", { name: /^日志/ })).not.toContainText("+");
    expect(searches(state, "/api/journal")).toEqual(["?limit=50&offset=0", "?limit=50&offset=50", "?limit=50&offset=100"]);
  });
  test("超过后端 200 条上限时逐页加载，最早的一条可见、没有重复行、每个请求都是 limit=50", async ({ page }) => {
    const entries = Array.from({ length: 230 }, (_, index) => ({ id: `bulk-${index}`, symbol: "SPY", entry_type: "observation", note: `日志记录 ${index}`, created_at: `2026-09-${String(30 - Math.floor(index / 10)).padStart(2, "0")}T14:00:00Z` }));
    const notes = Array.from({ length: 230 }, (_, index) => ({ ...NOTES[0], id: `bulk-note-${index}`, symbol_base: "SPY", symbol_raw: "SPY", note_date: "2026-09-01", analysis_type: `笔记记录 ${index}` }));
    const state = await setup(page, { entries, notes });
    const more = page.getByRole("button", { name: "加载更多", exact: true });
    for (let loaded = 50; loaded < 230; loaded += 50) await more.click(), await expect(page.locator(".journal-record-list > article")).toHaveCount(Math.min(loaded + 50, 230));
    await expect(more).toHaveCount(0);
    await expect(page.locator(".journal-record-list > article").filter({ hasText: "日志记录 229" })).toHaveCount(1);
    const ids = await page.locator(".journal-record-list > article").evaluateAll(list => list.map(item => item.textContent));
    expect(new Set(ids).size).toBe(230);
    expect(searches(state, "/api/journal")).toEqual([0, 50, 100, 150, 200].map(offset => `?limit=50&offset=${offset}`));
    await page.getByRole("button", { name: /^交易笔记/ }).click();
    await expect(page.locator(".journal-note")).toHaveCount(50);
    for (let loaded = 50; loaded < 230; loaded += 50) await more.click(), await expect(page.locator(".journal-note")).toHaveCount(Math.min(loaded + 50, 230));
    await expect(more).toHaveCount(0);
    await expect(page.locator(".journal-note").filter({ hasText: "笔记记录 229" })).toHaveCount(1);
    const noteIds = await page.locator(".journal-note").evaluateAll(list => list.map(item => item.textContent));
    expect(new Set(noteIds).size).toBe(230);
    expect(searches(state, "/api/notes")).toEqual([0, 50, 100, 150, 200].map(offset => `?limit=50&offset=${offset}`));
  });
  test("不足一页时计数是实际条数且没有加载更多", async ({ page }) => {
    await setup(page);
    await expect(page.getByRole("button", { name: /^日志/ })).not.toContainText("最近");
    await expect(page.getByRole("button", { name: /^日志/ })).toContainText("2");
    await expect(page.locator(".journal-list-footer")).toContainText("已加载 2 条");
    await expect(page.getByRole("button", { name: "加载更多" })).toHaveCount(0);
  });
  test("free-form journal symbol validation keeps eight shortcuts in the shared Select", async ({ page }) => {
    const state = await setup(page);
    await page.getByRole("button", { name: "写日志", exact: true }).click();
    const editor = page.locator(".journal-editor:visible");
    await expect(page.locator("datalist")).toHaveCount(0);
    const symbol = editor.getByLabel("标的", { exact: true });
    const common = editor.getByRole("combobox", { name: "常用标的", exact: true });
    await common.click();
    await expect(page.getByRole("option")).toHaveCount(8);
    await page.keyboard.press("Escape");
    await expect(common).toBeFocused();
    await chooseSelect(common, "NVDA");
    await expect(symbol).toHaveValue("NVDA");
    await editor.getByLabel("日志内容").fill("自定义标的测试。");
    await symbol.fill("bad symbol!");
    await editor.getByRole("button", { name: "添加日志" }).click();
    await expect(symbol).toHaveAttribute("aria-invalid", "true");
    await expect(editor.locator("#journal-symbol-error")).toContainText("请输入有效代码");
    expect(writes(state)).toEqual([]);
    await symbol.fill("brk.b");
    await expect(symbol).toHaveAttribute("aria-invalid", "false");
    await editor.getByRole("button", { name: "添加日志" }).click();
    await expect(page.locator(".journal-record-list > article")).toHaveCount(3);
    expect(writes(state).at(-1).body.symbol).toBe("BRK.B");
  });
  const isDelete = (response) => response.request().method() === "DELETE";
  const dialog = (page) => page.getByRole("alertdialog", { name: "删除这条日志？" });
  const askDelete = (page, name) => page.getByRole("button", { name, exact: true }).click();
  const confirmDelete = async (page) => {
    const response = page.waitForResponse(isDelete);
    await dialog(page).getByRole("button", { name: "删除", exact: true }).click();
    return response;
  };
  const THREE = [
    { id: "e-a", symbol: "NVDA", entry_type: "review", note: "a", created_at: "2026-10-16T15:00:00Z" },
    { id: "e-b", symbol: "MES", entry_type: "review", note: "b", created_at: "2026-10-15T15:00:00Z" },
    { id: "e-c", symbol: "TSLA", entry_type: "review", note: "c", created_at: "2026-10-14T15:00:00Z" },
  ];
  test("删除先弹出确认：焦点进入对话框，取消不发送请求且焦点回到删除按钮", async ({ page }) => {
    const state = await setup(page);
    const trigger = page.getByRole("button", { name: "删除日志 NVDA", exact: true });
    await trigger.click();
    await expect(dialog(page)).toBeVisible();
    await expect(dialog(page).getByRole("button", { name: "取消", exact: true })).toBeFocused();
    await dialog(page).getByRole("button", { name: "取消", exact: true }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(trigger).toBeFocused();
    await expect(page.locator(".journal-record-list > article")).toHaveCount(2);
    await page.waitForTimeout(300);
    expect(writes(state)).toEqual([]);
  });
  test("确认后只发送一次删除，记录随即消失", async ({ page }) => {
    const state = await setup(page);
    await askDelete(page, "删除日志 NVDA");
    const response = await confirmDelete(page);
    expect(response.status()).toBe(200);
    await expect(page.locator(".journal-record-list > article")).toHaveCount(1);
    await expect(page.locator(".journal-record-list")).not.toContainText("NVDA");
    await expect(page.getByRole("alert")).toHaveCount(0);
    expect(writes(state).map(call => call.method + " " + call.path)).toEqual(["DELETE /api/journal/entry-1"]);
  });
  test("删除返回 404 视为已删除，不恢复也不报错", async ({ page }) => {
    await setup(page);
    await page.route("**/api/journal/entry-1", route => route.request().method() === "DELETE" ? route.fulfill({ status: 404, json: { error: "not found" } }) : route.fallback());
    await askDelete(page, "删除日志 NVDA");
    const response = await confirmDelete(page);
    expect(response.status()).toBe(404);
    await expect(page.locator(".journal-record-list > article")).toHaveCount(1);
    await expect(page.locator(".journal-record-list")).not.toContainText("NVDA");
    await expect(page.getByRole("alert")).toHaveCount(0);
  });
  test("删除失败时记录恢复到原来的排序位置并显示错误，重试成功", async ({ page }) => {
    const state = await setup(page, { entries: THREE, deleteError: "删除失败，请重试" });
    await askDelete(page, "删除日志 MES");
    const response = await confirmDelete(page);
    expect(response.status()).toBe(500);
    await expect(page.getByRole("alert")).toHaveText("删除失败，请重试");
    const rows = page.locator(".journal-record-list > article");
    await expect(rows).toHaveCount(3);
    await expect(rows.nth(0)).toContainText("NVDA");
    await expect(rows.nth(1)).toContainText("MES");
    await expect(rows.nth(2)).toContainText("TSLA");
    state.deleteError = null;
    await askDelete(page, "删除日志 MES");
    expect((await confirmDelete(page)).status()).toBe(200);
    await expect(rows).toHaveCount(2);
    await expect(page.locator(".journal-record-list")).not.toContainText("MES");
    expect(writes(state).filter(call => call.method === "DELETE")).toHaveLength(2);
  });
  test("删除请求挂起时确认保持忙碌且不重复发送，失败恢复排序后可删除另一条", async ({ page }) => {
    const state = await setup(page, { entries: THREE });
    let failB, requests = 0;
    const gate = new Promise(resolve => { failB = resolve; });
    await page.route("**/api/journal/e-b", async route => {
      if (route.request().method() !== "DELETE") return route.fallback();
      requests++;
      await gate;
      await route.fulfill({ status: 500, json: { error: "B 删除失败" } });
    });
    await askDelete(page, "删除日志 MES");
    const layer = dialog(page), confirm = layer.getByRole("button", { name: "删除", exact: true });
    await confirm.click();
    await expect(confirm).toBeDisabled();
    await expect(confirm).toHaveAttribute("aria-busy", "true");
    await expect(layer.getByRole("button", { name: "取消", exact: true })).toBeDisabled();
    await page.keyboard.press("Enter"); await page.keyboard.press("Escape"); await page.mouse.click(8, 8);
    await expect(layer).toBeVisible();
    expect(requests).toBe(1);
    failB();
    await expect(layer).toHaveCount(0);
    await expect(page.getByRole("alert")).toHaveText("B 删除失败");
    const rows = page.locator(".journal-record-list > article");
    await expect(rows).toHaveCount(3);
    await expect(rows.nth(1)).toContainText("MES");
    await askDelete(page, "删除日志 NVDA");
    expect((await confirmDelete(page)).status()).toBe(200);
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0)).toContainText("MES");
    expect(state.entries.map(entry => entry.id)).toEqual(["e-b", "e-c"]);
  });
  test("确认删除后焦点落到顶上来的下一行删除按钮，列表清空时落到列表标题", async ({ page }) => {
    await setup(page);
    await askDelete(page, "删除日志 NVDA");
    await confirmDelete(page);
    await expect(page.getByRole("button", { name: "删除日志 MES", exact: true })).toBeFocused();
    await askDelete(page, "删除日志 MES");
    await confirmDelete(page);
    await expect(page.locator(".journal-record-list > article")).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "日志记录", exact: true })).toBeFocused();
  });
  test("删除最后一行后焦点落到上一行，笔记同理", async ({ page }) => {
    await setup(page, { entries: THREE });
    await askDelete(page, "删除日志 TSLA");
    await confirmDelete(page);
    await expect(page.getByRole("button", { name: "删除日志 MES", exact: true })).toBeFocused();
    await page.getByRole("button", { name: /^交易笔记/ }).click();
    await page.getByRole("button", { name: "删除笔记 NVDA", exact: true }).click();
    await page.getByRole("alertdialog", { name: "删除这条笔记？" }).getByRole("button", { name: "删除", exact: true }).click();
    await expect(page.getByRole("button", { name: "删除笔记 SPY", exact: true })).toBeFocused();
  });
  test("相邻行是保存中的临时行（删除按钮禁用）时，焦点落到列表标题而不是 body", async ({ page }) => {
    let release;
    await setup(page, { entries: [ENTRIES[0]], createHold: new Promise(resolve => { release = resolve; }) });
    await page.getByRole("button", { name: "写日志", exact: true }).click();
    const editor = page.locator(".journal-editor:visible");
    await editor.getByLabel("标的", { exact: true }).fill("tsla");
    await editor.getByLabel("日志内容").fill("保存中");
    await editor.getByRole("button", { name: "添加日志" }).click();
    await expect(page.locator(".journal-record-list > article")).toHaveCount(2);
    await expect(page.getByRole("button", { name: "删除日志 TSLA", exact: true })).toBeDisabled();
    await askDelete(page, "删除日志 NVDA");
    await confirmDelete(page);
    await expect(page.getByRole("heading", { name: "日志记录", exact: true })).toBeFocused();
    release();
    await expect(page.getByRole("button", { name: "删除日志 TSLA", exact: true })).toBeEnabled();
  });
  // A page-2 request held across a delete: its late response belongs to a stale list generation and must be dropped.
  const staleSecondPage = async (page, kind) => {
    const entries = kind === "entries";
    const items = Array.from({ length: 101 }, (_, index) => entries
      ? { id: `bulk-${index}`, symbol: "SPY", entry_type: "observation", note: `记录 ${index}`, created_at: "2026-10-14T14:00:00Z" }
      : { ...NOTES[0], id: `bulk-${index}`, symbol_base: "SPY", symbol_raw: "SPY", note_date: "2026-09-01", analysis_type: `笔记 ${index}` });
    const state = await setup(page, { [kind]: items });
    const rows = page.locator(entries ? ".journal-record-list > article" : ".journal-note");
    if (!entries) await page.getByRole("button", { name: /^交易笔记/ }).click();
    await expect(rows).toHaveCount(50);
    const nums = () => rows.evaluateAll(list => list.map(item => Number(item.textContent.match(/(?:记录|笔记) (\d+)/)[1])));
    const range = (from, to) => Array.from({ length: to - from + 1 }, (_, index) => from + index);
    const api = entries ? "/api/journal" : "/api/notes";
    let release, held = false;
    const gate = new Promise(resolve => (release = resolve));
    await page.route(`**${api}*`, async route => {
      const url = new URL(route.request().url());
      if (url.pathname !== api || route.request().method() !== "GET" || url.searchParams.get("offset") !== "50" || held) return route.fallback();
      held = true;
      const stale = structuredClone(state[kind]).slice(50, 100);
      await gate;
      await route.fulfill({ json: { [kind]: stale, has_more: true } });
    });
    const more = page.getByRole("button", { name: "加载更多", exact: true });
    const heldRequest = page.waitForRequest(request => request.url().includes("offset=50"));
    await more.click();
    await heldRequest;
    await page.locator('[data-delete-id="bulk-0"]').click();
    const confirm = page.getByRole("alertdialog", { name: entries ? "删除这条日志？" : "删除这条笔记？" });
    const deleted = page.waitForResponse(isDelete);
    await confirm.getByRole("button", { name: "删除", exact: true }).click();
    await deleted;
    await expect.poll(nums).toEqual(range(1, 50));
    const staleResponse = page.waitForResponse(response => response.url().includes("offset=50"));
    release();
    await staleResponse;
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    expect(await nums()).toEqual(range(1, 50));
    await expect(page.locator(".journal-list-footer")).toContainText("已加载 50 条");
    await expect(more).toBeEnabled();
    await more.click();
    await expect(rows).toHaveCount(100);
    expect(await nums()).toEqual(range(1, 100));
    await expect(more).toHaveCount(0);
    // The held stale request never reached the shared handler, so the one recorded offset=50 call is the fresh follow-up.
    expect(state.calls.filter(call => call.path === api && call.method === "GET" && call.search.includes("offset=50"))).toHaveLength(1);
    expect(state.calls.some(call => call.path === api && call.search.includes("offset=100"))).toBe(false);
  };
  test("日志：第二页请求挂起时删除首行，迟到的旧第二页被忽略，之后加载更多不漏行不重复", async ({ page }) => {
    await staleSecondPage(page, "entries");
  });
  test("笔记：第二页请求挂起时删除首行，迟到的旧第二页被忽略，之后加载更多不漏行不重复", async ({ page }) => {
    await staleSecondPage(page, "notes");
  });
  // The page-1 reload after a delete fails: the old cursor must not survive, load-more stays unavailable until Retry reloads page 1.
  const failedFirstPage = async (page, kind) => {
    const entries = kind === "entries";
    const items = Array.from({ length: 101 }, (_, index) => entries
      ? { id: `bulk-${index}`, symbol: "SPY", entry_type: "observation", note: `记录 ${index}`, created_at: "2026-10-14T14:00:00Z" }
      : { ...NOTES[0], id: `bulk-${index}`, symbol_base: "SPY", symbol_raw: "SPY", note_date: "2026-09-01", analysis_type: `笔记 ${index}` });
    const state = await setup(page, { [kind]: items });
    const rows = page.locator(entries ? ".journal-record-list > article" : ".journal-note");
    if (!entries) await page.getByRole("button", { name: /^交易笔记/ }).click();
    const nums = () => rows.evaluateAll(list => list.map(item => Number(item.textContent.match(/(?:记录|笔记) (\d+)/)[1])));
    const api = entries ? "/api/journal" : "/api/notes";
    const more = page.getByRole("button", { name: "加载更多", exact: true });
    await expect(rows).toHaveCount(50);
    await more.click();
    await expect(rows).toHaveCount(100);
    let failing = true;
    await page.route(`**${api}*`, route => {
      const url = new URL(route.request().url());
      if (url.pathname !== api || route.request().method() !== "GET" || url.searchParams.get("offset") !== "0" || !failing) return route.fallback();
      return route.fulfill({ status: 500, json: { error: "boom" } });
    });
    await page.locator('[data-delete-id="bulk-0"]').click();
    const failed = page.waitForResponse(response => response.request().method() === "GET" && response.url().includes("offset=0") && response.status() === 500);
    await page.getByRole("alertdialog", { name: entries ? "删除这条日志？" : "删除这条笔记？" }).getByRole("button", { name: "删除", exact: true }).click();
    await failed;
    const retry = page.locator(".journal-load-error").getByRole("button", { name: "重试", exact: true });
    await expect(retry).toBeVisible();
    await expect(more).toHaveCount(0);
    failing = false;
    const reloaded = page.waitForResponse(response => response.request().method() === "GET" && response.url().includes("offset=0") && response.status() === 200);
    await retry.click();
    await reloaded;
    await expect(rows).toHaveCount(50);
    expect(await nums()).toEqual(Array.from({ length: 50 }, (_, index) => index + 1));
    await expect(page.locator(".journal-load-error")).toHaveCount(0);
    const next = page.waitForResponse(response => response.url().includes("offset=50"));
    await more.click();
    await next;
    await expect(rows).toHaveCount(100);
    expect(await nums()).toEqual(Array.from({ length: 100 }, (_, index) => index + 1));
    await expect(more).toHaveCount(0);
    // One offset=50 call from the first load-more, one after the retry; never a stale offset=100.
    expect(state.calls.filter(call => call.path === api && call.method === "GET" && call.search.includes("offset=50"))).toHaveLength(2);
    expect(state.calls.some(call => call.path === api && call.search.includes("offset=100"))).toBe(false);
  };
  test("日志：首页重载失败后不留旧游标，重试成功后加载更多从 offset=50 取起不漏行不重复", async ({ page }) => {
    await failedFirstPage(page, "entries");
  });
  test("笔记：首页重载失败后不留旧游标，重试成功后加载更多从 offset=50 取起不漏行不重复", async ({ page }) => {
    await failedFirstPage(page, "notes");
  });
  test("加载 100 条后删除第 60 条，首页重载后焦点在仍存在的删除按钮上而不是 body", async ({ page }) => {
    const entries = Array.from({ length: 100 }, (_, index) => ({ id: `bulk-${index}`, symbol: "SPY", entry_type: "observation", note: `记录 ${index}`, created_at: "2026-10-14T14:00:00Z" }));
    await setup(page, { entries });
    await page.getByRole("button", { name: "加载更多", exact: true }).click();
    const rows = page.locator(".journal-record-list > article");
    await expect(rows).toHaveCount(100);
    await page.locator('[data-delete-id="bulk-59"]').click();
    await confirmDelete(page);
    await expect(rows).toHaveCount(50);
    await expect(page.locator('[data-delete-id="bulk-59"]')).toHaveCount(0);
    await expect(page.locator('[data-delete-id="bulk-49"]')).toBeFocused();
    expect(await page.evaluate(() => document.activeElement === document.body)).toBe(false);
  });
  test("删除成功后，更早发出、更晚返回的笔记列表响应不会让该笔记重新出现", async ({ page }) => {
    const state = await setup(page);
    let release;
    const gate = new Promise((resolve) => (release = resolve));
    const held = { armed: false, started: false };
    await page.route(/\/api\/notes(\?|$)/, async route => {
      if (route.request().method() !== "GET" || !held.armed) return route.fallback();
      held.armed = false;
      const snapshot = structuredClone(state.notes);
      held.started = true;
      await gate;
      await route.fulfill({ json: { notes: snapshot } });
    });
    await notesEditor(page, "表单");
    await page.locator(".journal-note-form").getByLabel("标的", { exact: true }).fill("QQQ");
    held.armed = true;
    await page.locator(".journal-note-form").getByRole("button", { name: "导入", exact: true }).click();
    await expect.poll(() => held.started).toBe(true);
    await page.getByRole("button", { name: "删除笔记 NVDA", exact: true }).click();
    const response = page.waitForResponse(isDelete);
    await page.getByRole("alertdialog", { name: "删除这条笔记？" }).getByRole("button", { name: "删除", exact: true }).click();
    expect((await response).status()).toBe(200);
    await expect(page.locator(".journal-note")).toHaveCount(1);
    const listed = page.waitForResponse((r) => r.request().method() === "GET" && /\/api\/notes(\?|$)/.test(r.url()));
    release();
    await (await listed).finished();
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
    await expect(page.locator(".journal-note")).toHaveCount(1);
    await expect(page.locator(".journal-note")).toContainText("SPY");
    await expect(page.locator(".journal-record-list")).not.toContainText("NVDA");
  });
  test("交易笔记保留规范价位、来源及方向过滤，删除失败可恢复", async ({
    page,
  }) => {
    const state = await setup(page, { deleteError: "笔记删除失败" });
    await page.getByRole("button", { name: /^交易笔记/ }).click();
    await expect(page.locator(".journal-note")).toHaveCount(2);
    await expect(page.locator(".journal-note").first().locator(".journal-source > span")).toHaveText(["Markdown", "价格行为"]);
    await expect(
      page.locator(".journal-note").first().locator("dd"),
    ).toHaveText(["180", "174", "192", "2", "4"]);
    await chooseSelect(page.getByLabel("筛选笔记方向"), "long");
    await expect(page.locator(".journal-note")).toHaveCount(1);
    const noteDialog = page.getByRole("alertdialog", { name: "删除这条笔记？" });
    const confirmNote = async () => {
      const response = page.waitForResponse(isDelete);
      await noteDialog.getByRole("button", { name: "删除", exact: true }).click();
      return response;
    };
    await page
      .getByRole("button", { name: "删除笔记 NVDA", exact: true })
      .click();
    expect((await confirmNote()).status()).toBe(500);
    await expect(page.getByRole("alert")).toHaveText("笔记删除失败");
    await expect(page.locator(".journal-note")).toHaveCount(1);
    state.deleteError = null;
    await page
      .getByRole("button", { name: "删除笔记 NVDA", exact: true })
      .click();
    expect((await confirmNote()).status()).toBe(200);
    await expect(page.locator(".journal-note")).toHaveCount(0);
  });
  for (const [name, type, raw] of [
    ["plan.md", "md_upload", "# NVDA\n观察记录"],
    ["trades.csv", "csv", "symbol,direction\nNVDA,long"],
  ]) {
    test(`${name} 文件导入保持原文和文件类型`, async ({ page }) => {
      const state = await setup(page);
      await notesEditor(page);
      await page.getByLabel("选择笔记文件").setInputFiles({
        name,
        mimeType: "text/plain",
        buffer: Buffer.from(raw),
      });
      await expect(
        page.getByRole("status").filter({ hasText: "已导入" }),
      ).toContainText("已导入 1");
      expect(writes(state).at(-1).body).toEqual({ type, raw, filename: name });
    });
  }
  test("不支持或超过2MB文件不会提交，文件页签键盘可切换", async ({ page }) => {
    const state = await setup(page);
    await notesEditor(page);
    await page.getByLabel("选择笔记文件").setInputFiles({
      name: "notes.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("text"),
    });
    await expect(page.getByRole("alert")).toContainText("仅支持");
    await page.getByLabel("选择笔记文件").setInputFiles({
      name: "notes.md",
      mimeType: "text/plain",
      buffer: Buffer.alloc(2 * 1024 * 1024 + 1),
    });
    await expect(page.getByRole("alert")).toContainText("超过 2MB");
    expect(writes(state)).toEqual([]);
    await page.getByRole("button", { name: "文件", exact: true }).focus();
    await page.keyboard.press("End");
    await expect(
      page.getByRole("button", { name: "表单", exact: true }),
    ).toBeFocused();
  });
  test("文本AI导入只由点击触发，额度不足保留内容，结果保留扣费与错误明细", async ({
    page,
  }) => {
    const state = await setup(page, { noCredits: true });
    await notesEditor(page, "粘贴");
    await page
      .getByLabel("交易记录", { exact: true })
      .fill("NVDA 入场180，止损174，目标192。");
    expect(writes(state)).toEqual([]);
    await page.getByRole("button", { name: "导入", exact: true }).click();
    await expect(page.getByRole("alert")).toContainText("可用 0 Kits，需要 20 Kits");
    await expect(page.getByLabel("交易记录", { exact: true })).toHaveValue(
      "NVDA 入场180，止损174，目标192。",
    );
    state.noCredits = false;
    state.importResult = {
      imported: [
        {
          id: "n3",
          symbol: "NVDA",
          date: "2026-10-16",
          r2_key: "owner/canonical.md",
        },
      ],
      skipped: [{ reason: "duplicate", body_hash: "test" }],
      errors: [{ input: "line2", message: "第二条缺少标的" }],
      charged: 2,
    };
    await page.getByRole("button", { name: "导入", exact: true }).click();
    await expect(
      page.getByRole("status").filter({ hasText: "已导入" }),
    ).toContainText("已扣 20 Kits");
    await expect(page.getByLabel("交易记录", { exact: true })).toHaveValue("");
    await page.getByText("错误 1", { exact: true }).click();
    await expect(page.getByText("第二条缺少标的")).toBeVisible();
    expect(writes(state).at(-1).body).toEqual({
      type: "freetext",
      raw: "NVDA 入场180，止损174，目标192。",
    });
  });
  test("表单导入保留完整字段，未填写价位不会变成零", async ({ page }) => {
    const state = await setup(page);
    await notesEditor(page, "表单");
    const form = page.locator(".journal-note-form");
    await form.getByLabel("标的", { exact: true }).fill("NVDA");
    await form.getByLabel("日期", { exact: true }).fill("2026-10-16");
    await chooseSelect(form.getByLabel("方向", { exact: true }), "short");
    await chooseSelect(form.getByLabel("结果", { exact: true }), "loss");
    for (const [label, value] of [
      ["入场", "180"],
      ["止损", "186"],
      ["目标", "168"],
      ["盈亏比", "2"],
      ["信心 1–5", "4"],
    ])
      await form.getByLabel(label, { exact: true }).fill(value);
    await form.getByLabel("备注", { exact: true }).fill("突破失败。");
    await form.getByRole("button", { name: "导入", exact: true }).click();
    await expect(form.getByLabel("标的", { exact: true })).toHaveValue("");
    expect(writes(state).at(-1).body).toEqual({
      type: "web_form",
      symbol: "NVDA",
      date: "2026-10-16",
      direction: "short",
      entry_price: 180,
      stop_loss: 186,
      take_profit: 168,
      risk_reward: 2,
      outcome: "loss",
      confidence: 4,
      note: "突破失败。",
    });
    await form.getByLabel("标的", { exact: true }).fill("SPY");
    await form.getByRole("button", { name: "导入", exact: true }).click();
    await expect(form.getByLabel("标的", { exact: true })).toHaveValue("");
    expect(writes(state).at(-1).body).not.toHaveProperty("entry_price");
    expect(writes(state).at(-1).body).not.toHaveProperty("confidence");
  });
  test("表单导入对无法解析的价位和 1-5 之外的信心给出行内错误，不静默丢弃", async ({ page }) => {
    const state = await setup(page);
    await notesEditor(page, "表单");
    const form = page.locator(".journal-note-form");
    await form.getByLabel("标的", { exact: true }).fill("NVDA");
    await expect(form.getByLabel("信心 1–5", { exact: true })).toHaveAttribute("type", "number");
    await form.getByLabel("入场", { exact: true }).fill("18O");
    await form.getByLabel("盈亏比", { exact: true }).fill("2:1");
    await form.getByLabel("信心 1–5", { exact: true }).fill("7");
    await form.getByRole("button", { name: "导入", exact: true }).click();
    await expect(form.getByLabel("入场", { exact: true })).toHaveAttribute("aria-invalid", "true");
    await expect(form.locator("#journal-form-error-entry")).toHaveText("请输入数字");
    await expect(form.locator("#journal-form-error-rr")).toHaveText("请输入数字");
    await expect(form.locator("#journal-form-error-confidence")).toContainText("1 到 5");
    await expect(form.getByLabel("止损", { exact: true })).toHaveAttribute("aria-invalid", "false");
    expect(writes(state)).toEqual([]);
    await form.getByLabel("入场", { exact: true }).fill("180");
    await form.getByLabel("盈亏比", { exact: true }).fill("2");
    await form.getByLabel("信心 1–5", { exact: true }).fill("5");
    await form.getByRole("button", { name: "导入", exact: true }).click();
    await expect(form.getByLabel("标的", { exact: true })).toHaveValue("");
    expect(writes(state).at(-1).body).toMatchObject({ entry_price: 180, risk_reward: 2, confidence: 5 });
  });
  test("导入编辑区关闭或切换页签不会丢失未发送草稿", async ({ page }) => {
    const state = await setup(page);
    await notesEditor(page, "粘贴");
    await page.getByLabel("交易记录", { exact: true }).fill("未发送的 NVDA 观察记录");
    await page.getByRole("button", { name: "关闭编辑区", exact: true }).click();
    await page.locator(".ui-page-header").getByRole("button", { name: "导入笔记", exact: true }).click();
    await expect(page.getByLabel("交易记录", { exact: true })).toHaveValue("未发送的 NVDA 观察记录");
    await page.getByRole("button", { name: /^日志/ }).click();
    await page.getByRole("button", { name: /^交易笔记/ }).click();
    await page.locator(".ui-page-header").getByRole("button", { name: "导入笔记", exact: true }).click();
    await expect(page.getByLabel("交易记录", { exact: true })).toHaveValue("未发送的 NVDA 观察记录");
    expect(writes(state)).toEqual([]);
  });
  test("320px深色布局没有横向溢出，表单与末条记录可通过工作区滚动到达", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 812 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const state = await setup(page, { dark: true });
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await notesEditor(page, "表单");
    const form = page.locator(".journal-note-form");
    await form.getByLabel("标的", { exact: true }).fill("NVDA");
    await form
      .getByRole("button", { name: "导入", exact: true })
      .scrollIntoViewIfNeeded();
    await expect(
      form.getByRole("button", { name: "导入", exact: true }),
    ).toBeInViewport();
    await page.locator(".journal-note").last().scrollIntoViewIfNeeded();
    await expect(page.locator(".journal-note").last()).toBeInViewport();
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBe(320);
    const metrics = await page.locator(".journal-records > .ui-section").evaluate((el) => ({
      color: getComputedStyle(el).backgroundColor,
      font: getComputedStyle(el).fontSize,
      rect: el.getBoundingClientRect().toJSON(),
    }));
    expect(metrics.color).not.toBe("rgb(255, 255, 255)");
    expect(parseFloat(metrics.font)).toBeGreaterThanOrEqual(13);
    expect(metrics.rect.right).toBeLessThanOrEqual(320);
    await page.getByRole("button", { name: "关闭编辑区", exact: true }).click();
    await page.locator(".workspace-content").evaluate((el) => {
      el.scrollTop = 0;
    });
    await expect(page.locator(".ui-page-header")).toBeInViewport();
    await page.screenshot({
      path: "/tmp/kairo-journal-mobile-dark.png",
      fullPage: false,
      animations: "disabled",
    });
    expect(writes(state)).toEqual([]);
    expect(state.blocked).toEqual([]);
  });
  test("统计表按分组渲染，空值显示破折号，AI 点评只发送汇总表", async ({ page }) => {
    const state = await setup(page);
    await page.getByRole("button", { name: /^交易笔记/ }).click();
    const stats = page.locator(".journal-stats");
    await expect(stats.locator(".ui-inspector-head").filter({ hasText: /^统计$/ })).toBeVisible();
    await expect(stats.getByRole("group", { name: "统计概览" })).toContainText("胜率100.0%");
    await expect(stats.locator("tbody tr")).toHaveText([/周四\s*1\s*—\s*—/, /周五\s*1\s*100\.0%\s*2\.00/]);
    await chooseSelect(stats.getByLabel("统计分组"), "confidence");
    await expect(stats.locator("thead th")).toHaveCount(3);
    await expect(stats.locator("tbody tr")).toHaveText([/4\s*1\s*100\.0%/]);
    await expect(stats.getByText("消耗 1 次对话", { exact: true })).toBeVisible();
    await stats.getByRole("button", { name: "AI 点评", exact: true }).click();
    await expect(stats).toContainText("样本量仍偏小。");
    const chat = state.calls.find((call) => call.path === "/api/chat");
    const prompt = chat.body.messages[0].content;
    expect(prompt).toContain("| 周五 | 1 | 100.0% | 2.00 |");
    expect(prompt).not.toMatch(/note-1|180|174|192/);
    expect(state.blocked).toEqual([]);
  });
  test("没有笔记时统计区显示空状态且不提供 AI 点评", async ({ page }) => {
    await setup(page, { notes: [], stats: { ...STATS, total: 0, closed: 0, winRate: null, avgRR: null, expectancyPlanned: null, byWeekday: [], byDirection: [], byAnalysisType: [], bySymbol: [], confidenceCalibration: [] } });
    await page.getByRole("button", { name: /^交易笔记/ }).click();
    const stats = page.locator(".journal-stats");
    await expect(stats).toContainText("暂无可统计的交易笔记");
    await expect(stats.getByRole("button", { name: "AI 点评" })).toHaveCount(0);
  });
});

test('danger Cancel handles Enter without DELETE and journal modes push history with back/forward state', async ({ page }) => {
  const state = await setup(page);
  const trigger = page.getByRole('button', { name: '删除日志 NVDA', exact: true });
  await trigger.click();
  const dialog = page.getByRole('alertdialog', { name: '删除这条日志？' });
  await expect(dialog.getByRole('button', { name: '取消', exact: true })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog).toHaveCount(0);
  await expect(trigger).toBeFocused();
  expect(writes(state).filter(call => call.method === 'DELETE')).toEqual([]);
  const mode = page.getByRole('group', { name: '复盘类型' });
  await mode.getByRole('button', { name: /^交易笔记/ }).click();
  await expect(page).toHaveURL(/\/journal\?tab=notes$/);
  await expect(page.locator('.journal-note')).toHaveCount(2);
  await expect(page.locator('.journal-stats-table tbody tr')).toHaveCount(2);
  await require('./helpers/layout-guard').expectCleanLayout(page, 'WP6-journal-fixture');
  await page.goBack();
  await expect(page).toHaveURL(/\/journal$/);
  await expect(mode.getByRole('button', { name: /^日志/ })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.journal-entry:not(.journal-note)')).toHaveCount(2);
  await page.goForward();
  await expect(mode.getByRole('button', { name: /^交易笔记/ })).toHaveAttribute('aria-pressed', 'true');
});

test('681px grouped statistics use a keyboard-toggleable inspector and keep every aggregate', async ({ page }) => {
  await page.setViewportSize({ width: 681, height: 900 });
  const state = await setup(page);
  await page.getByRole('button', { name: /^交易笔记/ }).click();
  const inspector = page.getByRole('complementary', { name: '分组统计' });
  const grabber = inspector.getByRole('button', { name: '分组统计', exact: true });
  await expect(inspector.locator('.ui-inspector-section')).toHaveAttribute('open', '');
  if (await grabber.getAttribute('aria-expanded') === 'false') await grabber.click();
  await expect(grabber).toHaveAttribute('aria-expanded', 'true');
  await grabber.focus();
  await page.keyboard.press('Enter');
  await expect(grabber).toHaveAttribute('aria-expanded', 'false');
  await page.keyboard.press('Enter');
  await expect(grabber).toHaveAttribute('aria-expanded', 'true');
  await expect(inspector.getByLabel('统计分组')).toBeVisible();
  await chooseSelect(inspector.getByLabel('统计分组'), 'bySymbol');
  await expect(inspector.locator('tbody tr')).toHaveText([/NVDA\s*1\s*100\.0%\s*2\.00/, /SPY\s*1\s*—\s*—/]);
  await grabber.focus();
  await page.keyboard.press('Enter');
  await expect(grabber).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByRole('group', { name: '统计概览' }).locator('.ui-stat')).toHaveCount(5);
  expect(writes(state)).toEqual([]);
});
