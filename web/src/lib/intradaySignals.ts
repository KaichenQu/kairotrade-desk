export interface IntradaySignal {
  time: number | string;
  type: "buy" | "sell";
  reason: string;
}

export interface IntradaySignalsResponse {
  day?: string;
  symbol?: string;
  exchange?: string;
  generatedAt?: string;
  signals: IntradaySignal[];
  error?: boolean;
}

// The server scans the Pacific calendar day, so the request day is the Pacific date, not the browser's.
export function pacificDay(date = new Date()): string {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: "America/Los_Angeles",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(date);
  const part = (type: string) => parts.find((p) => p.type === type)?.value ?? "";
  return `${part("year")}-${part("month")}-${part("day")}`;
}

// The server echoes the bar time as sent by the data source: epoch seconds or an ISO string.
export function signalTimeMs(time: number | string): number {
  return typeof time === "number" ? time * 1000 : Date.parse(time);
}

export function normalizeIntradaySignals(input: unknown): IntradaySignal[] {
  if (!Array.isArray(input)) return [];
  const out: IntradaySignal[] = [];
  for (const item of input) {
    if (!item || typeof item !== "object") continue;
    const { time, type, reason } = item as Record<string, unknown>;
    if (type !== "buy" && type !== "sell") continue;
    if (typeof time !== "number" && typeof time !== "string") continue;
    if (!Number.isFinite(signalTimeMs(time))) continue;
    out.push({ time, type, reason: typeof reason === "string" ? reason : "" });
  }
  return out;
}
