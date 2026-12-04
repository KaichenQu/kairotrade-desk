import { ArrowDown, ArrowUp, ArrowUpDown } from "lucide-react";
import { Button } from "./ui/button";
import { PageHeader } from "./ui/PageHeader";
import { Section } from "./ui/Section";
import { StatTile, StatTiles } from "./ui/StatTile";
import { StateLine } from "./ui/StateLine";
import { Fragment, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { getLang, ui } from "../i18n";
import { fetchQuoteSnapshot, type Quote } from "../lib/api";
import { KEYS, readRaw, writeRaw } from "../lib/storage";
import { parseTradePlan, planState, planSummary, positionSize, quoteOffset, type PlanIssue, type PlanRow, type PlanState } from "../lib/tradePlan";
import "../styles/trade-plan.css";

type Feed = "ok" | "stale" | "pending" | "unavailable";
type View = PlanRow & { quote?: Quote; price?: number; q?: number; state: PlanState; feed: Feed; shares?: number; notional?: number };
type Quotes = { key: string; quotes: Record<string, Quote>; pending: string[]; loading: boolean; failed: boolean };

const BUDGET = /^\d+(\.\d{1,2})?$/;
const num = (value: number | undefined, digits: number) =>
  value === undefined ? "—" : value.toLocaleString(getLang() === "en" ? "en-US" : "zh-CN", { minimumFractionDigits: digits, maximumFractionDigits: digits });
const money = (value: number | undefined) => (value === undefined ? "—" : `$${num(value, 2)}`);
const pct = (value: number | undefined) => (value === undefined ? "—" : `${num(value, 1)}%`);
const signedPct = (value: number) => (Math.abs(value) < 0.05 ? "0%" : `${value > 0 ? "+" : "−"}${num(Math.abs(value), 1)}%`);
const bySymbol = (a: View, b: View) => (a.symbol < b.symbol ? -1 : a.symbol > b.symbol ? 1 : 0);
const stateLabel = (state: PlanState) =>
  ({ waiting: ui("待触发", "Waiting"), triggered: ui("已触发", "Triggered"), invalidated: ui("失效", "Invalidated"), reached: ui("已达", "Target reached"), unknown: ui("状态未知", "Unknown") })[state];
const directionLabel = (row: PlanRow) => (row.direction === "long" ? ui("做多", "Long") : ui("做空", "Short"));
const feedLabel = (feed: Feed) => ({ ok: "", stale: ui("行情已过期", "Quote stale"), pending: ui("行情待更新", "Quote not updated"), unavailable: ui("行情不可用", "Quote unavailable") })[feed];

function issueText(issue: PlanIssue): string {
  const { lineNumber: line, symbol } = issue;
  if (issue.flag === "duplicate") return ui(`第 ${line} 行 ${symbol}：已替换第 ${issue.previousLine} 行`, `Line ${line}, ${symbol}: replaces line ${issue.previousLine}`);
  if (issue.flag === "rMismatch") {
    const [supplied, computed] = [num(issue.suppliedR, 2), num(issue.computedR, 2)];
    return ui(`第 ${line} 行 ${symbol}：原文 R ${supplied}，重算 R ${computed}`, `Line ${line}, ${symbol}: supplied R ${supplied}, calculated R ${computed}`);
  }
  return {
    format: ui(`第 ${line} 行：格式无法识别`, `Line ${line}: unrecognized format`),
    price: ui(`第 ${line} 行：价格须大于 0`, `Line ${line}: prices must be above 0`),
    geometry: ui(`第 ${line} 行：止损和止盈须在入场价两侧`, `Line ${line}: stop and target must be on opposite sides of entry`),
    direction: ui(`第 ${line} 行：方向与价格位置不符`, `Line ${line}: direction conflicts with price levels`),
  }[issue.reason ?? "format"];
}

const quoteTime = (quote?: Quote) =>
  quote?.asOf ? <time dateTime={quote.asOf}>{new Date(quote.asOf).toLocaleString(getLang() === "en" ? "en-US" : "zh-CN", { year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false, timeZoneName: "short" })}</time> : ui("报价时间未知", "Quote time unknown");

function describe(view: View): string {
  return [
    view.symbol, directionLabel(view),
    `${ui("入场", "Entry")} ${num(view.entry, 2)}`, `${ui("止损", "Stop")} ${num(view.stop, 2)}`, `${ui("止盈", "Target")} ${num(view.target, 2)}`,
    `${ui("风险%", "Risk %")} ${pct(view.riskPct)}`, `${ui("盈利%", "Reward %")} ${pct(view.rewardPct)}`, `R ${num(view.computedR, 2)}`,
    `${ui("现价", "Current")} ${view.price === undefined ? ui("未知", "Unknown") : num(view.price, 2)}`, stateLabel(view.state),
    ...(view.quote?.asOf ? [`${ui("报价时间", "Quote time")} ${view.quote.asOf}`] : []), feedLabel(view.feed),
  ].filter(Boolean).join(ui("，", ", "));
}

function RangeChart({ views }: { views: View[] }) {
  const rowsBox = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [tip, setTip] = useState<{ symbol: string; top: number } | null>(null);
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) => setWidth(Math.floor(entry.contentRect.width)));
    observer.observe(rowsBox.current!);
    return () => observer.disconnect();
  }, []);
  const narrow = width < 480;
  const [rowHeight, left, right] = narrow ? [44, 96, 48] : [32, 112, 52];
  const plot = width - left - right;
  const a = Math.max(...views.map(view => view.riskPct));
  const b = Math.max(...views.map(view => view.rewardPct));
  const x = (value: number) => left + ((value + a) / (a + b)) * plot;
  const height = views.length * rowHeight;
  // Ticks in priority order (zero, ends, midpoints); a lower-priority label that would sit within 8px of a kept one is dropped.
  const ticks: { value: number; anchor: "start" | "middle" | "end"; from: number; to: number }[] = [];
  for (const [value, anchor] of [[0, "middle"], [-a, "start"], [b, "end"], ...(plot >= 400 ? [[-a / 2, "middle"], [b / 2, "middle"]] : [])] as [number, "start" | "middle" | "end"][]) {
    const textWidth = signedPct(value).length * 6.5;
    const from = anchor === "start" ? x(value) : anchor === "end" ? x(value) - textWidth : x(value) - textWidth / 2;
    if (ticks.every(tick => from + textWidth + 8 <= tick.from || from >= tick.to + 8)) ticks.push({ value, anchor, from, to: from + textWidth });
  }
  const show = (symbol: string, row: Element) => {
    const rowBox = row.getBoundingClientRect();
    setTip({ symbol, top: rowBox.bottom - panel.current!.getBoundingClientRect().top + 8 });
  };
  const active = views.find(view => view.symbol === tip?.symbol);
  return (
    <div className="tp-chart-body" ref={panel}>
      <svg className="tp-axis" width={width} height={28} aria-hidden="true">
        {width > 0 && ticks.map(tick => (
          <g key={tick.value}>
            <text x={x(tick.value)} y={12} textAnchor={tick.anchor}>{signedPct(tick.value)}</text>
            <line x1={x(tick.value)} x2={x(tick.value)} y1={20} y2={24} />
          </g>
        ))}
        {width > 0 && <line className="tp-zero" x1={x(0)} x2={x(0)} y1={20} y2={28} />}
      </svg>
      <div className="tp-rows" ref={rowsBox}>
        <svg role="group" aria-label={ui("交易计划区间图", "Trade plan ranges")} width={width} height={height} viewBox={`0 0 ${width} ${height}`}>
          <defs>
            <pattern id="tp-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><line x1="0" y1="0" x2="0" y2="6" /></pattern>
            <clipPath id="tp-label-clip"><rect x="0" y="0" width={left - 8} height={height} /></clipPath>
          </defs>
          {width > 0 && views.map((view, index) => {
            const top = index * rowHeight;
            const cy = top + rowHeight / 2;
            const [stopX, zeroX, targetX] = [x(-view.riskPct), x(0), x(view.rewardPct)];
            const reached = view.state === "reached";
            const fade = view.state === "invalidated" ? 0.4 : 1;
            let marker: ReactNode = null;
            if (view.q !== undefined) {
              const className = view.feed === "stale" ? "tp-marker is-stale" : "tp-marker";
              marker = view.q < -a ? <polygon className={className} points={`${left},${cy} ${left + 6},${cy - 4} ${left + 6},${cy + 4}`} />
                : view.q > b ? <polygon className={className} points={`${width - right},${cy} ${width - right - 6},${cy - 4} ${width - right - 6},${cy + 4}`} />
                : <path className={className} d={`M${x(view.q)},${cy - 4}l4,4l-4,4l-4,-4z`} />;
            }
            return (
              <g key={view.symbol} role="img" tabIndex={0} data-symbol={view.symbol} className={`tp-row is-${view.state}`} aria-label={describe(view)}
                aria-describedby={tip?.symbol === view.symbol ? "tp-tooltip" : undefined}
                onPointerEnter={event => show(view.symbol, event.currentTarget)} onClick={event => show(view.symbol, event.currentTarget)} onFocus={event => show(view.symbol, event.currentTarget)}
                onPointerLeave={() => setTip(null)} onBlur={() => setTip(null)} onKeyDown={event => { if (event.key === "Escape") setTip(null); }}>
                <rect className="tp-row-bg" x={0} y={top} width={width} height={rowHeight} />
                <line className="tp-rule" x1={0} x2={width} y1={top + rowHeight - 0.5} y2={top + rowHeight - 0.5} />
                <rect className="tp-risk" x={stopX} y={cy - 4} width={zeroX - stopX} height={8} fillOpacity={fade} />
                <rect className="tp-reward" x={zeroX} y={cy - 4} width={targetX - zeroX} height={8} fillOpacity={fade} />
                {fade < 1 && <rect x={stopX} y={cy - 4} width={targetX - stopX} height={8} fill="url(#tp-hatch)" />}
                <line className="tp-cap-risk" x1={stopX} x2={stopX} y1={cy - 6} y2={cy + 6} />
                <line className="tp-cap-reward" x1={targetX} x2={targetX} y1={cy - (reached ? 8 : 6)} y2={cy + (reached ? 8 : 6)} strokeWidth={reached ? 2 : 1} />
                {marker}
                <text className="tp-symbol" x={0} y={cy - (narrow ? 3 : 2)} clipPath="url(#tp-label-clip)">{view.symbol}</text>
                <text className="tp-state" x={0} y={cy + (narrow ? 13 : 12)} clipPath="url(#tp-label-clip)">{/* The 88px phone gutter cannot fit the stale suffix; the hollow marker, tooltip and table still say it. */}
                  {/* An unknown state is a missing quote, which the notice above already counts; the row's aria-label and the tooltip keep it. */}
                  {[view.state !== "unknown" && stateLabel(view.state), view.feed === "stale" && !narrow && feedLabel("stale")].filter(Boolean).join(" ")}</text>
                <text className="tp-r" x={width} y={cy + 4} textAnchor="end">{num(view.computedR, 2)}</text>
                <rect className="tp-focus" x={2} y={top + 2} width={width - 4} height={rowHeight - 4} />
              </g>
            );
          })}
          {width > 0 && <line className="tp-zero" x1={x(0)} x2={x(0)} y1={0} y2={height} />}
        </svg>
      </div>
      {tip && active && (
        <div id="tp-tooltip" role="tooltip" className="tp-tooltip material-float" style={{ top: tip.top }}>
          <strong className="tp-tooltip-title"><span>{active.symbol}</span>{" "}<span>{directionLabel(active)}</span>{" "}<span>{stateLabel(active.state)}</span></strong>
          <dl>
            <dt>{ui("入场", "Entry")}</dt><dd>{num(active.entry, 2)}</dd>
            <dt>{ui("止损", "Stop")}</dt><dd>{num(active.stop, 2)}</dd>
            <dt>{ui("止盈", "Target")}</dt><dd>{num(active.target, 2)}</dd>
            <dt>{ui("风险金额", "Risk amount")}</dt><dd>{money(active.risk)} / {pct(active.riskPct)}</dd>
            <dt>{ui("盈利金额", "Reward amount")}</dt><dd>{money(active.reward)} / {pct(active.rewardPct)}</dd>
            <dt>{ui("重算 R", "Calculated R")}</dt><dd>{num(active.computedR, 2)}</dd>
            {active.flags.includes("rMismatch") && <><dt>{ui("原文 R", "Supplied R")}</dt><dd>{num(active.suppliedR, 2)}</dd></>}
            <dt>{ui("现价", "Current")}</dt><dd>{active.price === undefined ? ui("未知", "Unknown") : num(active.price, 2)}</dd>
            <dt>{ui("现价偏移", "Current offset")}</dt><dd>{active.q === undefined ? "—" : signedPct(active.q)}</dd>
            <dt>{ui("报价时间", "Quote time")}</dt><dd>{active.quote ? quoteTime(active.quote) : ui("未知", "Unknown")}{active.feed === "stale" && ` ${feedLabel("stale")}`}</dd>
          </dl>
        </div>
      )}
    </div>
  );
}

type Column = { key: string; label: string; value: (view: View) => number | string | undefined; cell: (view: View) => ReactNode; className?: string };

export default function TradePlanPage() {
  const [text, setText] = useState(() => readRaw(KEYS.tradePlanText) ?? "");
  const [parsedText, setParsedText] = useState(text);
  const [composing, setComposing] = useState(false);
  const [budgetText, setBudgetText] = useState(() => readRaw(KEYS.tradePlanRisk) ?? "");
  const [saveFailed, setSaveFailed] = useState(false);
  const [sort, setSort] = useState({ key: "r", asc: false });
  const [retry, setRetry] = useState(0);
  const [feed, setFeed] = useState<Quotes>({ key: "", quotes: {}, pending: [], loading: false, failed: false });

  useEffect(() => {
    if (composing) return;
    const timer = setTimeout(() => setParsedText(text), 150);
    return () => clearTimeout(timer);
  }, [text, composing]);
  const { rows, issues } = useMemo(() => parseTradePlan(parsedText), [parsedText]);
  const symbolKey = rows.map(row => row.symbol).sort().join(",");

  useEffect(() => {
    if (!symbolKey) {
      setFeed({ key: "", quotes: {}, pending: [], loading: false, failed: false });
      return;
    }
    const symbols = symbolKey.split(",");
    let live = true;
    let timer: number | undefined;
    const load = async (followUp: boolean) => {
      setFeed(previous => ({ ...previous, loading: true }));
      const batches: string[][] = [];
      for (let start = 0; start < symbols.length; start += 50) batches.push(symbols.slice(start, start + 50)); // server cap per request
      const results = await Promise.allSettled(batches.map(batch => fetchQuoteSnapshot(batch)));
      if (!live) return;
      const quotes: Record<string, Quote> = {};
      const pending: string[] = [];
      let wait = 0;
      for (const result of results) {
        if (result.status === "rejected") continue;
        Object.assign(quotes, result.value.quotes);
        pending.push(...(result.value.pending ?? []));
        wait = Math.max(wait, result.value.retryAfterSeconds ?? 60);
      }
      setFeed(previous => {
        const retained = Object.fromEntries(symbols.filter(symbol => previous.quotes[symbol]).map(symbol => [symbol, { ...previous.quotes[symbol], stale: true }]));
        return { key: symbolKey, quotes: { ...retained, ...quotes }, pending, loading: false, failed: results.some(result => result.status === "rejected") };
      });
      // One automatic follow-up for symbols the server is still fetching; after that only the retry button.
      if (followUp && pending.length) timer = window.setTimeout(() => void load(false), Math.max(1, wait) * 1000);
    };
    void load(true);
    return () => { live = false; window.clearTimeout(timer); };
  }, [symbolKey, retry]);

  const amount = Number(budgetText);
  const sizes = rows.map(row => positionSize(row, amount));
  const totalRisk = sizes.reduce((total, size, index) => total + (size?.shares ?? NaN) * rows[index].risk, 0);
  const budget = BUDGET.test(budgetText.trim()) && Number.isFinite(amount) && amount > 0 && Number.isFinite(totalRisk) ? amount : undefined;
  const budgetError = budgetText.trim() !== "" && budget === undefined;
  const views: View[] = rows.map((row, index) => {
    const quote = feed.quotes[row.symbol];
    const price = quote && Number.isFinite(quote.price) && quote.price > 0 ? quote.price : undefined;
    const waiting = feed.loading || feed.key !== symbolKey || feed.pending.includes(row.symbol);
    return {
      ...row, ...(budget === undefined ? {} : sizes[index]),
      ...(price === undefined ? {} : { quote, price, q: quoteOffset(row, price) }),
      state: planState(row, price),
      feed: price !== undefined ? (quote?.stale ? "stale" : "ok") : waiting ? "pending" : "unavailable",
    };
  });
  const chartOrder = [...views].sort((a, b) => b.computedR - a.computedR || bySymbol(a, b));
  const summary = planSummary(rows);
  const count = (feedState: Feed) => views.filter(view => view.feed === feedState).length;
  const [pendingCount, staleCount, unavailableCount] = [count("pending"), count("stale"), count("unavailable")];
  const notices = [
    pendingCount > 0 && ui(`${pendingCount} 条行情待更新`, `${pendingCount} quotes not updated`),
    staleCount > 0 && ui(`${staleCount} 条行情已过期`, `${staleCount} stale quotes`),
    unavailableCount > 0 && ui(`${unavailableCount} 条行情不可用`, `${unavailableCount} quotes unavailable`),
    views.length > 0 && views.every(view => view.state === "invalidated") && ui(`${views.length} 条计划失效`, `${views.length} plans invalidated`),
  ].filter(Boolean) as string[];
  const showRetry = feed.key === symbolKey && (feed.failed || feed.pending.length > 0 || unavailableCount > 0);

  const invalid = issues.filter(issue => issue.flag === "invalid");
  const warnings = issues.length - invalid.length;
  const lines = invalid.map(issue => issue.lineNumber);
  const report = (invalid.length ? ui(`${rows.length} 条，第 ${lines.join(ui("、", ", "))} 行无法识别`, `${rows.length} setups; unrecognized lines: ${lines.join(", ")}`) : ui(`${rows.length} 条`, `${rows.length} setups`))
    + (warnings ? ui(`，${warnings} 条提示`, `; ${warnings} warnings`) : "");
  const empty = text.trim() && parsedText.trim() ? ui("暂无有效计划", "No valid plans") : ui("暂无计划", "No plans");

  const changeText = (value: string) => { setText(value); setSaveFailed(!writeRaw(KEYS.tradePlanText, value)); };
  const columns: Column[] = [
    { key: "symbol", label: ui("代码", "Symbol"), value: view => view.symbol, cell: view => <>
      <strong>{view.symbol}</strong>
      <span className="tp-sub">{[directionLabel(view), view.state !== "unknown" && stateLabel(view.state), view.flags.includes("duplicate") && ui("重复代码", "Duplicate symbol"), view.flags.includes("rMismatch") && ui("R 不符", "R mismatch")].filter(Boolean).map((label, index) => <Fragment key={String(label)}>{index > 0 && " "}<span>{label}</span></Fragment>)}</span>
    </> },
    { key: "r", label: "R", className: "is-num is-strong", value: view => view.computedR, cell: view => num(view.computedR, 2) },
    { key: "current", label: ui("现价", "Current"), className: "is-num", value: view => view.price, cell: view => <>{num(view.price, 2)}{view.feed !== "ok" && <span className="tp-sub">{feedLabel(view.feed)}</span>}</> },
    { key: "entry", label: ui("入场", "Entry"), className: "is-num", value: view => view.entry, cell: view => num(view.entry, 2) },
    { key: "stop", label: ui("止损", "Stop"), className: "is-num", value: view => view.stop, cell: view => num(view.stop, 2) },
    { key: "target", label: ui("止盈", "Target"), className: "is-num", value: view => view.target, cell: view => num(view.target, 2) },
    { key: "riskPct", label: ui("风险%", "Risk %"), className: "is-num is-down", value: view => view.riskPct, cell: view => pct(view.riskPct) },
    { key: "rewardPct", label: ui("盈利%", "Reward %"), className: "is-num is-up", value: view => view.rewardPct, cell: view => pct(view.rewardPct) },
    ...(budget === undefined ? [] : [
      { key: "shares", label: ui("股数", "Shares"), className: "is-num", value: (view: View) => view.shares, cell: (view: View) => num(view.shares, 0) },
      { key: "notional", label: ui("名义金额", "Notional"), className: "is-num", value: (view: View) => view.notional, cell: (view: View) => money(view.notional) },
    ]),
  ];
  const sortColumn = columns.find(column => column.key === sort.key) ?? columns[columns.length - 1];
  const tableOrder = [...views].sort((a, b) => {
    const [first, second] = [sortColumn.value(a), sortColumn.value(b)];
    if (first === undefined || second === undefined) return first === second ? bySymbol(a, b) : first === undefined ? 1 : -1; // missing values last both ways
    const order = first < second ? -1 : first > second ? 1 : 0;
    return (sort.asc ? order : -order) || bySymbol(a, b);
  });

  return (
    <div className="tp-page">
      <PageHeader />
      <div className="tp-summary">
        <StatTiles label={ui("计划统计", "Plan statistics")}>
          <StatTile label={ui("条数", "Setups")} value={String(summary.count)} />
          <StatTile label={ui("R 中位数", "Median R")} value={summary.medianR === null ? "—" : num(summary.medianR, 2)} />
          <StatTile label={ui("≥2R 条数", "Setups ≥2R")} value={String(summary.atLeast2R)} />
          <StatTile label={ui("风险% 中位数", "Median risk %")} value={summary.medianRiskPct === null ? "—" : pct(summary.medianRiskPct)} />
          {budget !== undefined && <StatTile label={ui("总风险金额", "Total risk amount")} value={money(totalRisk)} />}
        </StatTiles>
      </div>
      {/* The chart leads: left of the plan text from 1024, above it below. */}
      <div className="tp-grid">
        <div className="tp-chart"><Section variant="region" title={ui("区间图", "Ranges")} actions={views.length > 0 ? <ul className="tp-legend"><li><i className="is-risk" />{ui("风险", "Risk")}</li><li><i className="is-reward" />{ui("盈利", "Reward")}</li><li><i className="is-current" />{ui("现价", "Current")}</li></ul> : undefined}>
          {views.length > 0 && (notices.length > 0 || showRetry) && <div className="tp-notices">
            {notices.map(notice => <p key={notice}>{notice}</p>)}
            {showRetry && <Button variant="outline" size="sm" type="button" aria-busy={feed.loading} onClick={() => setRetry(value => value + 1)}>{ui("重试行情", "Retry quotes")}</Button>}
          </div>}
          {views.length > 0 ? <RangeChart views={chartOrder} /> : <StateLine kind="empty">{ui("粘贴计划后显示区间图", "Paste a plan to show ranges")}</StateLine>}
        </Section></div>
        <div className="tp-input"><Section variant="region">
          <label htmlFor="tp-text">{ui("计划文本", "Plan text")}</label>
          <textarea id="tp-text" value={text} spellCheck={false}
            placeholder={ui("TXN 买入 277.06 / 止损 258.17 / 止盈 334.03，R 3.02", "TXN Buy 277.06 / Stop 258.17 / Target 334.03, R 3.02")}
            aria-invalid={invalid.length > 0} aria-describedby={issues.length ? "tp-issues" : undefined}
            onChange={event => changeText(event.target.value)}
            onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)}
            onPaste={event => {
              // A second whole-batch paste at the end of a non-empty last line starts on its own line, so batches add up.
              const field = event.currentTarget;
              const pasted = event.clipboardData.getData("text");
              const atEnd = field.selectionStart === field.value.length && field.selectionEnd === field.value.length;
              if (atEnd && pasted && field.value.split(/\r\n?|\n/).pop()?.trim() && !/^[\r\n]/.test(pasted)) {
                event.preventDefault();
                changeText(`${field.value}\n${pasted}`);
              }
            }} />
          <p className="tp-report" role="status" aria-live="polite">{report}</p>
          {issues.length > 0 && <ul id="tp-issues" className="tp-issues" aria-label={ui("解析问题", "Parse issues")}>
            {issues.map(issue => <li key={`${issue.lineNumber}-${issue.flag}`}>{issueText(issue)}</li>)}
          </ul>}
          <label htmlFor="tp-risk" className="tp-risk-label">{ui("每笔风险 $", "Risk per trade $")}</label>
          <input id="tp-risk" type="text" inputMode="decimal" autoComplete="off" value={budgetText} placeholder={ui("选填", "Optional")}
            aria-invalid={budgetError} aria-describedby={budgetError ? "tp-risk-error" : undefined}
            onChange={event => { setBudgetText(event.target.value); setSaveFailed(!writeRaw(KEYS.tradePlanRisk, event.target.value)); }} />
          {budgetError && <div id="tp-risk-error"><StateLine kind="error">{ui("输入大于 0 的金额，最多两位小数", "Enter an amount above 0 with up to two decimal places")}</StateLine></div>}
          {saveFailed && <StateLine kind="error">{ui("本机保存失败，刷新后可能丢失", "Local save failed; changes may be lost on refresh")}</StateLine>}
        </Section></div>
      </div>
      <div className="tp-details"><Section variant="region" title={ui("明细", "Details")}>
            {views.length > 0 ? <div className="tp-table-scroll" role="region" tabIndex={0} aria-label={ui("交易计划明细", "Trade plan details")}>
              <table className={budget === undefined ? "" : "has-money"}>
                <colgroup>{columns.map(column => <col key={column.key} className={`tp-col-${column.key}`} />)}</colgroup>
                <thead><tr>{columns.map(column => {
                  const current = sort.key === column.key;
                  const nextAsc = current ? !sort.asc : true;
                  return <th key={column.key} className={column.className} aria-sort={current ? (sort.asc ? "ascending" : "descending") : undefined}>
                    <Button variant="ghost" size="sm" type="button" aria-label={nextAsc ? ui(`按${column.label}升序`, `Sort ${column.label} ascending`) : ui(`按${column.label}降序`, `Sort ${column.label} descending`)}
                      onClick={() => setSort({ key: column.key, asc: nextAsc })}>
                      {column.label}{current ? (sort.asc ? <ArrowUp size={16} aria-hidden="true" /> : <ArrowDown size={16} aria-hidden="true" />) : <ArrowUpDown size={16} aria-hidden="true" />}
                    </Button>
                  </th>;
                })}</tr></thead>
                <tbody>{tableOrder.map(view => <tr key={view.symbol} data-symbol={view.symbol}>
                  {columns.map(column => <td key={column.key} className={column.className} data-col={column.key} data-label={column.label}>{column.cell(view)}</td>)}
                </tr>)}</tbody>
              </table>
            </div> : <StateLine kind="empty">{empty}</StateLine>}
      </Section></div>
    </div>
  );
}
