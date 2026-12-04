import { ExternalLink } from "lucide-react";
import { Select, SelectOption } from "../../../components/ui/Select";
import type { ConnectionProvider, ProviderInfo, ProviderStatus } from "../../../lib/connections";
import { ui } from "../../../i18n";
import type { Method } from "../brokerStatus";
import { Button } from "../../../components/ui/button";

// The web tab's authorization-service picker; the MCP tab has none.
export default function ProviderRow({ method, provider, onProviderChange, busy, authenticated, loading, error, providers, providerInfo, currentStatus, onDisconnect }: {
  method: Method;
  provider: ConnectionProvider;
  onProviderChange: (provider: ConnectionProvider) => void;
  busy: string;
  authenticated: boolean;
  loading: boolean;
  error: string;
  providers: ProviderInfo[];
  providerInfo?: ProviderInfo;
  currentStatus?: ProviderStatus;
  onDisconnect: () => void;
}) {
  if (method !== "web") return null;
  const stateText = !authenticated
    ? ui("登录后管理连接", "Sign in to manage connections")
    : loading
      ? ui("检查中", "Checking")
      : error && !providers.length
        ? ui("状态未知", "Status unknown")
        : providerInfo?.configured
          ? ""
          : ui("暂不可用", "Unavailable");
  return (
    <div className="bc-provider-row">
      <label htmlFor="bc-provider">
        {ui("授权服务", "Authorization service")}
        <span className="bc-provider-select">
          <Select
            id="bc-provider"
            aria-label={ui("授权服务", "Authorization service")}
            value={provider}
            onValueChange={(selectedValue) => onProviderChange(selectedValue as ConnectionProvider)}
            disabled={Boolean(busy)}
          >
            <SelectOption value="snaptrade">SnapTrade</SelectOption>
            <SelectOption value="plaid">Plaid Investments</SelectOption>
          </Select>
        </span>
      </label>
      {stateText && <span className="bc-provider-state">{stateText}</span>}
      {currentStatus?.brokers.some(
        (item) => item.status === "connected",
      ) && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          aria-busy={busy === "provider"}
          disabled={Boolean(busy)}
          onClick={onDisconnect}
        >
          {ui("断开", "Disconnect")} {provider === "snaptrade" ? "SnapTrade" : "Plaid"}
        </Button>
      )}
      {currentStatus?.manageUrl && (
        <a
          href={currentStatus.manageUrl}
          target="_blank"
          rel="noopener noreferrer"
        >
          {ui("管理服务商连接", "Manage provider connections")}
          <ExternalLink size={12} />
        </a>
      )}
    </div>
  );
}
