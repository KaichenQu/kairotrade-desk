const { test, expect } = require("@playwright/test");
const BASE = process.env.TEST_BASE_URL || "http://127.0.0.1:5174";
const start = Date.parse("2026-10-12T13:30:00Z") / 1000;
function chart() {
  return {
    version: 1,
    type: "ohlc",
    symbol: "NVDA",
    interval: "5m",
    bars: [
      { t: start, open: 100, high: 110, low: 95, close: 105, volume: 0 },
      {
        t: start + 300,
        open: 105,
        high: 115,
        low: 100,
        close: 110,
        volume: null,
      },
      {
        t: start + 1200,
        open: 110,
        high: 120,
        low: 105,
        close: 115,
        volume: 100,
      },
    ],
    levels: [],
    scale: {
      x: "time",
      y: "linear",
      startTime: start,
      endTime: start + 1200,
      minPrice: 95,
      maxPrice: 120,
    },
    provisional: true,
    provenance: {
      id: "mock",
      label: "测试行情",
      asOf: "2026-10-12T14:00:00Z",
      fetchedAt: "2026-10-12T14:01:00Z",
      delayed: true,
      verified: true,
    },
  };
}
async function mount(page, props) {
  await page.goto(`${BASE}/research`);
  await page.evaluate(async (props) => {
    const reactModule = await import("/node_modules/.vite/deps/react.js");
    const React = reactModule.default || reactModule;
    const domModule = await import("/node_modules/.vite/deps/react-dom_client.js");
    const createRoot = domModule.createRoot || domModule.default?.createRoot;
    const { default: AnalysisChart } = await import(
      "/src/components/AnalysisChart.tsx"
    );
    document.querySelector("#root").style.display = "none";
    const host = document.createElement("div");
    host.id = "chart-test";
    host.style.cssText = "max-width:680px;margin:20px auto;padding:8px";
    document.body.append(host);
    createRoot(host).render(React.createElement(AnalysisChart, props));
  }, props);
}
test.describe("回答顶部比例图", () => {
  test.beforeEach(async ({ page }) => {
    await page.route("**/api/**", (route) =>
      route.fulfill({ status: 503, json: { error: "Mock only" } }),
    );
    await page.addInitScript(() => {
      localStorage.setItem("ab-lang", "zh");
      localStorage.setItem("ab-theme", "light");
    });
  });
  test("时间与价差保持真实比例，数值键盘可查且来源保留行情时间", async ({
    page,
  }) => {
    await mount(page, { chart: chart() });
    await expect(page.locator(".ac-candle")).toHaveCount(3);
    const coordinates = await page.locator(".ac-candle").evaluateAll((groups) =>
      groups.map((group) => {
        const wick = group.querySelector("line"),
          body = group.querySelector("rect");
        return {
          x: Number(wick.getAttribute("x1")),
          high: Number(wick.getAttribute("y1")),
          low: Number(wick.getAttribute("y2")),
          body: Number(body.getAttribute("y")),
        };
      }),
    );
    expect(
      (coordinates[2].x - coordinates[1].x) /
        (coordinates[1].x - coordinates[0].x),
    ).toBeCloseTo(3, 6);
    expect(coordinates[0].high - coordinates[1].high).toBeCloseTo(
      coordinates[1].high - coordinates[2].high,
      6,
    );
    expect(coordinates[0].low - coordinates[0].high).toBeCloseTo(
      coordinates[1].low - coordinates[1].high,
      6,
    );
    await expect(page.locator(".ac-meta")).toContainText(
      "2026-10-12 14:00 UTC",
    );
    await expect(page.locator(".ac-meta")).toContainText("延迟");
    const svg = page.locator(".analysis-chart > svg");
    await svg.focus();
    await page.keyboard.press("Home");
    await expect(page.locator(".ac-readout")).toContainText("O 100");
    // Copied text and screen readers keep a space between the date and each value.
    expect(await page.locator(".ac-readout").textContent()).toMatch(/ ET O 100\S* H \S+ L \S+ C \S+$/);
    await page.keyboard.press("ArrowRight");
    await expect(page.locator(".ac-readout")).toContainText("O 105");
    await page.getByText("OHLC 数据", { exact: true }).click();
    await expect(page.locator(".ac-data tbody tr")).toHaveCount(3);
  });
  test("末根收盘未确认只在最后一根尚未收盘时显示", async ({ page }) => {
    await mount(page, { chart: chart() });
    await expect(page.locator(".ac-meta")).toContainText("延迟");
    await expect(page.locator(".ac-meta")).not.toContainText("末根收盘未确认");
    const open = chart();
    const now = Math.floor(Date.now() / 1000);
    open.bars = open.bars.map((bar, index) => ({ ...bar, t: now - 120 - (open.bars.length - 1 - index) * 300 }));
    open.scale = { ...open.scale, startTime: open.bars[0].t, endTime: open.bars[open.bars.length - 1].t };
    await mount(page, { chart: open });
    await expect(page.locator(".ac-meta")).toContainText("末根收盘未确认");
  });
  test("无效数据不出图，普通散文不猜图", async ({ page }) => {
    const invalid = chart();
    invalid.bars[1].high = 1;
    await mount(page, {
      chart: invalid,
      text: "NVDA价格到150，2026年10月，可能上涨80%。",
    });
    await expect(page.locator("#chart-test")).toBeEmpty();
  });
  test("区域表仅绘制线性价位区间，不绘制时间或蜡烛", async ({ page }) => {
    await mount(page, {
      text: "| 区域 | 性质 | 依据 |\n|---|---|---|\n|100–110|Reuters [支撑](https://example.com/news)|前低|\n|130|阻力|前高|\n\n## Sources\n\n| 价格 | 性质 |\n|---|---|\n|140|引用价|",
    });
    await expect(
      page.getByRole("figure", { name: "文中价位图" }),
    ).toBeVisible();
    await expect(page.locator(".ac-candle")).toHaveCount(0);
    await expect(page.locator(".ac-text-level")).toHaveCount(2);
    await expect(page.locator(".ac-time")).toHaveCount(0);
    const support = await page.locator('.ac-text-level[data-low="100"] line').evaluateAll(lines => lines.map(line => Number(line.getAttribute('y1'))));
    const resistance = await page.locator('.ac-text-level[data-low="130"] line').evaluate(line => Number(line.getAttribute('y1')));
    expect((support[1] - resistance) / (support[0] - support[1])).toBeCloseTo(2, 6);
    await expect(page.locator(".ac-heading strong")).toHaveText("关键价位");
    await expect(page.locator(".ac-heading > span")).toHaveCount(0);
    await expect(page.locator('.ac-zone-price')).toHaveText(['130', '100–110']);
    await expect(page.locator('.ac-zone-name')).toHaveText(['阻力', '支撑']);
    await expect(page.locator('.analysis-chart')).not.toContainText(/Reuters|example\.com/);
  });
  test("320px深色图不溢出且保留精确OHLC数据", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 760 });
    await mount(page, { chart: chart() });
    await page.evaluate(() => {
      document.documentElement.dataset.theme = "dark";
      document.documentElement.dataset.marketColors = "cn";
    });
    await expect(page.locator(".ac-candle")).toHaveCount(3);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
    ).toBeLessThanOrEqual(320);
    await page.getByText("OHLC 数据", { exact: true }).click();
    await expect(page.locator(".ac-data tbody tr").last()).toContainText("115");
    await page.screenshot({
      path: "/tmp/kairo-analysis-chart-320.png",
      fullPage: true,
    });
  });
});

test('八组关键价位标注不重叠，真实价差不拉平', async ({ page }) => {
  await page.route('**/api/**', route => route.fulfill({ status: 503, json: { error: 'Mock only' } }));
  await page.addInitScript(() => { localStorage.setItem('ab-lang', 'zh'); localStorage.setItem('ab-theme', 'light'); });
  await mount(page, { text: '| 区域 | 性质 |\n|---|---|\n|243.37|周期高点/强阻力|\n|230.4–234.8|中期强阻力|\n|224–228.6|中期修复阻力|\n|217.15–218.7|短期关键枢纽|\n|212.85–213.32|短线支撑|\n|207.25–208.93|中期结构支撑|\n|196.85–202|下一参考支撑|\n|190.01|中期重要低点|' });
  await expect(page.locator('.ac-zone-price')).toHaveCount(8);
  for (const width of [1280, 375, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await expect.poll(async () => {
      const labels = await page.locator('.ac-zone-price, .ac-zone-name').evaluateAll(nodes => nodes.map(node => { const r = node.getBoundingClientRect(); return { y: r.y, bottom: r.bottom, right: r.right }; }));
      return labels.every((box, i) => box.right <= width && (!i || box.y >= labels[i - 1].bottom));
    }).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await page.screenshot({ path: `/tmp/kairo-price-levels-${width}.png`, fullPage: true, animations: 'disabled' });
  }
});
