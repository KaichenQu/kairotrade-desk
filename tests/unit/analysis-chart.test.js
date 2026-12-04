"use strict";
const { describe, it } = require("node:test");
const assert = require("node:assert/strict");
const path = require("node:path");
const { loadTs } = require("./load-ts");
const { buildLocalAnalysisChart, parseAnalysisChart, extractTextPriceLevels } =
  loadTs(path.join(__dirname, "../../web/src/lib/analysisChart.ts"), { "../i18n": { ui: (_zh, en) => en } });
const bars = Array.from({ length: 24 }, (_, i) => ({
  t: 1791811800 + i * 300,
  open: 100 + i,
  high: 103 + i,
  low: 98 + i,
  close: 102 + i,
  volume: i ? 100 : 0,
}));

describe("analysis chart provenance and numeric boundaries", () => {
  it("preserves actual irregular timestamps, OHLC and zero volume without inference", () => {
    const source = bars.map((bar, i) => ({
      ...bar,
      t: bar.t + (i > 10 ? 86400 : 0),
    }));
    const result = buildLocalAnalysisChart(source, {
      symbol: "NVDA",
      interval: "5m",
    });
    assert.equal(result.bars[0].volume, 0);
    assert.equal(result.bars[11].t - result.bars[10].t, 86700);
    assert.equal(result.provenance.verified, false);
    assert.equal(result.provenance.delayed, null);
    assert.equal(result.provenance.fetchedAt, null);
    assert.equal(result.scale.minPrice, 98);
    assert.equal(result.scale.maxPrice, 126);
    assert.equal(
      result.levels.find((level) => level.basis === "prior20_high").price,
      124,
    );
  });
  it("rejects malformed, reversed, duplicate and inconsistent candles without silently dropping rows", () => {
    const good = buildLocalAnalysisChart(bars);
    for (const patch of [
      { t: NaN },
      { t: bars[0].t },
      { high: 0 },
      { low: 1000 },
      { close: "102" },
      { volume: -1 },
    ]) {
      const data = structuredClone(good);
      data.bars[2] = { ...data.bars[2], ...patch };
      assert.equal(parseAnalysisChart(data), null, JSON.stringify(patch));
    }
    assert.equal(buildLocalAnalysisChart([{ ...bars[0], t: Infinity }]), null);
    assert.equal(buildLocalAnalysisChart([]), null);
    assert.equal(
      parseAnalysisChart({ ...good, bars: Array(501).fill(good.bars[0]) }),
      null,
    );
  });
  it("recomputes actual scale and rejects fabricated reference levels or bad provenance", () => {
    const good = buildLocalAnalysisChart(bars);
    assert.equal(
      parseAnalysisChart({ ...good, scale: { ...good.scale, maxPrice: 1e6 } })
        .scale.maxPrice,
      126,
    );
    assert.equal(
      parseAnalysisChart({
        ...good,
        levels: [{ ...good.levels[0], price: 999 }],
      }),
      null,
    );
    assert.equal(
      parseAnalysisChart({
        ...good,
        provenance: { ...good.provenance, asOf: "not a date" },
      }),
      null,
    );
    assert.equal(
      parseAnalysisChart({ ...good, bars: good.bars.slice(0, 1) }),
      null,
    );
  });
  it("permits genuine flat and single candles with no invented price or reference bars", () => {
    const good = buildLocalAnalysisChart([
      { ...bars[0], open: 100, high: 100, low: 100, close: 100 },
    ]);
    assert.equal(good.bars.length, 1);
    assert.equal(good.levels.length, 0);
    assert.equal(good.scale.minPrice, good.scale.maxPrice);
  });
  it("extracts only explicit numeric price-table cells, including the user region layout", () => {
    assert.deepEqual(
      extractTextPriceLevels(
        "| 区域 | 性质 | 依据 |\n|---|---|---|\n| 100–110 | 支撑 | 前低 |\n| $130 | 阻力 | 前高 |",
      ),
      [
        { label: "支撑", low: 100, high: 110 },
        { label: "阻力", low: 130, high: 130 },
      ],
    );
    assert.deepEqual(
      extractTextPriceLevels(
        "| 类型 | 价格 |\n|---|---|\n| 支撑 | $1,020.5 |\n| 阻力 | 1100 |",
      ),
      [
        { label: "支撑", low: 1020.5, high: 1020.5 },
        { label: "阻力", low: 1100, high: 1100 },
      ],
    );
  });
  it("does not turn arbitrary prose, percentages, dates or invalid ranges into market data", () => {
    for (const text of [
      "NVDA上涨到150，胜率80%。",
      "| 类型 | 概率 |\n|---|---|\n| 上涨 | 90 |",
      "| 类型 | 价位 |\n|---|---|\n| 上涨 | 90% |\n| 时间 | 2026-10-14 |\n| 零 | 0 |",
      "<script>alert(123)</script>",
    ])
      assert.deepEqual(extractTextPriceLevels(text), []);
  });
});
