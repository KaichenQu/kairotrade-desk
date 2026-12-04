import { useEffect, useState, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { BROKERS } from "../../../lib/connectionCatalog";
import {
  fetchConnectionProviders,
  fetchMcpStatus,
  fetchProviderStatus,
  type ConnectionProvider,
  type McpStatus,
  type ProviderInfo,
  type ProviderStatus,
} from "../../../lib/connections";
import { ui } from "../../../i18n";
import { OPERATIVE_MCP_BROKERS, type Method } from "../brokerStatus";

// Status of the visible tab. Its effect must be declared before useReturnBanner's, so a return banner set there
// survives this effect's error reset: call this hook first.
export function useConnectionStatuses({ authenticated, method, mounted, setError }: {
  authenticated: boolean;
  method: Method;
  mounted: MutableRefObject<boolean>;
  setError: Dispatch<SetStateAction<string>>;
}) {
  const [providers, setProviders] = useState<ProviderInfo[]>([]);
  const [statuses, setStatuses] = useState<Partial<Record<ConnectionProvider, ProviderStatus>>>({});
  const [mcpStatuses, setMcpStatuses] = useState<Record<string, McpStatus>>({});
  const [loading, setLoading] = useState(true);

  // Only the visible tab is checked: three requests for web authorization, one per cloud MCP broker for MCP.
  async function refresh(signal?: AbortSignal, tab = method) {
    if (!authenticated) { setLoading(false); return; }
    setLoading(true);
    setError("");
    try {
      const results = await Promise.allSettled(
        tab === "mcp"
          ? OPERATIVE_MCP_BROKERS.map((broker) => fetchMcpStatus(broker.id, signal))
          : [
              fetchConnectionProviders(signal),
              fetchProviderStatus("snaptrade", signal),
              fetchProviderStatus("plaid", signal),
            ],
      );
      if (signal?.aborted || !mounted.current) return;
      if (tab === "mcp") {
        setMcpStatuses(
          Object.fromEntries(
            results.map((result, index) => {
              const broker = OPERATIVE_MCP_BROKERS[index];
              return [
                broker.id,
                result.status === "fulfilled"
                  ? (result.value as McpStatus)
                  : { broker: broker.id, status: "error" },
              ];
            }),
          ),
        );
      } else {
        const [metadata, snaptrade, plaid] = results;
        setProviders(
          metadata.status === "fulfilled"
            ? (metadata.value as { providers: ProviderInfo[] }).providers
            : [],
        );
        const failedProvider = (id: ConnectionProvider): ProviderStatus => ({
          provider: id,
          configured: false,
          status: "error",
          brokers: BROKERS.map((broker) => ({ id: broker.id, status: "error" })),
        });
        setStatuses({
          snaptrade:
            snaptrade.status === "fulfilled"
              ? (snaptrade.value as ProviderStatus)
              : failedProvider("snaptrade"),
          plaid:
            plaid.status === "fulfilled"
              ? (plaid.value as ProviderStatus)
              : failedProvider("plaid"),
        });
      }
      if (results.some((result) => result.status === "rejected"))
        setError((current) => current || ui("部分连接状态检查失败。", "Some connection status checks failed."));
    } catch (err) {
      if (!signal?.aborted && mounted.current)
        setError(err instanceof Error ? err.message : ui("无法读取券商连接状态。", "Could not read broker connection status."));
    } finally {
      if (!signal?.aborted && mounted.current) setLoading(false);
    }
  }
  useEffect(() => {
    const controller = new AbortController();
    void refresh(controller.signal);
    return () => controller.abort();
  }, [authenticated, method]);

  return { providers, statuses, setStatuses, mcpStatuses, setMcpStatuses, loading, refresh };
}
