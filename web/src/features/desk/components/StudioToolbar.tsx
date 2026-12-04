import type { Dispatch, ReactNode, SetStateAction } from "react";
import { ChartNoAxesColumn } from "lucide-react";
import { OptionsToolButton } from "../../../components/OptionsToolButton";
import IndicatorManager from "../../../components/IndicatorManager";
import { normalizeIndicators, type readIndicators } from "../../../lib/indicators";
import { normalizeSessionLevels, type readSessionLevels } from "../../../lib/sessionLevels";
import type { Bar } from "../../../lib/helpers";
import { ui } from "../../../i18n";
import Segmented from "../../../components/ui/Segmented";
import { useMoreEnd } from "../../../lib/moreEnd";

type Indicators = ReturnType<typeof readIndicators>;
type SessionConfig = ReturnType<typeof readSessionLevels>;

interface Props {
  symbol: string;
  interval: string;
  bars: Bar[];
  lastBar: Bar | undefined;
  chartType: "candles" | "line";
  setChartType: (type: "candles" | "line") => void;
  periods: ReactNode;
  indicators: Indicators;
  setIndicators: Dispatch<SetStateAction<Indicators>>;
  sessionConfig: SessionConfig;
  setSessionConfig: (config: SessionConfig) => void;
  quickEma: Indicators[number] | undefined;
  showEma: boolean;
  showVolume: boolean;
  setShowVolume: Dispatch<SetStateAction<boolean>>;
  live: ReactNode;
}

// One floating row over the bottom of the plot: period and chart type, what is drawn over it, options, live updates.
export default function StudioToolbar({
  symbol, interval, bars, lastBar, chartType, setChartType, periods, indicators, setIndicators,
  sessionConfig, setSessionConfig, quickEma, showEma, showVolume, setShowVolume, live,
}: Props) {
  const moreEnd = useMoreEnd<HTMLDivElement>();
  return (
    <div
      ref={moreEnd}
      className="studio-toolbar"
      data-clip-ok="x"
      role="group"
      aria-label={ui("图表工具", "Chart tools")}
    >
      <div className="studio-toolbar-start">
        {periods}
        <div className="studio-view-types">
          <Segmented
            label={ui("图表类型", "Chart type")}
            items={[{ value: "line", label: ui("走势", "Line") }, { value: "candles", label: ui("K线", "Candles") }]}
            value={chartType}
            onChange={value => setChartType(value as "candles" | "line")}
          />
        </div>
      </div>
      <div className="studio-toolbar-end">
        <div className="studio-indicators">
          <IndicatorManager indicators={indicators} onChange={value => setIndicators(normalizeIndicators(value))} bars={bars} sessionLevels={sessionConfig} onSessionLevelsChange={value => setSessionConfig(normalizeSessionLevels(value))} interval={interval} />
          {quickEma && <button
            aria-pressed={showEma}
            onClick={() => setIndicators(previous => previous.map(item => item.id === quickEma.id ? { ...item, enabled: !item.enabled } : item))}
          >
            EMA {quickEma.params.period}
          </button>}
          <button
            className="studio-volume-button"
            title={ui("成交量", "Volume")}
            aria-pressed={showVolume}
            onClick={() => setShowVolume((value) => !value)}
          >
            <ChartNoAxesColumn size={16} aria-hidden="true" />
            <span>{ui("成交量", "Volume")}</span>
          </button>
        </div>
        <OptionsToolButton symbol={symbol} spot={lastBar?.close} />
        {live}
      </div>
    </div>
  );
}
