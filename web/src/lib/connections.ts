import { apiJSON } from "./apiOrigin";
import { ui } from "../i18n";
/// <reference types="vite/client" />
export type ConnectionProvider = "snaptrade" | "plaid";
export interface ProviderInfo {
  id: ConnectionProvider;
  name: string;
  configured: boolean;
  mode: string;
  status: string;
  brokers: string[];
}
export interface BrokerStatus {
  id: string;
  name?: string;
  status: string;
  connectionCount?: number;
}
export interface ProviderStatus {
  provider: string;
  configured: boolean;
  status: string;
  checkedAt?: string;
  brokers: BrokerStatus[];
  manageUrl?: string;
}
export interface McpStatus {
  broker: string;
  configured?: boolean;
  detail?: string;
  status: string;
  tools?: string[];
  discoveredTools?: string[];
  toolCount?: number;
  checkedAt?: string;
  authorizationUrl?: string;
  expiresAt?: string;
  mode?: string;
}
export interface ConnectionStart {
  provider: string;
  broker: string;
  attemptId: string;
  authorizationUrl?: string;
  linkToken?: string;
  redirectSupported?: boolean;
  expiresAt?: string;
}

function request<T>(path: string, body?: object, signal?: AbortSignal): Promise<T> {
  return apiJSON<T>(`/api/connections${path}`, {
    method: body ? "POST" : "GET",
    credentials: "include",
    signal,
    headers: body ? { "Content-Type": "application/json" } : {},
    ...(body ? { body: JSON.stringify(body) } : {}),
  }, { timeoutMs: 35000 });
}
export const fetchConnectionProviders = (signal?: AbortSignal) =>
  request<{ providers: ProviderInfo[]; storage: string }>(
    "/providers",
    undefined,
    signal,
  );
export const fetchProviderStatus = (
  provider: ConnectionProvider,
  signal?: AbortSignal,
) => request<ProviderStatus>(`/${provider}/status`, undefined, signal);
export const startProviderConnection = (
  provider: ConnectionProvider,
  broker: string,
) => request<ConnectionStart>(`/${provider}/start`, { broker });
export const cancelPlaidConnection = (broker: string, attemptId: string) =>
  request<ProviderStatus>("/plaid/cancel", { broker, attemptId });
export const resumePlaidConnection = (broker: string, attemptId: string) =>
  request<{ linkToken: string }>("/plaid/resume", { broker, attemptId });
export const completePlaidConnection = (
  broker: string,
  publicToken: string,
  attemptId: string,
) =>
  request<ProviderStatus>("/plaid/complete", {
    broker,
    publicToken,
    attemptId,
  });
export const disconnectProvider = (provider: ConnectionProvider) =>
  request<ProviderStatus>(`/${provider}/disconnect`, {});
export const fetchMcpStatus = (broker: string, signal?: AbortSignal) =>
  request<McpStatus>(`/mcp/${broker}/status`, undefined, signal);
export const startMcpConnection = (broker: string) =>
  request<McpStatus>(`/mcp/${broker}/start`, {});
export const disconnectMcp = (broker: string) =>
  request<McpStatus>(`/mcp/${broker}/disconnect`, {});

interface PlaidHandler {
  open(): void;
  destroy(): void;
}
interface PlaidLibrary {
  create(options: {
    token: string;
    receivedRedirectUri?: string;
    onSuccess: (publicToken: string) => void;
    onExit: (error: { display_message?: string } | null) => void;
  }): PlaidHandler;
}
declare global {
  interface Window {
    Plaid?: PlaidLibrary;
  }
}
let plaidLoading: Promise<PlaidLibrary> | null = null;
export function loadPlaidLink(): Promise<PlaidLibrary> {
  if (window.Plaid) return Promise.resolve(window.Plaid);
  if (plaidLoading) return plaidLoading;
  plaidLoading = new Promise((resolve, reject) => {
    const script = document.createElement("script");
    const timeout = window.setTimeout(() => {
      script.remove();
      plaidLoading = null;
      reject(new Error(ui("授权窗口加载超时，请重试。", "The authorization window timed out. Try again.")));
    }, 15000);
    script.src = "https://cdn.plaid.com/link/v2/stable/link-initialize.js";
    script.async = true;
    script.onload = () => {
      clearTimeout(timeout);
      if (window.Plaid) resolve(window.Plaid);
      else {
        plaidLoading = null;
        reject(new Error(ui("授权窗口未就绪。", "The authorization window is not ready.")));
      }
    };
    script.onerror = () => {
      clearTimeout(timeout);
      script.remove();
      plaidLoading = null;
      reject(new Error(ui("无法加载授权窗口，请检查网络。", "Could not load the authorization window. Check the network.")));
    };
    document.head.appendChild(script);
  });
  return plaidLoading;
}
