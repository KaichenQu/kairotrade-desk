import type { Bar } from './helpers';
import { normalizeChartBar } from './chartData';
import { KEYS, readRaw, writeJSON } from './storage';
import { US_EXCHANGES } from './sectors';

export interface ChartInstrument {
  market: 'us' | 'cn' | 'global';
  symbol: string;
  exchange: string;
  interval: string;
}
export interface ChartSnapshot {
  version: 1;
  instrument: ChartInstrument;
  bars: Bar[];
  source: string;
  delayed: boolean;
  asOf: string | null;
  storedAt: number | null;
  volumeComplete: boolean;
}
const MAX_ENTRIES = 8;
const MAX_BARS = 500;
const MAX_AGE = 7 * 24 * 60 * 60 * 1000;
const PERIODS = new Set(['3m', '5m', '15m', '30m', '45m', '1h', '2h', '3h', '4h', '1d', '1w', '1M']);

export function chartInstrument(symbol: string, exchange: string, interval: string): ChartInstrument | null {
  if (!/^[A-Z0-9][A-Z0-9.^!_=-]{0,23}$/.test(symbol) || !/^[A-Z][A-Z0-9_]{0,19}$/.test(exchange) || !PERIODS.has(interval)) return null;
  const market = ['SSE', 'SZSE'].includes(exchange) ? 'cn' : US_EXCHANGES.includes(exchange) || ['CME', 'CME_MINI', 'CBOT', 'COMEX', 'NYMEX'].includes(exchange) ? 'us' : 'global';
  return { market, symbol, exchange, interval };
}
// Continuous futures (MES1!) open on 5m; stocks, ETFs and everything else on daily.
export const defaultPeriod = (symbol: string) => (symbol.endsWith("!") ? "5m" : "1d");
export function chartSnapshotKey(instrument: ChartInstrument): string {
  return [instrument.market, instrument.exchange, instrument.symbol, instrument.interval].join(':');
}

// Reject a whole malformed window rather than joining candles across a missing row.
export function validateChartWindow(input: unknown): { bars: Bar[]; volumeComplete: boolean } | null {
  if (!Array.isArray(input) || !input.length || input.length > 1200) return null;
  const bars: Bar[] = [];
  let volumeComplete = true;
  for (const value of input) {
    if (!value || typeof value !== 'object') return null;
    const raw = value as Record<string, unknown>;
    const rawTime = raw.t ?? raw.time;
    if (typeof rawTime === 'number' && !Number.isSafeInteger(rawTime)) return null;
    if (typeof rawTime === 'string') {
      if (!/^\d{4}-\d{2}-\d{2}(?:T.*)?$/.test(rawTime)) return null;
      const date = new Date(`${rawTime.slice(0, 10)}T00:00:00Z`);
      if (!Number.isFinite(date.getTime()) || date.toISOString().slice(0, 10) !== rawTime.slice(0, 10)) return null;
    }
    const bar = normalizeChartBar(value);
    if (!bar || bar.t <= 0 || bar.t * 1000 > 8.64e15 || !Number.isSafeInteger(bar.t) ||
      [bar.open, bar.high, bar.low, bar.close].some(price => Math.abs(price) > Number.MAX_SAFE_INTEGER) ||
      bar.high < bar.low || bar.high < Math.max(bar.open, bar.close) || bar.low > Math.min(bar.open, bar.close) ||
      (bars.length > 0 && bar.t <= bars[bars.length - 1].t)) return null;
    const volume = (value as Record<string, unknown>).volume;
    if (typeof volume === 'number' && Number.isFinite(volume) && volume < 0) return null;
    if (typeof volume !== 'number' || !Number.isFinite(volume)) volumeComplete = false;
    bars.push(bar);
  }
  return { bars: bars.slice(-MAX_BARS), volumeComplete };
}
function validatedSnapshot(value: unknown, now: number): ChartSnapshot | null {
  if (!value || typeof value !== 'object') return null;
  const item = value as Partial<ChartSnapshot>;
  const identity = item.instrument;
  if (item.version !== 1 || !identity || typeof identity.symbol !== 'string' || typeof identity.exchange !== 'string' || typeof identity.interval !== 'string') return null;
  const instrument = chartInstrument(identity.symbol, identity.exchange, identity.interval);
  if (!instrument || instrument.market !== identity.market || typeof item.storedAt !== 'number' || !Number.isFinite(item.storedAt) || item.storedAt <= 0 || item.storedAt > now + 60_000 || now - item.storedAt > MAX_AGE) return null;
  if (typeof item.source !== 'string' || !item.source.trim() || item.source.length > 80 || /[<>\u0000-\u001f]/.test(item.source) || typeof item.delayed !== 'boolean' || typeof item.volumeComplete !== 'boolean') return null;
  if (item.asOf !== null && (typeof item.asOf !== 'string' || !Number.isFinite(Date.parse(item.asOf)))) return null;
  const window = validateChartWindow(item.bars);
  if (!window) return null;
  return { version: 1, instrument, ...window, source: item.source, delayed: item.delayed, asOf: item.asOf ?? null, storedAt: item.storedAt, volumeComplete: item.volumeComplete && window.volumeComplete };
}
function snapshots(now: number): ChartSnapshot[] {
  try {
    const raw = readRaw(KEYS.chartSnapshots);
    if (!raw || raw.length > 1_500_000) return [];
    const value: unknown = JSON.parse(raw);
    if (!Array.isArray(value) || value.length > MAX_ENTRIES) return [];
    return value.map(item => validatedSnapshot(item, now)).filter((item): item is ChartSnapshot => item !== null);
  } catch { return []; }
}
export function readChartSnapshot(instrument: ChartInstrument, now = Date.now()): ChartSnapshot | null {
  const hit = snapshots(now).find(item => chartSnapshotKey(item.instrument) === chartSnapshotKey(instrument));
  return hit || null;
}
export function readLastChartSnapshot(now = Date.now()): ChartSnapshot | null {
  return snapshots(now).sort((a, b) => (b.storedAt || 0) - (a.storedAt || 0))[0] || null;
}
export function writeChartSnapshot(snapshot: ChartSnapshot): void {
  const now = Date.now();
  const value = validatedSnapshot(snapshot, now);
  if (!value) return;
  const key = chartSnapshotKey(value.instrument);
  const entries = [value, ...snapshots(now).filter(item => chartSnapshotKey(item.instrument) !== key)].slice(0, MAX_ENTRIES);
  writeJSON(KEYS.chartSnapshots, entries); // Storage quota and privacy settings must not hide source data.
}
// `key` is the `base` of KEYS.chartSymbol, chartExchange or chartInterval (all local, device-wide, not owner-scoped).
export function savedChartSetting(key: string, fallback: string): string {
  return readRaw(KEYS.chartSymbol, key) || fallback;
}
