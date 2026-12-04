/// <reference types="vite/client" />
import {
  accountAccess,
  LoginRequiredError,
  previewAPI,
  publicAPI,
  requireAccount,
} from "./accountAccess";
import { languageTag, ui } from "../i18n";
import { localDateTime } from "./money";
import { errorMessage, unreachable } from "./errorCopy";
import { readSSE } from "./sse";
import { supabase } from "./supabase";
const configuredApiBase = (
  import.meta.env.VITE_API_BASE_URL ||
  import.meta.env.VITE_API_BASE ||
  ""
).trim();

function origin(): string {
  if (!configuredApiBase) return "";
  try {
    const url = new URL(configuredApiBase);
    const local = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
    if (
      (url.protocol !== "https:" &&
        !(import.meta.env.DEV && url.protocol === "http:" && local)) ||
      url.username ||
      url.password ||
      url.pathname !== "/" ||
      url.search ||
      url.hash
    )
      throw new Error("Invalid API origin");
    return url.origin;
  } catch {
    throw new Error(ui("API 地址配置无效。", "The API address is not valid."));
  }
}

export function apiURL(path: string): string {
  if (!/^\/api(?:\/|\?|$)/.test(path) || /[\\#\u0000-\u001f]/.test(path))
    throw new Error(ui("API 路径无效。", "Invalid API path."));
  const base = origin();
  const url = new URL(path, base || window.location.origin);
  if (
    url.origin !== (base || window.location.origin) ||
    (url.pathname !== "/api" && !url.pathname.startsWith("/api/"))
  )
    throw new Error(ui("API 路径无效。", "Invalid API path."));
  return `${base}${url.pathname}${url.search}`;
}

// auth-js refreshes an expired session inside getSession, so a tab that slept past the JWT never sends the stale one.
const accessToken = async () => (await supabase?.auth.getSession())?.data.session?.access_token;

// Requests that get a 401 together share one refresh; undefined when the session cannot be renewed.
let refreshing: Promise<string | undefined> | null = null;
function refreshedToken(): Promise<string | undefined> {
  refreshing ||= (async () => {
    try {
      return (await supabase?.auth.refreshSession())?.data.session?.access_token;
    } catch {
      return undefined;
    }
  })().finally(() => { refreshing = null; });
  return refreshing;
}

// Settles with `promise`, or rejects with the signal's reason (what fetch rejects with) as soon as it aborts; the
// SDK's shared refresh behind `promise` keeps running for its other callers.
function withAbort<T>(promise: Promise<T>, signal?: AbortSignal | null): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) return Promise.reject(signal.reason);
  return new Promise<T>((resolve, reject) => {
    const abort = () => reject(signal.reason);
    signal.addEventListener("abort", abort, { once: true });
    promise.then(resolve, reject).finally(() => signal.removeEventListener("abort", abort));
  });
}

export async function fetchWithAuth(
  path: string,
  init: RequestInit = {},
  authenticated = true,
): Promise<Response> {
  const url = apiURL(path);
  if (
    !accountAccess().authenticated &&
    !publicAPI(path, init.method || "GET") &&
    !previewAPI(path)
  ) {
    if (init.method && !["GET", "HEAD"].includes(init.method)) requireAccount();
    throw new LoginRequiredError();
  }
  const headers = new Headers(init.headers);
  let token: string | undefined;
  if (authenticated && accountAccess().authenticated) {
    token = await withAbort(accessToken(), init.signal);
    if (token) headers.set("Authorization", `Bearer ${token}`);
  } else headers.delete("Authorization");
  const send = () => {
    headers.set("Accept-Language", languageTag());
    return fetch(url, {
      ...init,
      headers,
      credentials: init.credentials || "omit",
      redirect: "error",
    });
  };
  const response = await send();
  if (response.status !== 401 || !token) return response;
  // One refresh, one retry: a 401 that survives it reaches apiFailure, and the shell signs this device out.
  const fresh = await withAbort(refreshedToken(), init.signal);
  if (!fresh || fresh === token) return response;
  headers.set("Authorization", `Bearer ${fresh}`);
  return send();
}

export class SnapshotPendingError extends Error {
  readonly retryAfterSeconds: number;

  constructor(retryAfterSeconds: number) {
    super(ui("数据准备中，请稍后查看。", "Data is being prepared. Check back shortly."));
    this.retryAfterSeconds = Math.max(1, Math.min(300, retryAfterSeconds || 60));
  }
}

export class NeedCreditsError extends Error {
  balance: number;
  need: number;
  balanceUnits?: number;
  needUnits?: number;
  constructor(balance: number, need: number, balanceUnits?: number, needUnits?: number) {
    super("Insufficient balance");
    this.balance = balance;
    this.need = need;
    this.balanceUnits = balanceUnits;
    this.needUnits = needUnits;
  }
}

// status 0 means no HTTP answer at all (network failure or timeout); `data` is the parsed JSON body, {} when there was none.
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status = 0,
    readonly data: Record<string, unknown> = {},
    readonly requestId?: string,
  ) {
    super(message);
    this.name = "ApiError";
  }

  get code(): string | undefined {
    return typeof this.data.code === "string" ? this.data.code : undefined;
  }
}

export class ApiTimeoutError extends ApiError {
  constructor() {
    super(unreachable());
    this.name = "ApiTimeoutError";
  }
}

async function responseData(response: Response): Promise<Record<string, unknown>> {
  try {
    const data: unknown = JSON.parse(await response.text());
    return data && typeof data === "object" && !Array.isArray(data) ? (data as Record<string, unknown>) : {};
  } catch {
    return {};
  }
}

const text = (value: unknown) => (typeof value === "string" ? value : "");

const PLAN_CODES = ["PLAN_REQUIRED", "PLAN_QUOTA_EXHAUSTED", "UPSTREAM_UNAVAILABLE"];
export const isPlanFailure = (code: unknown) => PLAN_CODES.includes(code as string);

// Advanced-plan failures share one copy for chat and research; PLAN_REQUIRED also asks the shell to open pricing at Max.
function planFailure(code: string, data: Record<string, unknown>): string {
  if (code === "PLAN_REQUIRED") {
    window.dispatchEvent(new CustomEvent("kairo:open-topup", { detail: { section: "max" } }));
    return ui("需要 Max 档位", "Max plan required");
  }
  if (code === "PLAN_QUOTA_EXHAUSTED") {
    const when = localDateTime(text(data.resetAt));
    return when
      ? ui(`今日 kairo-high 额度已用完，${when} 重置`, `Today's kairo-high allowance is used up; resets ${when}`)
      : ui("今日 kairo-high 额度已用完", "Today's kairo-high allowance is used up");
  }
  return ui("服务暂不可用，请稍后再试", "Service is temporarily unavailable. Please try again later.");
}

// Callers that know the request used the advanced option swap the neutral UPSTREAM_UNAVAILABLE copy for the advanced-option line.
export function highModelFailure(failure: Error, provider: string | undefined): Error {
  if (provider !== "kairo-high" || !(failure instanceof ApiError) || failure.data.code !== "UPSTREAM_UNAVAILABLE") return failure;
  return new ApiError(ui("kairo-high 暂时不可用，请稍后重试。", "kairo-high is temporarily unavailable. Please try again later."), failure.status, failure.data, failure.requestId);
}

// The one place a non-ok API response becomes an Error. A 401 also asks the shell to sign in
// (App shows the preview notice instead where there is no Supabase) unless `signIn` is false.
export async function apiFailure(response: Response, signIn = true): Promise<Error> {
  const data = await responseData(response);
  const { status } = response;
  const requestId = response.headers.get("X-Request-Id") || text(data.requestId) || undefined;
  if (status === 402 && (data.needCredits === true || data.code === "INSUFFICIENT_CREDITS"))
    return new NeedCreditsError(
      Number(data.balance ?? 0),
      Number(data.need ?? 1),
      typeof data.balanceUnits === "number" ? data.balanceUnits : undefined,
      typeof data.needUnits === "number" ? data.needUnits : undefined,
    );
  if (status === 503 && data.code === "SNAPSHOT_PENDING")
    return new SnapshotPendingError(Number(data.retryAfterSeconds) || 60);
  if (status === 429 && data.code === "FREE_DAILY_EXHAUSTED") {
    const when = localDateTime(text(data.resetAt));
    return new ApiError(
      when
        ? ui(`今日 Basic 额度已用完，${when} 后恢复`, `Today's Basic allowance is used up; resets at ${when}`)
        : ui("今日 Basic 额度已用完", "Today's Basic allowance is used up"),
      status, data, requestId,
    );
  }
  if ((status === 403 && data.code === "PLAN_REQUIRED") || (status === 429 && data.code === "PLAN_QUOTA_EXHAUSTED") || (status === 503 && data.code === "UPSTREAM_UNAVAILABLE"))
    return new ApiError(planFailure(data.code as string, data), status, data, requestId);
  if (status === 401) {
    if (signIn) window.dispatchEvent(new CustomEvent("kairo:sign-in-required", { detail: {} }));
    return new ApiError(ui("登录已失效，请重新登录后继续。", "Your session has expired. Sign in again to continue."), status, data, requestId);
  }
  return new ApiError(errorMessage(data.code, data.error, status), status, data, requestId);
}

// JSON request through the auth boundary: timeout (20 s), ok checked before parsing, non-JSON bodies tolerated
// (an HTML 502 never reaches JSON.parse), errors mapped by apiFailure. A caller abort stays the caller's AbortError.
export async function apiJSON<T = unknown>(
  path: string,
  init: RequestInit = {},
  { timeoutMs = 20000, authenticated = true, signIn = true }: { timeoutMs?: number; authenticated?: boolean; signIn?: boolean } = {},
): Promise<T> {
  const controller = new AbortController();
  const caller = init.signal;
  const forward = () => controller.abort(caller?.reason);
  if (caller?.aborted) forward();
  else caller?.addEventListener("abort", forward, { once: true });
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeoutMs);
  try {
    const response = await fetchWithAuth(path, { ...init, signal: controller.signal }, authenticated);
    if (!response.ok) throw await apiFailure(response, signIn);
    const body = await response.text();
    if (!body) return undefined as T;
    try {
      return JSON.parse(body) as T;
    } catch {
      throw new ApiError(unreachable(), response.status, {}, response.headers.get("X-Request-Id") || undefined);
    }
  } catch (failure) {
    if (caller?.aborted) throw failure;
    if (timedOut) throw new ApiTimeoutError();
    if (failure instanceof TypeError) throw new ApiError(unreachable());
    throw failure;
  } finally {
    clearTimeout(timer);
    caller?.removeEventListener("abort", forward);
  }
}

// Server-sent events through the auth boundary: a connect timeout cleared once headers arrive (the server sends its first
// frame right after them), a non-ok answer mapped by apiFailure and then `failure`, frames read by readSSE with its idle
// timeout. A caller abort stays the caller's AbortError; a network failure before headers is the unreachable ApiError.
export async function apiStream(
  path: string,
  init: RequestInit,
  onEvent: (payload: string, event?: string) => void,
  { connectTimeoutMs = 20000, idleMs, failure = (error: Error): unknown => error }: { connectTimeoutMs?: number; idleMs?: number; failure?: (error: Error) => unknown } = {},
): Promise<void> {
  const controller = new AbortController();
  const caller = init.signal ?? undefined;
  const forward = () => controller.abort(caller?.reason);
  if (caller?.aborted) forward();
  else caller?.addEventListener("abort", forward, { once: true });
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, connectTimeoutMs);
  try {
    let response: Response;
    try {
      response = await fetchWithAuth(path, { ...init, signal: controller.signal });
    } catch (error) {
      if (caller?.aborted) throw error;
      if (timedOut) throw failure(new ApiTimeoutError());
      if (error instanceof TypeError) throw failure(new ApiError(unreachable()));
      throw error;
    } finally {
      clearTimeout(timer);
    }
    if (!response.ok) throw failure(await apiFailure(response));
    await readSSE(response, onEvent, { signal: caller, ...(idleMs ? { idleMs } : {}) });
  } finally {
    clearTimeout(timer);
    caller?.removeEventListener("abort", forward);
  }
}
