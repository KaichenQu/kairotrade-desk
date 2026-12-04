import { ui, type Lang } from '../i18n';
import type { Bar } from './helpers';
import { KEYS, readRaw, writeJSON } from './storage';

export type IndicatorKind = 'sma' | 'ema' | 'wma' | 'bollinger' | 'rsi' | 'macd' | 'atr' | 'custom';
export type IndicatorSource = 'open' | 'high' | 'low' | 'close' | 'hl2' | 'hlc3' | 'ohlc4';
export interface IndicatorConfig {
  id: string;
  kind: IndicatorKind;
  enabled: boolean;
  color: string;
  params: Record<string, number>;
  source?: IndicatorSource;
  name?: string;
  expression?: string;
  pane?: 'overlay' | 'separate';
}
interface Parameter { key: string; label: (lang?: Lang) => string; defaultValue: number; min: number; max: number; step?: number }
interface CatalogEntry { kind: IndicatorKind; label: (lang?: Lang) => string; shortName: string; pane: 'overlay' | 'separate'; params: Parameter[] }
export interface IndicatorLine {
  key: string;
  label: string;
  color: string;
  type: 'line' | 'histogram';
  points: Array<{ t: number; value: number }>;
}
// `error` is a stable code (see INDICATOR_ERRORS in IndicatorManager for the user-facing text), never display copy.
export interface IndicatorResult { lines: IndicatorLine[]; pane: 'overlay' | 'separate'; error?: string }
const period = (value: number): Parameter => ({ key: 'period', label: (lang) => ui('周期', 'Period', lang), defaultValue: value, min: 1, max: 500, step: 1 });
export const INDICATOR_CATALOG: CatalogEntry[] = [
  { kind: 'sma', label: (lang) => ui('简单移动平均', 'Simple moving average', lang), shortName: 'SMA', pane: 'overlay', params: [period(20)] },
  { kind: 'ema', label: (lang) => ui('指数移动平均', 'Exponential moving average', lang), shortName: 'EMA', pane: 'overlay', params: [period(20)] },
  { kind: 'wma', label: (lang) => ui('加权移动平均', 'Weighted moving average', lang), shortName: 'WMA', pane: 'overlay', params: [period(20)] },
  { kind: 'bollinger', label: (lang) => ui('布林带', 'Bollinger bands', lang), shortName: 'BB', pane: 'overlay', params: [period(20), { key: 'multiplier', label: (lang) => ui('标准差倍数', 'Deviation multiplier', lang), defaultValue: 2, min: 0.1, max: 10, step: 0.1 }] },
  { kind: 'rsi', label: (lang) => ui('相对强弱指数', 'Relative strength index', lang), shortName: 'RSI', pane: 'separate', params: [period(14)] },
  { kind: 'macd', label: (lang) => ui('指数平滑异同平均', 'MACD', lang), shortName: 'MACD', pane: 'separate', params: [
    { ...period(12), key: 'fast', label: (lang) => ui('快线', 'Fast', lang) },
    { ...period(26), key: 'slow', label: (lang) => ui('慢线', 'Slow', lang) },
    { ...period(9), key: 'signal', label: (lang) => ui('信号线', 'Signal', lang) },
  ] },
  { kind: 'atr', label: (lang) => ui('平均真实波幅', 'Average true range', lang), shortName: 'ATR', pane: 'separate', params: [period(14)] },
  { kind: 'custom', label: (lang) => ui('自定义公式', 'Custom formula', lang), shortName: 'FX', pane: 'separate', params: [] },
];
const SOURCES: IndicatorSource[] = ['open', 'high', 'low', 'close', 'hl2', 'hlc3', 'ohlc4'];
// One Apple system colour family per series, each at least 3:1 on both themes' grounds (docs/design/system.md §1).
const COLORS: Record<IndicatorKind, string> = { sma: '#0a84ff', ema: '#ab8900', wma: '#af52de', bollinger: '#2a9aae', rsi: '#5e5ce6', macd: '#1997d1', atr: '#a2845e', custom: '#e0428f' };
let sequence = 0;
export function createIndicator(kind: IndicatorKind): IndicatorConfig {
  const entry = INDICATOR_CATALOG.find(item => item.kind === kind);
  if (!entry) throw new Error('UNSUPPORTED_INDICATOR');
  return { id: `${kind}-${Date.now().toString(36)}-${(++sequence).toString(36)}`, kind, enabled: true, color: COLORS[kind], params: Object.fromEntries(entry.params.map(p => [p.key, p.defaultValue])), source: 'close', pane: entry.pane, ...(kind === 'custom' ? { expression: 'ema(close,12)-ema(close,26)' } : {}) };
}
export function defaultIndicators(): IndicatorConfig[] { return [createIndicator('ema')]; }
export function normalizeIndicators(input: unknown): IndicatorConfig[] {
  if (!Array.isArray(input)) return defaultIndicators();
  const result: IndicatorConfig[] = [];
  const ids = new Set<string>();
  for (const value of input.slice(0, 12)) {
    if (!value || typeof value !== 'object') continue;
    const raw = value as Record<string, unknown>;
    const entry = INDICATOR_CATALOG.find(item => item.kind === raw.kind);
    if (!entry) continue;
    let next = createIndicator(entry.kind);
    if (typeof raw.id === 'string' && /^[A-Za-z0-9_-]{1,80}$/.test(raw.id) && !ids.has(raw.id)) next.id = raw.id;
    while (ids.has(next.id)) next = createIndicator(entry.kind);
    ids.add(next.id);
    next.enabled = raw.enabled !== false;
    if (typeof raw.color === 'string' && /^#[0-9a-f]{3}(?:[0-9a-f]{3})?$/i.test(raw.color)) next.color = raw.color;
    if (SOURCES.includes(raw.source as IndicatorSource)) next.source = raw.source as IndicatorSource;
    if (typeof raw.name === 'string') next.name = raw.name.replace(/[<>\u0000-\u001f]/g, '').slice(0, 40);
    if (entry.kind === 'custom') {
      next.expression = typeof raw.expression === 'string' ? raw.expression.slice(0, 513) : next.expression;
      next.pane = raw.pane === 'overlay' ? 'overlay' : 'separate';
    }
    const params = raw.params && typeof raw.params === 'object' ? raw.params as Record<string, unknown> : {};
    for (const param of entry.params) {
      const n = params[param.key];
      if (typeof n === 'number' && Number.isFinite(n)) next.params[param.key] = Math.min(param.max, Math.max(param.min, param.step === 1 ? Math.round(n) : n));
    }
    result.push(next);
  }
  return result;
}
export function readIndicators(): IndicatorConfig[] {
  try {
    const raw = readRaw(KEYS.chartIndicators);
    if (raw === null || raw.length > 24_000) return defaultIndicators();
    return normalizeIndicators(JSON.parse(raw));
  } catch { return defaultIndicators(); }
}
export function saveIndicators(input: unknown): void {
  writeJSON(KEYS.chartIndicators, normalizeIndicators(input)); // Chart settings remain usable without storage.
}

type Series = Array<number | null>;
function finite(value: number): number | null { return Number.isFinite(value) ? value : null; }
function moving(values: Series, p: number, kind: 'sma' | 'ema' | 'wma' | 'rma'): Series {
  const out: Series = Array(values.length).fill(null);
  let sum = 0, weighted = 0, run = 0, previous: number | null = null;
  for (let i = 0; i < values.length; i++) {
    const value = values[i];
    if (value === null) { sum = weighted = run = 0; previous = null; continue; }
    run++;
    if (kind === 'ema' || kind === 'rma') {
      if (run <= p) sum += value / p;
      if (run === p) previous = finite(sum);
      else if (run > p && previous !== null) {
        const alpha = kind === 'ema' ? 2 / (p + 1) : 1 / p;
        previous = finite(previous * (1 - alpha) + value * alpha);
      }
      if (run >= p) out[i] = previous;
    } else {
      weighted += p * value - sum;
      sum += value;
      if (run > p) sum -= values[i - p] as number;
      if (run >= p) {
        if (kind === 'sma') out[i] = finite(sum / p);
        else out[i] = finite(weighted / (p * (p + 1) / 2));
      }
    }
  }
  return out;
}
function rsi(values: Series, p: number): Series {
  const gains: Series = Array(values.length).fill(null), losses: Series = Array(values.length).fill(null);
  for (let i = 1; i < values.length; i++) {
    const a = values[i - 1], b = values[i];
    if (a !== null && b !== null) { gains[i] = Math.max(0, b - a); losses[i] = Math.max(0, a - b); }
  }
  const gain = moving(gains, p, 'rma'), loss = moving(losses, p, 'rma');
  return gain.map((g, i) => g === null || loss[i] === null ? null : g === 0 && loss[i] === 0 ? 50 : loss[i] === 0 ? 100 : finite(100 - 100 / (1 + g / (loss[i] as number))));
}
export function atr(bars: readonly Bar[], p: number): Series {
  return moving(bars.map((b, i) => i === 0 ? b.high - b.low : Math.max(b.high - b.low, Math.abs(b.high - bars[i - 1].close), Math.abs(b.low - bars[i - 1].close))), p, 'rma');
}
function extrema(values: Series, p: number, highest: boolean): Series {
  const out: Series = Array(values.length).fill(null), queue: number[] = [];
  let head = 0, run = 0;
  for (let i = 0; i < values.length; i++) {
    const value = values[i];
    if (value === null) { queue.length = 0; head = run = 0; continue; }
    run++;
    while (queue.length > head && (highest ? (values[queue[queue.length - 1]] as number) <= value : (values[queue[queue.length - 1]] as number) >= value)) queue.pop();
    queue.push(i);
    while (queue[head] <= i - p) head++;
    if (run >= p) out[i] = values[queue[head]];
  }
  return out;
}
function sourceSeries(bars: readonly Bar[], source: IndicatorSource): Series {
  return bars.map(b => source === 'hl2' ? b.high / 2 + b.low / 2 : source === 'hlc3' ? b.high / 3 + b.low / 3 + b.close / 3 : source === 'ohlc4' ? b.open / 4 + b.high / 4 + b.low / 4 + b.close / 4 : b[source]);
}

type Node = { kind: 'number'; value: number } | { kind: 'source'; source: IndicatorSource } | { kind: 'unary'; sign: number; child: Node } | { kind: 'binary'; op: string; left: Node; right: Node } | { kind: 'call'; name: string; args: Node[] };
function parseExpression(expression: string): Node {
  if (!expression.trim()) throw new Error('FORMULA_EMPTY');
  if (expression.length > 512) throw new Error('FORMULA_TOO_LONG');
  const tokens: string[] = [];
  let offset = 0;
  while (offset < expression.length) {
    if (/\s/.test(expression[offset])) { offset++; continue; }
    const match = /^(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?|^(?:ta\.)?[a-zA-Z_][a-zA-Z_0-9]*|^[+\-*/(),]/.exec(expression.slice(offset));
    if (!match || tokens.length >= 128) throw new Error('FORMULA_CHARS');
    tokens.push(match[0]); offset += match[0].length;
  }
  let cursor = 0, nodes = 0;
  const check = (depth: number) => { if (depth > 16 || ++nodes > 96) throw new Error('FORMULA_DEPTH'); };
  function atom(depth: number): Node {
    check(depth);
    const token = tokens[cursor++];
    if (token === '+' || token === '-') return { kind: 'unary', sign: token === '-' ? -1 : 1, child: atom(depth + 1) };
    if (token === '(') {
      const result = binary(0, depth + 1);
      if (tokens[cursor++] !== ')') throw new Error('PAREN_MISMATCH');
      return result;
    }
    if (token && /^(?:\d|\.)/.test(token)) {
      const value = Number(token);
      if (!Number.isFinite(value)) throw new Error('FORMULA_NUMBER');
      return { kind: 'number', value };
    }
    if (SOURCES.includes(token as IndicatorSource)) return { kind: 'source', source: token as IndicatorSource };
    const name = token?.replace(/^ta\./, '');
    if (!['sma', 'ema', 'wma', 'rsi', 'atr', 'highest', 'lowest', 'abs', 'min', 'max'].includes(name)) throw new Error('FORMULA_NAME');
    if (tokens[cursor++] !== '(') throw new Error('FUNC_PAREN');
    const args: Node[] = [];
    if (tokens[cursor] !== ')') {
      do { args.push(binary(0, depth + 1)); if (args.length > 2) throw new Error('FUNC_ARGS'); } while (tokens[cursor] === ',' && !!tokens[cursor++]);
    }
    if (tokens[cursor++] !== ')') throw new Error('PAREN_MISMATCH');
    const expected = name === 'abs' || name === 'atr' ? 1 : 2;
    if (args.length !== expected) throw new Error('FUNC_ARGS');
    if (['sma', 'ema', 'wma', 'rsi', 'atr', 'highest', 'lowest'].includes(name)) {
      const p = args[name === 'atr' ? 0 : 1];
      if (p.kind !== 'number' || !Number.isInteger(p.value) || p.value < 1 || p.value > 500) throw new Error('PERIOD_RANGE');
    }
    return { kind: 'call', name, args };
  }
  function binary(minPrecedence: number, depth: number): Node {
    let left = atom(depth);
    while (cursor < tokens.length) {
      const op = tokens[cursor], precedence = op === '+' || op === '-' ? 1 : op === '*' || op === '/' ? 2 : -1;
      if (precedence < minPrecedence) break;
      cursor++;
      left = { kind: 'binary', op, left, right: binary(precedence + 1, depth + 1) };
      check(depth);
    }
    return left;
  }
  const result = binary(0, 0);
  if (cursor !== tokens.length) throw new Error('FORMULA_FORMAT');
  return result;
}
function evaluate(node: Node, bars: readonly Bar[]): Series {
  if (node.kind === 'number') return Array(bars.length).fill(node.value);
  if (node.kind === 'source') return sourceSeries(bars, node.source);
  if (node.kind === 'unary') return evaluate(node.child, bars).map(v => v === null ? null : v * node.sign);
  if (node.kind === 'binary') {
    const a = evaluate(node.left, bars), b = evaluate(node.right, bars);
    return a.map((v, i) => {
      const w = b[i];
      if (v === null || w === null) return null;
      const value = node.op === '+' ? v + w : node.op === '-' ? v - w : node.op === '*' ? v * w : w === 0 ? NaN : v / w;
      if (!Number.isFinite(value)) throw new Error('FORMULA_OVERFLOW');
      return value;
    });
  }
  const name = node.name;
  if (name === 'atr') return atr(bars, (node.args[0] as { value: number }).value);
  const a = evaluate(node.args[0], bars);
  if (name === 'abs') return a.map(v => v === null ? null : Math.abs(v));
  if (name === 'min' || name === 'max') {
    const b = evaluate(node.args[1], bars);
    return a.map((v, i) => v === null || b[i] === null ? null : (name === 'min' ? Math.min : Math.max)(v, b[i] as number));
  }
  const p = (node.args[1] as { value: number }).value;
  if (name === 'rsi') return rsi(a, p);
  if (name === 'highest' || name === 'lowest') return extrema(a, p, name === 'highest');
  return moving(a, p, name as 'sma' | 'ema' | 'wma');
}

export function calculateIndicator(bars: readonly Bar[], config: IndicatorConfig): IndicatorResult {
  const entry = INDICATOR_CATALOG.find(item => item.kind === config?.kind);
  const pane = entry?.kind === 'custom' && config.pane === 'overlay' ? 'overlay' : entry?.pane || 'overlay';
  const empty = { lines: [], pane };
  if (!entry) return { ...empty, error: 'UNSUPPORTED_INDICATOR' };
  if (!config.enabled) return empty;
  if (!Array.isArray(bars) || bars.length > 5000 || bars.some((b, i) => !b || !Number.isSafeInteger(b.t) || b.t <= 0 || [b.open, b.high, b.low, b.close].some(n => typeof n !== 'number' || !Number.isFinite(n) || Math.abs(n) > Number.MAX_SAFE_INTEGER) || b.high < Math.max(b.open, b.close, b.low) || b.low > Math.min(b.open, b.close, b.high) || (i > 0 && b.t <= bars[i - 1].t))) return { ...empty, error: 'INVALID_BARS' };
  try {
    const normalized = normalizeIndicators([config])[0];
    const { params, color } = normalized;
    const values = sourceSeries(bars, normalized.source || 'close');
    const line = (key: string, label: string, data: Series, lineColor = color, type: 'line' | 'histogram' = 'line'): IndicatorLine => ({ key, label, color: lineColor, type, points: data.flatMap((value, i) => value !== null && Number.isFinite(value) ? [{ t: bars[i].t, value: value === 0 ? 0 : value }] : []) });
    if (entry.kind === 'custom') return { pane, lines: [line('value', normalized.name || '', evaluate(parseExpression(normalized.expression || ''), bars))] };
    if (entry.kind === 'sma' || entry.kind === 'ema' || entry.kind === 'wma') return { pane, lines: [line('value', `${entry.shortName} ${params.period}`, moving(values, params.period, entry.kind))] };
    if (entry.kind === 'rsi') return { pane, lines: [line('value', `RSI ${params.period}`, rsi(values, params.period))] };
    if (entry.kind === 'atr') return { pane, lines: [line('value', `ATR ${params.period}`, atr(bars, params.period))] };
    if (entry.kind === 'macd') {
      if (params.fast >= params.slow) return { ...empty, error: 'MACD_PERIODS' };
      const fast = moving(values, params.fast, 'ema'), slow = moving(values, params.slow, 'ema');
      const macd = fast.map((value, i) => value === null || slow[i] === null ? null : finite(value - (slow[i] as number)));
      const signal = moving(macd, params.signal, 'ema');
      const histogram = macd.map((value, i) => value === null || signal[i] === null ? null : finite(value - (signal[i] as number)));
      return { pane, lines: [line('macd', 'MACD', macd), line('signal', 'Signal', signal, '#cf7900'), line('histogram', 'Histogram', histogram, color, 'histogram')] };
    }
    const middle = moving(values, params.period, 'sma');
    const deviations = middle.map((mean, i) => {
      if (mean === null) return null;
      let variance = 0;
      for (let j = i - params.period + 1; j <= i; j++) variance += ((values[j] as number) - mean) ** 2 / params.period;
      return finite(Math.sqrt(variance) * params.multiplier);
    });
    const band = (sign: number) => middle.map((value, i) => value === null || deviations[i] === null ? null : finite(value + sign * (deviations[i] as number)));
    return { pane, lines: [line('upper', 'Upper band', band(1)), line('middle', 'Middle band', middle), line('lower', 'Lower band', band(-1))] };
  } catch (error) { return { ...empty, error: error instanceof Error ? error.message : 'CALC_FAILED' }; }
}
