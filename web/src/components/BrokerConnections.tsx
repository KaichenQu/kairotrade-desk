import { useAccountAccess } from "../lib/accountAccess";
import { BROKERS, type Broker } from "../lib/connectionCatalog";
import { useRef, useState } from "react";
import { Check } from "lucide-react";
import type { ConnectionProvider } from "../lib/connections";
import { ui } from "../i18n";
import ConfirmDialog from "./ConfirmDialog";
import { MCP_BROKERS, brokerStatus, type Method } from "../features/connections/brokerStatus";
import { useConnectionStatuses } from "../features/connections/hooks/useConnectionStatuses";
import { useReturnBanner } from "../features/connections/hooks/useReturnBanner";
import { usePlaidLink } from "../features/connections/hooks/usePlaidLink";
import { useBrokerActions } from "../features/connections/hooks/useBrokerActions";
import PageHeader from "./ui/PageHeader";
import Tabs from "./ui/Tabs";
import StateLine from "./ui/StateLine";
import { OverlayPresence } from "./ui/OverlayPresence";
import ProviderRow from "../features/connections/components/ProviderRow";
import BrokerCard from "../features/connections/components/BrokerCard";
import BrokerDetailsDialog from "../features/connections/components/BrokerDetailsDialog";
import "../styles/broker-connections.css";

export default function BrokerConnections() {
  const { authenticated } = useAccountAccess();
  const [method, setMethod] = useState<Method>("mcp");
  const [provider, setProvider] = useState<ConnectionProvider>("snaptrade");
  const [selected, setSelected] = useState<Broker | null>(null);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const mounted = useRef(true);
  // Hook order is effect order: the status refresh resets the error before the return banner sets it.
  const { providers, statuses, setStatuses, mcpStatuses, setMcpStatuses, loading, refresh } =
    useConnectionStatuses({ authenticated, method, mounted, setError });
  useReturnBanner({ authenticated, mounted, setError, setNotice });
  const { openPlaid } = usePlaidLink({ authenticated, mounted, setError, setNotice, setBusy, setStatuses });
  const { confirming, setConfirming, connect, disconnect } = useBrokerActions({
    method, provider, mounted, setBusy, setError, setNotice, setStatuses, setMcpStatuses, refresh: () => refresh(), openPlaid,
  });
  const providerInfo = providers.find((item) => item.id === provider);
  const currentStatus = statuses[provider];
  function close() {
    setSelected(null);
  }
  function openDetails(broker: Broker) {
    setSelected(broker);
    setError("");
  }
  const visibleBrokers = method === "mcp" ? MCP_BROKERS : BROKERS;
  const selectedStatus = (broker: Broker) => brokerStatus(broker, { authenticated, method, mcpStatuses, currentStatus, providerInfo });

  // The catalog's category is the group heading; groups keep the catalog's order.
  const groups: [string, Broker[]][] = [];
  for (const broker of visibleBrokers) {
    const group = groups.find(([category]) => category === broker.category);
    if (group) group[1].push(broker);
    else groups.push([broker.category, [broker]]);
  }

  return (
    <section className="broker-connections" aria-label={ui("券商连接", "Broker connections")}>
      <PageHeader tabs={<div className="bc-tabs">
        <Tabs label={ui("连接方式", "Connection method")} value={method} onChange={value => setMethod(value as Method)}
          items={[{ value: "web", label: ui("网页授权", "Web authorization") }, { value: "mcp", label: ui("官方 MCP", "Official MCP") }]} />
        <span className="bc-overview" role="status" aria-live="polite">
          {!authenticated
            ? ui("登录后管理连接", "Sign in to manage connections")
            : loading
            ? ui("检查中", "Checking")
            : (count => ui(`已核验 ${count} 个连接`, `${count} verified ${count === 1 ? "connection" : "connections"}`))(visibleBrokers.filter((broker) => selectedStatus(broker) === "connected").length)}
        </span>
      </div>} />
      <ProviderRow
        method={method}
        provider={provider}
        onProviderChange={(next) => {
          setProvider(next);
          setError("");
        }}
        busy={busy}
        authenticated={authenticated}
        loading={loading}
        error={error}
        providers={providers}
        providerInfo={providerInfo}
        currentStatus={currentStatus}
        onDisconnect={() => setConfirming("provider")}
      />
      {error && <StateLine kind="error">{error}</StateLine>}
      {notice && (
        <div className="bc-notice" role="status">
          <Check size={14} aria-hidden="true" />
          {notice}
        </div>
      )}
      <div className={`bc-grid bc-grid-${method}`} data-mk="spotlight">
        {groups.map(([category, brokers]) => (
          <div className="bc-group" key={category}>
            <h2 className="bc-group-title">{category}</h2>
            {brokers.map((broker) => (
              <BrokerCard
                key={broker.id}
                broker={broker}
                status={selectedStatus(broker)}
                method={method}
                authenticated={authenticated}
                loading={loading}
                busy={busy}
                mcpStatuses={mcpStatuses}
                providerInfo={providerInfo}
                onDetails={openDetails}
                onConfirm={setConfirming}
                onConnect={(target) => void connect(target)}
              />
            ))}
          </div>
        ))}
      </div>
      <OverlayPresence>{confirming && (
        <ConfirmDialog
          title={confirming === "provider"
            ? ui(`断开 ${provider === "snaptrade" ? "SnapTrade" : "Plaid"}`, `Disconnect ${provider === "snaptrade" ? "SnapTrade" : "Plaid"}`)
            : ui(`断开 ${confirming.name} MCP`, `Disconnect ${confirming.name} MCP`)}
          body={confirming === "provider"
            ? ui("撤销数据授权后，所有券商都会断开", "Revokes data authorization; every broker disconnects")
            : ui("清除工作台的 MCP 会话；彻底撤销授权请到券商页面。", "Clears the workspace MCP session; revoke access fully on the broker's page.")}
          cancelLabel={ui("取消", "Cancel")}
          confirmLabel={ui("断开", "Disconnect")}
          onCancel={() => setConfirming(null)}
          onConfirm={() => { const target = confirming; setConfirming(null); void disconnect(target); }}
        />
      )}</OverlayPresence>
      <OverlayPresence>{selected && <BrokerDetailsDialog
        selected={selected}
        status={selected ? selectedStatus(selected) : ""}
        method={method}
        provider={provider}
        providers={providers}
        providerInfo={providerInfo}
        mcpStatuses={mcpStatuses}
        close={close}
      />}</OverlayPresence>
    </section>
  );
}
