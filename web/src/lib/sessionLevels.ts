import type { Bar } from './helpers';
import { KEYS, readJSON, writeJSON } from './storage';

export type SessionLevelKey = 'priorHigh' | 'priorLow' | 'priorClose' | 'onHigh' | 'onLow' | 'orHigh' | 'orLow';
export const SESSION_LEVEL_KEYS: SessionLevelKey[] = ['priorHigh', 'priorLow', 'priorClose', 'onHigh', 'onLow', 'orHigh', 'orLow'];
export interface SessionLevels {
  levels: Array<{ key: SessionLevelKey; price: number }>;
  vwap: Array<{ t: number; value: number }> | null;
}
export type OrMinutes = 5 | 15 | 30;
export type SessionLevelsConfig = Record<SessionLevelKey, boolean> & { vwap: boolean; orMinutes: OrMinutes };

const INTERVAL_MINUTES: Record<string, number> = { '5m': 5, '15m': 15, '1h': 60 };
const OPEN = 570; // 09:30 ET
const CLOSE = 960; // 16:00 ET
const OR_OPTIONS: OrMinutes[] = [5, 15, 30];

export const isSessionInterval = (interval: string) => interval in INTERVAL_MINUTES;

const clock = new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', hourCycle: 'h23', weekday: 'short', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
interface Stamp { date: string; minutes: number; rth: boolean }
function stamp(t: number, step: number): Stamp {
  const parts: Record<string, string> = {};
  for (const part of clock.formatToParts(new Date(t * 1000))) parts[part.type] = part.value;
  const minutes = Number(parts.hour) * 60 + Number(parts.minute);
  return { date: `${parts.year}-${parts.month}-${parts.day}`, minutes, // A bar is RTH when its span [open, open + step) overlaps 09:30-16:00, so the 1h 09:00 bar counts.
    rth: !['Sat', 'Sun'].includes(parts.weekday) && minutes + step > OPEN && minutes < CLOSE };
}
const isWeekday = (date: string) => { const day = new Date(`${date}T00:00:00Z`).getUTCDay(); return day >= 1 && day <= 5; };
const nextDate = (date: string) => new Date(Date.parse(`${date}T00:00:00Z`) + 86_400_000).toISOString().slice(0, 10);
const keyOf = (s: Stamp) => `${s.date}T${String(s.minutes).padStart(4, '0')}`;

export function sessionLevels(bars: readonly Bar[], interval: string, orMinutes: OrMinutes): SessionLevels | null {
  const step = INTERVAL_MINUTES[interval];
  if (!step || !bars.length) return null;
  const stamps = bars.map(bar => stamp(bar.t, step));
  const last = stamps[stamps.length - 1];
  let anchor = last.date;
  if (!last.rth) {
    if (!(isWeekday(anchor) && last.minutes < OPEN)) { do anchor = nextDate(anchor); while (!isWeekday(anchor)); }
  }
  const anchorOpen = `${anchor}T${String(OPEN).padStart(4, '0')}`;

  // Prior RTH session: latest ET date before the anchor that has RTH bars.
  let prior = '';
  for (let i = 0; i < bars.length; i++) if (stamps[i].rth && stamps[i].date < anchor && stamps[i].date > prior) prior = stamps[i].date;
  const levels: SessionLevels['levels'] = [];
  if (prior) {
    let high = -Infinity, low = Infinity, close = NaN, lastIndex = -1;
    for (let i = 0; i < bars.length; i++) {
      if (!stamps[i].rth || stamps[i].date !== prior) continue;
      high = Math.max(high, bars[i].high); low = Math.min(low, bars[i].low); close = bars[i].close; lastIndex = i;
    }
    levels.push({ key: 'priorHigh', price: high }, { key: 'priorLow', price: low }, { key: 'priorClose', price: close });
    let onHigh = -Infinity, onLow = Infinity;
    for (let i = lastIndex + 1; i < bars.length && keyOf(stamps[i]) < anchorOpen && !stamps[i].rth; i++) { onHigh = Math.max(onHigh, bars[i].high); onLow = Math.min(onLow, bars[i].low); }
    if (onHigh !== -Infinity) levels.push({ key: 'onHigh', price: onHigh }, { key: 'onLow', price: onLow });
  }

  let orHigh = -Infinity, orLow = Infinity, cumulativeVolume = 0, cumulativePrice = 0;
  const vwap: Array<{ t: number; value: number }> = [];
  for (let i = 0; i < bars.length; i++) {
    const s = stamps[i];
    if (!s.rth || s.date !== anchor) continue;
    if (s.minutes < OPEN + orMinutes) { orHigh = Math.max(orHigh, bars[i].high); orLow = Math.min(orLow, bars[i].low); }
    cumulativeVolume += bars[i].volume;
    cumulativePrice += (bars[i].high + bars[i].low + bars[i].close) / 3 * bars[i].volume;
    if (cumulativeVolume > 0) vwap.push({ t: bars[i].t, value: cumulativePrice / cumulativeVolume });
  }
  if (step <= orMinutes && orHigh !== -Infinity) levels.push({ key: 'orHigh', price: orHigh }, { key: 'orLow', price: orLow });
  // Bar-derived (typical price x bar volume), not a tick VWAP.
  return { levels, vwap: vwap.length ? vwap : null };
}

export function defaultSessionLevels(): SessionLevelsConfig {
  return { priorHigh: false, priorLow: false, priorClose: false, onHigh: false, onLow: false, orHigh: false, orLow: false, vwap: false, orMinutes: 15 };
}
export function normalizeSessionLevels(input: unknown): SessionLevelsConfig {
  const next = defaultSessionLevels();
  if (!input || typeof input !== 'object') return next;
  const raw = input as Record<string, unknown>;
  for (const key of [...SESSION_LEVEL_KEYS, 'vwap' as const]) next[key] = raw[key] === true;
  if (OR_OPTIONS.includes(raw.orMinutes as OrMinutes)) next.orMinutes = raw.orMinutes as OrMinutes;
  return next;
}
export function readSessionLevels(): SessionLevelsConfig {
  return normalizeSessionLevels(readJSON(KEYS.sessionLevels, null));
}
export function saveSessionLevels(input: unknown): void {
  writeJSON(KEYS.sessionLevels, normalizeSessionLevels(input));
}
