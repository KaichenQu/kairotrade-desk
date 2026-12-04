import { useEffect, useRef, useState } from "react";
import { requireAccount } from "../../../lib/accountAccess";
import { ui } from "../../../i18n";
import { type Bar, type Verdict, fmtClock, parseVerdict, ptParts } from "../../../lib/helpers";
import type { ChartContext } from "../../../lib/chartContext";
import type { ChartInstrument } from "../../../lib/chartCache";
import { priceActionInput } from "../../../lib/priceAction";
import { NeedCreditsError, recordAiSignal, SignalLimitError, streamChatAPI } from "../../../lib/api";
import { StreamInterruptedError } from "../../../lib/sse";
import { chartAnalysisPrompt } from "../chartAnalysisPrompt";
import { type AiSignal, mergeSignals, readSignals, writeSignals } from "../aiSignalHistory";
import type { AddLog } from "./useDockLog";

const model = "kairo-low";

interface Options {
  initial: ChartInstrument;
  bars: Bar[];
  symbol: string;
  exchange: string;
  interval: string;
  useTradeNotes: boolean;
  addLog: AddLog;
  triggerOutOfCredits: (balance: number, need: number, balanceUnits?: number, needUnits?: number) => void;
  // Built at call time so the visible range is the one on screen when the question is sent.
  chartContextNow: () => ChartContext | null;
}

// The AI analysis panel: one streamed chart analysis at a time, its verdict and this browser's signal history.
export function useChartAnalysis({ initial, bars, symbol, exchange, interval, useTradeNotes, addLog, triggerOutOfCredits, chartContextNow }: Options) {
  const [aiOpen, setAiOpen] = useState(false);
  const [chartContextAttached, setChartContextAttached] = useState(true);
  const [liveContent, setLiveContent] = useState("");
  const [analysisError, setAnalysisError] = useState("");
  const [verdict, setVerdict] = useState<Verdict | null>(null);
  const [signals, setSignals] = useState<AiSignal[]>(() => readSignals(initial.exchange, initial.symbol));
  const shownSignals = useRef(signals);
  shownSignals.current = signals;
  // The history is the storage owner's: after a sign-out or account switch in this tab it shows the new owner's, and the
  // next signal is not merged with the previous owner's list.
  useEffect(() => {
    const reread = () => setSignals(readSignals(exchange, symbol));
    window.addEventListener("kairo-private-owner-change", reread);
    return () => window.removeEventListener("kairo-private-owner-change", reread);
  }, [exchange, symbol]);
  const [reasoning, setReasoning] = useState("");
  const [isStreaming, setIsStreaming] = useState(false);
  const [liveAbortController, setLiveAbortController] =
    useState<AbortController | null>(null);
  const analysisRef = useRef<AbortController | null>(null);

  async function runAnalysis(manual = false) {
    if (!requireAccount(true)) return;
    if (!bars.length || analysisRef.current) return;
    const controller = new AbortController();
    analysisRef.current = controller;
    setLiveAbortController(controller);
    setIsStreaming(true);
    setAiOpen(true);
    setLiveContent("");
    setAnalysisError("");
    setReasoning("");
    setVerdict(null);
    addLog(ui("正在分析当前图表。", "Analysing the current chart."), "sys");
    const prompt = chartAnalysisPrompt({ bars, symbol, exchange, interval });
    let fullContent = "";
    const chartContext = chartContextAttached ? chartContextNow() : null;
    try {
      await streamChatAPI(
        {
          messages: [{ role: "user", content: prompt }],
          model,
          symbol,
          useJournal: useTradeNotes,
          priceAction: priceActionInput(bars, symbol, interval),
          ...(chartContext ? { chartContext } : {}),
        },
        (text) => {
          fullContent += text;
          setLiveContent(fullContent);
        },
        controller.signal,
        (text) => setReasoning((previous) => previous + text),
      );
      if (controller.signal.aborted) return;
      const result = parseVerdict(fullContent);
      setVerdict(result);
      if (result && (result.dir === "long" || result.dir === "short")) {
        const stamp = ptParts();
        const signal: AiSignal = {
          time: `${stamp.dateStr.slice(5)} ${fmtClock(stamp)}`,
          type: result.dir === "short" ? "sell" : "buy",
          reason: result.oneLiner,
          manual,
          at: Date.now(),
        };
        // Built on what is stored now and what is on screen, so neither a signal another tab saved nor a history another
        // tab pruned is lost. The read and write stay outside an updater: StrictMode runs one twice.
        const next = mergeSignals([signal], readSignals(exchange, symbol), shownSignals.current);
        writeSignals(exchange, symbol, next);
        setSignals(next);
        if (manual) {
          try {
            await recordAiSignal({
              timestamp: new Date().toISOString(),
              symbol,
              exchange,
              interval,
              type: signal.type,
              verdict: result,
              manual: true,
            });
          } catch (cause) {
            addLog(
              cause instanceof SignalLimitError
                ? ui("分析已完成，本月信号记录已达上限，这次判断未写入记录。", "Analysis finished, but the monthly signal history limit is reached. This call was not recorded.")
                : ui("分析已完成，记录暂时无法保存。", "Analysis finished, but saving the record is unavailable."),
              "warn",
            );
          }
        }
      }
      addLog(ui("图表研究已完成。", "Chart research finished."), "ok");
    } catch (cause) {
      if (cause instanceof NeedCreditsError)
        triggerOutOfCredits(cause.balance, cause.need, cause.balanceUnits, cause.needUnits);
      else if (cause instanceof StreamInterruptedError && !controller.signal.aborted) {
        setAnalysisError(ui("分析中断，结果不完整，请重试。", "Analysis interrupted. The result is incomplete; try again."));
        addLog(ui("分析中断，结果不完整，未记录信号。", "Analysis interrupted. The result is incomplete and no signal was recorded."), "err");
      } else if (!controller.signal.aborted) {
        setAnalysisError(cause instanceof Error && cause.message ? cause.message : ui("分析服务暂不可用，请稍后重试。", "The analysis service is unavailable. Try again shortly."));
        addLog(ui("分析服务暂不可用，请检查模型连接后重试。", "The analysis service is unavailable. Check the model connection and retry."), "err");
      }
    } finally {
      if (analysisRef.current === controller) {
        analysisRef.current = null;
        setIsStreaming(false);
        setLiveAbortController(null);
      }
    }
  }

  // Stops a running analysis (instrument switch, unmount).
  const abort = () => analysisRef.current?.abort();
  // A new instrument starts with a closed, empty panel and its own signal history.
  function resetFor(nextExchange: string, nextSymbol: string) {
    setAiOpen(false);
    setLiveContent("");
    setAnalysisError("");
    setVerdict(null);
    setSignals(readSignals(nextExchange, nextSymbol));
  }

  return {
    aiOpen, setAiOpen, chartContextAttached, setChartContextAttached, liveContent, analysisError, verdict, signals,
    reasoning, isStreaming, liveAbortController, runAnalysis, abort, resetFor,
  };
}
