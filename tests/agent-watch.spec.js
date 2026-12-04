const { test, expect } = require("@playwright/test");
const { mockAccount } = require("./helpers/account");
const { chooseSelect } = require("./helpers/select");

const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const at = "2026-10-24T00:00:04Z";
const record = (over) => ({ observedAt: at, id: `${over.source}-${over.agent}-${over.symbol || ""}`, ...over });
const kalshi = [
  record({ source: "kalshi-fed", agent: "Hike 0bps", symbol: "KXFEDDECISION-26DEC", direction: "yes", since: "2026-12-10", score: 0.71, text: "Fed decision in Dec 2026", url: "https://kalshi.com/markets/kxfeddecision" }),
  record({ source: "kalshi-fed", agent: "Cut 25bps", symbol: "KXFEDDECISION-26DEC", direction: "yes", since: "2026-12-10", score: 0.27, text: "Fed decision in Dec 2026", url: "https://kalshi.com/markets/kxfeddecision" }),
  record({ source: "kalshi-fed", agent: "Hike 0bps", symbol: "KXFEDDECISION-27JAN", direction: "yes", since: "2027-01-28", score: 0.55, text: "Fed decision in Jan 2027", url: "https://kalshi.com/markets/kxfeddecision" }),
];
const poly = [
  record({ source: "polymarket-fed", agent: "2 cuts", symbol: "how-many-fed-rate-cuts-in-2026", direction: "yes", score: 0.44, text: "Will the Fed cut twice in 2026?", url: "https://polymarket.com/event/how-many-fed-rate-cuts-in-2026" }),
  record({ source: "polymarket-fed", agent: "1 cut", symbol: "how-many-fed-rate-cuts-in-2026", direction: "yes", score: 0.31, text: "Will the Fed cut once in 2026?", url: "https://polymarket.com/event/how-many-fed-rate-cuts-in-2026" }),
];
const trending = require("../internal/market/testdata/agentwatch/stocktwits.json").symbols.slice(0, 3).map(item => record({
  source: "stocktwits", agent: item.symbol, symbol: item.symbol, score: item.trending_score,
  text: `Trending rank: ${item.rank}.`, url: `https://stocktwits.com/symbol/${item.symbol}`,
}));
const header = (source, label, sourceUrl, records, over = {}) => ({
  source, label, sourceUrl, enabled: true, snapshotId: `${source}:1792800000000`, observedAt: at, stale: false, code: "", message: "", count: records.length, ...over,
});
const disabled = header("quiver-ai", "Quiver AI 策略", "https://www.quiverquant.com/strategies/", [], {
  enabled: false, snapshotId: null, observedAt: null, code: "SOURCE_DISABLED", message: "未启用。",
});
const sources = {
  "kalshi-fed": [header("kalshi-fed", "Kalshi 联储决议", "https://kalshi.com/markets/kxfeddecision", kalshi), kalshi],
  "polymarket-fed": [header("polymarket-fed", "Polymarket 利率", "https://polymarket.com/event/how-many-fed-rate-cuts-in-2026", poly), poly],
  stocktwits: [header("stocktwits", "StockTwits 热门", "https://stocktwits.com/sentiment/trending", trending, { stale: true }), trending],
};
const index = () => ({
  sources: [...Object.values(sources).map(([card, records]) => ({ ...card, top: records.slice(0, 3) })), { ...disabled, top: [] }],
});

async function setup(page, { index: body = index(), detail = (id) => sources[id] && { ...sources[id][0], nextRefreshAt: null, records: sources[id][1] }, status = 200, account = { signedIn: false }, lang = "zh" } = {}) {
  await mockAccount(page, account);
  if (lang === "en") await page.addInitScript(() => localStorage.setItem("ab-lang", "en"));
  await page.route("**/api/**", (route) => route.fulfill({ status: 503, json: { error: "测试未配置此接口。" } }));
  const requests = [];
  await page.route("**/api/agent-watch*", (route) => {
    const url = new URL(route.request().url());
    requests.push(url.searchParams.get("source") || "index");
    if (url.searchParams.get("source")) {
      const body = detail(url.searchParams.get("source"));
      return body ? route.fulfill({ json: body }) : route.fulfill({ status: 503, json: { error: "明细暂不可用。" } });
    }
    return route.fulfill({ status, json: body });
  });
  await page.goto(`${BASE}/agent-watch`);
  const bypass = page.locator(".login-bypass");
  await expect(page.locator(".workspace-shell").or(bypass)).toBeVisible();
  if (await bypass.isVisible()) await bypass.click();
  await expect(page.getByRole("heading", { level: 1, name: lang === "en" ? "Research watch" : "研究观察" })).toBeVisible();
  return requests;
}

test("赔率、观察卡片和引文保留数据且不展示提供方", async ({ page }) => {
  const requests = await setup(page);
  await expect(page).toHaveTitle("研究观察 · KairoTrade");
  await expect(page.locator('.workspace-nav a[href="/watch"]')).toHaveText("研究观察");

  const odds = page.locator(".aw-odds-group");
  await expect(odds).toHaveCount(2);
  const kalshiOdds = odds.filter({ hasText: "联储决议预测" });
  await expect(kalshiOdds).toContainText("Fed decision in Dec 2026");
  await expect(kalshiOdds.getByRole("meter")).toHaveCount(2);
  await expect(kalshiOdds.getByRole("meter", { name: "Hike 0bps" })).toHaveAttribute("aria-valuenow", "71");
  await expect(kalshiOdds.locator("time")).toHaveAttribute("datetime", at);
  await expect(kalshiOdds.getByRole("link")).toHaveCount(0);
  await expect(odds.filter({ hasText: "利率路径预测" })).toContainText("44.0%");
  await expect(odds.filter({ hasText: "利率路径预测" }).locator(".aw-event-title")).toHaveCount(0);
  await expect(page.getByText("how-many-fed-rate-cuts-in-2026")).toHaveCount(0);

  const cards = page.locator(".aw-card");
  await expect(cards).toHaveCount(4);
  const quiver = page.locator('.aw-card[data-source="quiver-ai"]');
  await expect(quiver).toContainText("未启用。");
  await expect(quiver.locator(".aw-quote-button")).toHaveCount(0);
  await expect(cards.filter({ hasText: "社区热门标的" }).locator(".aw-badge.is-stale")).toHaveText("待刷新");
  await expect(cards.filter({ hasText: "联储决议预测" }).locator(".aw-badge.is-stale")).toHaveCount(0);
  await expect(page.locator(".aw-card a")).toHaveCount(0);
  await expect(page.locator("iframe")).toHaveCount(0);
  expect(await page.locator(".agent-watch").innerText()).not.toMatch(/Quiver|Kalshi|Polymarket|StockTwits/i);
  await expect(quiver.locator("h2")).toHaveText("AI 策略组合");
  await expect(quiver.getByRole("link")).toHaveCount(0);

  await expect(page.getByRole("region", { name: "模型排名" })).toHaveCount(0);
  await expect(page.getByText("暂无带方向的标的记录。")).toBeVisible();

  const quoteCard = cards.filter({ hasText: "联储决议预测" });
  await expect(quoteCard.locator(".aw-quote-button")).toHaveCount(3);
  await quoteCard.getByRole("button", { name: "查看引文：Hike 0bps" }).first().click();
  const drawer = page.getByRole("dialog", { name: "Hike 0bps", exact: true });
  await expect(drawer).toContainText("Fed decision in Dec 2026");
  await expect(drawer).toContainText("2026-12-10");
  await expect(drawer.getByRole("link")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(drawer).toHaveCount(0);

  // Disabled and empty sources never trigger a detail request.
  expect([...new Set(requests)].sort()).toEqual(["index", "kalshi-fed", "polymarket-fed", "stocktwits"]);
});

test("自选标的存在时共识表只保留自选", async ({ page }) => {
  const symbol = trending[0].symbol;
  await page.route("**/src/lib/supabaseHelpers.ts*", (route) => route.fulfill({ contentType: "application/javascript", body: `
    export async function loadUserWatchlist(){return{favorites:new Set([${JSON.stringify(`NASDAQ:${symbol}`)}])}};
    export async function loadUserSettings(){return{use_trade_notes:false}};
    export async function updateUserSettings(){};
    export async function syncWatchlistItem(){};
  ` }));
  // Synthetic direction fields exercise the generic consensus/watchlist contract on a remaining source.
  await setup(page, { account: {}, detail: id => sources[id] && { ...sources[id][0], nextRefreshAt: null, records: sources[id][1].map(row => id === "stocktwits" ? { ...row, direction: "long" } : row) } });
  const consensus = page.getByRole("region", { name: "标的共识" });
  await expect(consensus.locator("tbody tr")).toHaveCount(1);
  await expect(consensus.locator("tbody tr")).toContainText(symbol);
});

test("来源为空时各区块显示空状态和接口原因", async ({ page }) => {
  const empty = header("kalshi-fed", "Kalshi 联储决议", "https://kalshi.com/markets/kxfeddecision", [], { snapshotId: null, observedAt: null, code: "SOURCE_UNAVAILABLE", message: "暂时无法读取公开页面，请稍后再试。" });
  const requests = await setup(page, { index: { sources: [{ ...empty, top: [] }, { ...disabled, top: [] }] } });
  await expect(page.locator(".aw-card").first()).toContainText("暂时无法读取公开页面，请稍后再试。");
  await expect(page.getByText("暂无赔率数据。")).toBeVisible();
  await expect(page.getByText("暂无模型排名。")).toHaveCount(0);
  await expect(page.getByText("暂无带方向的标的记录。")).toBeVisible();
  expect([...new Set(requests)]).toEqual(["index"]);
});

test("索引请求失败时显示服务端错误文本", async ({ page }) => {
  await setup(page, { status: 503, index: { error: "缓存暂时不可用。" } });
  await expect(page.getByRole("alert")).toContainText("缓存暂时不可用。");
  await expect(page.locator(".aw-card")).toHaveCount(0);
});

test("390px 宽度下卡片单列、来源内容不使页面横向溢出", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await setup(page);
  const boxes = await page.locator(".aw-card").evaluateAll((cards) => cards.slice(0, 2).map((card) => card.getBoundingClientRect().x));
  expect(boxes[0]).toBe(boxes[1]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

test("English UI maps source labels and state codes, keeps unknown server text, and follows a language switch", async ({ page }) => {
  const unknown = header("kalshi-cpi", "Kalshi CPI 环比", "https://kalshi.com/markets/kxcpi", [], { code: "SOURCE_NEW_STATE", message: "服务端新增状态说明。" });
  await setup(page, { lang: "en", index: { ...index(), sources: [...index().sources, { ...unknown, top: [] }] } });
  const quiver = page.locator('.aw-card[data-source="quiver-ai"]');
  await expect(quiver.locator("h2")).toHaveText("AI strategy portfolios");
  await expect(quiver).toContainText("Not enabled.");
  await expect(page.locator('.aw-card[data-source="kalshi-fed"] h2')).toHaveText("Fed decision odds");
  await expect(page.locator(".aw-odds-group").first()).toContainText("Fed decision odds");
  await expect(page.getByRole("region", { name: "Model ranking" })).toHaveCount(0);
  // Quoted server copy for an unmapped code is shown as sent.
  await expect(page.locator('.aw-card[data-source="kalshi-cpi"]')).toContainText("服务端新增状态说明。");
  const chrome = await page.locator(".aw-card h3, .aw-odds-group strong").allInnerTexts();
  expect(chrome.join(" ")).not.toMatch(/[\u3400-\u9fff]/);

  const trigger = page.locator(".workspace-settings-entry");
  if (!(await trigger.isVisible())) await page.locator(".workspace-tabbar").getByRole("button", { name: "More", exact: true }).click();
  await trigger.click();
  const dialog = page.getByRole("dialog", { name: "Settings" });
  await dialog.locator(".settings-navigation").getByRole("button", { name: "Time & language", exact: true }).click();
  await chooseSelect(dialog.getByRole("combobox", { name: "Display language", exact: true }), "zh");
  await page.keyboard.press("Escape");
  await expect(quiver.locator("h2")).toHaveText("AI 策略组合");
  await expect(quiver).toContainText("未启用。");
  await expect(page.locator('.aw-card[data-source="kalshi-fed"] h2')).toHaveText("联储决议预测");
});

test("a failed source detail shows a per-card retry that restores its rows", async ({ page }) => {
  let failures = 1;
  const requests = await setup(page, {
    detail: (id) => {
      if (id === "kalshi-fed" && failures-- > 0) return undefined;
      return sources[id] && { ...sources[id][0], nextRefreshAt: null, records: sources[id][1] };
    },
  });
  const card = page.locator('.aw-card[data-source="kalshi-fed"]');
  await expect(card).toContainText("明细加载失败，可重试");
  await expect(page.locator(".aw-odds-group")).toHaveCount(1);
  await card.getByRole("button", { name: "重试：联储决议预测" }).click();
  await expect(card).not.toContainText("明细加载失败，可重试");
  await expect(page.locator(".aw-odds-group")).toHaveCount(2);
  expect(requests.filter((id) => id === "kalshi-fed")).toHaveLength(2);
});

test("a failed index request offers a retry", async ({ page }) => {
  let calls = 0;
  await setup(page, { status: 503, index: { error: "缓存暂时不可用。" } });
  // The page chunk is lazy: swap the route only after the first index request has failed.
  await expect(page.getByRole("alert")).toBeVisible();
  await page.unroute("**/api/agent-watch*");
  await page.route("**/api/agent-watch*", (route) => {
    calls += 1;
    return route.fulfill({ json: { sources: [{ ...disabled, top: [] }] } });
  });
  await page.getByRole("alert").getByRole("button", { name: "重试" }).click();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.locator(".aw-card")).toHaveCount(1);
  expect(calls).toBe(1);
});

test('quote Drawer traps focus on its title, dismisses once and leaves URL history unchanged', async ({ page }) => {
  const { expectDialogContract, expectCleanLayout } = require('./helpers/layout-guard');
  await page.setViewportSize({ width: 1440, height: 900 });
  await setup(page);
  await expect(page.locator('.aw-odds-group')).toHaveCount(2);
  await expect(page.locator('.aw-card[data-source="stocktwits"] li')).toHaveCount(3);
  await expectCleanLayout(page, 'WP6-agent-watch-fixture');
  const history = await page.evaluate(() => window.history.length);
  const url = page.url();
  const trigger = page.locator('.aw-card[data-source="kalshi-fed"]').getByRole('button', { name: '查看引文：Hike 0bps' }).first();
  await expectDialogContract(page, { trigger, dialog: page.getByRole('dialog', { name: 'Hike 0bps', exact: true }), firstFocus: '.ui-dialog-header h2' });
  expect(page.url()).toBe(url);
  expect(await page.evaluate(() => window.history.length)).toBe(history);
});

test.describe('Agent Watch touch controls', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  test('quote targets are 44px, and mobile Escape restores the quote trigger', async ({ page }) => {
    await setup(page);
    await expect(page.locator('.aw-card')).toHaveCount(4);
    for (const control of await page.locator('.aw-quote-button').all()) {
      const box = await control.boundingBox();
      expect(box.height).toBeGreaterThanOrEqual(43.99); // Subpixel rounding after the route entrance.
      expect(box.width).toBeGreaterThanOrEqual(44);
    }
    const trigger = page.locator('.aw-quote-button').first();
    await trigger.click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.locator('.ui-dialog-header h2')).toBeFocused();
    expect((await dialog.boundingBox()).width).toBeCloseTo(390, 2);
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(trigger).toBeFocused();
  });
});
