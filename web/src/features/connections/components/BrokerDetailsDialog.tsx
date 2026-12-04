import { BrandLogo } from "../../../components/CompanyLogo";
import Dialog from "../../../components/ui/Dialog";
import type { Broker } from "../../../lib/connectionCatalog";
import type { ConnectionProvider, McpStatus, ProviderInfo } from "../../../lib/connections";
import { ui } from "../../../i18n";
import { STATUS, type Method } from "../brokerStatus";

export default function BrokerDetailsDialog({ selected, status, method, provider, providers, providerInfo, mcpStatuses, close }: {
  selected: Broker | null;
  // brokerStatus() of `selected`.
  status: string;
  method: Method;
  provider: ConnectionProvider;
  providers: ProviderInfo[];
  providerInfo?: ProviderInfo;
  mcpStatuses: Record<string, McpStatus>;
  close: () => void;
}) {
  return (
    <Dialog
      open={!!selected}
      onClose={close}
      title={selected ? ui(`${selected.name} 接入方案`, `${selected.name} connection plan`) : ''}
      className="bc-dialog"
      size="lg"
      initialFocus="[data-dialog-close]"
      aria-describedby={method === "web" && selected?.note ? "bc-dialog-description" : undefined}
    >
      {selected && (
        <div className={`bc-dialog-inner bc-${selected.id}`}>
          <div className="bc-dialog-top">
            <span className="bc-emblem" data-brand={selected.id} aria-hidden="true">
              <BrandLogo file={selected.logo} monogram={selected.monogram ?? selected.id.slice(0, 2).toUpperCase()} size={48} />
            </span>
            <span className={`bc-status ui-badge${status === "connected" ? " is-success" : ""}`} data-tone={status === "error" || status === "reconnect_required" ? "danger" : undefined}>
              {STATUS()[status] || ui("待核对", "To be verified")}
            </span>
          </div>
          {method === "web" && selected.note && <p id="bc-dialog-description">{selected.note}</p>}
          {method === "mcp" && selected.mcp && (
            <div className="bc-endpoint">
              <span>{ui("官方 MCP 地址", "Official MCP endpoint")}</span>
              <code>{selected.mcp}</code>
            </div>
          )}
          {method === "mcp" && selected.localMcp && selected.localPlan && (
            <div className="bc-local-plan">
              <div className="bc-endpoint">
                <span>{ui("本地启动方式", "Local launch command")}</span>
                <code>{selected.localPlan.command}</code>
              </div>
              <dl className="bc-plan-facts">
                <div>
                  <dt>{ui("能力范围", "Capabilities")}</dt>
                  <dd>{selected.localPlan.capabilities}</dd>
                </div>
                <div>
                  <dt>{ui("本机配置", "Local setup")}</dt>
                  <dd>{selected.localPlan.setup}</dd>
                </div>
              </dl>
            </div>
          )}
          {method === "web" && provider === "snaptrade" && status !== "connected" && (
            <p className="bc-status-detail">{ui("先在授权服务添加该券商，再回来核对", "Add the broker in the authorization service first, then return to verify")}</p>
          )}
          {method === "mcp" && selected.mcpPlan && (
            <div className="bc-catalog-plan">
              <dl className="bc-plan-facts">
                <div>
                  <dt>{ui("授权方式", "Authorization")}</dt>
                  <dd>{selected.mcpPlan.auth}</dd>
                </div>
                <div>
                  <dt>{ui("能力范围", "Capabilities")}</dt>
                  <dd>{selected.mcpPlan.capabilities}</dd>
                </div>
                <div>
                  <dt>{ui("接入条件", "Requirements")}</dt>
                  <dd>{selected.mcpPlan.requirement}</dd>
                </div>
              </dl>
            </div>
          )}
          {method === "mcp" &&
            selected.mcpPlan &&
            mcpStatuses[selected.id]?.configured !== true &&
            status !== "connected" && (
              <div className="bc-setup">
                <h3>{ui("服务状态", "Service status")}</h3>
                <p>
                  {mcpStatuses[selected.id]?.detail ||
                    ui("暂无服务状态，请稍后再试。", "No service status is available yet. Try again later.")}
                </p>
              </div>
            )}
          {method === "web" && providers.length > 0 && !providerInfo?.configured && (
            <details className="bc-setup" open>
              <summary>{ui("服务配置", "Service setup")}</summary>
              <p>{ui("该连接方式暂未开通", "This connection method is not available yet")}</p>
            </details>
          )}
        </div>
      )}
    </Dialog>
  );
}
