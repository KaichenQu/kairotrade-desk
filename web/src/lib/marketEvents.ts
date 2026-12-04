import { ApiError, SnapshotPendingError, apiJSON } from "./apiOrigin";
import { LoginRequiredError } from "./accountAccess";
import { futuresContract } from "./futuresContracts";

export interface CalendarEvent {
  id: string;
  name: string;
  nameEn: string;
  source: string; // "ForexFactory" today; official BLS/BEA/FOMC rows may follow
  time: number; // epoch ms
  impact: "high" | "medium";
  unofficial: boolean; // from the row's own source, since the backend may mix official and unofficial rows
}

export interface CalendarResponse {
  events: CalendarEvent[];
  updatedAt: string;
  stale: boolean;
  partial: boolean;
  warnings: string[];
}

export interface CotReport {
  date: string;
  nonCommercialLong: number;
  nonCommercialShort: number;
  net: number;
  netChange: number;
}

export interface CotResponse {
  symbol: string;
  market: string;
  reports: CotReport[];
  updatedAt: string;
  stale: boolean;
}

const isNum = (value: unknown): value is number => typeof value === "number" && Number.isFinite(value);
const str = (value: unknown) => (typeof value === "string" ? value : "");
const record = (value: unknown) => (value && typeof value === "object" ? value : {}) as Record<string, unknown>;

export function normalizeCalendar(raw: unknown): CalendarResponse {
  const data = record(raw);
  const feed = record(data.source);
  // A mixed feed (source.includesUnofficial) names its official sources; every other row source is unofficial.
  const official = record(feed.officialSources);
  const unofficial = (source: string) =>
    feed.includesUnofficial === true ? !Object.prototype.hasOwnProperty.call(official, source) : feed.unofficial === true && (!str(feed.name) || str(feed.name) === source);
  const warnings = (Array.isArray(data.warnings) ? data.warnings : []).filter((warning): warning is string => typeof warning === "string" && warning !== "");
  const events: CalendarEvent[] = [];
  for (const item of Array.isArray(data.events) ? data.events : []) {
    const row = record(item);
    const time = Date.parse(str(row.time));
    const name = str(row.name);
    if (!str(row.id) || !name || !Number.isFinite(time) || !str(row.source)) continue;
    events.push({
      id: str(row.id),
      name,
      nameEn: str(row.nameEn) || name,
      source: str(row.source),
      time,
      impact: row.impact === "high" ? "high" : "medium",
      unofficial: row.unofficial === true || unofficial(str(row.source)),
    });
  }
  events.sort((a, b) => a.time - b.time);
  return {
    events,
    updatedAt: str(data.updatedAt),
    stale: data.stale === true || data.status === "stale",
    partial: data.status === "partial" || warnings.length > 0,
    warnings,
  };
}

export function normalizeCot(raw: unknown): CotResponse {
  const data = record(raw);
  const reports: CotReport[] = [];
  for (const item of Array.isArray(data.reports) ? data.reports : []) {
    const row = record(item);
    if (!/^\d{4}-\d{2}-\d{2}/.test(str(row.date)) || !isNum(row.net) || !isNum(row.netChange)) continue;
    reports.push({
      date: str(row.date).slice(0, 10),
      nonCommercialLong: isNum(row.nonCommercialLong) ? row.nonCommercialLong : 0,
      nonCommercialShort: isNum(row.nonCommercialShort) ? row.nonCommercialShort : 0,
      net: row.net,
      netChange: row.netChange,
    });
  }
  reports.sort((a, b) => b.date.localeCompare(a.date));
  return {
    symbol: str(data.symbol),
    market: str(data.market),
    reports,
    updatedAt: str(data.updatedAt),
    stale: data.stale === true || data.status === "stale",
  };
}

// Any HTTP failure (404, the 503 the server answers while a snapshot is pending or the source is down) reads as "nothing to show",
// as does a sign-in redirect. apiJSON bounds the wait at 20 s; a timeout or network failure is rethrown.
async function getOptional(path: string, signal?: AbortSignal): Promise<unknown | null> {
  try {
    return await apiJSON(path, { signal }, { signIn: false });
  } catch (failure) {
    if (failure instanceof LoginRequiredError || (failure as Error)?.name === "AbortError" || failure instanceof SnapshotPendingError || (failure instanceof ApiError && failure.status > 0)) return null;
    throw failure;
  }
}

export async function fetchCalendar(days = 14, signal?: AbortSignal): Promise<CalendarResponse | null> {
  const raw = await getOptional(`/api/calendar?days=${days}`, signal);
  return raw === null ? null : normalizeCalendar(raw);
}

export async function fetchCot(root: string, signal?: AbortSignal): Promise<CotResponse | null> {
  const raw = await getOptional(`/api/cot?symbol=${encodeURIComponent(root)}`, signal);
  return raw === null ? null : normalizeCot(raw);
}

export function nextEvent(events: CalendarEvent[], nowMs: number): CalendarEvent | null {
  let best: CalendarEvent | null = null;
  for (const event of events) if (event.time > nowMs && (!best || event.time < best.time)) best = event;
  return best;
}

export function countdownParts(ms: number): { days: number; hours: number; minutes: number } {
  const total = Math.max(0, Math.floor(ms / 60000));
  return { days: Math.floor(total / 1440), hours: Math.floor((total % 1440) / 60), minutes: total % 60 };
}

// COT covers the equity-index futures only: ES/MES share the ES report, NQ/MNQ the NQ report.
export function cotRoot(symbol: string | null | undefined): "ES" | "NQ" | null {
  const root = futuresContract(symbol)?.root;
  return root === "ES" || root === "MES" ? "ES" : root === "NQ" || root === "MNQ" ? "NQ" : null;
}
