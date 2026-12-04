import { useState } from "react";
import { ChevronDown } from "lucide-react";
import MarketStructurePanel from "../../../components/MarketStructurePanel";
import SentimentPanel from "./SentimentPanel";
import type { Bar } from "../../../lib/helpers";
import { useMediaQuery } from "../../../lib/useMediaQuery";
import { ui } from "../../../i18n";

// Mirrors the phone breakpoint in chart-studio.css, where a closed body hides sentiment and COT too.
const FOLDED = "(max-width: 760px)";

interface Props {
  bars: Bar[];
  symbol: string;
  interval: string;
  volumeComplete: boolean;
}

// The first inspector sections: market structure behind its own head, then COT and sentiment.
// The head starts open from 761px and closed on phones; closing it from 761px folds the market structure groups only.
export default function ContextDock({ bars, symbol, interval, volumeComplete }: Props) {
  const folded = useMediaQuery(FOLDED);
  const [open, setOpen] = useState(() => !folded);
  return (
    <aside className="studio-context" aria-label={ui("行情背景", "Market context")}>
      <button
        type="button"
        className="studio-context-toggle"
        aria-expanded={open}
        aria-controls="studio-context-body"
        onClick={() => setOpen(value => !value)}
      >
        {ui("市场结构", "Market structure")}
        <ChevronDown size={15} />
      </button>
      <div id="studio-context-body" className="studio-context-body" data-open={open || undefined}>
        <MarketStructurePanel bars={bars} interval={interval} symbol={symbol} volumeComplete={volumeComplete} />
        <SentimentPanel symbol={symbol} shown={open || !folded} />
      </div>
    </aside>
  );
}
