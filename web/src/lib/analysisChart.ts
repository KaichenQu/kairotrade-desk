import { ui, type Lang } from "../i18n";
import { marked, type Tokens } from "marked";
import type { Bar } from "./helpers";

export interface AnalysisChartData {
  version: 1;
  type: "ohlc";
  symbol: string | null;
  interval: string;
  bars: Array<{
    t: number;
    open: number;
    high: number;
    low: number;
    close: number;
    volume: number | null;
  }>;
  levels: Array<{
    id: string;
    label: string;
    price: number;
    kind: "reference";
    basis: "prior20_high" | "prior20_low";
  }>;
  scale: {
    x: "time";
    y: "linear";
    startTime: number;
    endTime: number;
    minPrice: number;
    maxPrice: number;
  };
  provisional: boolean;
  provenance: {
    id: string;
    label: string;
    url?: string;
    asOf: string | null;
    fetchedAt: string | null;
    delayed: boolean | null;
    verified: boolean;
  };
}

const object = (value: unknown): value is Record<string, unknown> =>
  !!value && typeof value === "object" && !Array.isArray(value);
const finite = (value: unknown): value is number =>
  typeof value === "number" && Number.isFinite(value);
const dateOrNull = (value: unknown): value is string | null =>
  value === null ||
  (typeof value === "string" && Number.isFinite(Date.parse(value)));

export function parseAnalysisChart(value: unknown): AnalysisChartData | null {
  if (
    !object(value) ||
    value.version !== 1 ||
    value.type !== "ohlc" ||
    !Array.isArray(value.bars) ||
    !value.bars.length ||
    value.bars.length > 500
  )
    return null;
  if (
    value.symbol !== null &&
    (typeof value.symbol !== "string" || value.symbol.length > 40)
  )
    return null;
  if (
    typeof value.interval !== "string" ||
    value.interval.length > 30 ||
    typeof value.provisional !== "boolean"
  )
    return null;
  let previous = -Infinity;
  for (const bar of value.bars) {
    if (
      !object(bar) ||
      !finite(bar.t) ||
      bar.t <= 0 ||
      bar.t > 1e11 ||
      bar.t <= previous ||
      ![bar.open, bar.high, bar.low, bar.close].every(finite)
    )
      return null;
    const { open, high, low, close } = bar as {
      open: number;
      high: number;
      low: number;
      close: number;
    };
    if (
      low > Math.min(open, close) ||
      high < Math.max(open, close) ||
      low > high ||
      (bar.volume !== null && (!finite(bar.volume) || bar.volume < 0))
    )
      return null;
    previous = bar.t;
  }
  const p = value.provenance,
    s = value.scale;
  if (
    !object(p) ||
    typeof p.id !== "string" ||
    typeof p.label !== "string" ||
    p.label.length > 160 ||
    typeof p.verified !== "boolean" ||
    (p.delayed !== null && typeof p.delayed !== "boolean") ||
    !dateOrNull(p.asOf) ||
    !dateOrNull(p.fetchedAt)
  )
    return null;
  if (
    !object(s) ||
    s.x !== "time" ||
    s.y !== "linear" ||
    ![s.startTime, s.endTime, s.minPrice, s.maxPrice].every(finite) ||
    Number(s.startTime) > Number(s.endTime) ||
    Number(s.minPrice) > Number(s.maxPrice)
  )
    return null;
  if (
    !Array.isArray(value.levels) ||
    value.levels.length > 12 ||
    value.levels.some(
      (level) =>
        !object(level) ||
        typeof level.id !== "string" ||
        typeof level.label !== "string" ||
        level.label.length > 80 ||
        !finite(level.price) ||
        level.kind !== "reference" ||
        !["prior20_high", "prior20_low"].includes(String(level.basis)),
    )
  )
    return null;
  const bars = value.bars as AnalysisChartData["bars"];
  if (value.levels.length) {
    if (bars.length < 22) return null;
    const reference = bars.slice(-22, -2);
    for (const level of value.levels as AnalysisChartData["levels"]) {
      const expected =
        level.basis === "prior20_high"
          ? Math.max(...reference.map((bar) => bar.high))
          : Math.min(...reference.map((bar) => bar.low));
      if (
        Math.abs(level.price - expected) >
        Math.max(1, Math.abs(expected)) * 1e-9
      )
        return null;
    }
  }
  // Display domains are recomputed from the validated candles, never from model prose.
  return {
    ...(value as unknown as AnalysisChartData),
    scale: {
      x: "time",
      y: "linear",
      startTime: bars[0].t,
      endTime: bars[bars.length - 1].t,
      minPrice: Math.min(...bars.map((bar) => bar.low)),
      maxPrice: Math.max(...bars.map((bar) => bar.high)),
    },
  };
}

export function referenceLevelLabel(basis: "prior20_high" | "prior20_low") {
  return basis === "prior20_high" ? ui("参考高点", "Reference high") : ui("参考低点", "Reference low");
}

export function buildLocalAnalysisChart(
  bars: readonly Bar[],
  options: { symbol?: string; interval?: string } = {},
): AnalysisChartData | null {
  if (
    !bars.length ||
    bars.some(
      (bar) =>
        !Number.isFinite(bar.t) ||
        bar.t <= 0 ||
        !Number.isFinite(new Date(bar.t * 1000).getTime()),
    )
  )
    return null;
  const subset = bars
    .slice(-500)
    .map((bar) => ({
      t: bar.t,
      open: bar.open,
      high: bar.high,
      low: bar.low,
      close: bar.close,
      volume:
        Number.isFinite(bar.volume) && bar.volume >= 0 ? bar.volume : null,
    }));
  const references = subset.length >= 22 ? subset.slice(-22, -2) : [];
  return parseAnalysisChart({
    version: 1,
    type: "ohlc",
    symbol: options.symbol || null,
    interval: options.interval || "",
    bars: subset,
    levels: references.length
      ? [
          {
            id: "prior-high",
            label: referenceLevelLabel("prior20_high"),
            price: Math.max(...references.map((bar) => bar.high)),
            kind: "reference",
            basis: "prior20_high",
          },
          {
            id: "prior-low",
            label: referenceLevelLabel("prior20_low"),
            price: Math.min(...references.map((bar) => bar.low)),
            kind: "reference",
            basis: "prior20_low",
          },
        ]
      : [],
    scale: {
      x: "time",
      y: "linear",
      startTime: subset[0].t,
      endTime: subset[subset.length - 1].t,
      minPrice: 0,
      maxPrice: 0,
    },
    provisional: true,
    provenance: {
      id: "loaded-chart",
      label: ui("当前图表数据", "Current chart data"),
      asOf: new Date(subset[subset.length - 1].t * 1000).toISOString(),
      fetchedAt: null,
      delayed: null,
      verified: false,
    },
  });
}

export interface TextPriceLevel {
  label: string;
  low: number;
  high: number;
}
export function extractTextPriceLevels(text: string, lang?: Lang): TextPriceLevel[] {
  const levels: TextPriceLevel[] = [];
  // Only explicit numeric price columns in Markdown tables qualify. Percentages and prose do not.
  for (const token of marked.lexer(text.slice(0, 60000))) {
    if (token.type !== "table") continue;
    const table = token as Tokens.Table;
    const priceColumn = table.header.findIndex((cell) =>
      /^(?:价格|价位|关键价位|参考价|目标价|区域|价格区域|关键位置|price|price level|level)$/i.test(
        cell.text.replace(/[*`]/g, "").trim(),
      ),
    );
    if (priceColumn < 0) continue;
    for (const row of table.rows) {
      const raw = row[priceColumn]?.text.replace(/[*`,$￥¥]/g, "").trim();
      if (!raw) continue;
      const match = raw.match(
        /^(\d+(?:\.\d+)?)\s*(?:[-–—~～至]\s*(\d+(?:\.\d+)?))?$/,
      );
      if (!match) continue;
      const a = Number(match[1]),
        b = Number(match[2] || match[1]);
      if (!(a > 0 && b > 0 && a <= 1e9 && b <= 1e9)) continue;
      const label =
        row
          .find((_, index) => index !== priceColumn)
          ?.text.replace(/[*`<>]/g, "")
          .slice(0, 42) || ui("参考价位", "Reference level", lang);
      if (
        !levels.some(
          (level) =>
            level.label === label &&
            level.low === Math.min(a, b) &&
            level.high === Math.max(a, b),
        )
      )
        levels.push({ label, low: Math.min(a, b), high: Math.max(a, b) });
      if (levels.length >= 8) return levels;
    }
  }
  return levels;
}
