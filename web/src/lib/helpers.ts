import { ui } from '../i18n';
import { atr as atrSeries } from './indicators';

export interface Bar {
  t: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
  iso?: string;
}

export function isoToSec(iso: string): number { return Math.floor(Date.parse(iso) / 1000); }

export function ema(closes: number[], period: number): number[] {
  const k = 2 / (period + 1); const out: number[] = []; let prev: number | undefined;
  closes.forEach((c, i) => { prev = i === 0 ? c : c * k + prev! * (1 - k); out.push(prev!); });
  return out;
}

// Same Wilder (RMA) ATR as the chart's ATR indicator, so the footer and the indicator agree.
export function computeATR(bars: Bar[], period = 14): { atr: number; pct: number } | null {
  if (!bars || bars.length < 2) return null;
  const series = atrSeries(bars, period);
  let i = series.length - 1;
  while (i >= 0 && !Number.isFinite(series[i])) i--;
  if (i < 0) return null;
  const atr = series[i] as number;
  const last = bars[bars.length - 1].close;
  return { atr, pct: last ? (atr / last) * 100 : 0 };
}

export function isDailyPlus(interval: string): boolean {
  return ['1d', '1w', '1M'].includes(interval);
}

export function fmt(v: number | string): string { return Number(v).toLocaleString(ui('zh-CN', 'en-US'), { maximumFractionDigits: 4 }); }

// Pacific Time helpers
export interface PtParts { h: number; m: number; s: number; dateStr: string; }
export function ptParts(date?: Date): PtParts {
  const d = date || new Date();
  const fmt2 = new Intl.DateTimeFormat('en-US', {
    timeZone: 'America/Los_Angeles', hour: '2-digit', minute: '2-digit', second: '2-digit',
    year: 'numeric', month: '2-digit', day: '2-digit', hour12: false,
  });
  const p = Object.fromEntries(fmt2.formatToParts(d).map(x => [x.type, x.value]));
  return {
    h: parseInt(p.hour, 10),
    m: parseInt(p.minute, 10),
    s: parseInt(p.second, 10),
    dateStr: `${p.year}-${p.month}-${p.day}`,
  };
}
export function fmtClock(p: PtParts): string {
  return `${String(p.h).padStart(2,'0')}:${String(p.m).padStart(2,'0')}`;
}
export function barDateStr(bar: Bar): string {
  const d = new Date(bar.t * 1000);
  return d.toISOString().slice(0, 10);
}

export function mergeBars(existing: Bar[], incoming: Bar[]): Bar[] {
  const map = new Map(existing.map(b => [b.t, b]));
  for (const b of incoming) {
    const raw = { t: isoToSec((b as { time?: string }).time || ''), open: b.open, high: b.high, low: b.low, close: b.close, volume: b.volume };
    const t = raw.t || b.t;
    map.set(t, { ...raw, t });
  }
  return [...map.values()].sort((a, b) => a.t - b.t);
}

// Prompt builders
export function barsToFocusText(bars: Bar[], sym: string, ex: string, iv: string, { window: w = 288, focus = 24 } = {}): string {
  const win = bars.slice(-w);
  if (!win.length) return '';
  const emaArr = ema(win.map(b => b.close), 20);
  const splitAt = Math.max(0, win.length - focus);
  const hi = Math.max(...win.map(b => b.high));
  const lo = Math.min(...win.map(b => b.low));
  const last = win[win.length - 1];
  const lastEma = emaArr[emaArr.length - 1];
  const ohlc = (b: Bar) => `O:${b.open}  H:${b.high}  L:${b.low}  C:${b.close}  V:${b.volume}`;
  const ctx = win.slice(0, splitAt).map(b => {
    const p = ptParts(new Date(b.t * 1000));
    return `${p.dateStr} ${fmtClock(p)}  ${ohlc(b)}`;
  });
  const foc = win.slice(splitAt).map((b, i) => {
    const idx = splitAt + i;
    const rel = win.length - 1 - idx;
    const tag = (rel === 0 ? '[NOW]' : `[-${rel}]`).padStart(5);
    const p = ptParts(new Date(b.t * 1000));
    const e = emaArr[idx];
    return `${tag} ${p.dateStr} ${fmtClock(p)}  ${ohlc(b)}  EMA20:${e.toFixed(2)} ${b.close >= e ? '↑' : '↓'}`;
  });
  return [
    `${ex}:${sym} ${iv} — ${win.length}-bar sliding window (Pacific Time, newest last).`,
    ui(
      `Window High: ${hi}   Window Low: ${lo}   Last close ${last.close} 位于 EMA20(${lastEma.toFixed(2)}) ${last.close >= lastEma ? ui('上方', 'above') : ui('下方', 'below')}.`,
      `Window High: ${hi}   Window Low: ${lo}   Last close ${last.close} is ${last.close >= lastEma ? 'above' : 'below'} EMA20 (${lastEma.toFixed(2)}).`,
    ),
    ``,
    ui(
      `── CONTEXT(较早 ${ctx.length} 根 → 定位市场周期、摆动高低、前日高低/关键位)──`,
      `── CONTEXT (${ctx.length} earlier bars: market cycle, swing highs and lows, prior-day levels) ──`,
    ),
    ctx.join('\n'),
    ``,
    ui(
      `── FOCUS(最近 ${foc.length} 根 = 重点,bar-by-bar 读这里;[NOW]=最新棒,带 20-EMA)──`,
      `── FOCUS (${foc.length} recent bars: read bar by bar. [NOW] marks the latest bar, with EMA20) ──`,
    ),
    foc.join('\n'),
  ].join('\n');
}

export function barsToDailyText(bars: Bar[], sym: string, ex: string, iv: string, { window: w = 200, focus = 30 } = {}): string {
  const win = bars.slice(-w);
  if (!win.length) return '';
  const emaArr = ema(win.map(b => b.close), 20);
  const splitAt = Math.max(0, win.length - focus);
  const hi = Math.max(...win.map(b => b.high));
  const lo = Math.min(...win.map(b => b.low));
  const last = win[win.length - 1];
  const lastEma = emaArr[emaArr.length - 1];
  const ohlc = (b: Bar) => `O:${b.open}  H:${b.high}  L:${b.low}  C:${b.close}  V:${b.volume}`;
  const ctx = win.slice(0, splitAt).map(b => `${barDateStr(b)}  ${ohlc(b)}`);
  const foc = win.slice(splitAt).map((b, i) => {
    const idx = splitAt + i;
    const rel = win.length - 1 - idx;
    const tag = (rel === 0 ? '[NOW]' : `[-${rel}]`).padStart(5);
    const e = emaArr[idx];
    return `${tag} ${barDateStr(b)}  ${ohlc(b)}  EMA20:${e.toFixed(2)} ${b.close >= e ? '↑' : '↓'}`;
  });
  return [
    `${ex}:${sym} ${iv} — ${win.length}-bar sliding window (newest last).`,
    ui(
      `Window High: ${hi}   Window Low: ${lo}   Last close ${last.close} 位于 EMA20(${lastEma.toFixed(2)}) ${last.close >= lastEma ? ui('上方', 'above') : ui('下方', 'below')}.`,
      `Window High: ${hi}   Window Low: ${lo}   Last close ${last.close} is ${last.close >= lastEma ? 'above' : 'below'} EMA20 (${lastEma.toFixed(2)}).`,
    ),
    ``,
    ui(
      `── CONTEXT(较早 ${ctx.length} 根 → 定位长期趋势/区间、主要摆动高低、关键周期位)──`,
      `── CONTEXT (${ctx.length} earlier bars: longer-term trend or range, major swings, key levels) ──`,
    ),
    ctx.join('\n'),
    ``,
    ui(
      `── FOCUS(最近 ${foc.length} 根 = 重点,bar-by-bar 读这里;[NOW]=最新棒,带 20-EMA)──`,
      `── FOCUS (${foc.length} recent bars: read bar by bar. [NOW] marks the latest bar, with EMA20) ──`,
    ),
    foc.join('\n'),
  ].join('\n');
}

// Parse verdict from markdown
export interface Verdict {
  dir: 'long' | 'short' | 'flatten' | 'aside';
  label: string;
  oneLiner: string;
  setup: string;
  entry: string;
  stop: string;
  target: string;
  prob: string;
}

function stripInline(s: string): string { return s.replace(/[`*\[\]]/g, '').replace(/\s+/g, ' ').trim(); }
function grabField(md: string, label: string): string {
  const re = new RegExp('\\*\\*' + label + '\\*\\*\\s*[:：]\\s*(.+)', 'i');
  const m = md.match(re); return m ? stripInline(m[1]) : '';
}

export function parseVerdict(md: string): Verdict | null {
  const signal = grabField(md, 'Signal');
  const oneLiner = grabField(md, 'One-liner') || grabField(md, 'One-Liner') || grabField(md, 'Oneliner');
  let dir: Verdict['dir'], label: string;
  if (signal) {
    const s = signal.toUpperCase();
    if (/LONG|做多/.test(s)) { dir = 'long'; label = 'LONG'; }
    else if (/SHORT|做空/.test(s)) { dir = 'short'; label = 'SHORT'; }
    else if (/FLATTEN|平仓/.test(s)) { dir = 'flatten'; label = 'FLATTEN'; }
    else { dir = 'aside'; label = 'STAND ASIDE'; }
  } else {
    const bias = grabField(md, 'Bias');
    if (!bias) return null;
    const b = bias.toLowerCase();
    if (/no trade|wait|skip|观望|不交易|空仓/.test(b)) { dir = 'aside'; label = 'STAND ASIDE'; }
    else if (/\blong\b|做多|买入|买/.test(b)) { dir = 'long'; label = 'LONG'; }
    else if (/\bshort\b|做空|卖出|卖/.test(b)) { dir = 'short'; label = 'SHORT'; }
    else { dir = 'aside'; label = 'STAND ASIDE'; }
  }
  return {
    dir: dir!, label: label!, oneLiner,
    setup: grabField(md, 'Setup Name') || grabField(md, 'Setup ID'),
    entry: grabField(md, 'Entry'),
    stop: grabField(md, 'Stop Loss'),
    target: grabField(md, 'Target 2 \\(Swing\\)') || grabField(md, 'Target 1 \\(Scalp\\)') || grabField(md, 'Target 2') || grabField(md, 'Target 1'),
    prob: grabField(md, 'Win Probability'),
  };
}

export function buildUserContent(text: string, image: { mediaType: string; data: string } | null) {
  const parts: object[] = [];
  if (image) parts.push({ type: 'image', source: { type: 'base64', media_type: image.mediaType, data: image.data } });
  if (text.trim()) parts.push({ type: 'text', text: text.trim() });
  return parts;
}
