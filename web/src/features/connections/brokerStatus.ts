import { Capacitor } from "@capacitor/core";
import {
  ADDITIONAL_MCP_BROKERS,
  BROKERS,
  SNAPTRADE_MCP,
  type Broker,
} from "../../lib/connectionCatalog";
import type { McpStatus, ProviderInfo, ProviderStatus } from "../../lib/connections";
import { ui } from "../../i18n";

export type Method = "web" | "mcp";

export const MCP_BROKERS = [
  ...BROKERS.filter((broker) => broker.mcp),
  SNAPTRADE_MCP,
  ...BROKERS.filter((broker) => broker.localMcp),
  ...ADDITIONAL_MCP_BROKERS,
];
export const OPERATIVE_MCP_BROKERS = MCP_BROKERS.filter((broker) => broker.mcp);

export const STATUS = (): Record<string, string> => ({
  connected: ui("已连接", "Connected"),
  disconnected: ui("未连接", "Not connected"),
  unconfigured: ui("待配置", "Not configured"),
  awaiting_connection: ui("待添加券商", "Add a broker"),
  authorization_required: ui("待授权", "Authorization needed"),
  error: ui("检查失败", "Check failed"),
  unsupported: ui("暂不支持", "Not supported"),
  ready: ui("可授权", "Ready to authorize"),
  pending: ui("待核对", "To be verified"),
  reconnect_required: ui("需重新授权", "Reauthorization needed"),
  unavailable: ui("暂不可用", "Unavailable"),
  connecting: ui("连接中", "Connecting"),
  local: ui("本地 MCP", "Local MCP"),
  tools_unverified: ui("工具待核对", "Tools to be verified"),
  signin_required: ui("登录后连接", "Sign in to connect"),
});
export const mobileAuthorization = () =>
  Capacitor.isNativePlatform() ||
  window.matchMedia("(display-mode: standalone)").matches ||
  (navigator as Navigator & { standalone?: boolean }).standalone === true;

export interface StatusContext {
  authenticated: boolean;
  method: Method;
  mcpStatuses: Record<string, McpStatus>;
  currentStatus?: ProviderStatus;
  providerInfo?: ProviderInfo;
}

export function brokerStatus(broker: Broker, { authenticated, method, mcpStatuses, currentStatus, providerInfo }: StatusContext): string {
  if (!authenticated) return "signin_required";
  if (method === "mcp") {
    if (broker.localMcp) return "local";
    return mcpStatuses[broker.id]?.status || "disconnected";
  }
  return (
    currentStatus?.brokers.find((item) => item.id === broker.id)?.status ||
    (providerInfo?.configured ? "disconnected" : "unconfigured")
  );
}

export function connectLabel(broker: Broker, { authenticated, method, authorized, ready, status, publicOnly, connected }: {
  authenticated: boolean; method: Method; authorized: boolean; ready: boolean; status: string; publicOnly: boolean; connected: boolean;
}): string {
  return !authenticated ? ui(`登录后连接 ${broker.name}`, `Sign in to connect ${broker.name}`) :
    method === "mcp" && !authorized && !ready
      ? ui(`查看 ${broker.name} MCP ${publicOnly ? ui("限制", "limits") : ui("配置", "setup")}`, `View ${broker.name} MCP ${publicOnly ? "limits" : "setup"}`)
      : status === "tools_unverified"
        ? ui(`断开 ${broker.name} MCP 授权`, `Disconnect ${broker.name} MCP authorization`)
        : publicOnly
          ? ui(`${connected ? ui("断开", "Disconnect") : ui("连接", "Connect")} ${broker.name} 行情`, `${connected ? "Disconnect" : "Connect"} ${broker.name} market data`)
          : ui(`${connected ? (method === "web" ? ui("已连接", "Connected") : ui("断开", "Disconnect")) : ui("连接", "Connect")} ${broker.name}${method === "mcp" ? " MCP" : ""}`, `${connected ? (method === "web" ? "Connected" : "Disconnect") : "Connect"} ${broker.name}${method === "mcp" ? " MCP" : ""}`);
}
