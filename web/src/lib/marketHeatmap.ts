import { ApiError, apiJSON } from "./apiOrigin";
import { ui } from "../i18n";
import type { MarketId } from "./markets";

export interface MarketSector {
  id: string;
  label: string;
  labelEn: string;
  ticker: string;
  leaders: { symbol: string; name: string }[];
  price: number | null;
  previousClose: number | null;
  changePct: number | null;
  asOf: string | null;
  currency: string | null;
  status: "ready" | "stale" | "unavailable";
  delayed: boolean;
  provenance: { id: string; label: string; url?: string };
}

export interface MarketHeatmap {
  market: MarketId;
  status: "ready" | "partial" | "stale" | "unavailable";
  currency: string;
  timezone: string;
  universe: "us-sector-etfs";
  metric: "regular_market_change_pct";
  checkedAt: string;
  fetchedAt: string | null;
  cached: boolean;
  stale: boolean;
  coverage: { available: number; total: number };
  sectors: MarketSector[];
}

export async function fetchMarketHeatmap(
  market: MarketId,
  signal: AbortSignal,
): Promise<MarketHeatmap> {
  // A non-ok answer that is itself a full "unavailable" heatmap is data, not an error.
  const data = await apiJSON<MarketHeatmap & { error?: string }>(
    `/api/market-heatmap?${new URLSearchParams({ market })}`,
    { signal },
  ).catch((failure) => {
    if (failure instanceof ApiError && failure.data.status === "unavailable") return failure.data as unknown as MarketHeatmap & { error?: string };
    throw failure;
  });
  if (data.market !== market || !Array.isArray(data.sectors))
    throw new Error(data.error || ui("行情数据格式有误", "Invalid market data"));
  return data;
}
