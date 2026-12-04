import { Inspector } from "./ui/Inspector";
import { Segmented } from "./ui/Segmented";
import { Button } from "./ui/button";
import { useSearchParams } from "react-router-dom";
import { Section } from "./ui/Section";
import { StateLine } from "./ui/StateLine";
import { fieldError } from "./ui/Motion";
import { lazy, Suspense, useEffect, useState } from "react";
import { ChevronDown, ArrowRight, CalendarDays, FileSearch, Filter, Search } from "lucide-react";
import { ui } from "../i18n";
import type { DisclosureDataset } from "../lib/disclosures";
import { count, datasetName } from "../features/disclosures/disclosureFormat";
import { useDisclosures } from "../features/disclosures/hooks/useDisclosures";
import { InsightOverview } from "../features/disclosures/components/InsightOverview";
import { Form4Table } from "../features/disclosures/components/Form4Table";
import { FilingTable } from "../features/disclosures/components/FilingTable";
import { DataFooter } from "../features/disclosures/components/DataFooter";
import { SourceDetails } from "../features/disclosures/components/SourceDetails";
import "../styles/disclosure-research.css";

const CompanyFilings = lazy(() => import("./OfficialMarketData").then(module => ({ default: module.CompanyFilings })));

export default function DisclosureResearch() {
  const [params, setParams] = useSearchParams();
  const candidate = params.get("dataset");
  const dataset: DisclosureDataset = candidate === "insiders" || candidate === "offexchange" ? candidate : "congress";
  const ticker = params.get("symbol") || "";
  const appliedSymbol = /^[A-Z][A-Z0-9.-]{0,14}$/.test(ticker) ? ticker : "";
  const [symbol, setSymbol] = useState(appliedSymbol);
  const search = params.get("q") || "";
  const setDataset = (value: DisclosureDataset) => setParams(previous => {
    const next = new URLSearchParams(previous);
    next.set("dataset", value); next.delete("q"); return next;
  }, { replace: true });
  const setSearch = (value: string) => setParams(previous => {
    const next = new URLSearchParams(previous);
    if (value) next.set("q", value); else next.delete("q"); return next;
  }, { replace: true });
  const [symbolError, setSymbolError] = useState("");
  useEffect(() => {
    if (symbolError) {
      const field = document.getElementById("disclosure-symbol");
      if (field) fieldError(field, symbolError);
    }
  }, [symbolError]);
  const { result, setResult, loading, error, load } = useDisclosures(dataset, appliedSymbol);

  useEffect(() => { setSymbol(appliedSymbol); }, [appliedSymbol]);

  function submitSymbol(event: React.FormEvent) {
    event.preventDefault();
    if (loading) return;
    const next = symbol.trim().toUpperCase();
    if (next && !/^[A-Z][A-Z0-9.-]{0,14}$/.test(next)) {
      setSymbolError(ui("请输入有效美股代码，例如 NVDA 或 BRK.B。", "Enter a valid US ticker, for example NVDA or BRK.B."));
      return;
    }
    setSymbolError("");
    if (next === appliedSymbol) { void load(next); return; }
    setResult(null);
    setParams(previous => {
      const updated = new URLSearchParams(previous);
      if (next) updated.set("symbol", next); else updated.delete("symbol");
      return updated;
    }, { replace: true });
  }

  const rows = (result?.rows || []).filter(
    (row) =>
      !search.trim() ||
      `${row.ticker} ${row.actor} ${row.role} ${row.rawAction}`
        .toLocaleLowerCase()
        .includes(search.trim().toLocaleLowerCase()),
  );
  const sourcePeriod =
    result?.source?.periodLabel ||
    result?.rows.find((row) => row.sourcePeriod)?.sourcePeriod;
  const statusLabel = loading
    ? ui("读取中", "Loading")
    : error
      ? ui("请求失败", "Request failed")
      : result?.status === "ready"
        ? ui("已更新", "Updated")
        : result?.status === "stale"
          ? ui("数据已过期", "Stale data")
          : result?.status === "unconfigured"
            ? ui("暂无数据", "No data yet")
            : result?.status === "unavailable"
              ? ui("暂不可用", "Unavailable")
              : ui("等待读取", "Waiting to load");

  return (
    <main className="disclosure-research">
      {/* One compact row: dataset on the left, ticker query and status on the right. */}
      <div className="dr-toolbar">
        <div className="dr-tabs"><Segmented size="sm" label={ui("披露数据类型", "Disclosure dataset")} value={dataset} onChange={value => setDataset(value as DisclosureDataset)} items={(["congress", "insiders", "offexchange"] as const).map(value => ({ value, label: datasetName(value) }))} /></div>
        <div className="dr-filters dr-query">
          <form onSubmit={submitSymbol}>
            <label htmlFor="disclosure-symbol" className="ui-visually-hidden">{ui("美股代码", "US ticker")}</label>
            <div className="dr-symbol-field">
              <Search size={15} aria-hidden="true" />
              <input
                id="disclosure-symbol"
                name="symbol"
                spellCheck={false}
                autoCapitalize="characters"
                value={symbol}
                onChange={(event) => {
                  setSymbol(event.target.value.toUpperCase());
                  setSymbolError("");
                }}
                aria-invalid={Boolean(symbolError)}
                aria-describedby={symbolError ? "disclosure-symbol-error" : undefined}
                maxLength={15}
                placeholder={ui("全部标的，如 NVDA", "All tickers, e.g. NVDA")}
                autoComplete="off"
              />
              <Button disabled={loading} aria-busy={loading} type="submit" variant="ghost" size="icon" aria-label={ui("查询", "Search")} title={ui("查询", "Search")}>
                {loading ? <span className="ui-spinner" aria-hidden="true" /> : <ArrowRight size={16} aria-hidden="true" />}
              </Button>
            </div>
            {symbolError && (
              <div><span id="disclosure-symbol-error" className="ui-visually-hidden" data-mk-error>{symbolError}</span><StateLine kind="error">{symbolError}</StateLine></div>
            )}
          </form>
        </div>
        <div className="dr-source-bar">
          <span className="dr-status" data-tone={result?.status === "ready" ? "accent" : error || result?.status === "unavailable" || result?.status === "stale" ? "warn" : undefined}>
            {statusLabel}
          </span>
        </div>
      </div>

      {error && <div className="dr-notice"><StateLine kind="error" action={{ label: ui("重试", "Retry"), onClick: () => { void load(); } }}>{error}</StateLine></div>}
      {result?.message && (
        <div className="dr-notice">
          <StateLine kind={result.status === "stale" || result.status === "unavailable" ? "error" : "empty"}>{result.message}</StateLine>
        </div>
      )}
      {sourcePeriod && (
        <div className="dr-source-period" role="note">
          <CalendarDays size={14} aria-hidden="true" />
          <p>{sourcePeriod}</p>
        </div>
      )}

      {/* Main column: filings, insight tiles, active tickers, raw records. Collection facts are the inspector from 1180. */}
      <div className="dr-layout">
        <div className="dr-main">
          {appliedSymbol && <><Suspense fallback={null}><CompanyFilings symbol={appliedSymbol} /></Suspense><Form4Table symbol={appliedSymbol} /></>}
          <InsightOverview
            insights={result?.insights}
            dataset={dataset}
            loading={loading && !result}
          />
          <Section variant="region"><details className="dr-records">
            <summary>
              <FileSearch size={17} aria-hidden="true" />
              <span>{ui("原始记录", "Raw records")}</span>
              <span>
                {result
                  ? ui(`${count(result.rows.length)} 条已载入`, `${count(result.rows.length)} loaded`)
                  : ui("尚未读取", "Not loaded yet")}
              </span>
              <ChevronDown size={17} aria-hidden="true" />
            </summary>
            <div className="dr-record-body">
              <div className="dr-filters dr-record-filters">
                <div className="dr-local-filter">
                  <label htmlFor="disclosure-search" className="ui-visually-hidden">{ui("在结果中筛选", "Filter loaded results")}</label>
                  <div>
                    <Filter size={14} aria-hidden="true" />
                    <input
                      id="disclosure-search"
                      value={search}
                      onChange={(event) => setSearch(event.target.value)}
                      placeholder={
                        dataset === "offexchange"
                          ? ui("输入股票代码", "Enter a ticker")
                          : ui("姓名、代码或职务", "Name, ticker or role")
                      }
                      autoComplete="off"
                    />
                  </div>
                </div>
                {result && ["ready", "stale"].includes(result.status) && <span className="dr-record-count">{ui(`${rows.length} / ${result.rows.length} 条记录`, `${rows.length} / ${result.rows.length} current records`)}</span>}
              </div>
              <div className="dr-results"><Section title={dataset === "offexchange" ? ui("场外成交数据", "Off-exchange volume")
                : dataset === "congress" ? ui("国会交易披露", "Congress trades") : ui("内部人交易披露", "Insider trades")} titleId="disclosure-results-title" variant="region">
                {loading && !result ? (
                  <StateLine kind="loading">{ui("正在读取公开数据…", "Loading public data…")}</StateLine>
                ) : rows.length ? (
                  <FilingTable rows={rows} dataset={dataset} />
                ) : (
                  <StateLine kind="empty">{search ? ui("没有匹配记录，修改筛选重试", "No matches; change the filter") : result?.status === "ready" ? ui("近期样本无匹配记录，可更换标的", "No match in the recent sample; try another ticker") : ui("尚未读取数据，可重新查询", "No data loaded; search again")}</StateLine>
                )}
              </Section></div>
            </div>
          </details></Section>
        </div>
        <Inspector className="dr-inspector" label={ui("数据口径与采集", "Basis and collection")}>
          <SourceDetails />
          <DataFooter result={result} appliedSymbol={appliedSymbol} />
        </Inspector>
      </div>
    </main>
  );
}
