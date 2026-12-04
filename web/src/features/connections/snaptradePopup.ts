import { KEYS, physicalKey } from "../../lib/storage";

export type SnaptradeResult = "verified" | "pending" | "cancelled" | "error";
const RESULTS = ["verified", "pending", "cancelled", "error"];

// Sends the already-open popup to SnapTrade and watches for its return: a BroadcastChannel or postMessage from the
// callback page, or the popup reaching /connections on this origin. `settle` and `refresh` also run when the popup is
// closed by hand; after a result the next poll sees the closed popup and runs them once more (as before the split).
// The watch gives up after 10 minutes.
export function watchSnaptradePopup(popup: Window, href: string, { settle, refresh, result }: {
  settle: () => void;
  refresh: () => void;
  result: (value: SnaptradeResult) => void;
}): void {
  popup.sessionStorage.setItem(physicalKey(KEYS.snaptradePopup), "1");
  const channel = typeof BroadcastChannel === "function" ? new BroadcastChannel("kairo-snaptrade-auth") : null;
  const handleResult = (value: string) => {
    if (!RESULTS.includes(value)) return;
    channel?.close();
    popup.close();
    settle();
    refresh();
    result(value as SnaptradeResult);
  };
  if (channel) channel.onmessage = (event) => handleResult(event.data?.result);
  const onReturn = (event: MessageEvent) => {
    if (event.origin !== window.location.origin || event.source !== popup ||
        event.data?.type !== "kairo:snaptrade-return") return;
    window.removeEventListener("message", onReturn);
    handleResult(event.data.result);
  };
  window.addEventListener("message", onReturn);
  popup.location.replace(href);
  const checkReturn = window.setInterval(() => {
    if (popup.closed) {
      window.clearInterval(checkReturn);
      window.removeEventListener("message", onReturn);
      channel?.close();
      settle();
      refresh();
      return;
    }
    try {
      const returned = new URL(popup.location.href);
      if (returned.origin === window.location.origin && returned.pathname === "/connections" &&
          returned.searchParams.size === 2 && returned.searchParams.get("provider") === "snaptrade" &&
          RESULTS.includes(returned.searchParams.get("connection") || "")) {
        window.clearInterval(checkReturn);
        window.removeEventListener("message", onReturn);
        channel?.close();
        popup.close();
        settle();
        refresh();
        result(returned.searchParams.get("connection") as SnaptradeResult);
      }
    } catch { /* The provider owns the window until it returns to this origin. */ }
  }, 500);
  window.setTimeout(() => {
    window.clearInterval(checkReturn);
    window.removeEventListener("message", onReturn);
    channel?.close();
    settle();
  }, 10 * 60 * 1000);
}
