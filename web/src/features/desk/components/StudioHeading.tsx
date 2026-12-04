import type { RefObject } from "react";
import { ChevronDown } from "lucide-react";
import CompanyLogo from "../../../components/CompanyLogo";
import { DeskEventChip, type useCalendar } from "../../../components/DeskEventChip";
import { type Bar, fmt, isDailyPlus } from "../../../lib/helpers";
import { ui } from "../../../i18n";
import { Number } from "../../../components/ui/Number";
import type { ConnectionState, SnapshotState } from "../hooks/useChartFeed";
import { connectionLabel, delayedBarsLabel } from "../deskLabels";

interface Props {
  symbolButton: RefObject<HTMLButtonElement>;
  watchlistOpen: boolean;
  onOpenWatchlist: () => void;
  symbol: string;
  exchange: string;
  interval: string;
  price: number | undefined;
  change: number | null;
  changePct: number | null;
  stale: boolean;
  calendar: ReturnType<typeof useCalendar>;
  connState: ConnectionState;
  snapshotState: SnapshotState;
  delayed: boolean;
  hoveredBar: Bar | null;
  displayedBar: Bar | undefined;
  atr: { atr: number } | null;
}

// The headline over the chart's top-left corner: symbol and price, then status, next event and the bar readout.
export default function StudioHeading({
  symbolButton, watchlistOpen, onOpenWatchlist, symbol, exchange, interval, price, change, changePct, stale, calendar, connState, snapshotState, delayed,
  hoveredBar, displayedBar, atr,
}: Props) {
  const cached = snapshotState === "cached" || snapshotState === "stale" || snapshotState === "dailyPending";
  const delayedDaily = connState === "loaded" && delayed && isDailyPlus(interval);
  const status = cached
    ? connState === "connecting" ? ui("更新中", "Updating") : snapshotState === "stale" ? ui("更新失败", "Update failed") : ui("非实时", "Not live")
    : delayedDaily ? delayedBarsLabel(interval) : connectionLabel(connState);
  const badge = cached || delayedDaily || connState === "connecting" || connState === "error";
  return (
    <div className="studio-heading">
      <div className="studio-heading-main">
        <button
          ref={symbolButton}
          className="studio-symbol"
          data-depth-symbol={symbol}
          onClick={onOpenWatchlist}
          aria-label={ui("选择标的", "Choose symbol")}
          aria-expanded={watchlistOpen}
        >
          <span className="studio-symbol-avatar">
            <CompanyLogo symbol={symbol} />
          </span>
          <span>
            <b>{symbol}</b>
            <small>{exchange}</small>
          </span>
          <ChevronDown size={15} />
        </button>
        <div className="studio-price-row">
          <Number key={`${exchange}:${symbol}`} value={price !== undefined ? fmt(price) : "—"} className="studio-price" />
          <div
            className={`studio-price-change${change === null ? "" : change < 0 ? " is-down" : " is-up"}`}
          >
            {change !== null && changePct !== null ? (
              <>
                <span>{change >= 0 ? "+" : ""}{fmt(change)}</span>{" "}
                <span>{changePct >= 0 ? "+" : ""}{changePct.toFixed(2)}%</span>
              </>
            ) : "—"}
            {stale && <> <span>{ui("过期", "Stale")}</span></>}
          </div>
        </div>
      </div>
      <div className="studio-heading-meta">
        <div className="studio-heading-actions">
          <span className={`studio-status${badge ? " ui-badge" : ""}`}>{status}</span>
          <DeskEventChip calendar={calendar} />
        </div>
        <div className="studio-ohlc" aria-label={ui("K线数据", "Bar data")}>
          <span className="studio-hover-time">
            {hoveredBar ? ui("光标数据", "Cursor") : ui("最新K线", "Latest bar")}
          </span>
          {[
            [ui("开", "O"), displayedBar?.open],
            [ui("高", "H"), displayedBar?.high],
            [ui("低", "L"), displayedBar?.low],
            [ui("收", "C"), displayedBar?.close],
          ].map(([label, value]) => (
            <span key={label}>
              <i>{label}</i>
              <b>{typeof value === "number" ? fmt(value) : "—"}</b>
            </span>
          ))}
          <span>
            <i>ATR 14</i>
            <b>{atr ? fmt(atr.atr) : "—"}</b>
          </span>
        </div>
      </div>
    </div>
  );
}
