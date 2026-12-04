import { useEffect, useRef, useState, type ReactNode } from "react";
import { NeedCreditsError, fetchIntradaySignals } from "../lib/api";
import { useCredits } from "../contexts/CreditsContext";
import { pacificDay, signalTimeMs, type IntradaySignal } from "../lib/intradaySignals";
import {
  buildLocalAnalysisChart,
  type AnalysisChartData,
} from "../lib/analysisChart";
import ResearchAnswer from "./ResearchAnswer";
import { ArrowDownRight, ArrowUpRight, Pause } from "lucide-react";
import { Bar, Verdict } from "../lib/helpers";
import { ui } from "../i18n";
import { Button } from "./ui/button";
import StateLine from "./ui/StateLine";
import { requireAccount, useAccountAccess } from "../lib/accountAccess";

interface AiSignalItem {
  time: string;
  type: "buy" | "sell";
  reason: string;
  manual?: boolean;
}

interface AiSignalPanelProps {
  symbol?: string;
  exchange?: string;
  interval?: string;
  bars: Bar[];
  verdict: Verdict | null;
  liveContent: string;
  error?: string;
  isStreaming: boolean;
  liveAbortController: AbortController | null;
  signals: AiSignalItem[];
  onAnalyze: () => void;
  contextChip?: ReactNode;
  t: (k: string) => string;
}

const verdictLabel = (dir: Verdict["dir"]) =>
  dir === "long" ? ui("偏多", "Bullish lean") : dir === "short" ? ui("偏空", "Bearish lean") : ui("观望", "Wait");

const SvgUp = () => <ArrowUpRight size={11} strokeWidth={1.7} />;
const SvgDown = () => <ArrowDownRight size={11} strokeWidth={1.7} />;
const SvgLong = () => <ArrowUpRight size={22} strokeWidth={1.7} />;
const SvgShort = () => <ArrowDownRight size={22} strokeWidth={1.7} />;
const SvgAside = () => <Pause size={22} strokeWidth={1.7} />;

const etTime = (time: number | string) =>
  new Intl.DateTimeFormat("en-GB", {
    timeZone: "America/New_York",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(signalTimeMs(time));

type IntradayState =
  | { status: "idle" }
  | { status: "loading" }
  | { status: "error" }
  | { status: "done"; day: string; signals: IntradaySignal[] };

function IntradaySignals({ symbol, exchange }: { symbol: string; exchange: string }) {
  const { triggerOutOfCredits } = useCredits();
  const [state, setState] = useState<IntradayState>({ status: "idle" });
  const controller = useRef<AbortController | null>(null);
  useEffect(() => {
    setState({ status: "idle" });
    return () => controller.current?.abort();
  }, [symbol, exchange]);
  const run = async () => {
    if (!requireAccount(true)) return;
    controller.current?.abort();
    const abort = new AbortController();
    controller.current = abort;
    const day = pacificDay();
    setState({ status: "loading" });
    try {
      const data = await fetchIntradaySignals(symbol, exchange, day, abort.signal);
      if (abort.signal.aborted) return;
      setState(data.error ? { status: "error" } : { status: "done", day, signals: data.signals });
    } catch (cause) {
      if (abort.signal.aborted) return;
      if (cause instanceof NeedCreditsError) {
        triggerOutOfCredits(cause.balance, cause.need, cause.balanceUnits, cause.needUnits);
        setState({ status: "idle" });
      } else setState({ status: "error" });
    }
  };
  const loading = state.status === "loading";
  return (
    <div className="sig-section">
      <div className="ai-signal-head">
        <Button type="button" size="sm" variant="outline" className="intraday-btn" onClick={() => void run()} aria-busy={loading || undefined}>
          {loading ? ui("扫描中…", "Scanning…") : ui("日内信号", "Intraday signals")}
        </Button>
        <span className="sig-time">{ui("消耗 1 轮", "Uses 1 round")}</span>
      </div>
      {state.status === "error" && (
        <StateLine kind="error" action={{ label: ui("重试", "Retry"), onClick: () => void run() }}>{ui("日内信号获取失败", "Could not load intraday signals")}</StateLine>
      )}
      {state.status === "done" && (
        state.signals.length === 0 ? (
          <StateLine kind="empty">{ui("今日暂无日内信号", "No intraday signals today")}</StateLine>
        ) : (
          <>
            <div className="sig-section-title">{ui("日内信号", "Intraday signals")} {state.day}</div>
            <div className="sig-list">
              {state.signals.map((sig, i) => (
                <div key={i} className="sig-row">
                  <span className={`sig-tag-${sig.type}`}>
                    {sig.type === "buy" ? <SvgUp /> : <SvgDown />}
                    {sig.type === "buy" ? ui(" 偏多", " Bullish") : ui(" 偏空", " Bearish")}
                  </span>
                  <span className="sig-time">{etTime(sig.time)}</span>
                  <span className="sig-reason">{sig.reason}</span>
                </div>
              ))}
            </div>
          </>
        )
      )}
    </div>
  );
}

export function AiSignalPanel({
  symbol,
  exchange,
  interval,
  bars,
  verdict,
  liveContent,
  error,
  isStreaming,
  liveAbortController,
  signals,
  onAnalyze,
  contextChip,
  t,
}: AiSignalPanelProps) {
  const access = useAccountAccess();
  const signedOut = !access.authenticated && !access.preview;
  const signInHint = ui("登录后可使用", "Sign in to use");
  const [answerChart, setAnswerChart] = useState<AnalysisChartData | null>(
    null,
  );
  useEffect(() => {
    if (isStreaming) setAnswerChart(buildLocalAnalysisChart(bars, { symbol, interval }));
  }, [isStreaming]);
  const handleAnalyzeClick = () => {
    if (isStreaming && liveAbortController) {
      liveAbortController.abort();
    } else {
      onAnalyze();
    }
  };

  return (
    <div className="ai-signal">
      <div className="ai-signal-head">
        <span className="ai-signal-title">{t("panelTitle")}</span>
        {signedOut && <span id="ai-signed-out-hint" className="ui-visually-hidden">{signInHint}</span>}
        {contextChip}
        <Button
          type="button"
          size="sm"
          variant={isStreaming ? "danger" : "default"}
          className="instant-btn"
          title={signedOut ? signInHint : undefined}
          aria-describedby={signedOut ? "ai-signed-out-hint" : undefined}
          onClick={handleAnalyzeClick}
          disabled={isStreaming ? !liveAbortController : bars.length === 0}
        >
          {isStreaming ? t("stopBtn") : t("analyzeLive")}
        </Button>
      </div>

      {symbol?.includes("!") && exchange && <IntradaySignals symbol={symbol} exchange={exchange} />}

      {verdict && (
        <div className={`verdict-card verdict-card-${verdict.dir}`}>
          <div className="verdict-banner">
            <div className="vb-icon">
              {verdict.dir === "long" && <SvgLong />}
              {verdict.dir === "short" && <SvgShort />}
              {(verdict.dir === "flatten" || verdict.dir === "aside") && (
                <SvgAside />
              )}
            </div>
            <div className="vb-text">
              <div className="vb-label">{verdictLabel(verdict.dir)}</div>
              {verdict.oneLiner && (
                <div className="vb-desc">{verdict.oneLiner}</div>
              )}
            </div>
          </div>
        </div>
      )}

      {error && (
        <StateLine kind="error" action={isStreaming ? undefined : { label: ui("重试", "Retry"), onClick: onAnalyze }}>{error}</StateLine>
      )}
      <div className="analysis-stream as-body">
        {liveContent ? (
          <ResearchAnswer text={liveContent} chart={answerChart ?? undefined} />
        ) : (
          <StateLine kind="empty">{t("liveAnalysisEmpty")}</StateLine>
        )}
      </div>

      {signals.length > 0 && (
        <div className="sig-section">
          <div className="sig-section-title">{t("signalsTitle")}</div>
          <div className="sig-list">
            {signals.slice(0, 8).map((sig, i) => (
              <div key={i} className="sig-row">
                <span
                  className={`sig-tag-${sig.type === "buy" ? "buy" : "sell"}`}
                >
                  {sig.type === "buy" ? <SvgUp /> : <SvgDown />}
                  {sig.type === "buy" ? ui(" 偏多", " Bullish") : ui(" 偏空", " Bearish")}
                </span>
                <span className="sig-time">{sig.time}</span>
                <span className="sig-reason">{sig.reason}</span>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
