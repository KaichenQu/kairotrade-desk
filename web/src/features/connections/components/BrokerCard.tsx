import { BrandLogo } from "../../../components/CompanyLogo";
import { ArrowUpRight, Check, Info, Plug, Unplug } from "lucide-react";
import { requireAccount } from "../../../lib/accountAccess";
import type { Broker } from "../../../lib/connectionCatalog";
import type { McpStatus, ProviderInfo } from "../../../lib/connections";
import { ui } from "../../../i18n";
import { STATUS, connectLabel, type Method } from "../brokerStatus";
import { Button } from "../../../components/ui/button";

// One row of the connections list: logo, name, quiet status, then the primary action and the guide.
export default function BrokerCard({ broker, status, method, authenticated, loading, busy, mcpStatuses, providerInfo, onDetails, onConfirm, onConnect }: {
  broker: Broker;
  // brokerStatus() of `broker`.
  status: string;
  method: Method;
  authenticated: boolean;
  loading: boolean;
  busy: string;
  mcpStatuses: Record<string, McpStatus>;
  providerInfo?: ProviderInfo;
  onDetails: (broker: Broker, trigger: HTMLElement) => void;
  onConfirm: (broker: Broker) => void;
  onConnect: (broker: Broker) => void;
}) {
  const localOnly = method === "mcp" && Boolean(broker.localMcp);
  const publicOnly =
    method === "mcp" && broker.mcpMode === "public-data";
  const connected = status === "connected";
  const authorized = connected || status === "tools_unverified";
  const ready =
    method === "mcp"
      ? !broker.mcpPlan || mcpStatuses[broker.id]?.configured === true
      : Boolean(providerInfo?.configured);
  return (
    <article className={`bc-card bc-${broker.id}`} data-mk-spot="">
      <span className="ui-card-decoration" aria-hidden="true">
        <span className="ui-card-backplate" data-mk="tilt" data-mk-max="4" data-mk-backplate="" />
      </span>
      <span className="bc-emblem" data-brand={broker.id} aria-hidden="true">
        <BrandLogo file={broker.logo} monogram={broker.monogram ?? broker.id.slice(0, 2).toUpperCase()} size={32} />
      </span>
      <div className="bc-identity">
        <h3>{broker.name}</h3>
        {method === "mcp" &&
          !connected &&
          mcpStatuses[broker.id]?.detail && (
            <p className="bc-status-detail">
              {mcpStatuses[broker.id].detail}
            </p>
          )}
        {method === "mcp" && connected && (
          <span className="bc-tool-count">
            {ui(`可用读取工具 ${mcpStatuses[broker.id]?.toolCount || 0} 个`, `${mcpStatuses[broker.id]?.toolCount || 0} allowed read tools`)}
          </span>
        )}
      </div>
      {/* Signed out, a cloud row's button already says 登录后连接, so the status would only repeat it. */}
      {(authenticated || localOnly) && <span
        className={`bc-status${connected ? " is-connected is-success" : ""}`}
        data-status={status}
        data-tone={status === "error" || status === "reconnect_required" ? "danger" : undefined}
      >
        {!authenticated
          ? ui("登录后连接", "Sign in to connect")
          : localOnly
          ? ui("本地 MCP", "Local MCP")
          : loading
            ? ui("检查中", "Checking")
            : publicOnly && !ready
              ? ui("公共行情暂不可用", "Public market data unavailable")
              : STATUS()[status] || ui("待核对", "To be verified")}
      </span>}
      <div className="bc-card-bottom">
        {localOnly ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={(event) =>
              onDetails(broker, event.currentTarget)
            }
          >
            {ui("本地配置", "Local setup")}
            <Plug size={12} aria-hidden="true" />
          </Button>
        ) : (
          <Button
            type="button"
            variant="outline"
            size="sm"
            aria-busy={busy === broker.id}
            disabled={
              Boolean(busy) ||
              loading ||
              (connected && method === "web")
            }
            onClick={(event) => {
              if (!requireAccount()) return;
              if (authorized) onConfirm(broker);
              else if (method === "mcp" && !ready) onDetails(broker, event.currentTarget);
              else onConnect(broker);
            }}
            aria-label={connectLabel(broker, { authenticated, method, authorized, ready, status, publicOnly, connected })}
          >
            {busy === broker.id ? null : connected && method === "web" ? (
              <Check size={13} />
            ) : authorized ? (
              <Unplug size={13} />
            ) : (
              <ArrowUpRight size={14} />
            )}
            {!authenticated
              ? ui("登录后连接", "Sign in to connect")
              : status === "tools_unverified"
              ? ui("断开授权", "Disconnect authorization")
              : connected
                ? method === "web"
                  ? null // the green 已连接 status says it; the check and the aria-label carry the button
                  : ui("断开工作台", "Disconnect workspace")
                : method === "mcp" && !ready
                  ? publicOnly
                    ? ui("接入限制", "Access limits")
                    : ui("配置说明", "Setup guide")
                  : publicOnly
                    ? ui("连接行情", "Connect market data")
                    : ui("连接账户", "Connect account")}
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="bc-details"
          aria-label={ui(`查看 ${broker.name} 接入方案`, `View ${broker.name} connection plan`)}
          title={ui("接入说明", "Connection guide")}
          onClick={(event) => onDetails(broker, event.currentTarget)}
        >
          <Info size={16} aria-hidden="true" />
        </Button>
      </div>
    </article>
  );
}
