import "./index.css";
import { Capacitor } from "@capacitor/core";
import { StrictMode, useLayoutEffect } from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import AppErrorBoundary from "./components/AppErrorBoundary";
import * as authentication from "./lib/supabase";
import { ui } from "./i18n";
import { setupWebApp } from "./lib/webApp";
import { configureMotionKit, mountMotionKit } from "./lib/motionKit";

document.documentElement.dataset.platform = Capacitor.getPlatform();
setupWebApp(Capacitor.isNativePlatform());
configureMotionKit();

const connectionReturn = new URLSearchParams(window.location.search);
if (window.location.pathname === "/connections" &&
    connectionReturn.size === 2 && connectionReturn.get("provider") === "snaptrade" &&
    ["verified", "pending", "cancelled", "error"].includes(connectionReturn.get("connection") || "")) {
  if (typeof BroadcastChannel === "function") {
    const channel = new BroadcastChannel("kairo-snaptrade-auth");
    channel.postMessage({ result: connectionReturn.get("connection") });
    window.setTimeout(() => channel.close(), 1000);
  }
  if (window.opener) {
    window.opener.postMessage({ type: "kairo:snaptrade-return", result: connectionReturn.get("connection") }, window.location.origin);
  }
  if (sessionStorage.getItem("kairo-snaptrade-popup") === "1") {
    sessionStorage.removeItem("kairo-snaptrade-popup");
    window.close();
  }
}

// A deploy removes old hashed chunks; reload once per release to pick up the new ones.
window.addEventListener("vite:preloadError", (event) => {
  const key = `kairo-chunk-reload-${__APP_SHA__}`;
  try {
    if (sessionStorage.getItem(key)) return;
    sessionStorage.setItem(key, "1");
  } catch {
    return;
  }
  event.preventDefault();
  window.location.reload();
});

function MotionKitMount({ host }: { host: HTMLElement }) {
  useLayoutEffect(() => mountMotionKit(host), [host]);
  return null;
}

async function start() {
  const host = document.getElementById("root")!;
  const status = document.createElement("div");
  // Same look and 300 ms reveal as the StateLine loading line; React is not mounted yet.
  status.className = "ui-state-line ui-state-loading";
  status.setAttribute("role", "status");
  status.textContent = ui(
    "正在加载登录配置…",
    "Loading sign-in configuration…",
  );
  host.replaceChildren(status);
  if (typeof authentication.initializeSupabase === "function")
    await authentication.initializeSupabase();
  createRoot(host).render(
    <StrictMode>
      <MotionKitMount host={host} />
      <AppErrorBoundary>
        <App />
      </AppErrorBoundary>
    </StrictMode>,
  );
}
void start();
