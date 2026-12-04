import { Section } from "../../../components/ui/Section";
import { StateLine } from "../../../components/ui/StateLine";
import { useEffect, useState } from "react";
import { ChevronDown } from "lucide-react";
import { apiJSON, SnapshotPendingError } from "../../../lib/apiOrigin";
import { ui } from "../../../i18n";
import { count, formatDate } from "../disclosureFormat";

type Owner = {
  name: string;
  isDirector: boolean;
  isOfficer: boolean;
  isTenPercentOwner: boolean;
  isOther: boolean;
  officerTitle: string;
  otherText: string;
};
type Transaction = {
  id: string;
  owners: Owner[];
  securityTitle: string;
  transactionDate: string;
  filingDate: string;
  code: string;
  action: "buy" | "sell" | "other";
  shares: number | null;
  pricePerShare: number | null;
  acquiredDisposed: "A" | "D";
  sharesOwnedAfter: number | null;
  ownership: string;
};
type Form4Response = {
  status: "ready" | "partial" | "stale";
  items: Transaction[];
  filingCount: number;
  failedFilings: number;
  partial?: boolean;
  stale?: boolean;
  fetchedAt?: string | null;
};

function relationship(owner: Owner) {
  return [
    owner.isDirector && ui("董事", "Director"),
    owner.isOfficer && (owner.officerTitle || ui("高管", "Officer")),
    owner.isTenPercentOwner && ui("持股超 10%", "10% owner"),
    owner.isOther && (owner.otherText || ui("其他关系", "Other relationship")),
  ].filter(Boolean);
}

// A first load that only ever hears SNAPSHOT_PENDING stops polling once its waits add up to this, and offers 重试.
export const FORM4_PENDING_MS = 10 * 60_000;

export function Form4Table({ symbol }: { symbol: string }) {
  const [state, setState] = useState<{ symbol: string; value?: Form4Response; failed?: boolean; pending?: boolean; waited?: boolean }>({ symbol: "" });
  // Bumped by the retry action: the automatic retry runs once, so a lasting failure needs a manual way back.
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setState({ symbol });
    let retry: ReturnType<typeof setTimeout> | undefined;
    let lastValue: Form4Response | undefined;
    let delay = 300000;
    let pendingDelay = 0;
    let pendingWaited = 0;
    let initialFailureRetried = false;
    let inFlight = false;
    let needsLoad = true;
    function schedule(wait: number) {
      clearTimeout(retry);
      retry = undefined;
      needsLoad = true;
      if (!document.hidden) retry = setTimeout(() => { void load(); }, wait);
    }
    async function load() {
      if (controller.signal.aborted || inFlight) return;
      clearTimeout(retry);
      retry = undefined;
      if (document.hidden) { needsLoad = true; return; }
      needsLoad = false;
      inFlight = true;
      try {
        const value = await apiJSON<Form4Response>(`/api/form4?${new URLSearchParams({ symbol })}`, { signal: controller.signal }, { timeoutMs: 15000, signIn: false });
        if (!Array.isArray(value?.items) || !["ready", "partial", "stale"].includes(value.status)) throw new Error("Invalid Form 4 response");
        if (controller.signal.aborted) return;
        delay = lastValue && lastValue.fetchedAt === value.fetchedAt ? Math.min(delay * 2, 600000) : 300000;
        pendingDelay = 0;
        lastValue = value;
        setState({ symbol, value });
        if (value.partial || value.stale || value.status === "partial" || value.status === "stale") schedule(delay);
      } catch (failure) {
        if (controller.signal.aborted) return;
        if (failure instanceof SnapshotPendingError) {
          const serverDelay = failure.retryAfterSeconds * 1000;
          if (lastValue) {
            setState({ symbol, value: lastValue, pending: true });
            delay = Math.min(Math.max(delay * 2, serverDelay), 600000);
            schedule(delay);
          } else if (pendingWaited < FORM4_PENDING_MS) {
            setState({ symbol, pending: true });
            pendingDelay = pendingDelay ? Math.min(Math.max(pendingDelay * 2, serverDelay), 600000) : serverDelay;
            pendingWaited += pendingDelay;
            schedule(pendingDelay);
          } else setState({ symbol, pending: true, waited: true });
        } else {
          setState({ symbol, value: lastValue ? { ...lastValue, stale: true } : undefined, failed: true });
          if (lastValue) {
            delay = Math.min(delay * 2, 600000);
            schedule(delay);
          } else if (!initialFailureRetried) {
            initialFailureRetried = true;
            schedule(60000);
          }
        }
      } finally {
        inFlight = false;
        if (!controller.signal.aborted && needsLoad && !document.hidden && retry === undefined) void load();
      }
    }
    function onVisibility() {
      if (document.hidden) { clearTimeout(retry); retry = undefined; }
      else if (needsLoad && !inFlight) void load();
    }
    document.addEventListener("visibilitychange", onVisibility);
    void load();
    return () => {
      clearTimeout(retry);
      document.removeEventListener("visibilitychange", onVisibility);
      controller.abort();
    };
  }, [symbol, attempt]);
  const current = state.symbol === symbol ? state : { symbol };
  const value = current.value;
  const numeric = (value: number | null) => value === null ? "—" : count(value);
  return (
    <div className="dr-results dr-form4" aria-busy={!value && !current.failed && !current.waited}>
      <Section variant="region" title={ui(`${symbol} 内部人交易`, `${symbol} insider transactions`)} titleId="form4-title" actions={<>
        <span className="ui-badge">Form 4</span>
        {value && <span className="ui-badge">{ui(`${value.filingCount} 份申报`, `${value.filingCount} filings`)}</span>}
        {value && (value.partial || value.status === "partial") && <span className="ui-badge" data-tone="warn">{ui("部分申报待补齐", "Some filings incomplete")}</span>}
      </>}>
      {!value ? (
        <StateLine kind={current.failed ? "error" : current.waited ? "empty" : "loading"} action={current.failed || current.waited ? { label: ui("重试", "Retry"), onClick: () => setAttempt(count => count + 1) } : undefined}>{current.failed || current.waited ? ui("Form 4 暂不可用", "Form 4 unavailable") : current.pending ? ui("正在加载 Form 4", "Loading Form 4") : ui("正在读取 Form 4…", "Loading Form 4…")}</StateLine>
      ) : value.items.length ? (
        <div className="dr-table-wrap" role="region" tabIndex={0} aria-label={ui("Form 4 交易记录表", "Form 4 transactions table")}>
          <table className="ui-table" data-stack="768">
            <thead><tr>
              {[ui("申报主体与职务", "Owner and role"), ui("证券类别", "Security"), ui("交易日期", "Trade date"), ui("交易代码", "Code"), ui("申报股数", "Shares"), ui("每股价格（美元）", "Price (USD)"), ui("取得 / 处置", "Acquired / disposed"), ui("交易后持股", "Shares after"), ui("持有方式", "Ownership"), ui("披露日期", "Filing date")].map((label, index) => <th key={label} scope="col" data-numeric={[4, 5, 7].includes(index) || undefined}>{label}</th>)}
            </tr></thead>
            <tbody>{value.items.map(row => (
              <tr key={row.id}>
                <td>{row.owners.map((owner, index) => <div key={index}><strong>{owner.name}</strong><span className="dr-cell-note dr-cell-parts">{relationship(owner).map((part, partIndex) => <span key={partIndex}>{part}</span>)}</span></div>)}</td>
                <td data-label={ui("证券", "Security")}>{row.securityTitle || "—"}</td>
                <td data-label={ui("交易", "Traded")}><time dateTime={row.transactionDate}>{formatDate(row.transactionDate)}</time></td>
                <td data-label={ui("代码", "Code")}><span className={`dr-action dr-action-${row.action}`}><span>{row.code}</span>{row.action === "buy" ? <span>{ui("买入", "Buy")}</span> : row.action === "sell" ? <span>{ui("卖出", "Sell")}</span> : null}</span></td>
                <td data-numeric data-label={ui("股数", "Shares")} className={`dr-amount${row.action === "buy" ? " up" : row.action === "sell" ? " dn" : ""}`}>{numeric(row.shares)}</td>
                <td data-numeric data-label={ui("价格", "Price")}>{numeric(row.pricePerShare)}</td>
                <td data-label={ui("方向", "A/D")}>{row.acquiredDisposed === "A" ? ui("取得", "Acquired") : ui("处置", "Disposed")}</td>
                <td data-numeric data-label={ui("交易后", "After")}>{numeric(row.sharesOwnedAfter)}</td>
                <td data-label={ui("持有", "Held")}>{row.ownership === "D" ? ui("直接", "Direct") : row.ownership === "I" ? ui("间接", "Indirect") : "—"}</td>
                <td data-label={ui("披露", "Filed")}><time dateTime={row.filingDate}>{formatDate(row.filingDate)}</time></td>
              </tr>
            ))}</tbody>
          </table>
        </div>
      ) : <StateLine kind="empty">{value.partial || value.status === "partial" ? ui("申报记录未完整读取，稍后重试", "Filings incomplete; try later") : ui("近期无非衍生品交易记录，可更换标的", "No recent non-derivative transactions; try another ticker")}</StateLine>}
      <details className="dr-form4-basis">
        <summary className="ui-disclosure">{ui("数据口径", "Data coverage")}<ChevronDown size={14} aria-hidden="true" /></summary>
        <div>
          <p>{ui("最近 90 天、最多 25 份 Form 4", "Up to 25 Form 4 filings from the last 90 days")}</p>
        </div>
      </details>
      </Section>
    </div>
  );
}
