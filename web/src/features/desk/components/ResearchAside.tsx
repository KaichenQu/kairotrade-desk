import { useEffect, useState, type ReactNode } from "react";
import { ChevronDown, X } from "lucide-react";
import { AiSignalPanel } from "../../../components/AiSignalPanel";
import PriceActionReview from "../../../components/PriceActionReview";
import { type Bar, fmtClock, ptParts } from "../../../lib/helpers";
import { t, ui } from "../../../i18n";
import StateLine from "../../../components/ui/StateLine";
import { Button } from "../../../components/ui/button";
import type { useChartAnalysis } from "../hooks/useChartAnalysis";

// Own state, so the one-second tick re-renders this span and not the whole pane.
function PtClock() {
  const [clock, setClock] = useState(() => fmtClock(ptParts()));
  useEffect(() => {
    const timer = setInterval(() => setClock(fmtClock(ptParts())), 1000);
    return () => clearInterval(timer);
  }, []);
  return <span>{clock} PT</span>;
}

interface Props {
  bars: Bar[];
  symbol: string;
  exchange: string;
  interval: string;
  analysis: ReturnType<typeof useChartAnalysis>;
  paOpen: boolean;
  setPaOpen: (open: boolean) => void;
  log: ReactNode;
}

// The inspector's research sections: AI analysis (intraday signals inside it), PA review, the research log, then the Pacific clock.
export default function ResearchAside({ bars, symbol, exchange, interval, analysis, paOpen, setPaOpen, log }: Props) {
  const {
    aiOpen, setAiOpen, chartContextAttached, setChartContextAttached, liveContent, analysisError, verdict, signals,
    isStreaming, liveAbortController, runAnalysis,
  } = analysis;
  return (
    <aside
      className="studio-research"
      aria-label={ui("图表研究", "Chart research")}
    >
      <details
        className="studio-disclosure studio-ai-disclosure"
        open={aiOpen}
        onToggle={(event) => setAiOpen(event.currentTarget.open)}
      >
        <summary>
          <span>{ui("AI 分析", "AI analysis")}</span>
          {isStreaming
            ? <StateLine kind="loading">{ui("进行中", "In progress")}</StateLine>
            : analysisError && <StateLine kind="error">{ui("失败", "Failed")}</StateLine>}
          <ChevronDown size={15} />
        </summary>
        <AiSignalPanel
          symbol={symbol}
          exchange={exchange}
          interval={interval}
          bars={bars}
          verdict={verdict}
          liveContent={liveContent}
          error={analysisError}
          isStreaming={isStreaming}
          liveAbortController={liveAbortController}
          signals={signals}
          onAnalyze={() => void runAnalysis(true)}
          contextChip={chartContextAttached ? (
            <span className="studio-context-chip">
              {ui("已附带图表上下文", "Chart context attached")}
              <Button type="button" variant="ghost" size="icon" aria-label={ui("移除图表上下文", "Remove chart context")} onClick={() => setChartContextAttached(false)}>
                <X size={11} />
              </Button>
            </span>
          ) : (
            <Button type="button" variant="ghost" size="sm" className="studio-context-attach" onClick={() => setChartContextAttached(true)}>
              {ui("附带图表上下文", "Attach chart context")}
            </Button>
          )}
          t={t as (key: string) => string}
        />
      </details>
      <details
        className="studio-disclosure studio-pa-disclosure"
        open={paOpen}
        onToggle={(event) => setPaOpen(event.currentTarget.open)}
      >
        <summary>
          <span>{ui("价格行为核对", "Price action review")}</span>
          <ChevronDown size={15} />
        </summary>
        <PriceActionReview bars={bars} symbol={symbol} interval={interval} />
      </details>
      {log}
      <div className="studio-research-foot">
        <PtClock />
      </div>
    </aside>
  );
}
