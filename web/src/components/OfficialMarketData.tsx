import { useEffect, useRef, useState } from "react";
import { ArrowUpRight, FileText } from "lucide-react";
import { Link } from "react-router-dom";
import { getLang, ui } from "../i18n";
import { apiJSON } from "../lib/apiOrigin";
import { useVisibleInterval } from "../lib/useVisibleInterval";
import { Button } from "./ui/button";
import "../styles/official-data.css";

type DataStatus = "ready" | "partial" | "stale" | "unavailable";
interface Envelope<T> {
  status: DataStatus;
  asOf: string | null;
  fetchedAt: string | null;
  cached: boolean;
  stale: boolean;
  items: T[];
}
interface MacroItem {
  id: string;
  label?: string;
  value: number | null;
  unit?: string;
  period?: string;
  status?: string;
  tone?: "bullish" | "bearish" | "neutral";
}
interface Filing {
  id: string;
  form: string;
  date: string;
  title?: string;
}

function useOfficialData<T>(path: string | null) {
  const lang = getLang();
  const [state, setState] = useState<{
    path: string | null;
    lang: typeof lang;
    value: Envelope<T> | null;
    loading: boolean;
    failed: boolean;
  }>({ path: null, lang, value: null, loading: false, failed: false });
  const [nonce, setNonce] = useState(0);
  const quiet = useRef(false);
  useEffect(() => {
    const controller = new AbortController();
    let active = true;
    // A periodic refresh keeps the last value on screen; a path change or a manual retry starts clean.
    const background = quiet.current;
    quiet.current = false;
    setState((previous) => ({
      path,
      lang,
      value: background && previous.path === path && previous.lang === lang ? previous.value : null,
      loading: Boolean(path) && !background,
      failed: false,
    }));
    if (path)
      queueMicrotask(async () => {
        if (!active) return;
        try {
          const value = await apiJSON<Envelope<T>>(path, { signal: controller.signal }, { timeoutMs: 15000, signIn: false });
          if (
            !["ready", "partial", "stale", "unavailable"].includes(
              value?.status,
            ) ||
            !Array.isArray(value?.items)
          )
            throw new Error("Official data unavailable");
          if (active) setState({ path, lang, value, loading: false, failed: false });
        } catch {
          if (active)
            setState((previous) => ({
              path,
              lang,
              value: background && previous.path === path && previous.lang === lang ? previous.value : null,
              loading: false,
              failed: true,
            }));
        }
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [path, nonce, lang]);
  const current = state.path === path && state.lang === lang;
  return {
    value: current ? state.value : null,
    loading: Boolean(path) && (!current || state.loading),
    failed: current && state.failed,
    reload: () => setNonce((value) => value + 1),
    refresh: () => {
      quiet.current = true;
      setNonce((value) => value + 1);
    },
  };
}

function periodLabel(period: unknown) {
  if (typeof period !== "string" || !period.trim()) return "—";
  return /^\d{4}-(0[1-9]|1[0-2])$/.test(period)
    ? ui(`${period.slice(0, 4)} 年 ${Number(period.slice(5))} 月`, `${period.slice(0, 4)}-${period.slice(5)}`)
    : period.slice(0, 40);
}

function statusLabel(
  status: DataStatus | undefined,
  stale: boolean | undefined,
) {
  if (status === "stale" || stale) return ui("数据已过期", "Stale data");
  return status === "unavailable" || !status
    ? ui("暂不可用", "Unavailable")
    : "";
}

// The core series stay on screen even when the response leaves them out; every other series the API returns follows in its order.
const CORE_SERIES = ["cpi-yoy", "unemployment"];
const SERIES_LABELS: Record<string, () => string> = {
  "cpi-yoy": () => ui("CPI 同比", "CPI YoY"),
  "core-cpi-yoy": () => ui("核心 CPI 同比", "Core CPI YoY"),
  unemployment: () => ui("失业率", "Unemployment"),
  payrolls: () => ui("非农新增", "Payrolls"),
  "wages-yoy": () => ui("时薪同比", "Wages YoY"),
  "ppi-yoy": () => ui("PPI 同比", "PPI YoY"),
};

function seriesLabel(item: MacroItem) {
  if (Object.prototype.hasOwnProperty.call(SERIES_LABELS, item.id)) return SERIES_LABELS[item.id]();
  return typeof item.label === "string" && item.label.trim() ? item.label.trim().slice(0, 24) : "—";
}

// Payrolls are stored in units of ten thousand jobs. The response unit is display copy.
function formatSeries(item: MacroItem | undefined) {
  if (!item || item.status === "unavailable" || typeof item.value !== "number" || !Number.isFinite(item.value)) return null;
  const locale = getLang() === "zh" ? "zh-CN" : "en-US";
  if (item.id === "payrolls") {
    const sign = item.value > 0 ? "+" : item.value < 0 ? "−" : "";
    const size = Math.abs(item.value);
    return getLang() === "zh"
      ? { value: `${sign}${size.toLocaleString(locale, { maximumFractionDigits: 1 })}`, unit: ui("万人", "K") }
      : { value: `${sign}${(size * 10).toLocaleString(locale, { maximumFractionDigits: 0 })}`, unit: "K" };
  }
  return item.unit === "%" ? { value: item.value.toLocaleString(locale, { maximumFractionDigits: 2 }), unit: "%" } : null;
}

function shortPeriod(period: unknown) {
  if (typeof period !== "string" || !/^\d{4}-(0[1-9]|1[0-2])$/.test(period)) return periodLabel(period);
  return ui(`${period.slice(0, 4)}.${period.slice(5)}`, `${period.slice(5)}/${period.slice(2, 4)}`);
}

export function MacroDataStrip() {
  const { value, loading, failed, reload, refresh } = useOfficialData<MacroItem>("/api/macro");
  useVisibleInterval(refresh, 5 * 60 * 1000);
  const returned = (value?.items || []).filter((item): item is MacroItem => typeof item?.id === "string");
  const series = [...returned, ...CORE_SERIES.filter((id) => !returned.some((item) => item.id === id)).map((id) => ({ id, value: null, status: "unavailable" }) as MacroItem)];
  const status = loading
    ? ui("读取中", "Loading")
    : failed || value?.status === "unavailable"
      ? ui("暂不可用", "Unavailable")
      : statusLabel(value?.status, value?.stale);
  return (
    <section className="official-macro" aria-labelledby="official-macro-title" aria-busy={loading}>
      <div className="om-head">
        <h2 id="official-macro-title">{ui("宏观", "Macro")}</h2>
        {status && <span className="om-status" role="status">{status}</span>}
        {!loading && (failed || value?.status === "unavailable") && (
          <Button type="button" variant="ghost" size="sm" onClick={reload}>{ui("重试", "Retry")}</Button>
        )}
      </div>
      <ul className="om-cells" aria-label={ui("宏观数据", "Economic data")}>
        {series.map((item, index) => {
          const label = seriesLabel(item);
          const shown = formatSeries(item);
          // Neutral and unjudged releases keep the default text color.
          const tone = shown && (item.tone === "bullish" || item.tone === "bearish") ? item.tone : undefined;
          const question = shown && typeof item.period === "string"
            ? ui(`研究${label}对市场的可能影响。官方统计数值：${shown.value}${shown.unit}；期间：${item.period}。请区分该数据事实、可能的影响与仍需验证的价格或宏观证据，不据此推定市场方向。`, `Research the possible market impact of ${label}. Value: ${shown.value}${shown.unit}. Period: ${item.period}. Separate the facts, possible implications and evidence still needed.`)
            : null;
          return (
            <li key={`${item.id}-${index}`}>
              <article className="om-cell" aria-label={label} data-missing={shown ? undefined : ""}>
                <h3>{label}</h3>
                <strong className="om-value" data-tone={tone}>
                  {shown ? <>{shown.value}<span>{shown.unit}</span></> : "—"}
                  {tone && <span className="ui-visually-hidden">{tone === "bullish" ? ui("利好", "Bullish") : ui("利空", "Bearish")}</span>}
                </strong>
                <time dateTime={typeof item.period === "string" ? item.period : undefined}>{shortPeriod(item.period)}</time>
                {question && (
                  <Link className="official-research" to={`/research?${new URLSearchParams({ question })}`} aria-label={ui("研究影响", "Research impact")} title={ui(`研究${label}的影响`, `Research the impact of ${label}`)}>
                    <ArrowUpRight size={14} aria-hidden="true" />
                  </Link>
                )}
              </article>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function filingName(form: string) {
  const names: Record<string, string> = {
    "10-K": ui("年度报告", "Annual report"),
    "10-Q": ui("季度报告", "Quarterly report"),
    "8-K": ui("重大事项", "Current report"),
    "6-K": ui("境外公司报告", "Foreign issuer report"),
    "20-F": ui("境外公司年报", "Foreign issuer annual report"),
    "4": ui("内部人申报", "Insider filing"),
    "3": ui("内部人初始申报", "Initial insider filing"),
    "5": ui("内部人年度申报", "Annual insider filing"),
    "S-1": ui("注册申报", "Registration filing"),
    "DEF 14A": ui("股东委托书", "Proxy statement"),
    "13F-HR": ui("机构申报", "Institutional filing"),
    "SC 13G": ui("股权申报", "Ownership filing"),
    "SC 13D": ui("股权申报", "Ownership filing"),
  };
  const label = names[form.replace(/\/A$/, "")];
  return label ?? ui("证券申报", "Securities filing");
}

export function CompanyFilings({ symbol }: { symbol: string }) {
  const ticker = symbol.trim().toUpperCase();
  const path = /^[A-Z][A-Z0-9.-]{0,14}$/.test(ticker)
    ? `/api/filings?${new URLSearchParams({ symbol: ticker })}`
    : null;
  const { value, loading, failed, reload } = useOfficialData<Filing>(path);
  if (!path) return null;
  const items =
    value?.status === "unavailable"
      ? []
      : (value?.items || [])
          .filter(
            (item) =>
              typeof item?.form === "string" &&
              /^[A-Z0-9][A-Z0-9 /.-]{0,24}$/.test(item.form),
          )
          .slice(0, 5);
  const status = loading
    ? ui("读取中", "Loading")
    : statusLabel(value?.status, value?.stale);
  const question = items.length
    ? [
        ui(`研究 ${ticker} 的公开公司申报。`, `Research ${ticker}’s public filings.`),
        ...items.map((item) => {
          const date = item.date || ui("未提供", "date unavailable");
          return ui(`${item.form}，申报日期 ${date}`, `${item.form}, filed ${date}`);
        }),
        ui(
          "当前仅取得申报元数据，未读取全文。请先区分已知事实和待核实内容，判断可能影响前应核对申报全文及价格数据，不推定利多或利空。",
          "Only filing details are available here. Separate confirmed facts from open questions. Check the full filings and price data before assessing any bullish or bearish implications.",
        ),
      ]
        .join("\n")
        .slice(0, 1900)
    : "";
  return (
    <section
      className="official-filings"
      aria-label={`${ticker} ${ui("公司申报", "filings")}`}
      aria-busy={loading}
    >
      <header className="of-heading">
        <h2>
          {ticker}
        </h2>
        <div className="of-heading-actions">
          {status && (
            <span className="om-status" role="status">
              {status}
            </span>
          )}
          {!loading && (failed || value?.status === "unavailable") && (
            <Button type="button" variant="ghost" size="sm" onClick={reload}>{ui("重试", "Retry")}</Button>
          )}
          {question && (
            <Link
              className="official-research"
              to={`/research?${new URLSearchParams({ symbol: ticker, question })}`}
            >
              {ui("研究披露", "Research filings")}
              <ArrowUpRight size={12} aria-hidden="true" />
            </Link>
          )}
        </div>
      </header>
      {items.length ? (
        <ul className="of-list">
          {items.map((item, index) => {
            const date = /^\d{4}-\d{2}-\d{2}$/.test(item.date)
              ? item.date
              : "—";
            const contents = (
              <>
                <FileText size={15} aria-hidden="true" />
                <span className="of-name">{filingName(item.form)}</span>
                <span className="of-form">{item.form}</span>
                <time dateTime={date === "—" ? undefined : date}>{date}</time>
              </>
            );
            return (
              <li key={`${item.id || item.form}-${index}`}>
                <div className="of-record">{contents}</div>
              </li>
            );
          })}
        </ul>
      ) : (
        <p className="of-empty">
          {loading
            ? ui("正在读取申报…", "Loading filings…")
            : value?.status === "ready"
              ? ui("暂无近期申报", "No recent filings")
              : ui("申报暂不可用", "Filings unavailable")}
        </p>
      )}
    </section>
  );
}
