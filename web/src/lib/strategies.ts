import { ApiError, apiJSON } from "./apiOrigin";
import { unavailableFailure } from "./scan";
import { ui } from "../i18n";

export type SignalStatus = "pending" | "open" | "target" | "stop" | "exit" | "unresolved";
export type Visibility = "public" | "private";

export interface StrategySource {
  author?: string;
  license?: string;
  copyright?: string;
}

export interface Strategy {
  slug: string;
  name: string;
  status: "active" | "draft";
  visibility: Visibility;
  builtin: boolean;
  canEdit: boolean;
  source: StrategySource | null;
  timeframe: string;
  lastRunAt: string | null;
  lastBarAt: string | null;
  openCount?: number | null;
}

// The engine's `Describe` output (internal/strategy/describe.go), passed through; `ruleText` is the one place that reads it.
// A `series` rule binds a name used in the long and short expressions, so its direction is `both`.
export interface RiskRule {
  atr: string;
  stop_multiplier: number;
  reward_risk: number;
  enabled: boolean;
  relock_on_signal: boolean;
  fill: string;
  both_in_bar: string;
}

export interface Rule {
  direction: "long" | "short" | "both";
  kind: "series" | "entry" | "exit" | "risk";
  name?: string;
  expression?: string;
  risk?: RiskRule;
}

export interface Signal {
  symbol: string;
  direction: "long" | "short";
  signalAt: string | null;
  status: SignalStatus | (string & {});
  referencePrice: number | null;
  entryAt: string | null;
  entryPrice: number | null;
  stopPrice: number | null;
  targetPrice: number | null;
  exitAt: string | null;
  exitPrice: number | null;
  provisional: boolean;
}

export interface StrategyDetail extends Strategy {
  universeCount: number | null;
  rules: Rule[];
  signals: Signal[];
}

export interface StrategyList {
  strategies: Strategy[];
  canImport: boolean;
}

// `signedOut` is a 401 (an expired session): the page shows what a guest sees.
export type Fetched<T> = { kind: "ready"; data: T } | { kind: "unavailable" } | { kind: "notFound" } | { kind: "signedOut" };

export const unavailableLine = () => ui("策略库暂未开放", "The strategy library is not available yet");
const signedOut = (failure: unknown) => failure instanceof ApiError && failure.status === 401;

// Go always sends `source`; a part it does not know is an empty string.
export const hasLicenseNotice = (source: StrategySource | null | undefined): source is StrategySource =>
  !!(source && (source.license || source.copyright));

export const DASH = "—";

// A code the web does not know yet prints as itself.
const STATUS = new Map<string, () => string>([
  ["pending", () => ui("待成交", "Awaiting fill")],
  ["open", () => ui("持仓", "Open")],
  ["target", () => ui("止盈", "Target hit")],
  ["stop", () => ui("止损", "Stopped")],
  ["exit", () => ui("离场", "Exited")],
  ["unresolved", () => ui("未结", "Unresolved")],
]);
export const statusLabel = (status: string) => STATUS.get(status)?.() ?? status;
export const directionLabel = (direction: string) =>
  direction === "long" ? ui("多", "Long") : direction === "short" ? ui("空", "Short") : direction === "both" ? ui("共用", "Shared") : direction;
const KIND = new Map<string, () => string>([
  ["series", () => ui("定义", "Series")],
  ["entry", () => ui("入场", "Entry")],
  ["exit", () => ui("离场", "Exit")],
  ["risk", () => ui("风控", "Risk")],
]);
export const kindLabel = (kind: string) => KIND.get(kind)?.() ?? kind;

// 持仓 holds every signal still in play (a pending fill and an unresolved one included); 已结束 the three exits.
export type SignalFilter = "all" | "open" | "ended";
export const FILTERS: SignalFilter[] = ["all", "open", "ended"];
const ENDED = new Set(["target", "stop", "exit"]);
export const matchesFilter = (status: string, filter: SignalFilter) => filter === "all" || ENDED.has(status) === (filter === "ended");
export const parseFilter = (value: string | null): SignalFilter => (FILTERS.find((filter) => filter === value) ?? "all");

const num = (value: number) => String(value);

// One rule as text. Entry and exit rules are the engine's expression, as given; a series rule is `name = expression`;
// a risk rule is written from its `risk` fields.
export function ruleText(rule: Rule): string {
  if (rule.kind === "series") return `${rule.name ?? DASH} = ${rule.expression ?? ""}`;
  if (rule.kind !== "risk") return rule.expression ?? "";
  const risk = rule.risk;
  if (!risk) return DASH;
  if (risk.enabled === false) return ui("未启用", "Disabled");
  const sign = rule.direction === "long" ? "−" : "+";
  const parts = [
    ui(
      `止损 = 成交价 ${sign} ${num(risk.stop_multiplier)} × ATR（${risk.atr}），目标 = ${num(risk.reward_risk)} × 风险`,
      `Stop = fill ${sign} ${num(risk.stop_multiplier)} × ATR (${risk.atr}); target = ${num(risk.reward_risk)} × risk`,
    ),
    ui("成交当根生效", "Applies from the fill bar"),
    ...(risk.relock_on_signal ? [ui("同向再次出信号时重新锁定 ATR", "ATR is locked again on a repeat signal in the same direction")] : []),
    ...(risk.both_in_bar === "stop" ? [ui("同根同时触及按止损", "Both touched in one bar counts as the stop")] : risk.both_in_bar === "target" ? [ui("同根同时触及按目标", "Both touched in one bar counts as the target")] : []),
  ];
  return parts.join(ui("；", "; "));
}

const TIME = new Intl.DateTimeFormat("en-US", { timeZone: "America/New_York", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
// New York wall time as `MM-DD HH:mm`; a missing or unparsable time is `—`.
export function newYorkTime(iso: string | null | undefined): string {
  const date = iso ? new Date(iso) : null;
  if (!date || Number.isNaN(date.getTime())) return DASH;
  const part = Object.fromEntries(TIME.formatToParts(date).map(({ type, value }) => [type, value]));
  return `${part.month}-${part.day} ${part.hour}:${part.minute}`;
}

// Null stays `—`, never 0. Sub-dollar prices keep four decimals.
export const formatPrice = (value: number | null | undefined) => (value == null ? DASH : value.toFixed(Math.abs(value) < 1 ? 4 : 2));

// A pending signal has no fill: its reference is the signal close and every price on the row is an estimate.
export const isProvisional = (signal: Signal) => signal.status === "pending" || signal.provisional === true;
export const referencePrice = (signal: Signal) => (signal.status === "pending" ? signal.referencePrice : signal.entryPrice);

// Go encodes a nil slice as null.
export const normalizeList = (data: Partial<StrategyList>): StrategyList => ({ strategies: data.strategies ?? [], canImport: data.canImport === true });
export const normalizeDetail = (data: StrategyDetail): StrategyDetail => ({ ...data, rules: data.rules ?? [], signals: data.signals ?? [] });

// Both reads answer a 401 with the signed-out page and its Sign in button rather than sending the reader to /login.
export async function fetchStrategies(signal: AbortSignal): Promise<Fetched<StrategyList>> {
  try {
    const data = await apiJSON<StrategyList | { status: "unavailable" }>("/api/strategies", { signal }, { signIn: false });
    return "status" in data && data.status === "unavailable" ? { kind: "unavailable" } : { kind: "ready", data: normalizeList(data as StrategyList) };
  } catch (failure) {
    if (signedOut(failure)) return { kind: "signedOut" };
    if (unavailableFailure(failure)) return { kind: "unavailable" };
    throw failure;
  }
}

// On a detail route a 404 is a strategy the user may not see, not a missing feature.
export async function fetchStrategy(slug: string, signal: AbortSignal): Promise<Fetched<StrategyDetail>> {
  try {
    const data = await apiJSON<StrategyDetail | { status: "unavailable" }>(`/api/strategies/${encodeURIComponent(slug)}`, { signal }, { signIn: false });
    return data.status === "unavailable" ? { kind: "unavailable" } : { kind: "ready", data: normalizeDetail(data) };
  } catch (failure) {
    if (signedOut(failure)) return { kind: "signedOut" };
    if (unavailableFailure(failure, false)) return { kind: "unavailable" };
    if (failure instanceof ApiError && failure.status === 404) return { kind: "notFound" };
    throw failure;
  }
}

const json = (method: string, body: unknown): RequestInit => ({ method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });

export const patchStrategy = (slug: string, body: { visibility: Visibility } | { status: "active" }) =>
  apiJSON<Strategy>(`/api/strategies/${encodeURIComponent(slug)}`, json("PATCH", body));

export const IMPORT_MAX_BYTES = 64 * 1024;
// The server also caps the encoded request body, where JSON escapes count.
export const IMPORT_MAX_BODY_BYTES = 80 * 1024;
export const byteLength = (text: string) => new TextEncoder().encode(text).length;

export interface ImportBody {
  script: string;
  source: Record<"url" | "commit" | "path" | "author" | "license", string>;
}

// The server gives an import 95 s; the client waits a little longer so the server's own answer arrives.
export const importStrategy = (body: ImportBody) =>
  apiJSON<{ strategy: Strategy; rules: Rule[] }>("/api/strategies/import", json("POST", body), { timeoutMs: 100_000 });
