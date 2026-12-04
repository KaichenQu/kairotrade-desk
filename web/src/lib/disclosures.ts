import { getLang, ui } from "../i18n";
import { ApiError, apiJSON } from "./apiOrigin";
/// <reference types="vite/client" />
export type DisclosureDataset = "congress" | "insiders" | "offexchange";

export interface DisclosureInsights {
  version: number;
  dataset: DisclosureDataset;
  symbol: string;
  window: {
    days: number | null;
    startDate: string | null;
    endDate: string | null;
    basis: "transaction_date" | "source_page_period";
    sourcePeriod?: string;
  };
  coverage: {
    inputRows: number;
    eligibleRows: number;
    missingDateRows: number;
    excludedFutureRows: number;
    outsideWindowRows?: number;
    invalidRows?: number;
  };
  summary: {
    buyEvents: number;
    sellEvents: number;
    otherEvents: number;
    actorCount: number;
    tickerCount: number;
    direction:
      | "buy_dominant"
      | "sell_dominant"
      | "balanced"
      | "insufficient"
      | "not_applicable";
    medianDisclosureLagDays?: number | null;
    lagSampleCount?: number;
    shortVolumePercent?: number | null;
  };
  cards: {
    id: string;
    title: string;
    value: string;
    detail: string;
    tone: "positive" | "negative" | "neutral";
  }[];
  tickers: {
    ticker: string;
    buyEvents: number;
    sellEvents: number;
    totalEvents: number;
    actorCount: number;
    interpretation?: string;
    amountRanges?: string[];
    observedTotalVolume?: number;
    observedShortVolume?: number;
    shortVolumePercent?: number | null;
  }[];
}

export interface DisclosureRow {
  id: string;
  ticker: string;
  actor: string;
  role: string;
  action: "buy" | "sell" | "other";
  rawAction: string;
  transactionDate: string | null;
  disclosureDate: string | null;
  disclosureTimeLabel?: string;
  sourcePeriod?: string;
  amountRange: string | null;
  shares: number | null;
  pricePerShare: number | null;
  offexchangeShortVolume?: number | null;
  offexchangeTotalVolume?: number | null;
  shortVolumePercent?: number | null;
}

export interface DisclosureResponse {
  dataset: DisclosureDataset;
  symbol: string;
  configured: boolean;
  source: {
    periodLabel?: string;
  };
  coverage?: {
    sourceRows: number;
    matchedRows: number;
    displayedRows: number;
    pageOnly: boolean;
  };
  status: "unconfigured" | "idle" | "ready" | "stale" | "unavailable";
  code?: string;
  message: string;
  cached?: boolean;
  fetchedAt: string | null;
  checkedAt: string;
  nextRefreshAt?: string | null;
  retryAfterSeconds?: number;
  validatedAt?: string | null;
  cacheMinutes: number;
  rows: DisclosureRow[];
  insights?: DisclosureInsights;
}

export async function fetchDisclosures(
  dataset: DisclosureDataset,
  symbol: string,
  signal: AbortSignal,
): Promise<DisclosureResponse> {
  const query = new URLSearchParams({
    dataset,
    ...(symbol ? { symbol } : {}),
    lang: getLang(),
  });
  try {
    return await apiJSON<DisclosureResponse>(`/api/disclosures?${query}`, { signal });
  } catch (failure) {
    // A server-written error text wins; otherwise a status gets its plain disclosure copy.
    if (failure instanceof ApiError && failure.status && !failure.data.error) throw new Error(disclosureFailure(failure.status));
    throw failure;
  }
}

function disclosureFailure(status: number) {
  if (status === 401 || status === 403) return ui("没有权限读取披露数据，请重新登录后重试。", "You do not have access to disclosure data. Sign in again and retry.");
  if (status === 429) return ui("请求过于频繁，请稍后再试。", "Too many requests. Try again in a moment.");
  if (status >= 500) return ui("披露数据服务暂时不可用，请稍后重试。", "The disclosure data service is unavailable right now. Try again later.");
  return ui("无法读取披露数据，请稍后重试。", "Could not load disclosure data. Try again later.");
}
