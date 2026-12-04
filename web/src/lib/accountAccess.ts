import { useSyncExternalStore } from "react";
import { ui } from "../i18n";

let access = { authenticated: false, preview: false };
const listeners = new Set<() => void>();

export function setAccountAccess(authenticated: boolean, preview = false) {
  const next = {
    authenticated,
    preview: import.meta.env.DEV && preview && !authenticated,
  };
  if (
    next.authenticated === access.authenticated &&
    next.preview === access.preview
  )
    return;
  access = next;
  listeners.forEach((listener) => listener());
}

export function accountAccess() {
  return access;
}

export function useAccountAccess() {
  return useSyncExternalStore((listener) => {
    listeners.add(listener);
    return () => listeners.delete(listener);
  }, accountAccess);
}

export class LoginRequiredError extends Error {
  constructor() {
    super(ui("请先登录账户。", "Sign in to your account first."));
    this.name = "LoginRequiredError";
  }
}

export function requireAccount(allowPreview = false, next?: string): boolean {
  if (access.authenticated || (allowPreview && access.preview)) return true;
  window.dispatchEvent(new CustomEvent("kairo:sign-in-required", { detail: { next } }));
  return false;
}

export function publicAPI(path: string, method = "GET"): boolean {
  const pathname = path.split("?")[0];
  return (
    ((method === "GET" || method === "HEAD") &&
      [
        "/api/config",
        "/api/bars",
        "/api/news",
        "/api/news/stream",
        "/api/disclosures",
        "/api/agent-watch",
        "/api/picks",
        "/api/quotes",
        "/api/hot",
        "/api/watch-picks",
        "/api/spark",
        "/api/market-heatmap",
        "/api/calendar",
        "/api/cot",
        "/api/macro",
        "/api/filings",
        "/api/data-sources",
        "/api/form4",
        "/api/analyst",
        "/api/sentiment",
        "/api/price-action/structures",
      ].includes(pathname)) ||
    (method === "POST" && pathname === "/api/price-action/evaluate")
  );
}

export function previewAPI(path: string): boolean {
  return (
    access.preview &&
    /^\/api\/(?:chat|translate|research\/(?:run|capabilities)|ai-signals\/record|intraday-signals|llm-test|live)$/.test(
      path.split("?")[0],
    )
  );
}
