import { KEYS, ownerSuffixes, physicalKey, readJSON, removeRaw, writeJSON } from '../../lib/storage';
import { aliasesOf, instrumentKey } from '../../lib/instrumentKey';

export interface AiSignal {
  time: string;
  type: "buy" | "sell";
  reason: string;
  manual?: boolean;
  // Epoch ms when it was stored; signals saved before it existed rank by `time`.
  at?: number;
}

// One history per instrument and owner; past this many instruments the one with the oldest newest signal goes first.
export const MAX_SIGNAL_INSTRUMENTS = 30;
const MAX_SIGNALS = 40;

// GET /api/ai-signals reads manual records; the dock history remains local to this browser. Keys use the drawings'
// instrument names, so a ticker reached by two paths keeps one history.
const keyOf = (name: string) => physicalKey(KEYS.aiSignals, name);
function readHistory(key: string): AiSignal[] {
  try {
    const stored = readJSON(KEYS.aiSignals, [], key);
    return Array.isArray(stored)
      ? stored.filter((item) => (item?.type === "buy" || item?.type === "sell") && typeof item.time === "string" && typeof item.reason === "string")
          .slice(0, MAX_SIGNALS).map((item) => ({ time: item.time, type: item.type, reason: item.reason.slice(0, 120), manual: item.manual === true,
            ...(Number.isFinite(item.at) ? { at: item.at } : {}) }))
      : [];
  } catch { return []; }
}

// Epoch ms of a signal: `at`, else its `MM-DD HH:MM` (Pacific) in the latest year that is not in the future.
// shortcut: the Pacific offset is taken as 8 h; it only orders histories, so an hour off around DST does not matter.
function signalTime(item: AiSignal, now = Date.now()): number {
  if (item.at !== undefined) return item.at;
  const match = /^(\d{2})-(\d{2}) (\d{2}):(\d{2})/.exec(item.time);
  if (!match) return 0;
  const [month, day, hour, minute] = match.slice(1).map(Number);
  const at = (year: number) => Date.UTC(year, month - 1, day, hour + 8, minute);
  const year = new Date(now).getUTCFullYear();
  return at(year) > now + 86_400_000 ? at(year - 1) : at(year);
}

// Newest first, each signal once, at most MAX_SIGNALS.
export function mergeSignals(...lists: AiSignal[][]): AiSignal[] {
  const seen = new Set<string>(), merged: AiSignal[] = [];
  for (const item of lists.flat()) {
    const id = item.at !== undefined ? `at:${item.at}` : `${item.time}|${item.type}|${item.reason}|${item.manual === true}`;
    if (!seen.has(id)) { seen.add(id); merged.push(item); }
  }
  return merged.sort((a, b) => signalTime(b) - signalTime(a)).slice(0, MAX_SIGNALS);
}

export function readSignals(exchange: string, symbol: string): AiSignal[] {
  const name = instrumentKey(`${exchange}:${symbol}`);
  return mergeSignals(...[name, ...aliasesOf(name, ownerSuffixes(KEYS.aiSignals))].map(each => readHistory(keyOf(each))));
}

// `signals` holds what readSignals found, so the other spellings go once it is stored. The history is a convenience:
// a failed write is only reported, and the caller keeps its list on screen.
export function writeSignals(exchange: string, symbol: string, signals: AiSignal[]): boolean {
  const name = instrumentKey(`${exchange}:${symbol}`);
  if (!writeJSON(KEYS.aiSignals, signals, keyOf(name))) return false;
  const saved = ownerSuffixes(KEYS.aiSignals);
  for (const alias of aliasesOf(name, saved)) removeRaw(KEYS.aiSignals, keyOf(alias));
  prune(name, saved.filter(each => instrumentKey(each) !== name));
  return true;
}

// Keeps this owner's histories to MAX_SIGNAL_INSTRUMENTS and never drops the one just written. Counting keys reads no
// values; the histories are parsed only past the cap, that is once per new instrument beyond it.
function prune(kept: string, others: string[]) {
  if (others.length < MAX_SIGNAL_INSTRUMENTS) return;
  const newest = (name: string) => Math.max(0, ...readHistory(keyOf(name)).map(item => signalTime(item)));
  const ranked = others.map(name => ({ name, at: newest(name) })).sort((a, b) => b.at - a.at);
  for (const { name } of ranked.slice(MAX_SIGNAL_INSTRUMENTS - 1)) if (name !== kept) removeRaw(KEYS.aiSignals, keyOf(name));
}
