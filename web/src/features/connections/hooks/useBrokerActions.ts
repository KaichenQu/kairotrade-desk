import { useState, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { requireAccount } from "../../../lib/accountAccess";
import type { Broker } from "../../../lib/connectionCatalog";
import {
  cancelPlaidConnection,
  disconnectMcp,
  disconnectProvider,
  startMcpConnection,
  startProviderConnection,
  type ConnectionProvider,
  type McpStatus,
  type ProviderStatus,
} from "../../../lib/connections";
import { ui } from "../../../i18n";
import { mobileAuthorization, type Method } from "../brokerStatus";
import { watchSnaptradePopup } from "../snaptradePopup";
import { clearAttempt, saveAttempt } from "./usePlaidLink";

function redirect(url: string) {
  const target = new URL(url);
  if (target.protocol !== "https:" || target.username || target.password)
    throw new Error(ui("授权地址无效，未离开工作台。", "Invalid authorization address. You were not redirected."));
  window.location.assign(target.href);
}

export function useBrokerActions({ method, provider, mounted, setBusy, setError, setNotice, setStatuses, setMcpStatuses, refresh, openPlaid }: {
  method: Method;
  provider: ConnectionProvider;
  mounted: MutableRefObject<boolean>;
  setBusy: (busy: string) => void;
  setError: (message: string) => void;
  setNotice: (message: string) => void;
  setStatuses: Dispatch<SetStateAction<Partial<Record<ConnectionProvider, ProviderStatus>>>>;
  setMcpStatuses: Dispatch<SetStateAction<Record<string, McpStatus>>>;
  refresh: () => Promise<void>;
  openPlaid: (brokerId: string, attemptId: string, linkToken: string) => Promise<void>;
}) {
  const [confirming, setConfirming] = useState<Broker | "provider" | null>(null);

  async function connect(broker: Broker) {
    if (!requireAccount()) return;
    if (method === "mcp" && !broker.mcp) return;
    setBusy(broker.id);
    setError("");
    setNotice("");
    const popup = method === "web" && provider === "snaptrade" && !mobileAuthorization()
      ? window.open("about:blank", "_blank")
      : null;
    try {
      if (method === "mcp") {
        const result = await startMcpConnection(broker.id);
        if (!mounted.current) return;
        if (result.authorizationUrl) {
          if (broker.mcpMode === "public-data")
            throw new Error(ui("未打开授权页面，请重试", "The authorization page did not open. Try again."));
          redirect(result.authorizationUrl);
        } else if (result.status === "connected") {
          setMcpStatuses((previous) => ({ ...previous, [broker.id]: result }));
          setNotice(ui(`${broker.name} 已连接`, `${broker.name} connected`));
        } else if (result.status === "tools_unverified") {
          setMcpStatuses((previous) => ({ ...previous, [broker.id]: result }));
          setNotice(ui("授权完成，读取工具待核对。", "Authorization complete. Read tools are being verified."));
        } else
          throw new Error(
            result.detail || ui("尚未取得券商授权，请检查官方接入要求。", "Broker authorization was not obtained. Check the official requirements."),
          );
      } else {
        const result = await startProviderConnection(provider, broker.id);
        if (!mounted.current) { popup?.close(); return; }
        if (result.authorizationUrl) {
          const target = new URL(result.authorizationUrl);
          if (target.protocol !== "https:" || target.username || target.password ||
              target.origin !== "https://dashboard.snaptrade.com")
            throw new Error(ui("授权地址无效，未离开工作台。", "Invalid authorization address. You were not redirected."));
          if (popup) {
            // The button stays busy until the popup returns, closes or times out, so a second click cannot open another popup.
            watchSnaptradePopup(popup, target.href, {
              settle: () => { if (mounted.current) setBusy(""); },
              refresh: () => void refresh(),
              result: (value) => {
                if (value === "cancelled") setError(ui("券商授权已取消，可重新连接。", "Broker authorization was cancelled. You can reconnect."));
                else if (value === "error") setError(ui("未能验证服务商授权，请重新连接。", "Could not verify the provider authorization. Reconnect."));
                else setNotice(ui("已从授权页面返回，服务端正在核对连接状态。", "Returned from authorization. The server is verifying the connection."));
              },
            });
            return;
          }
          else if (mobileAuthorization()) redirect(target.href);
          else throw new Error(ui("浏览器拦截了授权窗口，请允许弹窗后重试。", "The browser blocked the authorization window. Allow pop-ups and retry."));
        }
        else if (result.linkToken && provider === "plaid") {
          if (mobileAuthorization() && !result.redirectSupported) {
            await cancelPlaidConnection(broker.id, result.attemptId);
            throw new Error(ui("移动端暂不支持此授权，请在电脑上连接。", "This authorization is unavailable on mobile. Connect from a computer."));
          }
          if (result.redirectSupported) saveAttempt(broker.id, result.attemptId);
          try {
            await openPlaid(broker.id, result.attemptId, result.linkToken);
          } catch (failure) {
            await cancelPlaidConnection(broker.id, result.attemptId).catch(() => {});
            throw failure;
          }
          return;
        } else throw new Error(ui("服务未返回授权入口。", "The service returned no usable authorization entry."));
      }
    } catch (err) {
      popup?.close();
      if (provider === "plaid") clearAttempt();
      if (mounted.current)
        setError(err instanceof Error ? err.message : ui("暂时无法发起授权。", "Could not start authorization right now."));
    }
    if (mounted.current) setBusy("");
  }
  // `"provider"` disconnects the whole authorization service and spins its own button, not a broker card.
  async function disconnect(target: Broker | "provider") {
    if (!requireAccount()) return;
    setBusy(target === "provider" ? "provider" : target.id);
    setError("");
    try {
      if (target !== "provider" && method === "mcp") {
        const result = await disconnectMcp(target.id);
        setMcpStatuses((previous) => ({ ...previous, [target.id]: result }));
      } else {
        const result = await disconnectProvider(provider);
        setStatuses((previous) => ({ ...previous, [provider]: result }));
      }
      setNotice(
        target !== "provider" && method === "mcp"
          ? ui("已清除工作台的 MCP 会话；彻底撤销授权请到授权页面。", "The workspace MCP session was cleared. To fully revoke access, use the authorization page.")
          : ui("已撤销数据授权。券商侧连接请到服务商页面管理", "Data authorization revoked. Manage broker links on the provider page"),
      );
    } catch (err) {
      await refresh();
      setError(err instanceof Error ? err.message : ui("断开连接失败。", "Disconnect failed."));
    } finally {
      setBusy("");
    }
  }

  return { confirming, setConfirming, connect, disconnect };
}
