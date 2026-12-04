import { useEffect, useRef, type MutableRefObject } from "react";
import { ui } from "../../../i18n";

// Marks the page mounted and shows the one-shot banner for an OAuth return (?mcp= or ?connection=). Call it after
// useConnectionStatuses so the banner is set after that hook's error reset.
export function useReturnBanner({ authenticated, mounted, setError, setNotice }: {
  authenticated: boolean;
  mounted: MutableRefObject<boolean>;
  setError: (message: string) => void;
  setNotice: (message: string) => void;
}) {
  const callbackReturn = useRef<string>();
  useEffect(() => {
    mounted.current = true;
    // The banner is one-shot: read the OAuth return params once, then drop them (and their companions) from the URL.
    if (callbackReturn.current === undefined) {
      const query = new URLSearchParams(window.location.search);
      callbackReturn.current = query.get("mcp") || query.get("connection") || "";
      if (callbackReturn.current) {
        ["mcp", "connection", "broker", "provider"].forEach((name) => query.delete(name));
        window.history.replaceState(window.history.state, "", `${window.location.pathname}${query.size ? `?${query}` : ""}${window.location.hash}`);
      }
    }
    const callbackResult = callbackReturn.current;
    const failures: Record<string, string> = {
      authorization_denied: ui("券商授权已取消，可重新连接。", "Broker authorization was cancelled. You can reconnect."),
      cancelled: ui("授权已取消，可重新连接。", "Authorization was cancelled. You can reconnect."),
      invalid_state: ui("授权会话已失效，请在此页面重新连接。", "The authorization session expired. Reconnect on this page."),
      connection_failed: ui("未能验证 MCP 连接，请检查券商授权后重试。", "Could not verify the MCP connection. Check the broker authorization and retry."),
      error: ui("未能验证服务商授权，请重新连接。", "Could not verify the provider authorization. Reconnect."),
    };
    if (callbackResult && failures[callbackResult])
      setError(failures[callbackResult]);
    else if (callbackResult === "tools_unverified")
      setNotice(ui("授权完成，读取工具待核对。", "Authorization complete. Read tools are being verified."));
    else if (callbackResult)
      setNotice(ui("已从授权页面返回，服务端正在核对连接状态。", "Returned from authorization. The server is verifying the connection."));
    return () => {
      mounted.current = false;
    };
  }, [authenticated]);
}
