import { useAccountAccess } from "../lib/accountAccess";
// These components bring the indicator, watchlist and PA review styles; importing them above the desk sheets keeps the cascade order.
import StudioHeading from "../features/desk/components/StudioHeading";
import StudioCommandRow, { StudioPeriods } from "../features/desk/components/StudioCommandRow";
import StudioToolbar from "../features/desk/components/StudioToolbar";
import ChartFrame from "../features/desk/components/ChartFrame";
import { ChartNotices, ChartSource, LiveButton, ResearchLog } from "../features/desk/components/ChartFooter";
import DeskInspector from "../features/desk/components/DeskInspector";
import WatchColumn from "../features/desk/components/WatchColumn";
import { Watchlist, quoteOf, quoteSymbolFor, useWatchlistDrawer } from "./Watchlist";
import { WIDE, useMediaQuery } from "../lib/useMediaQuery";
import StateLine from "./ui/StateLine";
import { OverlayPresence } from "./ui/OverlayPresence";
import ResearchAside from "../features/desk/components/ResearchAside";
import ContextDock from "../features/desk/components/ContextDock";
import PageHeader from "./ui/PageHeader";
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import type { ChartHandle } from "./Chart";
import { sessionLevelLabel } from "./IndicatorManager";
import { INDICATOR_CATALOG, readIndicators, saveIndicators } from "../lib/indicators";
import { buildChartContext } from "../lib/chartContext";
import { SESSION_LEVEL_KEYS, readSessionLevels, saveSessionLevels, sessionLevels } from "../lib/sessionLevels";
import { DeskEventBand, useCalendar } from "./DeskEventChip";
import { useTheme } from "../contexts/ThemeContext";
import { useCredits } from "../contexts/CreditsContext";
import { getLang, ui } from "../i18n";
import { computeATR } from "../lib/helpers";
import { chartInstrument, chartSnapshotKey, defaultPeriod } from "../lib/chartCache";
import { linkedInstrument } from "../lib/symbolLookup";
import { fetchListingExchange } from "../lib/api";
import { useIntradaySparks } from "../lib/useIntradaySparks";
import { useSharedSelection } from "../lib/routeMotion";
import "../styles/desk-legacy.css";
import "../styles/chart-studio.css";
import { useDockLog } from "../features/desk/hooks/useDockLog";
import { useChartFeed } from "../features/desk/hooks/useChartFeed";
import { useLiveStream } from "../features/desk/hooks/useLiveStream";
import { useChartAnalysis } from "../features/desk/hooks/useChartAnalysis";


interface Props {
  useTradeNotes?: boolean;
  // The capsule's 形态 toggle, and the 截图分析 entry that opens the screenshot view.
  patterns?: boolean;
  // The capsule's 做空 toggle: short plans join the long ones.
  shortOn?: boolean;
  onScreenshot?: () => void;
  active?: boolean; // false while another desk tab is shown: the stream is stopped, not kept in the background
  onConnChange?: (connected: boolean) => void;
  onExchangeChange?: (exchange: string) => void;
}
export default function LivePane({
  useTradeNotes = false,
  patterns = false,
  shortOn = false,
  onScreenshot = () => undefined,
  active = true,
  onConnChange,
  onExchangeChange,
}: Props = {}) {
  const { theme } = useTheme();
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const selectShared = useSharedSelection();
  const calendar = useCalendar();
  const { triggerOutOfCredits } = useCredits();
  const access = useAccountAccess();
  const signedOut = !access.authenticated && !access.preview;
  const { docklogs, addLog } = useDockLog();
  const [paOpen, setPaOpen] = useState(false);
  const [chartType, setChartType] = useState<"candles" | "line">("candles");
  const [indicators, setIndicators] = useState(readIndicators);
  const quickEma = indicators.find(item => item.kind === "ema");
  const showEma = quickEma?.enabled || false;
  useEffect(() => { saveIndicators(indicators); }, [indicators]);
  const [sessionConfig, setSessionConfig] = useState(readSessionLevels);
  useEffect(() => { saveSessionLevels(sessionConfig); }, [sessionConfig]);
  const [showVolume, setShowVolume] = useState(true);
  const [dockOpen, setDockOpen] = useState(false);
  const chartRef = useRef<ChartHandle>(null);
  // Effect order below is today's: settings saves, feed (countdown, initial load, ab-* writes), ?symbol=, live, callbacks, cleanup, drawer.
  const feed = useChartFeed(searchParams, addLog);
  const {
    symbol, exchange, interval, symbolInput, setSymbolInput, bars, hoveredBar, setHoveredBar,
    connState, setConnState, snapshotState, error, setError, pending, delayed, volumeComplete, sourceAsOf, activeInstrument, loadHistory,
  } = feed;
  const anySessionLevel = sessionConfig.vwap || SESSION_LEVEL_KEYS.some(key => sessionConfig[key]);
  const computedSessionLevels = useMemo(() => (anySessionLevel ? sessionLevels(bars, interval, sessionConfig.orMinutes) : undefined), [bars, interval, sessionConfig.orMinutes, anySessionLevel]);
  // Levels currently drawn on the chart, named for reuse (e.g. chat requests).
  const lang = getLang();
  const enabledSessionLevels = useMemo(
    () => (computedSessionLevels?.levels ?? []).filter(level => sessionConfig[level.key]).map(level => ({ key: level.key, name: sessionLevelLabel(level.key), price: level.price })),
    [computedSessionLevels, sessionConfig, lang],
  );
  const drawnSessionLevels = useMemo(
    () => computedSessionLevels ? { lines: enabledSessionLevels.map(level => ({ key: level.key, title: level.name, price: level.price })), vwap: sessionConfig.vwap ? computedSessionLevels.vwap : null } : undefined,
    [computedSessionLevels, enabledSessionLevels, sessionConfig.vwap],
  );
  // Built at call time so the visible range is the one on screen when the question is sent.
  const chartContextNow = () => buildChartContext({
    symbol,
    interval,
    visibleRange: chartRef.current?.visibleRange(),
    indicators: [
      ...indicators.filter(item => item.enabled).map(item => `${item.name || INDICATOR_CATALOG.find(entry => entry.kind === item.kind)?.shortName || item.kind} ${item.params.period || ""}`.trim()),
      ...(sessionConfig.vwap && computedSessionLevels?.vwap ? ["VWAP"] : []),
    ],
    levels: enabledSessionLevels.map(level => ({ name: level.name, price: level.price })),
  });
  const lastBar = bars[bars.length - 1];
  const shownError = pending === 0
    ? ui("暂无行情", "No market data yet")
    : pending
    ? ui(`正在加载行情，${pending} 秒后重试`, `Loading market data; retrying in ${pending}s`)
    : error;
  // US keeps only daily bars and only signed-in reads fetch an exchange's other periods; a signed-in desk lands on US only
  // when the listing lookup failed.
  const usPeriodReason = access.authenticated
    ? ui("其他周期请输入完整代码，如 NYSE:KO", "For other periods enter the full code, e.g. NYSE:KO")
    : ui("登录后可看其他周期", "Sign in for other periods");
  const displayedBar = hoveredBar || lastBar;
  // The header reads the watchlist's quote; an instrument the store does not key shows the last close.
  const quoteSymbol = quoteSymbolFor(symbol, exchange);
  const storeItem = useIntradaySparks(quoteSymbol ? [quoteSymbol] : []).get(quoteSymbol ?? "");
  const quote = quoteSymbol ? quoteOf(storeItem, undefined, connState === "live" ? lastBar?.close : undefined) : null;
  const shown = quote?.price != null ? quote : null;
  const [viewReset, setViewReset] = useState(0);
  const atr = computeATR(bars);

  // Bumped by every code submit and instrument pick, not by a period click: a listing lookup applies only if nothing
  // newer was submitted or picked while it ran.
  const pickSeq = useRef(0);
  function pickInstrument(sym: string, ex: string, requested: string, source?: HTMLButtonElement) {
    pickSeq.current++;
    selectInstrument(sym, ex, requested, source);
  }

  function selectInstrument(sym: string, ex: string, requested: string, source?: HTMLButtonElement) {
    const current = activeInstrument.current;
    // A futures/stock switch re-opens on the new class's default period; within a class the period stays. US keeps only
    // daily bars (barQuery answers 400 for anything else), so a US pick falls to daily like a typed bare code.
    const iv = ex === "US" ? "1d" : defaultPeriod(sym) === defaultPeriod(current.symbol) ? requested : defaultPeriod(sym);
    const instrument = chartInstrument(sym, ex, iv);
    if (!instrument) return;
    const update = () => {
      // Picking the instrument already shown reloads it and brings the view back to its default position.
      if (chartSnapshotKey(instrument) === chartSnapshotKey(current)) setViewReset(count => count + 1);
      stopLive();
      activeInstrument.current = instrument;
      analysis.abort();
      feed.showInstrument(instrument);
      analysis.resetFor(ex, sym);
      setPaOpen(false);
      setHoveredBar(null);
      if (watchlistOpen) closeWatchlist();
      void loadHistory(sym, ex, iv);
    };
    const heading = symbolButton.current;
    if (source && heading && (sym !== current.symbol || ex !== current.exchange)) selectShared(source, heading, update);
    else update();
  }

  async function submitInstrument(event: React.FormEvent) {
    event.preventDefault();
    const raw = symbolInput.trim().toUpperCase();
    const open = activeInstrument.current;
    // The prefilled code is the open chart's symbol and keeps its exchange; anything else resolves like the command
    // palette and ?symbol= links: the typed exchange, else a favourite's, a sector tile's, a desk future's, else US.
    const found = raw === open.symbol ? open : linkedInstrument(raw);
    if (!found) {
      setError(ui("请输入有效代码，如 QCOM 或 NYSE:KO。", "Enter a valid symbol, e.g. QCOM or NYSE:KO."));
      return;
    }
    // Counted only once valid: an invalid code loads nothing, so a lookup already running still opens its chart.
    const seq = ++pickSeq.current;
    let ex = found.exchange;
    // Nothing named the exchange: a signed-in desk asks for the listing so intraday opens; a guest is daily-only anyway.
    if (ex === "US" && !raw.includes(":") && access.authenticated) {
      // The lookup can take up to 3 s, so the chart's loading state starts at the key press.
      setConnState("connecting");
      ex = await fetchListingExchange(found.symbol) ?? ex;
      if (pickSeq.current !== seq) return;
    }
    selectInstrument(found.symbol, ex, interval);
  }

  useEffect(() => {
    const raw = searchParams.get("symbol")?.trim();
    if (!raw) return;
    const instrument = linkedInstrument(raw);
    const open = activeInstrument.current;
    // The same instrument keeps its period; only a different one opens on the default.
    if (instrument && (instrument.symbol !== open.symbol || instrument.exchange !== open.exchange))
      pickInstrument(instrument.symbol, instrument.exchange, instrument.interval);
    // Handled: drop the param so a tab click, a later pick or a reload cannot snap the chart back, and searching it again re-adds it.
    setSearchParams(current => {
      const next = new URLSearchParams(current);
      next.delete("symbol");
      return next;
    }, { replace: true });
  }, [searchParams]);
  const live = useLiveStream(feed, active, addLog);
  const { isLive, reconnect, reconnectFailed, resume, startLive, stopLive } = live;
  const analysis = useChartAnalysis({
    initial: feed.initial.instrument, bars, symbol, exchange, interval, useTradeNotes, addLog, triggerOutOfCredits, chartContextNow,
  });
  const {
    aiOpen, setAiOpen, chartContextAttached, setChartContextAttached, liveContent, analysisError, verdict, signals,
    reasoning, isStreaming, liveAbortController, runAnalysis,
  } = analysis;
  useEffect(() => {
    onConnChange?.(connState === "live");
  }, [connState, onConnChange]);
  useEffect(() => {
    onExchangeChange?.(exchange);
  }, [exchange, onExchangeChange]);
  useEffect(
    () => () => {
      feed.dispose();
      live.dispose();
      analysis.abort();
    },
    [],
  );
  const { watchlistOpen, openWatchlist, symbolButton, closeWatchlist } = useWatchlistDrawer(active);
  // From 1180px the watchlist column and the inspector column sit beside the chart; narrower, the inspector is a bottom sheet.
  const wide = useMediaQuery(WIDE);
  const studioRef = useRef<HTMLDivElement>(null);
  const headRef = useRef<HTMLDivElement>(null);
  // The overlay legend starts under the headline, and the headline stops short of the floating view switch (App.tsx),
  // so both sizes are written as custom properties on .desk-live: a late layout settle (font swap) then never mutates the
  // studio, which the desk clock test watches; unchanged values are not rewritten.
  useEffect(() => {
    const live = studioRef.current?.parentElement, head = headRef.current;
    const capsule = live?.closest(".route-view")?.querySelector(".instrumentbar");
    const footer = live?.querySelector(".studio-chart-footer");
    if (!live || !head) return;
    const write = (name: string, value: string) => { if (live.style.getPropertyValue(name) !== value) live.style.setProperty(name, value); };
    const fit = () => {
      write("--desk-head-h", `${Math.ceil(head.offsetTop + head.offsetHeight)}px`);
      if (capsule) write("--desk-capsule-w", `${Math.ceil(capsule.getBoundingClientRect().width)}px`);
      // In a short window the source line shares the legend's line, and the legend stops before it.
      if (footer) write("--desk-footer-w", `${Math.ceil(footer.getBoundingClientRect().width)}px`);
      // The headline, the indicator legend under it and the view tools float over the plot's top band; in a short window
      // that band is more than the axis's 20% margin, and the latest candles would be drawn under it.
      const plot = live.querySelector("#chart");
      if (!plot) return;
      // Only boxes in the plot's upper half count: the source line sits at the bottom of a tall plot, and in a short window
      // the view tools sit in the tool row under it.
      const box = plot.getBoundingClientRect();
      const covers = [head, ...live.querySelectorAll(".studio-overlay-legend, .studio-zoom, .studio-chart-footer")].map(el => el.getBoundingClientRect()).filter(r => r.top < box.top + box.height / 2).map(r => r.bottom);
      chartRef.current?.clearTop(Math.max(...covers) - box.top);
    };
    const observer = new ResizeObserver(fit);
    observer.observe(head);
    if (capsule) observer.observe(capsule);
    if (footer) observer.observe(footer);
    const plot = live.querySelector("#chart");
    if (plot) observer.observe(plot);
    return () => observer.disconnect();
  }, []);

  return (
    <div className="desk-live">
      {wide && (
        <WatchColumn activeKey={`${exchange}:${symbol}`} currentInterval={interval} onSelect={pickInstrument} onOpenAll={openWatchlist} />
      )}
      <div className="chart-studio" ref={studioRef}>
        <PageHeader hidden />
        <DeskEventBand calendar={calendar} />
        <section className="studio-main" aria-label={ui("K 线研究","Chart studio")}>
          <ChartFrame
            chartRef={chartRef} bars={bars} symbol={symbol} instrument={`${exchange}:${symbol}`}
            seriesKey={chartSnapshotKey(activeInstrument.current)} viewReset={viewReset} theme={theme} interval={interval} chartType={chartType}
            indicators={indicators} drawnSessionLevels={drawnSessionLevels} showVolume={showVolume} setHoveredBar={setHoveredBar}
            connState={connState} signInRequired={feed.signInRequired} pendingShown={!watchlistOpen && pending !== null}
            onPriceScaleWidth={width => {
              const route = studioRef.current?.closest<HTMLElement>(".workspace-desk-route");
              const value = `${width}px`;
              if (route && width > 0 && route.style.getPropertyValue("--desk-scale") !== value) route.style.setProperty("--desk-scale", value);
            }}
            onReload={() => void loadHistory()}
            onAsk={() => {
              const chartContext = chartContextNow();
              navigate("/research", { state: { chartContext, symbol } });
            }}
            patterns={patterns} shortOn={shortOn} onScreenshot={onScreenshot}
          />
          <div className="studio-overlay-head" ref={headRef}>
            <StudioHeading
              symbolButton={symbolButton} watchlistOpen={watchlistOpen} onOpenWatchlist={openWatchlist}
              symbol={symbol} exchange={exchange} interval={interval} price={shown ? shown.price! : lastBar?.close}
              change={shown ? shown.change : null} changePct={shown ? shown.changePct : null} stale={shown?.stale ?? false}
              calendar={calendar} connState={connState} snapshotState={snapshotState} delayed={delayed}
              hoveredBar={hoveredBar} displayedBar={displayedBar} atr={atr}
            />
            <ChartNotices
              shownError={watchlistOpen ? "" : shownError} pending={pending}
              reconnect={reconnect} reconnectFailed={reconnectFailed} resume={resume} onStartLive={() => void startLive()}
            />
          </div>
          <ChartSource
            bars={bars} lastBar={lastBar} connState={connState} snapshotState={snapshotState} delayed={delayed}
            interval={interval} sourceAsOf={sourceAsOf}
          />
          <StudioToolbar
            periods={<StudioPeriods exchange={exchange} interval={interval} usPeriodReason={usPeriodReason}
              onPeriod={(id) => selectInstrument(symbol, exchange, id)} />}
            symbol={symbol} interval={interval} bars={bars} lastBar={lastBar} chartType={chartType} setChartType={setChartType}
            indicators={indicators} setIndicators={setIndicators}
            sessionConfig={sessionConfig} setSessionConfig={setSessionConfig} quickEma={quickEma} showEma={showEma}
            showVolume={showVolume} setShowVolume={setShowVolume}
            live={<LiveButton signedOut={signedOut} isLive={isLive} connState={connState} onToggleLive={() => (isLive ? stopLive() : void startLive())} />}
          />
        </section>
        {/* One inspector: a column beside the chart from 1180px, a bottom sheet below; the two asides inside keep their own labels. */}
        <DeskInspector>
          <ContextDock bars={bars} symbol={symbol} interval={interval} volumeComplete={volumeComplete} />
          <ResearchAside bars={bars} symbol={symbol} exchange={exchange} interval={interval}
            analysis={analysis} paOpen={paOpen} setPaOpen={setPaOpen}
            log={<ResearchLog dockOpen={dockOpen} setDockOpen={setDockOpen} docklogs={docklogs} reasoning={reasoning} signals={signals} />} />
        </DeskInspector>
      <OverlayPresence>{watchlistOpen && (
        <Watchlist onClose={closeWatchlist}
          activeKey={`${exchange}:${symbol}`} currentInterval={interval} onSelect={pickInstrument}
          header={<>
            <StudioCommandRow
              symbolInput={symbolInput} setSymbolInput={setSymbolInput}
              submitInstrument={submitInstrument}
            />
            {error && <StateLine kind="error">{error}</StateLine>}
          </>} />
      )}</OverlayPresence>
      </div>
    </div>
  );
}
