import { useCallback, useEffect, useRef, useState } from "react";
import { ui } from "../../../i18n";
import { type Bar, isDailyPlus, mergeBars } from "../../../lib/helpers";
import { normalizeChartBar } from "../../../lib/chartData";
import {
  chartInstrument, chartSnapshotKey, defaultPeriod, readChartSnapshot, readLastChartSnapshot,
  savedChartSetting, validateChartWindow, writeChartSnapshot,
  type ChartInstrument, type ChartSnapshot,
} from "../../../lib/chartCache";
import { SnapshotPendingError, fetchBars } from "../../../lib/api";
import { ApiError } from "../../../lib/apiOrigin";
import { KEYS, dropLegacy, readJSON, writeRaw } from "../../../lib/storage";
import { linkedInstrument } from "../../../lib/symbolLookup";
import { isTile, tileExchange } from "../../../lib/sectors";
import { accountAccess } from "../../../lib/accountAccess";
import type { AddLog } from "./useDockLog";

export type ConnectionState = "idle" | "connecting" | "live" | "loaded" | "error";
export const nBars = 300;

// First watchlist stock ("NASDAQ:AAPL"), else SPY: the desk opens on a stock, not a futures contract.
function defaultInstrument(): ChartInstrument {
  const stored = readJSON(KEYS.watchlistFavs, []);
  for (const entry of Array.isArray(stored) ? stored : []) {
    const [symbol, exchange = "US"] = String(entry).split(":").reverse();
    // Futures contracts (MES1!) are not stocks, so the first stock after them wins.
    const found = symbol.endsWith("!") ? null : chartInstrument(symbol, tileExchange(symbol, exchange) ?? exchange, "1d");
    if (found) return found;
  }
  return chartInstrument("SPY", "AMEX", "1d")!;
}

// Stored tile intraday bars are for signed-in users, so a signed-out visit never shows ones cached while signed in.
function shownSnapshot(snapshot: ChartSnapshot | null): ChartSnapshot | null {
  const { authenticated, preview } = accountAccess();
  const { symbol, exchange, interval } = snapshot?.instrument ?? { symbol: "", exchange: "", interval: "" };
  // Only a tile's daily is read for everyone (the daily store); its other periods, weekly too, are signed-in reads.
  return snapshot && (authenticated || preview || interval === "1d" || !isTile(exchange, symbol)) ? snapshot : null;
}

function initialChart(params: URLSearchParams): { instrument: ChartInstrument; snapshot: ChartSnapshot | null } {
  // A linked instrument is what the desk opens with, so the first load is its own and no other instrument is ever fetched.
  const linked = linkedInstrument(params.get("symbol") ?? "");
  const savedSymbol = savedChartSetting("ab-symbol", "");
  const savedExchange = tileExchange(savedSymbol, savedChartSetting("ab-exchange", "")) ?? "";
  try { dropLegacy(KEYS.chartInterval); } catch { /* Blocked storage has nothing to migrate. */ }
  // A US pair saved before picks fell to daily would ask for a period US does not keep.
  const selected = chartInstrument(savedSymbol, savedExchange, savedExchange === "US" ? "1d" : savedChartSetting(KEYS.chartInterval.base, ""))
    || chartInstrument(savedSymbol, savedExchange, defaultPeriod(savedSymbol));
  // The same instrument keeps its saved period; only a different one opens on the default.
  const keepsPeriod = linked && selected && linked.symbol === selected.symbol && linked.exchange === selected.exchange;
  const saved = (keepsPeriod ? selected : linked) || selected || defaultInstrument();
  const snapshot = shownSnapshot(readChartSnapshot(saved));
  const last = !linked && !selected && !snapshot ? shownSnapshot(readLastChartSnapshot()) : null;
  return last ? { instrument: last.instrument, snapshot: last } : { instrument: saved, snapshot };
}

// The chart's instrument, bars and history loading. liveRef/hasLiveBar live here because a history load merges into a running stream.
// "cached": bars that are not live (a restored snapshot or a stale intraday answer); "stale": a refresh that failed.
export type SnapshotState = "empty" | "cached" | "current" | "stale" | "dailyPending";

// kickedRetrySeconds in internal/market/history.go: the wait the server sends while the id's fetch is queued or running.
const IN_FLIGHT_RETRY_SECONDS = 5;
const IN_FLIGHT_RETRY_LIMIT_MS = 120_000;

export function useChartFeed(searchParams: URLSearchParams, addLog: AddLog) {
  const [initial] = useState(() => initialChart(searchParams));
  const [symbol, setSymbol] = useState(initial.instrument.symbol);
  const [exchange, setExchange] = useState(initial.instrument.exchange);
  const [interval, setIntervalVal] = useState(initial.instrument.interval);
  const [symbolInput, setSymbolInput] = useState(symbol);
  const [bars, setBars] = useState<Bar[]>(initial.snapshot?.bars || []);
  const [hoveredBar, setHoveredBar] = useState<Bar | null>(null);
  const [connState, setConnState] = useState<ConnectionState>(initial.snapshot ? "loaded" : "idle");
  const [snapshotState, setSnapshotState] = useState<SnapshotState>(initial.snapshot ? "cached" : "empty");
  const [error, setError] = useState("");
  const [pending, setPending] = useState<number | null>(null);
  const [signInRequired, setSignInRequired] = useState(false);
  const [delayed, setDelayed] = useState(initial.snapshot?.delayed || false);
  const [volumeComplete, setVolumeComplete] = useState(initial.snapshot?.volumeComplete || false);
  const [sourceAsOf, setSourceAsOf] = useState<string | null>(initial.snapshot?.asOf || null);
  const liveRef = useRef<EventSource | null>(null);
  const historyRequest = useRef(0);
  const historyAbort = useRef<AbortController | null>(null);
  const historyRetry = useRef<number | null>(null);
  const historyVisible = useRef<(() => void) | null>(null);
  const hasLiveBar = useRef(false);
  const activeInstrument = useRef(initial.instrument);
  const currentBars = useRef<Bar[]>(initial.snapshot?.bars || []);
  const currentSnapshot = useRef<ChartSnapshot | null>(initial.snapshot);
  const volumeKnown = useRef(initial.snapshot?.volumeComplete || false);

  const restoreSnapshot = useCallback((snapshot: ChartSnapshot | null) => {
    currentSnapshot.current = snapshot;
    currentBars.current = snapshot?.bars || [];
    volumeKnown.current = snapshot?.volumeComplete || false;
    setBars(currentBars.current);
    setVolumeComplete(volumeKnown.current);
    setSourceAsOf(snapshot?.asOf || null);
    setDelayed(snapshot?.delayed || false);
    setSnapshotState(snapshot ? "cached" : "empty");
    setHoveredBar(null);
  }, []);

  const loadHistory = useCallback(
    async (sym = symbol, ex = exchange, iv = interval, attempt = 0, quiet = false, shortSince = 0): Promise<Bar[]> => {
      const instrument = chartInstrument(sym, ex, iv);
      if (!instrument) return [];
      if (historyRetry.current !== null) window.clearTimeout(historyRetry.current);
      historyRetry.current = null;
      historyVisible.current?.();
      historyAbort.current?.abort();
      const controller = new AbortController();
      historyAbort.current = controller;
      const request = ++historyRequest.current;
      const timeout = window.setTimeout(() => controller.abort("history-timeout"), 35_000);
      // A quiet re-read keeps the bars and the connection state on screen.
      if (!quiet) {
        setConnState("connecting");
        setError("");
        setPending(null);
        setSignInRequired(false);
        addLog(ui(`正在加载 ${ex}:${sym} · ${iv}`, `Loading ${ex}:${sym} · ${iv}`), "sys");
      }
      try {
        const response = await fetchBars(sym, ex, iv, nBars, controller.signal);
        if (controller.signal.aborted || request !== historyRequest.current || chartSnapshotKey(activeInstrument.current) !== chartSnapshotKey(instrument)) return [];
        const incoming = validateChartWindow(response.bars);
        if (!incoming) throw new Error(ui("行情源没有返回有效的 K 线。", "The data source returned no valid bars."));
        const source = response.source || "TradingView";
        const cached = readChartSnapshot(instrument);
        const previous = cached?.source === source ? cached.bars : [];
        let merged = mergeBars(previous, incoming.bars).slice(-nBars);
        const streaming = liveRef.current !== null && hasLiveBar.current;
        if (streaming) merged = mergeBars(merged, currentBars.current).slice(-nBars);
        const knownVolumeTimes = new Set(
          response.bars.filter(bar => Number.isFinite(bar.volume) && bar.volume >= 0)
            .map(normalizeChartBar).filter((bar): bar is Bar => bar !== null).map(bar => bar.t),
        );
        if (cached?.source === source && cached.volumeComplete) cached.bars.forEach(bar => knownVolumeTimes.add(bar.t));
        if (streaming && volumeKnown.current) currentBars.current.forEach(bar => knownVolumeTimes.add(bar.t));
        const complete = merged.slice(-20).every(bar => knownVolumeTimes.has(bar.t));
        const observedAt = response.asOf || response.fetchedAt;
        const asOf = !streaming && typeof observedAt === "string" && Number.isFinite(Date.parse(observedAt)) ? observedAt : null;
        const snapshot: ChartSnapshot = {
          version: 1, instrument, bars: merged, source: streaming ? "TradingView" : source,
          delayed: streaming ? false : response.delayed ?? true, asOf, storedAt: Date.now(), volumeComplete: complete,
        };
        currentBars.current = merged;
        currentSnapshot.current = snapshot;
        volumeKnown.current = complete;
        setBars(merged);
        setVolumeComplete(complete);
        setSourceAsOf(asOf);
        setDelayed(snapshot.delayed);
        // A stale daily answer means the session's bar has not landed yet; a stale intraday one is data that is not live.
        // "stale" stays for a refresh that really failed.
        setSnapshotState(!response.stale ? "current" : isDailyPlus(iv) ? "dailyPending" : "cached");
        setHoveredBar(null);
        writeChartSnapshot(snapshot);
        setConnState(streaming ? "live" : "loaded");
        if (!quiet) addLog(ui("K 线已加载", "Bars loaded"), "ok");
        // The server queued a fresher snapshot behind these bars: read once more, only while this instrument is still shown.
        if (!quiet && response.retryAfterSeconds) {
          historyRetry.current = window.setTimeout(() => {
            historyRetry.current = null;
            if (chartSnapshotKey(activeInstrument.current) === chartSnapshotKey(instrument)) void loadHistory(sym, ex, iv, 0, true);
          }, Math.max(1, Math.min(300, response.retryAfterSeconds)) * 1000);
        }
        return merged;
      } catch (failure) {
        if ((controller.signal.aborted && controller.signal.reason !== "history-timeout") || request !== historyRequest.current || chartSnapshotKey(activeInstrument.current) !== chartSnapshotKey(instrument)) return [];
        if (quiet) return currentBars.current;
        // The server keeps stored tile intraday bars for signed-in users: one sign-in line, no retry and no poll.
        if (failure instanceof ApiError && failure.code === "AUTH_REQUIRED") {
          restoreSnapshot(null);
          setConnState("idle");
          setSignInRequired(true);
          return [];
        }
        const tile = isTile(ex, sym);
        // A tile never ends in an error: any failure (a 502, a timeout, an offline wake) is the pending state, retried quickly and then every 5 minutes.
        const pendingAnswer = failure instanceof SnapshotPendingError ? failure : null;
        // The server sends its short retry only while this id's fetch is queued or running, so that wait uses up no
        // attempt; after 2 minutes of them in a row they count again, so a server stuck saying so cannot hold the desk.
        const since = pendingAnswer?.retryAfterSeconds === IN_FLIGHT_RETRY_SECONDS ? shortSince || Date.now() : 0;
        const free = since > 0 && Date.now() - since < IN_FLIGHT_RETRY_LIMIT_MS;
        if (tile || pendingAnswer && (attempt < 5 || free)) {
          setConnState("idle");
          if (attempt < 5 || free) {
            const wait = pendingAnswer?.retryAfterSeconds ?? 5;
            setPending(wait);
            historyRetry.current = window.setTimeout(() => {
              historyRetry.current = null;
              void loadHistory(sym, ex, iv, free ? attempt : attempt + 1, false, since);
            }, wait * 1000);
          } else {
            // Tile series are filled by the server on its own schedule: keep asking every 5 minutes while visible, never an error.
            setPending(0);
            historyRetry.current = window.setTimeout(() => {
              historyRetry.current = null;
              const poll = () => { historyVisible.current?.(); void loadHistory(sym, ex, iv, 5); };
              if (document.visibilityState === "visible") return poll();
              document.addEventListener("visibilitychange", onVisible);
              historyVisible.current = () => { document.removeEventListener("visibilitychange", onVisible); historyVisible.current = null; };
              function onVisible() { if (document.visibilityState === "visible") poll(); }
            }, 300_000);
          }
          return [];
        }
        setConnState("error");
        if (currentBars.current.length) setSnapshotState("stale");
        setError(failure instanceof ApiError && failure.status === 400 ? failure.message : ui("暂时无法取得行情，请稍后重试。", "Market data is unavailable right now. Try again shortly."));
        addLog(ui("行情加载失败，请检查数据服务。", "Market data failed to load."), "err");
        return [];
      } finally {
        window.clearTimeout(timeout);
        if (historyAbort.current === controller) historyAbort.current = null;
      }
    },
    [symbol, exchange, interval, addLog],
  );

  useEffect(() => {
    if (!pending) return;
    const id = window.setTimeout(() => setPending((value) => (value && value > 1 ? value - 1 : value)), 1000);
    return () => window.clearTimeout(id);
  }, [pending]);

  // Shows another instrument from its cached snapshot; the caller stops live, sets activeInstrument and starts the history load.
  function showInstrument(instrument: ChartInstrument) {
    setSymbol(instrument.symbol);
    setExchange(instrument.exchange);
    setIntervalVal(instrument.interval);
    setSymbolInput(instrument.symbol);
    restoreSnapshot(shownSnapshot(readChartSnapshot(instrument)));
  }

  useEffect(() => {
    // Defer one microtask so StrictMode's discarded mount never starts a second request.
    let cancelled = false;
    queueMicrotask(() => {
      if (!cancelled) void loadHistory(initial.instrument.symbol, initial.instrument.exchange, initial.instrument.interval);
    });
    return () => { cancelled = true; };
  }, []);
  // Chart viewing does not require local storage: writeRaw never throws.
  useEffect(() => {
    writeRaw(KEYS.chartSymbol, symbol);
    writeRaw(KEYS.chartExchange, exchange);
    writeRaw(KEYS.chartInterval, interval);
  }, [symbol, exchange, interval]);

  // Unmount: drop the pending history request and its retry.
  function dispose() {
    historyRequest.current++;
    historyAbort.current?.abort();
    if (historyRetry.current !== null) window.clearTimeout(historyRetry.current);
    historyVisible.current?.();
  }

  return {
    initial, symbol, exchange, interval, symbolInput, setSymbolInput,
    bars, setBars, hoveredBar, setHoveredBar, connState, setConnState, snapshotState, setSnapshotState,
    error, setError, pending, signInRequired, delayed, setDelayed, volumeComplete, setVolumeComplete, sourceAsOf, setSourceAsOf,
    liveRef, hasLiveBar, activeInstrument, currentBars, currentSnapshot, volumeKnown,
    loadHistory, showInstrument, dispose,
  };
}

export type ChartFeed = ReturnType<typeof useChartFeed>;
