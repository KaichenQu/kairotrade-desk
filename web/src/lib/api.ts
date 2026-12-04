import { ApiError, NeedCreditsError, SnapshotPendingError, apiStream, highModelFailure, apiJSON, apiURL } from "./apiOrigin";
import { errorMessage } from "./errorCopy";
import { getLang, ui } from "../i18n";
import { normalizeIntradaySignals, type IntradaySignalsResponse } from "./intradaySignals";
import { privateStorageKey } from "./privateStorage";
import { KEYS, dropLegacy, physicalKey, storageArea } from "./storage";
import { LoginRequiredError, accountAccess, requireAccount } from "./accountAccess";
import { getResearchProvider, setResearchProvider, type ResearchProvider } from './localModel';
/// <reference types="vite/client" />

export { NeedCreditsError, SnapshotPendingError };

// A metered call, however it ends, tells the credits badge to refresh, unless the account changed meanwhile;
// an aborted call is still settling on the server, so the badge refreshes once more after it.
export async function metered<T>(signal: AbortSignal | undefined, run: () => Promise<T>): Promise<T> {
  const owner = privateStorageKey('kairo-usage');
  try {
    return await run();
  } finally {
    if (privateStorageKey('kairo-usage') === owner)
      window.dispatchEvent(new CustomEvent('kairo-usage-change', { detail: { settling: Boolean(signal?.aborted) } }));
  }
}

export async function fetchBars(
  symbol: string,
  exchange: string,
  interval: string,
  nBars: number,
  signal?: AbortSignal,
) {
  const u = new URLSearchParams({
    symbol,
    exchange,
    interval,
    nBars: String(nBars),
  });
  return apiJSON<{
    bars: {
      time: string;
      open: number;
      high: number;
      low: number;
      close: number;
      volume: number;
    }[];
    source?: string;
    delayed?: boolean;
    asOf?: string;
    fetchedAt?: string;
    stale?: boolean;
    partial?: boolean;
    /** Set when the server queued a fresher snapshot behind these bars. */
    retryAfterSeconds?: number;
  }>(`/api/bars?${u}`, { signal }, { signIn: accountAccess().authenticated }); // An anonymous 401 is the chart's sign-in line, not a redirect.
}

// A bare US code's listing exchange (KO → NYSE) from the signed-in /api/listing; null when unknown, failing or slower
// than 3 s, so the desk opens the US auto market instead of waiting.
export async function fetchListingExchange(symbol: string): Promise<string | null> {
  try {
    const { exchange } = await apiJSON<{ exchange: string | null }>(`/api/listing?${new URLSearchParams({ symbol })}`, {}, { timeoutMs: 3000, signIn: false });
    return exchange;
  } catch {
    return null;
  }
}

// Reconnect delays for the live streams (chart, ticker tape, news).
export const LIVE_BACKOFF = [1000, 2000, 5000, 15000, 30000];

// EventSource cannot send headers, so the stream is opened with a single-use 30 s ticket from POST /api/live/ticket,
// fetched fresh on every connect. The dev preview has no session and the local server serves /api/live without one.
export async function createLiveEventSource(
  symbol: string,
  exchange: string,
  interval: string,
): Promise<EventSource> {
  if (!requireAccount(true)) throw new LoginRequiredError();
  const u = new URLSearchParams({ symbol, exchange, interval, lang: getLang() });
  if (!accountAccess().preview) {
    const { ticket } = await apiJSON<{ ticket: string }>(`/api/live/ticket`, { method: "POST" });
    u.set("ticket", ticket);
  }
  return new EventSource(apiURL(`/api/live?${u}`));
}

export async function fetchNews(signal?: AbortSignal) {
  return apiJSON<{
    articles: {
      id?: string;
      title: string;
      description?: string;
      url: string;
      image_url?: string;
      published_at?: string;
      sources?: string[];
      original_title?: string;
      original_description?: string;
      translation_status?: "translated" | "pending" | "unavailable";
      tickers?: string[];
    }[];
    translationStatus?: "translated" | "pending" | "unavailable";
    translationMessage?: string;
    translationReason?: string;
    retryAfterMs?: number;
    stale?: boolean;
    fetchedAt?: string;
  }>(`/api/news`, { signal });
}

export class SignalLimitError extends Error {
  constructor() {
    super("Signal history limit reached");
    this.name = "SignalLimitError";
  }
}

export async function recordAiSignal(body: object) {
  try {
    return await apiJSON(`/api/ai-signals/record`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } catch (failure) {
    if (failure instanceof ApiError && failure.status === 429) throw new SignalLimitError();
    throw failure;
  }
}

export async function fetchIntradaySignals(
  symbol: string,
  exchange: string,
  day: string,
  signal?: AbortSignal,
): Promise<IntradaySignalsResponse> {
  const u = new URLSearchParams({ symbol, exchange, day });
  return metered(signal, async () => {
    const data = await apiJSON<IntradaySignalsResponse>(`/api/intraday-signals?${u}`, { signal }, { timeoutMs: 180000 });
    return { ...data, signals: normalizeIntradaySignals(data.signals) };
  });
}

export async function translate(text: string, target: string) {
  return apiJSON<{ text: string }>(`/api/translate`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text, target, lang: getLang() }),
  }, { timeoutMs: 60000 });
}

export interface Pick {
  date: string;
  symbol: string;
  exchange?: string;
  sector: string;
  last?: number;
  change_pct?: number;
  entry_record: number;
  stop?: number;
  target?: number;
  conviction?: number;
  vqm?: string;
  action?: string;
  thesis?: string;
}

export async function loadPicks(): Promise<{
  picks: Pick[];
  file: string | null;
  date?: string;
}> {
  return apiJSON(`/api/picks`);
}

export interface JournalEntry {
  id: string;
  symbol: string;
  entry_type: string;
  note: string;
  created_at: string;
}

export async function fetchJournal(limit = 50, offset = 0): Promise<{ entries: JournalEntry[]; hasMore: boolean }> {
  const d = await apiJSON<{ entries?: JournalEntry[]; has_more?: boolean }>(`/api/journal?limit=${limit}&offset=${offset}`);
  return { entries: d?.entries || [], hasMore: d?.has_more === true };
}

export async function createJournalEntry(body: {
  symbol: string;
  entry_type: string;
  note: string;
}): Promise<JournalEntry> {
  const d = await apiJSON<{ entry?: JournalEntry }>(`/api/journal`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!d?.entry) throw new ApiError(ui("服务返回了无法识别的内容。", "The service returned an unreadable response."));
  return d.entry;
}

const ignoreGone = (request: Promise<unknown>) =>
  request.then(() => undefined, (failure) => {
    if (!(failure instanceof ApiError && failure.status === 404)) throw failure;
  });

// A 404 means the row is already gone.
export async function deleteJournalEntry(id: string): Promise<void> {
  await ignoreGone(apiJSON(`/api/journal/${id}`, { method: "DELETE" }));
}

export interface Quote {
  // Resolved by the server (NASDAQ, NYSE, AMEX, SSE, SZSE); null when it could not be mapped.
  exchange?: string | null;
  price: number;
  prevClose: number;
  changePct: number;
  asOf?: string;
  fetchedAt?: string;
  stale?: boolean;
}

export interface QuoteSnapshot {
  quotes: Record<string, Quote>;
  pending?: string[];
  retryAfterSeconds?: number;
}

export async function fetchQuoteSnapshot(symbols: string[]): Promise<QuoteSnapshot> {
  const u = new URLSearchParams({ symbols: symbols.join(",") });
  return apiJSON<QuoteSnapshot>(`/api/quotes?${u}`);
}

// Yahoo's spark endpoint (proxied by /api/spark) returns a flat map keyed by
// the Yahoo ticker it was queried with — NOT the nested `{ spark: { result: [...] } }`
// shape some Yahoo docs describe. Verified against the live endpoint directly.
export interface SparkSeries {
  timestamp: number[];
  close: (number | null)[];
  interval?: string;
  previousClose?: number;
  stale?: boolean;
}
export type SparkPoint = { i: number; v: number };

export interface SparkSnapshot {
  [symbol: string]: SparkSeries | { pending?: string[]; retryAfterSeconds?: number; fetchedAt?: string; stale?: boolean } | undefined;
  _snapshot?: { pending?: string[]; retryAfterSeconds?: number; fetchedAt?: string; stale?: boolean };
}

export async function fetchSparkSnapshot(symbols: string[], range = "1mo"): Promise<SparkSnapshot> {
  const u = new URLSearchParams({ symbols: symbols.join(","), range });
  return apiJSON<SparkSnapshot>(`/api/spark?${u}`);
}

// ─── Trade notes (multi-source import: web form, .md/.csv upload, freetext) ─
export interface TradeNote {
  id: string;
  symbol_base: string;
  symbol_raw: string;
  note_date: string | null;
  direction: "long" | "short" | "neutral";
  entry_price: number | null;
  stop_loss: number | null;
  take_profit: number | null;
  risk_reward: number | null;
  outcome: "win" | "loss" | "breakeven" | "open" | "unknown";
  confidence: number | null;
  analysis_type: string | null;
  source: "obsidian_sync" | "web_form" | "md_upload" | "csv" | "freetext";
  created_at: string;
}

export interface ImportNotesResult {
  imported: {
    id: string;
    symbol: string;
    date: string | null;
    r2_key?: string;
  }[];
  skipped: { reason: string; body_hash: string }[];
  errors: { input: string; message: string }[];
  charged: number;
}

// The server always returns the structured {imported,skipped,errors,charged}
// body — even on 400 when nothing was imported — so only throw when the
// response has no `imported` array (a hard error like an unauth/validation
// failure that never reached the import loop).
export async function importNotes(body: object): Promise<ImportNotesResult> {
  return metered(undefined, async () => {
    try {
      return await apiJSON<ImportNotesResult>(`/api/notes/import`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      }, { timeoutMs: 60000 });
    } catch (failure) {
      if (failure instanceof ApiError && Array.isArray(failure.data.imported)) return failure.data as unknown as ImportNotesResult;
      throw failure;
    }
  });
}

export async function fetchTradeNotes(
  symbol?: string,
  limit = 50,
  offset = 0,
): Promise<{ notes: TradeNote[]; hasMore: boolean }> {
  const u = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  if (symbol) u.set("symbol", symbol);
  const d = await apiJSON<{ notes?: TradeNote[]; has_more?: boolean }>(`/api/notes?${u}`);
  return { notes: d?.notes || [], hasMore: d?.has_more === true };
}

// A 404 means the row is already gone.
export async function deleteTradeNote(id: string): Promise<void> {
  await ignoreGone(apiJSON(`/api/notes/${id}`, { method: "DELETE" }));
}

export interface CreditsInfo {
  balance: number | null;
  balanceUnits?: number;
  reservedUnits?: number;
  currency?: "CNY";
  unitsPerYuan?: number;
  freeModelRemaining: number;
  freeQuestionsRemaining?: number;
  dailyFreeQuestionsLimit?: number;
  freeResetAt?: string;
  welcomeQuestionsRemaining?: number;
  welcomeQuestionsLimit?: number;
  plan?: Plan;
  planExpiresAt?: string | null;
  planFlashRemaining?: number;
  planFlashLimit?: number;
  planStrongRemaining?: number;
  planStrongLimit?: number;
  enabled: boolean;
}

export type Plan = "free" | "pro" | "max";

export interface RedeemResult {
  kind: "kits_10" | "kits_100" | "pro_month" | "max_month";
  plan?: Plan;
  planExpiresAt?: string | null;
  kitsAdded?: number;
  credits: CreditsInfo;
}

export async function redeemCode(code: string): Promise<RedeemResult> {
  return apiJSON<RedeemResult>(`/api/redeem`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ code, lang: getLang() }),
  });
}

export async function fetchCredits(): Promise<CreditsInfo> {
  return apiJSON<CreditsInfo>(`/api/credits`);
}

export interface Pack {
  id: string;
  label: string;
  amount: number;
  currency: string;
  pips: number;
}

export type PaymentMethod = "card" | "wechat_pay" | "alipay";

export interface PlanOffer {
  id: "pro" | "max";
  priceCny: number;
  period: "month";
  dailyFlash: number;
  dailyStrong?: number;
}

export interface BillingOptions {
  packs: Pack[];
  afdianUrl?: string;
  basic?: { id: "free"; priceCny: number; dailyFlash: number };
  plans?: PlanOffer[];
  payments?: { configured: boolean; methods: PaymentMethod[]; adaptivePricing: boolean };
  pricing?: {
    currency: "CNY";
    markup: number;
    unit: string;
    peak: { cacheHit: number; cacheMiss: number; output: number };
    offPeak: { cacheHit: number; cacheMiss: number; output: number };
  };
}

export async function fetchBillingOptions(): Promise<BillingOptions> {
  return apiJSON<BillingOptions>(`/api/packs`);
}

export async function createCheckoutSession(packId: string, paymentMethod?: PaymentMethod): Promise<string> {
  return (await apiJSON<{ url: string }>(`/api/checkout`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ pack: packId, ...(paymentMethod ? { paymentMethod } : {}) }),
  })).url;
}

// ─── Bring-your-own LLM provider ───────────────────────────────────────────
// Stored only in the current user session; the server never persists it. Active only when
// all three fields are non-empty — a partial config is treated as unset. Every read and write also drops the
// legacy unscoped localStorage copy.
export interface LlmSettings {
  baseUrl: string;
  apiKey: string;
  model: string;
}

export function loadLlmSettings(): LlmSettings {
  try {
    dropLegacy(KEYS.llmCustom);
    const raw = storageArea(KEYS.llmCustom.area).getItem(physicalKey(KEYS.llmCustom));
    if (!raw) return { baseUrl: "", apiKey: "", model: "" };
    const d = JSON.parse(raw);
    return {
      baseUrl: d.baseUrl || "",
      apiKey: d.apiKey || "",
      model: d.model || "",
    };
  } catch {
    return { baseUrl: "", apiKey: "", model: "" };
  }
}

export function saveLlmSettings(s: LlmSettings): void {
  // Raw Storage calls keep the throwing behaviour this function always had.
  dropLegacy(KEYS.llmCustom);
  if (s.baseUrl && s.apiKey && s.model) {
    storageArea(KEYS.llmCustom.area).setItem(physicalKey(KEYS.llmCustom), JSON.stringify(s));
    setResearchProvider('byok');
  } else {
    storageArea(KEYS.llmCustom.area).removeItem(physicalKey(KEYS.llmCustom));
    setResearchProvider('server');
  }
}

export function isCustomLlmActive(): boolean {
  const s = loadLlmSettings();
  return getResearchProvider() === 'byok' && Boolean(s.baseUrl && s.apiKey && s.model);
}

export async function testLlmConnection(
  settings: LlmSettings,
): Promise<{ ok: boolean; model?: string; error?: string }> {
  try {
    return await apiJSON<{ ok: boolean; model?: string; error?: string }>(`/api/llm-test`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(settings),
    }, { timeoutMs: 60000 });
  } catch (failure) {
    if (!(failure instanceof ApiError)) throw failure;
    return typeof failure.data.ok === "boolean"
      ? (failure.data as { ok: boolean; model?: string; error?: string })
      : { ok: false, error: failure.message };
  }
}

// Request-body rules for the chosen model source, shared by chat and research: byok carries a complete `llm`, server omits `provider`.
export function withProvider<T extends object>(body: T, provider: ResearchProvider) {
  const llm = provider === 'byok' ? loadLlmSettings() : null;
  if (llm && (!llm.baseUrl || !llm.apiKey || !llm.model)) throw new Error(ui('请先在设置中填写完整的自带 API 配置。', 'Fill in the full bring-your-own API settings first.'));
  return { ...body, lang: getLang(), ...(provider === 'server' ? {} : { provider, ...(llm ? { llm } : {}) }) };
}

// Chat and research model streams send headers with their first frame, which can wait on the model; the server
// caps those calls at 120 s, so the client connect bound sits just above it.
export const STREAM_CONNECT_MS = 125_000;

export async function streamChatAPI(
  body: object,
  onText: (t: string) => void,
  signal?: AbortSignal,
  onThinking?: (t: string) => void,
  onChart?: (chart: unknown) => void,
): Promise<void> {
  return metered(signal, async () => {
    const provider = getResearchProvider();
    await apiStream(`/api/chat`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(withProvider(body, provider)),
      signal,
    }, (payload) => {
      let obj: {
        error?: string;
        thinking?: string;
        text?: string;
        chart?: unknown;
        needCredits?: boolean;
        code?: string;
        requestId?: string;
        balanceUnits?: number;
        needUnits?: number;
      };
      try {
        obj = JSON.parse(payload);
      } catch {
        return;
      }
      if (obj.needCredits && obj.code === 'INSUFFICIENT_CREDITS')
        throw new NeedCreditsError(0, 0, obj.balanceUnits, obj.needUnits);
      if (obj.error) throw new ApiError(errorMessage(obj.code, obj.error, 0), 200, obj, obj.requestId);
      if (obj.thinking && onThinking) onThinking(obj.thinking);
      if (obj.chart && onChart) onChart(obj.chart);
      if (obj.text) onText(obj.text);
    }, { connectTimeoutMs: STREAM_CONNECT_MS, failure: (error) => highModelFailure(error, provider) });
  });
}

export type SentimentBias = "bullish" | "bearish" | "neutral" | "mixed";
// zh is the collector's Simplified Chinese translation; absent counts stay absent rather than 0.
// gist, tone and offTopic (not mainly about the symbol; hidden) come from the server's analysis and may be absent on any post.
export interface SentimentPost { url: string; author: string; text: string; at?: string; zh?: string; likes?: number; reposts?: number; views?: number; gist?: string; tone?: SentimentTone; offTopic?: boolean }
export type SentimentTone = "bullish" | "bearish" | "neutral";
export interface SentimentPoint { tone: SentimentTone; text: string }
// summary only on digests stored before points existed.
export interface SentimentItem { symbol: string; bias: SentimentBias; summary?: string; points?: SentimentPoint[]; themes: string[]; posts: SentimentPost[] }
export interface SentimentDigest { generatedAt?: string; items: SentimentItem[] }

// Public snapshot; signed-in missing-symbol reads join the next shared scan.
export async function fetchSentiment(signal?: AbortSignal, symbol?: string): Promise<SentimentDigest> {
  return apiJSON(`/api/sentiment${symbol ? `?symbols=${encodeURIComponent(symbol)}` : ""}`, { signal }, { signIn: false });
}
