import { StatTile } from "../../../components/ui/StatTile";
import { Link } from "react-router-dom";
import { ArrowRight, ChartCandlestick } from "lucide-react";
import CompanyLogo from "../../../components/CompanyLogo";
import { ui } from "../../../i18n";
import type { DisclosureDataset, DisclosureInsights } from "../../../lib/disclosures";
import { count, insightResearchLink } from "../disclosureFormat";

// A stat tile: logo and ticker as the label, the record count or volume as the number.
export function TickerCard({
  insights,
  ticker,
  dataset,
}: {
  insights: DisclosureInsights;
  ticker: DisclosureInsights["tickers"][number];
  dataset: DisclosureDataset;
}) {
  const chartLabel = ui(`查看 ${ticker.ticker} 图表`, `View ${ticker.ticker} chart`);
  return (
    <article className="ui-stat dr-ticker-card">
      <header className="dr-ticker-head">
        <h3 className="dr-symbol"><CompanyLogo symbol={ticker.ticker} />{ticker.ticker}</h3>
        <Link to={`/desk?symbol=${encodeURIComponent(ticker.ticker)}`} aria-label={chartLabel} title={chartLabel}><ChartCandlestick size={16} aria-hidden="true" /></Link>
      </header>
      <StatTile label={ui("记录", "Records")} value={dataset === "offexchange" ? ticker.observedTotalVolume == null ? "—" : ui(`${count(ticker.observedTotalVolume)} 股`, `${count(ticker.observedTotalVolume)} shares`) : ui(`${ticker.totalEvents} 笔`, `${ticker.totalEvents} ${ticker.totalEvents === 1 ? "record" : "records"}`)} />
      {/* `interpretation` repeats these counts, so the tile shows the numbers. */}
      {dataset !== "offexchange" && <p className="dr-ticker-split">
        <span className={ticker.buyEvents ? "up" : undefined}>{ui(`买入 ${ticker.buyEvents}`, `Buy ${ticker.buyEvents}`)}</span>
        <span className={ticker.sellEvents ? "dn" : undefined}>{ui(`卖出 ${ticker.sellEvents}`, `Sell ${ticker.sellEvents}`)}</span>
      </p>}
      <div className="dr-ticker-card-footer">
        <span>
          {dataset === "offexchange"
            ? ticker.shortVolumePercent != null
              ? ui(`卖空成交占比 ${ticker.shortVolumePercent.toFixed(1)}%`, `Short volume share ${ticker.shortVolumePercent.toFixed(1)}%`)
              : ui("占比无法计算", "Share not computable")
            : ui(`${ticker.actorCount} 位申报主体`, `${ticker.actorCount} ${ticker.actorCount === 1 ? "filer" : "filers"}`)}
        </span>
        <Link
          to={insightResearchLink(insights, ticker)}
          aria-label={ui(`研究标的 ${ticker.ticker}`, `Research ${ticker.ticker}`)}
        >
          {ui("研究", "Research")}
          <ArrowRight size={13} aria-hidden="true" />
        </Link>
      </div>
    </article>
  );
}
