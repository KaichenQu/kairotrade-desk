import { apiJSON } from "./apiOrigin";
import type { Bar } from "./helpers";

export interface PriceActionSource {
  caseNumber: number;
  title: string;
  url: string;
  diagramUrl: string;
}
export interface PriceActionObservation {
  id: string;
  title: string;
  direction: string;
  confirmation: string;
  barTimes: string[];
  interpretation: string;
  invalidation: string;
  source: PriceActionSource;
}
export interface PriceActionReport {
  available: boolean;
  status: string;
  reason?: string;
  barsUsed?: number;
  lastBarTime?: string;
  lastBarClosed?: boolean;
  referenceRange?: {
    lookback: number;
    high: number;
    low: number;
    lastClosePosition: number | null;
  };
  observations: PriceActionObservation[];
  sources: PriceActionSource[];
}
export const INTERVAL_SECONDS: Record<string, number> = {
  "1m": 60, "3m": 180, "5m": 300, "15m": 900, "30m": 1800, "45m": 2700, "1h": 3600, "2h": 7200, "3h": 10800, "4h": 14400,
  "1d": 86400, "1w": 604800,
};
// How often the desk asks again for structures that are behind the chart, failed or empty: one bar length, kept between
// the server's fastest stored series (5 minutes) and its slowest re-read of a series (an hour), so never faster than the
// answer can change.
export const structureRetrySeconds = (interval: string) => Math.min(3600, Math.max(300, INTERVAL_SECONDS[interval] ?? 3600));
// A bar is closed once its open time plus the interval has passed; a weekly bar ends at the first Saturday 00:00 UTC
// after it opens (after the Friday close of US stocks and CME futures, so the weekend reads it closed); a monthly bar
// ends at the start of the next UTC calendar month. shortcut: bar times are read in UTC and exchange holidays are not
// modelled, upgrade with exchange calendars.
export function lastBarClosed(bars: ReadonlyArray<{ t: number }>, interval: string, now = Date.now()) {
  const last = bars[bars.length - 1];
  if (!last) return false;
  if (interval === "1M") {
    const start = new Date(last.t * 1000);
    return Date.UTC(start.getUTCFullYear(), start.getUTCMonth() + 1, 1) <= now;
  }
  if (interval === "1w") {
    const start = new Date(last.t * 1000);
    return Date.UTC(start.getUTCFullYear(), start.getUTCMonth(), start.getUTCDate() + ((6 - start.getUTCDay() + 7) % 7 || 7)) <= now;
  }
  const span = INTERVAL_SECONDS[interval];
  return !!span && (last.t + span) * 1000 <= now;
}
export function priceActionInput(
  bars: Bar[],
  symbol: string,
  interval: string,
) {
  return {
    symbol,
    interval,
    lastBarClosed: lastBarClosed(bars, interval),
    bars: bars.slice(-300).map((bar) => ({
      time: bar.t,
      open: bar.open,
      high: bar.high,
      low: bar.low,
      close: bar.close,
    })),
  };
}
export type StructureKind =
  | "three_push_up" | "three_push_down"
  | "symmetric_triangle" | "ascending_triangle" | "descending_triangle"
  | "double_top" | "double_bottom"
  | "ascending_channel" | "descending_channel";
export interface StructurePoint { time: number; price: number }
export interface Structure {
  kind: StructureKind;
  anchors: Array<StructurePoint & { side: "high" | "low" }>;
  lines: Array<{ from: StructurePoint; to: StructurePoint }>;
  // A close left the structure, or its lines met. An ended structure's two boundary lines run to where it ended; three
  // pushes keep theirs at the last push. An older server sends no ended field.
  ended?: boolean;
  // Three pushes only: the polygon the overlay tints. The other kinds are tinted between their two lines.
  fill?: StructurePoint[];
  // Three pushes only: each push from the swing before it, drawn as an arrow in place of the lines. A v5 answer has none.
  legs?: Array<{ from: StructurePoint; to: StructurePoint }>;
}
// limit: the entry is a limit order back at the line (a channel's), else a stop entry beyond it. A v6 answer has none.
export interface StructurePlan { side: "long" | "short"; entry: number; stop: number; target: number; limit?: boolean }
// plans holds both sides of structures[0], long first; asOf is the last closed bar the server read, null before one closed.
export interface StructuresReport {
  structures: Structure[];
  plans: StructurePlan[];
  asOf: number | null;
  // Unix seconds before which no newer closed bar can exist, so asking again earlier cannot change the answer; null with no closed bar.
  recheckAt: number | null;
}
// The server computes from its own closed bars and shares the result, so the request names the chart and carries no bars.
export async function fetchStructures(symbol: string, exchange: string, interval: string, signal: AbortSignal): Promise<StructuresReport> {
  const query = new URLSearchParams({ symbol, exchange, interval });
  const report = await apiJSON<StructuresReport>(`/api/price-action/structures?${query}`, { signal }, { signIn: false });
  // The detector may answer with no structures or no plans at all (a Go nil slice arrives as null).
  return { ...report, structures: report.structures ?? [], plans: report.plans ?? [], recheckAt: report.recheckAt ?? null };
}
// The open time of the newest bar that has closed, the client's side of the server's asOf.
export function newestClosed(bars: Bar[], interval: string): number | null {
  const at = bars.length - (lastBarClosed(bars, interval) ? 1 : 2);
  return at >= 0 ? bars[at].t : null;
}
export async function evaluatePriceAction(
  bars: Bar[],
  symbol: string,
  interval: string,
  signal: AbortSignal,
): Promise<PriceActionReport> {
  return apiJSON<PriceActionReport>(`/api/price-action/evaluate`, {
    method: "POST",
    signal,
    headers: {
      "Content-Type": "application/json",
    },
    body: JSON.stringify(priceActionInput(bars, symbol, interval)),
  });
}
