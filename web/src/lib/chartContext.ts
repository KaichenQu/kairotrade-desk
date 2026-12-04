// Chart context attached to desk questions. Bounds mirror the server (counted in runes, so truncation is by code point).
export interface ChartContext {
  symbol: string;
  interval: string;
  visibleRange: { from: number; to: number };
  indicators: string[];
  levels: Array<{ name: string; price: number }>;
}

export interface ChartContextInput {
  symbol: string;
  interval: string;
  visibleRange: { from: number; to: number } | null | undefined;
  indicators: string[];
  levels: Array<{ name: string; price: number }>;
}

const MAX_INDICATORS = 12;
const MAX_INDICATOR_UNITS = 40;
const MAX_LEVELS = 12;
const MAX_LEVEL_UNITS = 24;
const MAX_SYMBOL_UNITS = 41;
const MAX_RANGE_END = 4102444800;
// Same patterns as the server (internal/ai): symbol is checked upper-cased, interval is alphanumeric.
const SYMBOL = /^(?:[A-Z][A-Z0-9_]{0,15}:)?[A-Z0-9^][A-Z0-9.!^=-]{0,23}$/;
const INTERVAL = /^[A-Za-z0-9_]{1,16}$/;
const CONTROL = /[\u0000-\u001F\u007F-\u009F]/g;

// The server counts UTF-16 units and rejects blank or control-character text, so clip by unit (never splitting a pair) and strip controls.
const clip = (value: string, max: number) => {
  let out = '';
  for (const char of value.replace(CONTROL, ' ').trim()) {
    if (out.length + char.length > max) break;
    out += char;
  }
  return out.trim();
};

// Returns null whenever the server would answer 400, so callers omit the field (the server rejects an explicit null).
export function buildChartContext(input: ChartContextInput): ChartContext | null {
  const symbol = input.symbol.trim();
  const interval = input.interval.trim();
  const range = input.visibleRange;
  if (!symbol || symbol.length > MAX_SYMBOL_UNITS || !SYMBOL.test(symbol.toUpperCase()) || !INTERVAL.test(interval)) return null;
  if (!range || !Number.isFinite(range.from) || !Number.isFinite(range.to)) return null;
  const a = Math.floor(range.from);
  const b = Math.floor(range.to);
  const from = Math.min(a, b);
  const to = Math.max(a, b);
  if (from < 0 || to > MAX_RANGE_END || from === to) return null;
  return {
    symbol,
    interval,
    visibleRange: { from, to },
    indicators: input.indicators.map(name => clip(name, MAX_INDICATOR_UNITS)).filter(Boolean).slice(0, MAX_INDICATORS),
    levels: input.levels
      .filter(level => Number.isFinite(level.price))
      .map(level => ({ name: clip(level.name, MAX_LEVEL_UNITS), price: level.price }))
      .filter(level => level.name)
      .slice(0, MAX_LEVELS),
  };
}
