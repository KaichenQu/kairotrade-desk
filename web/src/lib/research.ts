import { ApiError, NeedCreditsError, apiJSON, apiStream, highModelFailure, isPlanFailure } from "./apiOrigin";
import { STREAM_CONNECT_MS, metered, withProvider } from "./api";
import { errorMessage, MODEL_UNAVAILABLE_CODES } from "./errorCopy";
import { KEYS, readJSON, writeJSON } from "./storage";
import { parseAnalysisChart, type AnalysisChartData } from "./analysisChart";
import type { ResearchProvider } from './localModel';
import type { ChartContext } from './chartContext';
import { getLang, ui } from '../i18n';
/// <reference types="vite/client" />
export type ResearchView = "research" | "connections";

export interface ResearchSource {
  id: string;
  label: string;
  url?: string;
  asOf?: string;
  detail?: string;
}

export interface ResearchCapabilities {
  configured: boolean;
  provider?: string;
  model?: string;
  connections: { id: string; name: string; status: string; detail?: string }[];
  checkedAt: string;
  localProviders?: { id: 'local-browser' | 'local-client'; name: string; available: boolean; connected: boolean; reason?: string }[];
  serverProviders?: { id: 'kairo-high'; name: string; available: boolean; requiresPlan: 'max' }[];
}

export interface ResearchEvent {
  chart?: AnalysisChartData;
  phase?: "context" | "analysis" | "complete";
  message?: string;
  source?: ResearchSource;
  text?: string;
  thinking?: string;
  warning?: string;
  error?: string;
  code?: string;
  requestId?: string;
  needCredits?: boolean;
  balanceUnits?: number;
  needUnits?: number;
}

export interface SavedResearch {
  chart?: AnalysisChartData;
  id: string;
  question: string;
  symbol?: string;
  answer: string;
  sources: ResearchSource[];
  createdAt: string;
}

export class ResearchError extends Error {
  requestId?: string;
  constructor(message: string, requestId?: string) {
    super(message);
    this.requestId = requestId;
  }
}

export const researchMessage = (code: unknown, error: unknown, status = 0) =>
  MODEL_UNAVAILABLE_CODES.includes(code as string)
    ? ui('研究服务暂时不可用，请稍后重试。', 'Research is temporarily unavailable. Please try again later.')
    : error ? errorMessage(code, error, status) : '';

// ApiError (status + parsed body from the shared client) becomes a ResearchError with the research copy;
// NeedCreditsError, SnapshotPendingError and abort errors pass through.
export function researchError(failure: unknown): unknown {
  if (!(failure instanceof ApiError)) return failure;
  const fallback: Record<number, string> = {
    400: ui('请检查问题和股票代码，然后重新提交。', 'Check the question and symbol, then submit again.'),
    401: ui('登录已失效，请重新登录后继续研究。', 'Your session has expired. Sign in again to continue.'),
    402: ui('研究额度不足，请稍后再试，或在设置中改用自带 API。', 'Research quota is used up. Try again later, or switch to your own API in Settings.'),
    503: ui('研究服务尚未配置或暂时不可用，请检查连接后重试。', 'Research is not configured or temporarily unavailable. Check connections and retry.'),
  };
  const { code, error } = failure.data;
  return new ResearchError(
    (isPlanFailure(code) && failure.message) || researchMessage(code, error, failure.status) ||
      fallback[failure.status] ||
      (failure.status
        ? ui(`研究请求失败（HTTP ${failure.status}）`, `Research request failed (HTTP ${failure.status})`)
        : failure.message),
    failure.requestId,
  );
}

export async function fetchResearchCapabilities(
  signal?: AbortSignal,
): Promise<ResearchCapabilities> {
  return apiJSON<ResearchCapabilities>(`/api/research/capabilities?lang=${getLang()}`, { signal }).catch((failure) => {
    throw researchError(failure);
  });
}

export async function runResearch(
  body: { question: string; symbol?: string; watchlist?: string[]; provider?: ResearchProvider; chartContext?: ChartContext },
  onEvent: (event: ResearchEvent) => void,
  signal: AbortSignal,
): Promise<void> {
  return metered(signal, async () => {
    await apiStream(`/api/research/run`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(withProvider(body, body.provider ?? 'server')),
      signal,
    }, (payload) => {
      let event: ResearchEvent;
      try {
        event = JSON.parse(payload);
      } catch {
        throw new Error(ui("研究内容传输不完整，请重新运行。", "The research content arrived incomplete. Run it again."));
      }
      if (event.needCredits && event.code === 'INSUFFICIENT_CREDITS')
        throw new NeedCreditsError(0, 0, event.balanceUnits, event.needUnits);
      if (event.error) throw new ResearchError(researchMessage(event.code, event.error), event.requestId);
      onEvent(event);
    }, { connectTimeoutMs: STREAM_CONNECT_MS, failure: (error) => researchError(highModelFailure(error, body.provider)) });
  });
}

export function loadResearchHistory(): SavedResearch[] {
  try {
    const parsed = readJSON(KEYS.researchHistory, []);
    if (!Array.isArray(parsed)) return [];
    return parsed
      .filter((item): item is SavedResearch =>
        Boolean(
          item &&
            typeof item.id === "string" &&
            typeof item.question === "string" &&
            typeof item.answer === "string" &&
            typeof item.createdAt === "string" &&
            Array.isArray(item.sources),
        ),
      )
      .slice(0, 20)
      .map((item) => ({
        ...item,
        chart: parseAnalysisChart(item.chart) || undefined,
      }));
  } catch {
    return [];
  }
}

export function storeResearchHistory(history: SavedResearch[]): boolean {
  return writeJSON(KEYS.researchHistory, history.slice(0, 20));
}
