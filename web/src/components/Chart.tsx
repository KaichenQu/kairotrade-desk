import { forwardRef, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef } from "react";
import {
  createChart,
  CrosshairMode,
  isBusinessDay,
  LineStyle,
  LineType,
  TickMarkType,
  type IChartApi,
  type IPriceLine,
  type ISeriesApi,
  type Time,
  type LogicalRange,
} from "lightweight-charts";
import { type Bar } from "../lib/helpers";
import { calculateIndicator, createIndicator, normalizeIndicators, INDICATOR_CATALOG, type IndicatorConfig, type IndicatorLine } from "../lib/indicators";
import { lineLabel } from "../lib/indicatorLabels";
import { useMarketColors } from "../contexts/MarketColorContext";
import { getLang, ui } from "../i18n";
import { KEYS, readJSON, writeRaw } from "../lib/storage";
import { PHONE_DESK, SHORT_WINDOW, WIDE, useMediaQuery } from "../lib/useMediaQuery";
import { useDrawingLayer, type DrawingProps } from "../features/desk/drawings/useDrawingLayer";
import { useStructureLayer } from "../features/desk/structures/layer";
import type { Patterns } from "../features/desk/structures/useStructures";

interface ChartMarker {
  time: Time;
  position: string;
  color: string;
  shape: string;
  size: number;
}
export interface ChartHandle {
  zoomIn: () => void;
  zoomOut: () => void;
  fitContent: () => void;
  toggleCross: () => boolean;
  focus: () => void;
  visibleRange: () => { from: number; to: number } | null;
  // Pixels at the plot's top that floating controls cover; the price axis keeps the candles below them.
  clearTop: (px: number) => void;
}
export interface SessionLevelLines {
  lines: Array<{ key: string; title: string; price: number }>;
  vwap: Array<{ t: number; value: number }> | null;
}
interface Props {
  bars: Bar[];
  seriesKey?: string;
  // Bumped when the shown instrument is picked again: the view refits once, in the same commit as that pick.
  viewReset?: number;
  theme: "light" | "dark";
  isDaily: boolean;
  markers?: ChartMarker[];
  chartType?: "candles" | "line";
  showEma?: boolean;
  indicators?: IndicatorConfig[];
  sessionLevels?: SessionLevelLines;
  showVolume?: boolean;
  drawing: DrawingProps;
  // 形态: undefined while off; a null report draws nothing, failed shows its line in place of the levels.
  patterns?: Patterns;
  onHover?: (bar: Bar | null) => void;
  onPriceScaleWidth?: (width: number) => void;
  onChartReady?: (
    chart: IChartApi,
    candleSeries: ISeriesApi<"Candlestick">,
    emaSeries: ISeriesApi<"Line">,
    volSeries: ISeriesApi<"Histogram">,
  ) => void;
}
export interface Series {
  chart: IChartApi;
  candles: ISeriesApi<"Candlestick">;
  line: ISeriesApi<"Area">;
  average: ISeriesApi<"Line">;
  volume: ISeriesApi<"Histogram">;
}

type IndicatorSeries = ISeriesApi<'Line'> | ISeriesApi<'Histogram'>;
interface IndicatorChart {
  chart: IChartApi;
  series: Map<string, IndicatorSeries>;
  primary: IndicatorSeries | null;
  values: Map<string, number>;
}

// Bars of space after the last candle in the default view; it keeps the axis labels off the last candles.
const RIGHT_MARGIN = 6;
const defaultRange = (count: number) => ({ from: Math.max(0, count - 90), to: count - 1 + RIGHT_MARGIN });
const PANE_MIN = 64;
const MAIN_MIN = 160;
const PANE_STEP = 16;
// The default matches the .studio-indicator-canvas height in chart-studio.css.
const paneDefault = () => window.matchMedia(PHONE_DESK).matches ? 150 : 170;
const clampTo = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value));
function storedPaneHeights(): Record<string, number> {
  const raw = readJSON(KEYS.chartPaneHeights, {});
  const heights: Record<string, number> = {};
  if (raw && typeof raw === 'object') for (const [id, value] of Object.entries(raw)) if (typeof value === 'number' && Number.isFinite(value)) heights[id] = value;
  return heights;
}

function palette(theme: "light" | "dark") {
  document.documentElement.setAttribute("data-theme", theme);
  const style = getComputedStyle(document.documentElement);
  const context = document.createElement("canvas").getContext("2d")!;
  const color = (name: string, fallback: string, opacity = 1) => {
    context.clearRect(0, 0, 1, 1);
    context.fillStyle = fallback;
    context.fillStyle = style.getPropertyValue(name).trim() || fallback;
    context.fillRect(0, 0, 1, 1);
    const [red, green, blue, alpha] = context.getImageData(0, 0, 1, 1).data;
    return `rgba(${red},${green},${blue},${(alpha / 255) * opacity})`;
  };
  return {
    text: color("--chart-axis", "#6e6e73"),
    up: color("--up", "#1c7934"),
    down: color("--dn", "#cd0014"),
    upFill: color("--up", "#1c7934", 0.1),
    downFill: color("--dn", "#cd0014", 0.1),
    average: color("--ws-accent", "#0066cc"),
    crosshair: color("--ws-muted", "#424245", 0.6),
    volume: color("--chart-volume", "#c7c7cc"),
    levelPrior: color("--ws-ink", "#1d1d1f"),
    levelOvernight: color("--ws-muted", "#424245"),
    levelRange: color("--ws-accent", "#0066cc"),
    vwap: color("--warn", "#a84800"),
    drawing: color("--ws-accent", "#0066cc"),
    drawingFill: color("--ws-accent", "#0066cc", 0.12),
    drawingSurface: color("--panel", "#ffffff"),
    // 形态 structures, newest first: three colours apart from the drawing accent and the market up/down colours.
    structures: theme === "dark" ? ["#ff9f0a", "#bf5af2", "#63e6e2"] : ["#a84800", "#8944ab", "#007d74"],
    // Opacity of a structure's tint, alive then ended, set by eye so candles, grid and level labels stay readable.
    structureTint: theme === "dark" ? { alive: 0.14, ended: 0.08 } : { alive: 0.12, ended: 0.06 },
    entry: color("--ws-ink", "#1d1d1f"),
    stop: color("--dn", "#cd0014"),
    target: color("--up", "#1c7934"),
    muted: color("--ws-muted", "#424245"),
    font: style.getPropertyValue("--sans").trim() || "sans-serif",
  };
}
// The line takes the market colour of the loaded window's direction: first close to last close.
function trendLine(colors: ReturnType<typeof palette>, bars: Bar[]) {
  const rising = !bars.length || bars[bars.length - 1].close >= bars[0].close;
  return { lineColor: rising ? colors.up : colors.down, topColor: rising ? colors.upFill : colors.downFill };
}
function timeFor(bar: Bar, daily: boolean): Time {
  const date = new Date(bar.t * 1000);
  return daily
    ? {
        year: date.getUTCFullYear(),
        month: date.getUTCMonth() + 1,
        day: date.getUTCDate(),
      }
    : (bar.t as Time);
}
function timeKey(time: Time): string {
  return isBusinessDay(time)
    ? `${time.year}-${time.month}-${time.day}`
    : String(time);
}
function displayTime(time: Time): string {
  if (isBusinessDay(time)) return `${time.year}/${time.month}/${time.day}`;
  return new Date(Number(time) * 1000).toLocaleString(
    getLang() === "en" ? "en-US" : "zh-CN",
    {
      timeZone: "America/New_York",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    },
  );
}

function displayTick(time: Time, type: TickMarkType): string {
  if (type === TickMarkType.DayOfMonth) {
    const [date, timeZone] = isBusinessDay(time)
      ? [new Date(Date.UTC(time.year, time.month - 1, time.day)), "UTC"]
      : [new Date(Number(time) * 1000), "America/New_York"];
    const en = getLang() === "en";
    return date.toLocaleDateString(en ? "en-US" : "zh-CN", { timeZone, month: en ? "short" : "numeric", day: "numeric" });
  }
  return isBusinessDay(time)
            ? `${time.month}/${time.day}`
            : new Date(Number(time) * 1000).toLocaleTimeString(
                getLang() === "en" ? "en-US" : "zh-CN",
                {
                  timeZone: "America/New_York",
                  hour: "2-digit",
                  minute: "2-digit",
                  hour12: false,
                },
              )
}

const Chart = forwardRef<ChartHandle, Props>(function Chart(
  {
    bars,
    seriesKey = "",
    viewReset = 0,
    theme,
    isDaily,
    markers = [],
    chartType = "candles",
    showEma = true,
    indicators,
    sessionLevels,
    showVolume = true,
    drawing,
    patterns,
    onHover,
    onPriceScaleWidth,
    onChartReady,
  },
  ref,
) {
  const { marketColors } = useMarketColors();
  const locale = getLang() === "en" ? "en-US" : "zh-CN";
  // On a phone the series title label sits over the last bars; the legend above the chart already names each line.
  const narrow = useMediaQuery("(max-width: 599px)");
  // With 形态 on its level labels own the plot's right edge, where a title would sit under one; the legend names each line.
  const patternsOn = patterns !== undefined;
  const containerRef = useRef<HTMLDivElement>(null);
  const api = useRef<Series | null>(null);
  const topClear = useRef(0);
  const volumeShown = useRef(showVolume);
  volumeShown.current = showVolume;
  // The one writer of the price axis margins. At least 20% stays clear for the headline; a short plot gives the covered band
  // in pixels instead, capped at half the pane. The volume band under the candles (28%) then shrinks, down to 12%; in a
  // wide, short window (22%) it gives up twice what the top takes past 20%, down to 10%; with volume off the candles keep the
  // 10% floor. Below the 1180px desktop (WIDE) a short window goes down to 6%, so the candles keep over half the pane even on
  // a 344-412px-tall cover screen in landscape, and the volume band keeps at least 18px (its tallest bar about 16), rising
  // into the candles' lowest band. From 1180px the margins are the desktop's own.
  const fitTopMargin = () => {
    const chart = api.current?.chart;
    if (!chart) return;
    const height = chart.paneSize().height;
    const top = height ? Math.min(0.5, Math.max(0.2, topClear.current / height)) : 0.2;
    const short = window.matchMedia(SHORT_WINDOW).matches, wide = window.matchMedia(WIDE).matches;
    const bottom = !volumeShown.current ? 0.1
      : short ? Math.min(0.22, Math.max(wide ? 0.1 : 0.06, 0.68 - 2 * top))
      : Math.min(0.28, Math.max(0.12, 0.5 - top));
    // The volume band depends on the pane height too, so a resize that leaves both price margins clamped still re-sizes it.
    const volumeTop = 1 - (short && !wide && height ? Math.max(bottom, 0.02 + 18 / height) : bottom);
    const current = chart.priceScale("right").options().scaleMargins;
    const volume = volumeShown.current ? chart.priceScale("volume").options().scaleMargins : null;
    if (current.top === top && current.bottom === bottom && (!volume || volume.top === volumeTop)) return;
    chart.priceScale("right").applyOptions({ scaleMargins: { top, bottom } });
    if (volume) chart.priceScale("volume").applyOptions({ scaleMargins: { top: volumeTop, bottom: 0.02 } });
  };
  const barMap = useRef(new Map<string, Bar>());
  const stackRef = useRef<HTMLDivElement>(null);
  const candlePaneRef = useRef<HTMLDivElement>(null);
  const paneHeights = useRef<Record<string, number> | null>(null);
  const paneDrag = useRef<{ id: string; y: number; height: number } | null>(null);
  const paneFrame = useRef(0);
  const paneHosts = useRef(new Map<string, HTMLDivElement>());
  const paneApis = useRef(new Map<string, IndicatorChart>());
  const overlaySeries = useRef(new Map<string, IndicatorSeries>());
  const drawnLevels = useRef<{ chart: IChartApi; series: ISeriesApi<"Candlestick" | "Area">; handles: IPriceLine[]; vwap: ISeriesApi<"Line"> | null; signature: string } | null>(null);
  const syncingRange = useRef(false);
  const syncingCrosshair = useRef(false);
  const fallbackEma = useRef(createIndicator('ema'));
  const visibleBars = useMemo(() => {
    const grouped = new Map<string, Bar>();
    for (const bar of bars) {
      const key = timeKey(timeFor(bar, isDaily)), previous = grouped.get(key);
      grouped.set(key, previous && isDaily ? { ...previous, high: Math.max(previous.high, bar.high), low: Math.min(previous.low, bar.low), close: bar.close, volume: previous.volume + bar.volume } : bar);
    }
    return [...grouped.values()];
  }, [bars, isDaily]);
  const evaluated = useMemo(() => normalizeIndicators(indicators === undefined ? [{ ...fallbackEma.current, enabled: showEma }] : indicators)
    .filter(config => config.enabled).map(config => ({ config, result: calculateIndicator(visibleBars, config) })), [indicators, showEma, visibleBars]);
  const calculated = useMemo(() => evaluated.filter(item => !item.result.error), [evaluated]);
  const failed = evaluated.filter(item => item.result.error);
  const separate = calculated.filter(item => item.result.pane === 'separate');
  const overlay = calculated.filter(item => item.result.pane === 'overlay');
  const syncRange = (source: IChartApi, range: LogicalRange | null) => {
    if (!range || syncingRange.current) return;
    // A scroll past the right margin, from the main chart or a pane, is pulled back on every chart (fixRightEdge would drop
    // the margin); a view wider than the series stays.
    const shift = Math.min(range.to - (barMap.current.size - 1 + RIGHT_MARGIN), range.from);
    const target = shift > 0.5 ? { from: range.from - shift, to: range.to - shift } : range;
    syncingRange.current = true;
    try {
      for (const chart of [api.current?.chart, ...[...paneApis.current.values()].map(pane => pane.chart)]) {
        if (!chart || (chart === source && target === range)) continue;
        const current = chart.timeScale().getVisibleLogicalRange();
        if (!current || Math.abs(current.from - target.from) > 0.00001 || Math.abs(current.to - target.to) > 0.00001) chart.timeScale().setVisibleLogicalRange(target);
      }
    } finally { syncingRange.current = false; }
  };
  const syncCrosshair = (source: IChartApi, time?: Time) => {
    if (syncingCrosshair.current) return;
    syncingCrosshair.current = true;
    try {
      const main = api.current;
      const bar = time ? barMap.current.get(timeKey(time)) : undefined;
      hoverHandler.current?.(bar || null);
      if (main && source !== main.chart) {
        if (time && bar) main.chart.setCrosshairPosition(bar.close, time, main.candles);
        else main.chart.clearCrosshairPosition();
      }
      for (const pane of paneApis.current.values()) {
        if (pane.chart === source) continue;
        const value = time ? pane.values.get(timeKey(time)) : undefined;
        if (time && value !== undefined && pane.primary) pane.chart.setCrosshairPosition(value, time, pane.primary);
        else pane.chart.clearCrosshairPosition();
      }
    } finally { syncingCrosshair.current = false; }
  };
  // Pane heights are written straight to the DOM: React state per drag frame would redraw the legends for nothing the charts need.
  const paneNodes = () => [...(stackRef.current?.querySelectorAll<HTMLElement>('.studio-indicator-pane') ?? [])];
  const writeSeparator = (pane: HTMLElement, height: number, max: number) => {
    const bar = pane.querySelector<HTMLElement>('.studio-pane-sep');
    bar?.setAttribute('aria-valuenow', String(Math.round(height)));
    bar?.setAttribute('aria-valuemax', String(Math.round(max)));
  };
  const layoutPanes = () => {
    const candle = candlePaneRef.current;
    const panes = paneNodes();
    if (!candle || !panes.length) { if (candle) candle.style.height = ''; return; }
    candle.style.height = '';
    const base = candle.offsetHeight;
    if (!base) return;
    paneHeights.current ??= storedPaneHeights();
    const fallback = paneDefault();
    const total = base + fallback * panes.length;
    const heights = panes.map(pane => Math.max(PANE_MIN, paneHeights.current![pane.dataset.indicatorId ?? ''] ?? fallback));
    let excess = heights.reduce((sum, value) => sum + value, 0) - (total - MAIN_MIN);
    for (let index = heights.length - 1; index >= 0 && excess > 0; index--) {
      const cut = Math.min(excess, heights[index] - PANE_MIN);
      heights[index] -= cut;
      excess -= cut;
    }
    const used = heights.reduce((sum, value) => sum + value, 0);
    candle.style.height = `${total - used}px`;
    panes.forEach((pane, index) => {
      const canvas = pane.querySelector<HTMLElement>('.studio-indicator-canvas');
      if (canvas) canvas.style.height = `${heights[index]}px`;
      writeSeparator(pane, heights[index], total - MAIN_MIN - (used - heights[index]));
    });
  };
  const resizePane = (pane: HTMLElement, wanted: number) => {
    const candle = candlePaneRef.current;
    const canvas = pane.querySelector<HTMLElement>('.studio-indicator-canvas');
    if (!candle || !canvas) return 0;
    const current = canvas.offsetHeight, main = candle.offsetHeight;
    const max = Math.max(PANE_MIN, current + main - MAIN_MIN);
    const next = Math.round(clampTo(wanted, PANE_MIN, max));
    canvas.style.height = `${next}px`;
    candle.style.height = `${main + current - next}px`;
    writeSeparator(pane, next, max);
    return next;
  };
  const rememberPane = (id: string, height: number | null) => {
    const heights = paneHeights.current ??= storedPaneHeights();
    if (height === null) delete heights[id]; else heights[id] = height;
    writeRaw(KEYS.chartPaneHeights, JSON.stringify(heights));
  };
  const startPaneDrag = (event: React.PointerEvent<HTMLElement>, id: string) => {
    if (event.button !== 0) return;
    const canvas = event.currentTarget.closest('.studio-indicator-pane')?.querySelector<HTMLElement>('.studio-indicator-canvas');
    if (!canvas) return;
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
    paneDrag.current = { id, y: event.clientY, height: canvas.offsetHeight };
    event.currentTarget.classList.add('is-dragging');
    stackRef.current?.classList.add('is-resizing');
  };
  const movePaneDrag = (event: React.PointerEvent<HTMLElement>) => {
    const drag = paneDrag.current, pane = event.currentTarget.closest<HTMLElement>('.studio-indicator-pane');
    if (!drag || !pane) return;
    const wanted = drag.height + drag.y - event.clientY;
    cancelAnimationFrame(paneFrame.current);
    paneFrame.current = requestAnimationFrame(() => resizePane(pane, wanted));
  };
  const endPaneDrag = (event: React.PointerEvent<HTMLElement>) => {
    const drag = paneDrag.current, pane = event.currentTarget.closest<HTMLElement>('.studio-indicator-pane');
    if (!drag || !pane) return;
    cancelAnimationFrame(paneFrame.current);
    paneDrag.current = null;
    event.currentTarget.classList.remove('is-dragging');
    stackRef.current?.classList.remove('is-resizing');
    rememberPane(drag.id, resizePane(pane, drag.height + drag.y - event.clientY));
  };
  const keyPane = (event: React.KeyboardEvent<HTMLElement>, id: string) => {
    const step = event.key === 'ArrowUp' ? PANE_STEP : event.key === 'ArrowDown' ? -PANE_STEP : 0;
    const pane = event.currentTarget.closest<HTMLElement>('.studio-indicator-pane');
    const canvas = pane?.querySelector<HTMLElement>('.studio-indicator-canvas');
    if (!step || !pane || !canvas) return;
    event.preventDefault();
    rememberPane(id, resizePane(pane, canvas.offsetHeight + step));
  };
  const resetPane = (id: string) => { rememberPane(id, null); layoutPanes(); };
  const hoverHandler = useRef(onHover);
  hoverHandler.current = onHover;
  // Keyboard stepping feeds the same readout and crosshair as the pointer.
  const cursor = useRef(-1);
  const stepBar = (event: React.KeyboardEvent) => {
    const main = api.current;
    if (!main || !visibleBars.length || !["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const last = visibleBars.length - 1;
    const next = event.key === "Home" ? 0 : event.key === "End" ? last
      : Math.max(0, Math.min(last, (cursor.current < 0 ? last : cursor.current) + (event.key === "ArrowLeft" ? -1 : 1)));
    cursor.current = next;
    const bar = visibleBars[next];
    main.chart.setCrosshairPosition(bar.close, timeFor(bar, isDaily), chartType === "line" ? main.line : main.candles);
    hoverHandler.current?.(bar);
  };
  const clearCursor = () => {
    if (cursor.current < 0) return;
    cursor.current = -1;
    api.current?.chart.clearCrosshairPosition();
    hoverHandler.current?.(null);
  };
  // Survives the chart being rebuilt on a theme, locale or interval change.
  const crossHidden = useRef(false);
  const initialFit = useRef(false);
  const fittedReset = useRef(viewReset);
  const readyHandler = useRef(onChartReady);
  readyHandler.current = onChartReady;
  const priceScaleHandler = useRef(onPriceScaleWidth);
  priceScaleHandler.current = onPriceScaleWidth;

  const paneIds = separate.map(item => item.config.id).join('|');
  useLayoutEffect(() => {
    layoutPanes();
    let frame = 0;
    const onResize = () => { cancelAnimationFrame(frame); frame = requestAnimationFrame(layoutPanes); };
    window.addEventListener('resize', onResize);
    return () => { window.removeEventListener('resize', onResize); cancelAnimationFrame(frame); };
  }, [paneIds]);

  useEffect(() => {
    if (!containerRef.current) return;
    const colors = palette(theme);
    initialFit.current = false;
    const chart = createChart(containerRef.current, {
      autoSize: true,
      layout: {
        attributionLogo: false,
        background: { color: "transparent" },
        textColor: colors.text,
        fontFamily: colors.font,
        fontSize: 12,
      },
      grid: {
        vertLines: { visible: false },
        horzLines: { visible: false },
      },
      rightPriceScale: {
        borderVisible: false,
        // The desk's headline sits over the plot's top-left, so the latest candles keep 20% clear under it.
        scaleMargins: { top: 0.2, bottom: 0.28 },
        minimumWidth: 64,
      },
      timeScale: {
        borderVisible: false,
        lockVisibleTimeRangeOnResize: true,
        // Only a fixed left edge makes the library shift the first time label inside the axis instead of clipping it.
        fixLeftEdge: true,
        timeVisible: !isDaily,
        secondsVisible: false,
        rightOffset: RIGHT_MARGIN,
        barSpacing: 7,
        tickMarkFormatter: displayTick,
      },
      crosshair: {
        mode: crossHidden.current ? CrosshairMode.Hidden : CrosshairMode.Normal,
        vertLine: {
          color: colors.crosshair,
          style: LineStyle.Dashed,
          labelVisible: true,
        },
        horzLine: {
          color: colors.crosshair,
          style: LineStyle.Dashed,
          labelVisible: true,
        },
      },
      localization: { locale, timeFormatter: displayTime },
    });
    const candles = chart.addCandlestickSeries({
      upColor: colors.up,
      downColor: colors.down,
      wickUpColor: colors.up,
      wickDownColor: colors.down,
      borderVisible: false,
      priceLineVisible: false,
    });
    const line = chart.addAreaSeries({
      ...trendLine(colors, []),
      lineWidth: 2,
      lineType: LineType.Curved,
      bottomColor: "transparent",
      priceLineVisible: false,
      crosshairMarkerVisible: false,
      visible: false,
    });
    const average = chart.addLineSeries({
      color: colors.average,
      lineWidth: 1,
      priceLineVisible: false,
      lastValueVisible: false,
      crosshairMarkerVisible: false,
    });
    const volume = chart.addHistogramSeries({
      color: colors.volume,
      priceFormat: { type: "volume" },
      priceScaleId: "volume",
      lastValueVisible: false,
      priceLineVisible: false,
    });
    chart
      .priceScale("volume")
      .applyOptions({
        scaleMargins: { top: 0.72, bottom: 0.02 },
        borderVisible: false,
      });
    api.current = { chart, candles, line, average, volume };
    chart.subscribeCrosshairMove(param => syncCrosshair(chart, param.time));
    chart.timeScale().subscribeVisibleLogicalRangeChange(range => syncRange(chart, range));
    let frame = 0;
    const reportPriceScaleWidth = () => {
      cancelAnimationFrame(frame);
      // The chart updates its cached price scale width after the time scale size notification.
      frame = requestAnimationFrame(() => priceScaleHandler.current?.(chart.priceScale("right").width()));
      fitTopMargin();
    };
    chart.timeScale().subscribeSizeChange(reportPriceScaleWidth);
    reportPriceScaleWidth();
    // A height change alone (a fold to a shorter screen, an indicator pane) leaves the time scale's size alone, so the
    // margins are re-fitted from the chart element's own size, a frame later when autoSize has applied it.
    let fitFrame = 0;
    const heightWatch = new ResizeObserver(() => { cancelAnimationFrame(fitFrame); fitFrame = requestAnimationFrame(fitTopMargin); });
    heightWatch.observe(containerRef.current);
    readyHandler.current?.(chart, candles, average, volume);
    return () => {
      cancelAnimationFrame(frame);
      cancelAnimationFrame(fitFrame);
      heightWatch.disconnect();
      for (const pane of paneApis.current.values()) pane.chart.remove();
      paneApis.current.clear();
      overlaySeries.current.clear();
      chart.remove();
      api.current = null;
    };
  }, [isDaily]);

  useEffect(() => {
    const series = api.current;
    if (!series) return;
    const colors = palette(theme);
    series.chart.applyOptions({
      layout: {
        textColor: colors.text,
        fontFamily: colors.font,
      },
      crosshair: {
        vertLine: { color: colors.crosshair },
        horzLine: { color: colors.crosshair },
      },
      localization: { locale },
    });
    series.candles.applyOptions({
      upColor: colors.up,
      downColor: colors.down,
      wickUpColor: colors.up,
      wickDownColor: colors.down,
    });
    series.line.applyOptions(trendLine(colors, visibleBars));
    series.average.applyOptions({ color: colors.average });
    series.volume.applyOptions({ color: colors.volume });
  }, [theme, marketColors, isDaily, locale]);

  useEffect(() => { initialFit.current = false; cursor.current = -1; hoverHandler.current?.(null); }, [seriesKey]);

  useEffect(() => {
    const series = api.current;
    if (!series) return;
    const colors = palette(theme);
    barMap.current = new Map(visibleBars.map(bar => [timeKey(timeFor(bar, isDaily)), bar]));
    series.candles.setData(
      visibleBars.map((bar) => ({
        time: timeFor(bar, isDaily),
        open: bar.open,
        high: bar.high,
        low: bar.low,
        close: bar.close,
      })),
    );
    series.line.setData(
      visibleBars.map((bar) => ({
        time: timeFor(bar, isDaily),
        value: bar.close,
      })),
    );
    series.line.applyOptions(trendLine(colors, visibleBars));
    series.average.setData([]);
    series.volume.setData(
      visibleBars.map((bar) => ({
        time: timeFor(bar, isDaily),
        value: bar.volume,
      })),
    );
  }, [visibleBars, theme, marketColors, isDaily, seriesKey]);

  useEffect(() => {
    if (!api.current) return;
    const { candles, line, average, volume, chart } = api.current;
    candles.applyOptions({ visible: chartType === "candles" });
    line.applyOptions({ visible: chartType === "line" });
    average.applyOptions({ visible: false });
    volume.applyOptions({ visible: showVolume });
    // The line mode reads time only, so its horizontal crosshair and price label are hidden.
    const horzLine = chartType === "line" ? { visible: false, labelVisible: false } : { visible: true, labelVisible: true };
    chart.applyOptions({ crosshair: { horzLine } });
    fitTopMargin();
  }, [chartType, showEma, showVolume, theme, isDaily, bars.length]);
  useEffect(() => {
    api.current?.candles.setMarkers(
      markers as import("lightweight-charts").SeriesMarker<Time>[],
    );
  }, [markers, theme, isDaily]);

  useEffect(() => {
    const main = api.current;
    if (!main) return;
    const colors = palette(theme);
    const range = main.chart.timeScale().getVisibleLogicalRange();
    const padded = (line: IndicatorLine) => {
      const points = new Map(line.points.map(point => [point.t, point.value]));
      return visibleBars.map(bar => points.has(bar.t) ? { time: timeFor(bar, isDaily), value: points.get(bar.t)!, ...(line.type === 'histogram' ? { color: points.get(bar.t)! >= 0 ? colors.up : colors.down } : {}) } : { time: timeFor(bar, isDaily) });
    };
    const updateLines = (chart: IChartApi, existing: Map<string, IndicatorSeries>, lines: Array<{ key: string; line: IndicatorLine }>) => {
      const wanted = new Set(lines.map(item => item.key));
      for (const [key, series] of existing) if (!wanted.has(key)) { chart.removeSeries(series); existing.delete(key); }
      for (const { key, line } of lines) {
        let series = existing.get(key);
        if (!series) {
          series = line.type === 'histogram'
            ? chart.addHistogramSeries({ priceLineVisible: false, lastValueVisible: false, priceScaleId: 'right' })
            : chart.addLineSeries({ lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: true, priceScaleId: 'right' });
          existing.set(key, series);
        }
        series.applyOptions({ color: line.color, title: narrow || patternsOn ? '' : lineLabel(line) });
        series.setData(padded(line));
      }
    };
    updateLines(main.chart, overlaySeries.current, overlay.flatMap(({ config, result }) => result.lines.map(line => ({ key: `${config.id}:${line.key}`, line }))));
    const wanted = new Set(separate.map(item => item.config.id));
    for (const [id, pane] of paneApis.current) if (!wanted.has(id)) { pane.chart.remove(); paneApis.current.delete(id); }
    for (const { config, result } of separate) {
      let pane = paneApis.current.get(config.id);
      const host = paneHosts.current.get(config.id);
      if (!host) continue;
      if (!pane) {
        const chart = createChart(host, {
          autoSize: true,
          layout: { attributionLogo: false, background: { color: "transparent" }, textColor: colors.text, fontFamily: colors.font, fontSize: 12 },
          grid: { vertLines: { visible: false }, horzLines: { visible: false } },
          rightPriceScale: { borderVisible: false, minimumWidth: 64, scaleMargins: { top: 0.18, bottom: 0.12 } },
          timeScale: { borderVisible: false, lockVisibleTimeRangeOnResize: true, fixLeftEdge: true, timeVisible: !isDaily, secondsVisible: false, rightOffset: RIGHT_MARGIN, tickMarkFormatter: displayTick },
          crosshair: { mode: main.chart.options().crosshair.mode, vertLine: { color: colors.crosshair, style: LineStyle.Dashed }, horzLine: { color: colors.crosshair, style: LineStyle.Dashed } },
          localization: { locale, timeFormatter: displayTime },
        });
        pane = { chart, series: new Map(), values: new Map(), primary: null };
        paneApis.current.set(config.id, pane);
        chart.timeScale().subscribeVisibleLogicalRangeChange(value => syncRange(chart, value));
        // Data, option and size changes replay the pane's synced crosshair with a point but no pointer event; only real moves drive the readout.
        chart.subscribeCrosshairMove(param => { if (!param.point || param.sourceEvent) syncCrosshair(chart, param.time); });
      }
      pane.chart.applyOptions({ layout: { textColor: colors.text }, crosshair: { vertLine: { color: colors.crosshair }, horzLine: { color: colors.crosshair } }, localization: { locale } });
      updateLines(pane.chart, pane.series, result.lines.map(line => ({ key: line.key, line })));
      if (config.kind === 'rsi') {
        pane.chart.priceScale('right').applyOptions({ scaleMargins: { top: 0, bottom: 0 } });
        for (const series of pane.series.values()) series.applyOptions({ autoscaleInfoProvider: () => ({ priceRange: { minValue: 0, maxValue: 100 } }) });
      }
      pane.primary = pane.series.get(result.lines[0]?.key) || null;
      pane.values = new Map((result.lines[0]?.points || []).map(point => [timeKey(timeFor({ t: point.t } as Bar, isDaily)), point.value]));
      if (range) pane.chart.timeScale().setVisibleLogicalRange(range);
    }
    if (range) main.chart.timeScale().setVisibleLogicalRange(range);
  }, [calculated, visibleBars, isDaily, theme, marketColors, locale, narrow, patternsOn]);

  // Declared after the indicator effect, whose re-applied range would replace a fit queued before it.
  useEffect(() => {
    const scale = api.current?.chart.timeScale();
    if (!scale) return;
    if (!bars.length) { initialFit.current = false; return; }
    if (initialFit.current && fittedReset.current === viewReset) return;
    initialFit.current = true;
    fittedReset.current = viewReset;
    const fit = () => scale.setVisibleLogicalRange(defaultRange(barMap.current.size));
    // A range applied before the first draw gives the time scale a width is dropped, so a chart restored from cache fits on its first size.
    if (scale.width() > 0) fit();
    else {
      const sized = () => { scale.unsubscribeSizeChange(sized); fit(); };
      scale.subscribeSizeChange(sized);
    }
  }, [visibleBars, isDaily, seriesKey, viewReset]);

  useEffect(() => {
    // A rebuilt chart (isDaily) already dropped its old lines, so a draw on another chart is only forgotten.
    const main = api.current;
    const previous = drawnLevels.current && drawnLevels.current.chart === main?.chart ? drawnLevels.current : null;
    if (!main || !sessionLevels) {
      if (previous) {
        for (const handle of previous.handles) previous.series.removePriceLine(handle);
        if (previous.vwap) previous.chart.removeSeries(previous.vwap);
      }
      drawnLevels.current = null;
      return;
    }
    const colors = palette(theme);
    const series = chartType === "line" ? main.line : main.candles;
    // Live ticks only move the VWAP data; price lines are rebuilt when the set, the series or the theme changes.
    const signature = `${chartType}|${theme}|${sessionLevels.lines.map(level => `${level.key}:${level.title}:${level.price}`).join(";")}`;
    let handles = previous?.handles ?? [];
    if (!previous || previous.series !== series || previous.signature !== signature) {
      if (previous) for (const handle of previous.handles) previous.series.removePriceLine(handle);
      handles = sessionLevels.lines.map(level => series.createPriceLine({
        price: level.price,
        title: level.title,
        color: level.key.startsWith("prior") ? colors.levelPrior : level.key.startsWith("on") ? colors.levelOvernight : colors.levelRange,
        lineWidth: 1,
        lineStyle: level.key.startsWith("prior") ? LineStyle.Dashed : level.key.startsWith("on") ? LineStyle.Dotted : LineStyle.LargeDashed,
        axisLabelVisible: true,
      }));
    }
    let vwap = previous?.vwap ?? null;
    if (sessionLevels.vwap) {
      if (vwap) vwap.applyOptions({ color: colors.vwap });
      else vwap = main.chart.addLineSeries({ color: colors.vwap, lineWidth: 2, priceLineVisible: false, lastValueVisible: true, crosshairMarkerVisible: false, title: "VWAP" });
      vwap.setData(sessionLevels.vwap.map(point => ({ time: timeFor({ t: point.t } as Bar, isDaily), value: point.value })));
    } else if (vwap) {
      main.chart.removeSeries(vwap);
      vwap = null;
    }
    drawnLevels.current = { chart: main.chart, series, handles, vwap, signature };
  }, [sessionLevels, chartType, theme, isDaily]);

  const drawingStyle = useMemo(() => {
    const colors = palette(theme);
    return { line: colors.drawing, fill: colors.drawingFill, surface: colors.drawingSurface, font: colors.font };
  }, [theme, marketColors]);
  // Declared after the chart is built, so its layer attaches to the chart of this render.
  useDrawingLayer({ api, host: containerRef, bars: visibleBars, isDaily, chartType, style: drawingStyle, props: drawing });
  const structureStyle = useMemo(() => {
    const colors = palette(theme);
    return { colors: colors.structures, tint: colors.structureTint, entry: colors.entry, stop: colors.stop, target: colors.target, muted: colors.muted, surface: colors.drawingSurface, font: colors.font };
  }, [theme, marketColors]);
  const patternStatus = useStructureLayer({ api, bars: visibleBars, isDaily, chartType, style: structureStyle, patterns, barSeconds: drawing.barSeconds });

  useImperativeHandle(ref, () => {
    const zoom = (factor: number) => {
      const scale = api.current?.chart.timeScale();
      const range = scale?.getVisibleLogicalRange();
      if (!scale || !range) return;
      const middle = (range.from + range.to) / 2;
      const half = ((range.to - range.from) * factor) / 2;
      scale.setVisibleLogicalRange({ from: middle - half, to: middle + half });
    };
    return {
      zoomIn: () => zoom(0.75),
      zoomOut: () => zoom(1.3),
      // 重置视图 returns to the first-load view: the default bar range, with the price axis autoscaling again after a drag.
      fitContent: () => {
        const chart = api.current?.chart;
        if (!chart) return;
        chart.priceScale("right").applyOptions({ autoScale: true });
        chart.timeScale().setVisibleLogicalRange(defaultRange(barMap.current.size));
      },
      focus: () => containerRef.current?.focus(),
      clearTop: (px: number) => { topClear.current = px; fitTopMargin(); },
      visibleRange: () => {
        const range = api.current?.chart.timeScale().getVisibleRange();
        if (!range) return null;
        const seconds = (time: Time) => isBusinessDay(time) ? Date.UTC(time.year, time.month - 1, time.day) / 1000 : Number(time);
        return { from: seconds(range.from), to: seconds(range.to) };
      },
      toggleCross: () => {
        const chart = api.current?.chart;
        if (!chart) return !crossHidden.current;
        crossHidden.current = !crossHidden.current;
        const mode = crossHidden.current ? CrosshairMode.Hidden : CrosshairMode.Normal;
        for (const target of [chart, ...[...paneApis.current.values()].map(pane => pane.chart)]) target.applyOptions({ crosshair: { mode } });
        return !crossHidden.current;
      },
    };
  }, [visibleBars.length]);
  return (
    <div ref={stackRef} className={`studio-chart-stack ${separate.length ? 'has-indicator-panes' : ''}`}>
      <div ref={candlePaneRef} className="studio-candle-pane">
        {/* The 形态 overlay is canvas only; this line names what it shows. */}
        {patternStatus !== null && <p className="ui-visually-hidden" role="status">{patternStatus}</p>}
        <span id="studio-chart-keys" className="ui-visually-hidden">{ui('左右方向键逐根查看K线，Home 和 End 跳到首尾', 'Arrow keys step through bars; Home and End jump to the first and last')}</span>
        {/* data-overlay-ok: the bar-data row and the view tools float over the plot by design (layout guard). */}
        <div ref={containerRef} id="chart" data-overlay-ok role="img" tabIndex={visibleBars.length ? 0 : -1} aria-describedby="studio-chart-keys" aria-label={chartType === 'candles' ? ui('价格K线图', 'Price candlestick chart') : ui('价格走势图', 'Price line chart')} style={{ width: '100%', height: '100%' }} onKeyDown={stepBar} onBlur={clearCursor} />
        {(overlay.length > 0 || failed.length > 0) && <div className="studio-overlay-legend" aria-label={ui('主图指标', 'Overlay indicators')}>
          {overlay.map(({ config, result }) => <span className="studio-overlay-label" data-overlay-ok key={config.id} data-indicator-id={config.id} style={{ color: config.color }}>
            {config.name || INDICATOR_CATALOG.find(item => item.kind === config.kind)?.shortName} {config.params.period || ''}
            <b>{result.lines[0]?.points.length ? result.lines[0].points[result.lines[0].points.length - 1].value.toLocaleString(locale, { maximumFractionDigits: 2 }) : '—'}</b>
          </span>)}
          {failed.map(({ config }) => <span className="studio-overlay-label studio-indicator-failed" data-overlay-ok key={config.id} data-indicator-id={config.id} data-indicator-failed>
            {config.name || INDICATOR_CATALOG.find(item => item.kind === config.kind)?.shortName} {config.params.period || ''}
            <b>{ui('指标无法计算', 'Cannot compute')}</b>
          </span>)}
        </div>}
      </div>
      {separate.map(({ config, result }) => <section className="studio-indicator-pane" key={config.id} data-indicator-id={config.id} data-indicator-kind={config.kind} aria-label={`${INDICATOR_CATALOG.find(item => item.kind === config.kind)?.shortName} ${ui('指标窗格', 'indicator pane')}`}>
        <div className="studio-pane-sep" role="separator" aria-orientation="horizontal" tabIndex={0}
          aria-label={ui(`调整${config.name || config.kind.toUpperCase()}窗格高度`, `Resize the ${config.name || config.kind.toUpperCase()} pane`)}
          aria-valuemin={PANE_MIN} aria-valuemax={PANE_MIN} aria-valuenow={PANE_MIN}
          onPointerDown={event => startPaneDrag(event, config.id)} onPointerMove={movePaneDrag} onPointerUp={endPaneDrag} onPointerCancel={endPaneDrag}
          onKeyDown={event => keyPane(event, config.id)} onDoubleClick={() => resetPane(config.id)} />
        <div className="studio-pane-legend">
          <strong>{config.name || INDICATOR_CATALOG.find(item => item.kind === config.kind)?.shortName} {config.params.period || ''}</strong>
          {result.lines.map(line => <span key={line.key} style={{ color: line.color }}>{result.lines.length > 1 && line.key !== 'macd' ? lineLabel(line) : ''} <b>{line.points.length ? line.points[line.points.length - 1].value.toLocaleString(locale, { maximumFractionDigits: 2 }) : '—'}</b></span>)}
        </div>
        <div className="studio-indicator-canvas" role="img" aria-label={`${config.name || config.kind.toUpperCase()} ${ui('指标图', 'indicator chart')}`} ref={node => { if (node) paneHosts.current.set(config.id, node); else paneHosts.current.delete(config.id); }} />
      </section>)}
    </div>
  );
});
export default Chart;
