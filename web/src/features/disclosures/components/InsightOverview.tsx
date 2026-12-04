import { StatTile, StatTiles } from "../../../components/ui/StatTile";
import { Section } from "../../../components/ui/Section";
import { StateLine } from "../../../components/ui/StateLine";
import { Database } from "lucide-react";
import { ui } from "../../../i18n";
import type { DisclosureDataset, DisclosureInsights } from "../../../lib/disclosures";
import { count } from "../disclosureFormat";
import { TickerCard } from "./TickerCard";

export function InsightOverview({
  insights,
  dataset,
  loading,
}: {
  insights?: DisclosureInsights;
  dataset: DisclosureDataset;
  loading: boolean;
}) {
  const totals = insights
    ? insights.summary.buyEvents + insights.summary.sellEvents
    : 0;
  const buyPercent =
    totals && insights ? (insights.summary.buyEvents / totals) * 100 : 0;
  return (
    <div
      className="dr-overview"
      aria-busy={loading}
    >
      <Section variant="region" titleId="disclosure-insights-title" title={dataset === "offexchange" ? ui("场外成交观察", "Off-exchange volume") : dataset === "insiders" ? ui("内部人交易倾向", "Insider trading tilt") : ui("近期交易解读", "Recent trades")} actions={insights ? <span className="dr-overview-window">{insights.window.basis === "transaction_date" ? `${insights.window.startDate} — ${insights.window.endDate}` : ui("交易日期未提供", "Transaction dates unavailable")}</span> : undefined}>
      {insights ? (
        <>
          <StatTiles label={ui("解读统计", "Insight statistics")}>
            {insights.cards.map((card, index) => (
              <article
                key={card.id}
                className={`ui-stat dr-insight-card dr-insight-${card.tone}${index === 0 ? " is-primary" : ""}`}
              >
                <StatTile label={card.title} value={card.value} direction={card.tone === "positive" ? "up" : card.tone === "negative" ? "down" : "flat"} change={card.detail} />
                {card.id === "direction" && totals > 0 && (
                  <div
                    className="dr-event-balance"
                    role="img"
                    aria-label={ui(`按申报笔数，买入 ${insights.summary.buyEvents} 笔，卖出 ${insights.summary.sellEvents} 笔`, `By filing count: ${insights.summary.buyEvents} buys, ${insights.summary.sellEvents} sells`)}
                  >
                    <div className="dr-balance-track">
                      <span style={{ width: `${buyPercent}%` }} />
                      <span style={{ width: `${100 - buyPercent}%` }} />
                    </div>
                    <div>
                      <span>{ui("买入", "Buys")} {insights.summary.buyEvents}</span>
                      <span>{ui("卖出", "Sells")} {insights.summary.sellEvents}</span>
                    </div>
                  </div>
                )}
              </article>
            ))}
          </StatTiles>
          <div className="dr-insight-coverage">
            <Database size={13} aria-hidden="true" />
            <span>
              {insights.window.basis === "transaction_date"
                ? ui("近 30 日有效样本", "Valid sample, last 30 days")
                : ui("有效样本", "Valid sample")}{" "}
              {ui(`${count(insights.coverage.eligibleRows)} 条`, `${count(insights.coverage.eligibleRows)} rows`)}
            </span>
            {insights.coverage.missingDateRows > 0 && (
              <span>{ui(`缺少交易日期 ${insights.coverage.missingDateRows} 条`, `${insights.coverage.missingDateRows} missing transaction date`)}</span>
            )}
            {insights.coverage.excludedFutureRows > 0 && (
              <span>{ui(`已排除未来日期 ${insights.coverage.excludedFutureRows} 条`, `${insights.coverage.excludedFutureRows} future-dated excluded`)}</span>
            )}
          </div>
          {insights.tickers.length > 0 && (
            <div className="dr-active-tickers">
              <Section variant="region" title={ui("活跃标的", "Active tickers")} titleId="disclosure-active-title">
              <div className="dr-ticker-grid"><StatTiles label={ui("活跃标的", "Active tickers")}>
                {insights.tickers.map((ticker) => (
                  <TickerCard
                    key={ticker.ticker}
                    insights={insights}
                    ticker={ticker}
                    dataset={dataset}
                  />
                ))}
              </StatTiles></div></Section>
            </div>
          )}
        </>
      ) : loading ? (
        <>
          <StateLine kind="loading">{ui("正在整理公开数据…", "Preparing public data…")}</StateLine>
          <StatTiles>{[0, 1, 2].map(index => <StatTile key={index} label={ui("解读统计", "Insight statistics")} value="—" loading />)}</StatTiles>
        </>
      ) : (
        <StateLine kind="empty">{ui("暂无解读，展开原始记录核对", "No reading; open raw records to check")}</StateLine>
      )}
      </Section>
    </div>
  );
}
