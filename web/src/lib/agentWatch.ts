import { ui } from "../i18n";
import { ApiError, apiJSON } from "./apiOrigin";
import { neutralLabel } from "./vendorNeutral";

// Shapes mirror internal/market/agent_watch.go (AgentRecord, agentHeader, agentDetail).
export interface AgentRecord {
  source: string;
  agent: string;
  symbol?: string;
  direction?: string;
  since?: string;
  pnl?: number;
  score?: number;
  text?: string;
  observedAt: string;
  id: string;
}

export interface AgentSourceHeader {
  source: string;
  label: string;
  enabled: boolean;
  snapshotId: string | null;
  observedAt: string | null;
  stale: boolean;
  code: string;
  message?: string;
  count: number;
}

export interface AgentSourceCard extends AgentSourceHeader {
  top: AgentRecord[];
}

export interface AgentSourceDetail extends AgentSourceHeader {
  nextRefreshAt: string | null;
  records: AgentRecord[];
}

export const ODDS_SOURCES = ["kalshi-fed", "polymarket-fed"];

// Stable source IDs from internal/market/agent_watch.go; the server only sends Chinese labels.
const SOURCE_LABELS: Record<string, () => string> = {
  "kalshi-fed": () => ui("联储决议预测", "Fed decision odds"),
  "kalshi-cpi": () => ui("CPI 环比预测", "CPI m/m odds"),
  "polymarket-fed": () => ui("利率路径预测", "Rate path odds"),
  "quiver-ai": () => ui("AI 策略组合", "AI strategy portfolios"),
  stocktwits: () => ui("社区热门标的", "Community trending"),
  ai4trade: () => ui("AI 交易排行", "AI trading leaderboard"),
};

// State codes from agentMessages / disclosureMessages on the server; an unknown code keeps the server text.
const STATE_MESSAGES: Record<string, () => string> = {
  SOURCE_DISABLED: () => ui("未启用。", "Not enabled."),
  SOURCE_TIMEOUT: () => ui("公开页面响应超时，请稍后再试。", "The public page timed out. Try again later."),
  SOURCE_ACCESS_REQUIRED: () => ui("公开页面限制访问，采集已暂停至少 6 小时。", "The public page restricts access. Collection is paused for at least 6 hours."),
  SOURCE_RATE_LIMITED: () => ui("来源限制请求频率，采集已暂停至少 1 小时。", "The source is rate limiting requests. Collection is paused for at least 1 hour."),
  SOURCE_SCHEMA_CHANGED: () => ui("公开页面结构已变化，暂时无法读取。", "The public page layout changed and cannot be read for now."),
  SOURCE_TOO_LARGE: () => ui("公开页面超过采集大小限制，暂时无法读取。", "The public page exceeds the collection size limit and cannot be read for now."),
  SOURCE_UNAVAILABLE: () => ui("暂时无法读取公开页面，请稍后再试。", "The public page cannot be read right now. Try again later."),
  SOURCE_COOLDOWN: () => ui("请稍后再试。", "Try again later."),
  SOURCE_BUSY: () => ui("数据正在更新，请稍后再试。", "Data is updating. Try again later."),
  CACHE_UNAVAILABLE: () => ui("数据暂时不可用，请稍后再试。", "Data is unavailable right now. Try again later."),
};

// Called at render time so a language switch relabels cards, odds and the drawer together.
export function localizeHeader<T extends AgentSourceHeader>(header: T): T {
  const label = Object.prototype.hasOwnProperty.call(SOURCE_LABELS, header.source) ? SOURCE_LABELS[header.source]() : header.label;
  const message = Object.prototype.hasOwnProperty.call(STATE_MESSAGES, header.code) ? STATE_MESSAGES[header.code]() : header.message;
  return {
    ...header,
    label: neutralLabel(label, ui("市场观察", "Market watch")),
    message: message && neutralLabel(message, ""),
  };
}

async function load<T>(path: string, signal: AbortSignal): Promise<T> {
  try {
    return await apiJSON<T>(path, { signal });
  } catch (failure) {
    if (failure instanceof ApiError && failure.status && !failure.data.error)
      throw new Error(ui("Agent 观察数据暂时不可用，请稍后重试。", "Agent Watch data is unavailable right now. Try again later."));
    throw failure;
  }
}

export const fetchAgentWatchIndex = (signal: AbortSignal) => load<{ sources: AgentSourceCard[] }>("/api/agent-watch", signal);

export const fetchAgentWatchSource = (source: string, signal: AbortSignal) =>
  load<AgentSourceDetail>(`/api/agent-watch?${new URLSearchParams({ source })}`, signal);

export interface OddsGroup {
  source: string;
  label: string;
  observedAt: string | null;
  title: string | null;
  rows: AgentRecord[];
}

// The nearest event of one prediction-market source: rows sharing the first row's symbol, at most 6.
export function oddsGroup(detail: AgentSourceDetail): OddsGroup | null {
  const priced = detail.records.filter((record) => typeof record.score === "number" && record.symbol);
  if (!priced.length) return null;
  const rows = priced.filter((record) => record.symbol === priced[0].symbol).slice(0, 6);
  const texts = new Set(rows.map((record) => record.text || ""));
  // Only a shared event text titles the group; the symbol is a source slug or ticker, not a reader-facing name.
  const title = texts.size === 1 && rows[0].text ? rows[0].text : null;
  return { source: detail.source, label: detail.label, observedAt: detail.observedAt, title, rows };
}

const LONG = new Set(["long", "buy", "pick"]);
const SHORT = new Set(["short", "sell"]);

export interface ConsensusRow {
  symbol: string;
  long: number;
  short: number;
  since: string | null;
  pnl: number | null;
}

// Long/short agent counts per symbol; prediction-market "yes" rows carry no side and are left out.
// The watchlist narrows the table only when it shares a symbol with the records, so a futures-only list never blanks it.
export function consensusRows(records: AgentRecord[], watchlist: string[]): { rows: ConsensusRow[]; filtered: boolean } {
  const listed = new Set(watchlist.map((symbol) => symbol.toUpperCase()));
  const filtered = records.some((record) => record.symbol && listed.has(record.symbol.toUpperCase()));
  const watched = filtered ? listed : new Set<string>();
  const bySymbol = new Map<string, { long: Set<string>; short: Set<string>; since: string | null; pnl: number | null }>();
  for (const record of records) {
    const side = record.direction?.toLowerCase() || "";
    const symbol = record.symbol?.toUpperCase();
    if (!symbol || (!LONG.has(side) && !SHORT.has(side))) continue;
    if (watched.size && !watched.has(symbol)) continue;
    const row = bySymbol.get(symbol) || { long: new Set<string>(), short: new Set<string>(), since: null, pnl: null };
    (LONG.has(side) ? row.long : row.short).add(`${record.source}:${record.agent}`);
    if (record.since && (!row.since || record.since < row.since)) row.since = record.since;
    if (typeof record.pnl === "number") row.pnl = (row.pnl ?? 0) + record.pnl;
    bySymbol.set(symbol, row);
  }
  const rows = [...bySymbol]
    .map(([symbol, row]) => ({ symbol, long: row.long.size, short: row.short.size, since: row.since, pnl: row.pnl }))
    .sort((a, b) => b.long + b.short - (a.long + a.short) || a.symbol.localeCompare(b.symbol));
  return { rows, filtered };
}

export const formatTime = (value: string | null) =>
  value ? new Date(value).toLocaleString(ui("zh-CN", "en-US"), { hour12: false }) : ui("尚未读取", "Not loaded yet");

export const formatDate = (value: string | null | undefined) => (value ? value.slice(0, 10) : "—");

export const formatNumber = (value: number | null | undefined, digits = 1, suffix = "") =>
  typeof value === "number" && Number.isFinite(value) ? `${value.toFixed(digits)}${suffix}` : "—";
