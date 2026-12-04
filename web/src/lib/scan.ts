import { ApiError, apiJSON } from "./apiOrigin";

// Codes come from the engine; the web renders an unknown one as its raw code.
export type ScanSource = "momentum" | "options_flow" | "sma_reclaim";
export type ScanFlag = "earnings" | "wide_stop" | "minute_aggregate";
export type CommentModel = "kairo-low" | "kairo-high";

export interface ScanCandidate {
  ticker: string;
  name: string;
  setup: "A" | "B";
  sources: (ScanSource | (string & {}))[];
  price: number | null;
  changePct: number | null;
  rvol: number | null;
  entry: number;
  noChase: number;
  stop: number;
  r: number;
  rPct: number;
  target1: number;
  maxHoldDays: number;
  flags: (ScanFlag | (string & {}))[];
  decimals: number;
  quality: "A" | "B" | "C" | null;
  // Model-written Chinese text by design (stored as comment_zh): data, not UI copy.
  catalyst: string | null;
  riskFlags: string[];
  comment: string | null;
}

export interface ScanRun {
  status?: undefined;
  date: string;
  phase: "intraday" | "final";
  generatedAt: string;
  dates: string[];
  feed: string;
  optionsFlow: { enabled: boolean };
  commentModel: CommentModel | null;
  candidates: ScanCandidate[];
  // `excluded` is capped by the engine; `excludedCounts` counts every exclusion.
  excluded: { ticker: string; reason: string }[];
  excludedCounts?: Partial<Record<string, number>> | null;
}

export type ScanResult = ScanRun | { status: "unavailable" };

const unavailable = { status: "unavailable" } as const;

// A feature that is not live yet answers `status: unavailable` in an error body, or 404 from an API that predates the
// route (`on404`; a detail route passes false, where 404 means not found). Shared by the scan and strategy fetchers.
export const unavailableFailure = (failure: unknown, on404 = true): boolean =>
  failure instanceof ApiError && (failure.data.status === "unavailable" || (on404 && failure.status === 404));

// Go encodes a nil slice as null; every array the web reads is treated as empty when missing.
export function normalizeScan(run: ScanRun): ScanRun {
  return {
    ...run,
    excluded: run.excluded ?? [],
    candidates: (run.candidates ?? []).map(row => ({ ...row, sources: row.sources ?? [], flags: row.flags ?? [], riskFlags: row.riskFlags ?? [] })),
  };
}

// No date asks for the latest run, which also covers a non-trading day. "Unavailable" (feature not live yet,
// or an API that predates the route) is data for the empty state, never an error.
export async function fetchScan(date: string | null, signal: AbortSignal): Promise<ScanResult> {
  try {
    const data = await apiJSON<ScanRun | { status: "unavailable" }>(`/api/scan${date ? `?${new URLSearchParams({ date })}` : ""}`, { signal });
    return data.status === "unavailable" ? unavailable : normalizeScan(data);
  } catch (failure) {
    if (unavailableFailure(failure)) return unavailable;
    throw failure;
  }
}
