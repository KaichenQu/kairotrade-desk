import { useCallback, useEffect, useRef, useState } from "react";
import { requireAccount } from "../../../lib/accountAccess";
import { getLang, ui } from "../../../i18n";
import { mergeBars } from "../../../lib/helpers";
import { normalizeChartBar } from "../../../lib/chartData";
import { chartSnapshotKey, validateChartWindow, writeChartSnapshot, type ChartInstrument } from "../../../lib/chartCache";
import { LIVE_BACKOFF, createLiveEventSource } from "../../../lib/api";
import { nBars, type ChartFeed } from "./useChartFeed";
import type { AddLog } from "./useDockLog";

// Live bars over SSE on top of the feed's history, with backoff reconnects. `active` false = the chart tab was left.
export function useLiveStream(feed: ChartFeed, active: boolean, addLog: AddLog) {
  const {
    liveRef, hasLiveBar, activeInstrument, currentBars, currentSnapshot, volumeKnown, connState, loadHistory,
    setBars, setVolumeComplete, setSnapshotState, setSourceAsOf, setDelayed, setConnState, setError,
  } = feed;
  const [isLive, setIsLive] = useState(false);
  const [reconnect, setReconnect] = useState(0); // try number while backing off, 0 when connected or stopped
  const [reconnectFailed, setReconnectFailed] = useState(false);
  const [resume, setResume] = useState(false); // live was stopped because the chart tab was left
  const lang = getLang();
  const streamLang = useRef(lang);
  const liveIntent = useRef(0);
  const liveAttempt = useRef(0);
  const liveTimer = useRef<number | null>(null);
  const lastLiveSave = useRef(0);

  const stopLive = useCallback(() => {
    liveIntent.current++;
    if (liveRef.current && hasLiveBar.current && currentSnapshot.current && currentBars.current.length) {
      writeChartSnapshot({ ...currentSnapshot.current, bars: currentBars.current, storedAt: Date.now() });
    }
    hasLiveBar.current = false;
    liveRef.current?.close();
    liveRef.current = null;
    if (liveTimer.current !== null) window.clearTimeout(liveTimer.current);
    liveTimer.current = null;
    liveAttempt.current = 0;
    setReconnect(0);
    setReconnectFailed(false);
    setResume(false);
    setIsLive(false);
    setConnState((previous) =>
      previous === "live" || previous === "connecting" ? "loaded" : previous,
    );
  }, []);

  async function startLive() {
    if (!requireAccount(true)) return;
    if (liveRef.current || isLive || connState === "connecting") return;
    const intent = ++liveIntent.current;
    const instrument = activeInstrument.current;
    setReconnectFailed(false);
    setResume(false);
    setIsLive(true);
    hasLiveBar.current = false;
    const history = await loadHistory();
    if (intent !== liveIntent.current || chartSnapshotKey(instrument) !== chartSnapshotKey(activeInstrument.current)) return;
    if (!history.length) {
      setIsLive(false);
      return;
    }
    liveAttempt.current = 0;
    await connectLive(intent, instrument);
  }

  // Every connect (and reconnect) asks for a fresh ticket; liveIntent cancels a pending retry when live is stopped or the instrument changes.
  async function connectLive(intent: number, instrument: ChartInstrument) {
    let source: EventSource;
    try {
      source = await createLiveEventSource(instrument.symbol, instrument.exchange, instrument.interval);
    } catch {
      if (intent === liveIntent.current) liveDropped(intent, instrument);
      return;
    }
    if (intent !== liveIntent.current) {
      source.close();
      return;
    }
    liveRef.current = source;
    source.addEventListener("bar", (event: Event) => {
      if (liveRef.current !== source) return;
      try {
        const rawBar = JSON.parse((event as MessageEvent).data);
        const bar = normalizeChartBar(rawBar);
        if (!bar) return;
        if (!validateChartWindow([rawBar])) return;
        const next = mergeBars(currentBars.current, [bar]).slice(-nBars);
        currentBars.current = next;
        setBars(next);
        volumeKnown.current = volumeKnown.current && typeof rawBar.volume === "number" && Number.isFinite(rawBar.volume) && rawBar.volume >= 0;
        setVolumeComplete(volumeKnown.current);
        hasLiveBar.current = true;
        setSnapshotState("current");
        currentSnapshot.current = { version: 1, instrument, bars: next, source: "TradingView", delayed: false, asOf: null, storedAt: Date.now(), volumeComplete: volumeKnown.current };
        if (Date.now() - lastLiveSave.current >= 5000) {
          writeChartSnapshot(currentSnapshot.current);
          lastLiveSave.current = Date.now();
        }
        setSourceAsOf(null);
        setDelayed(false);
        setConnState("live");
        liveAttempt.current = 0;
        setReconnect(0);
      } catch {
        addLog(ui("已跳过无法解析的行情。", "Skipped an unreadable market tick."), "warn");
      }
    });
    source.onerror = () => {
      if (liveRef.current !== source) return;
      source.close();
      liveRef.current = null;
      liveDropped(intent, instrument);
    };
  }

  function liveDropped(intent: number, instrument: ChartInstrument) {
    const attempt = ++liveAttempt.current;
    if (attempt > LIVE_BACKOFF.length) {
      hasLiveBar.current = false;
      setIsLive(false);
      setReconnect(0);
      setReconnectFailed(true);
      setConnState("error");
      setError(ui("实时连接已中断，已加载的历史 K 线仍可查看。", "The live connection dropped. Loaded history is still available."));
      addLog(ui("实时连接已断开。", "Live connection lost."), "warn");
      return;
    }
    setReconnect(attempt);
    setConnState("loaded");
    addLog(ui(`实时连接已断开，重连中 (${attempt}/${LIVE_BACKOFF.length})`, `Live connection lost, reconnecting (${attempt}/${LIVE_BACKOFF.length})`), "warn");
    liveTimer.current = window.setTimeout(() => {
      liveTimer.current = null;
      if (intent === liveIntent.current) void connectLive(intent, instrument);
    }, LIVE_BACKOFF[attempt - 1]);
  }

  useEffect(() => {
    if (active || !isLive) return;
    stopLive();
    setResume(true);
  }, [active]);

  useEffect(() => {
    if (streamLang.current === lang) return;
    streamLang.current = lang;
    if (!active || !isLive) return;
    stopLive();
    setIsLive(true);
    void connectLive(liveIntent.current, activeInstrument.current);
  }, [lang]);

  // Unmount: cancel a pending reconnect and close the stream.
  function dispose() {
    liveIntent.current++;
    liveRef.current?.close();
    if (liveTimer.current !== null) window.clearTimeout(liveTimer.current);
  }

  return { isLive, reconnect, reconnectFailed, resume, startLive, stopLive, dispose };
}
