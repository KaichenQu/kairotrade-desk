import { Fragment, type ReactNode } from "react";
import { Section } from "../../components/ui/Section";
import { StateLine } from "../../components/ui/StateLine";
import { Quote, RefreshCw } from "lucide-react";
import { Button } from "../../components/ui/button";
import { neutralLabel } from "../../lib/vendorNeutral";
import { ui } from "../../i18n";
import { formatNumber, formatTime, type AgentRecord, type AgentSourceCard } from "../../lib/agentWatch";

function rowValue(record: AgentRecord): ReactNode {
  if (record.direction === "yes" && typeof record.score === "number") return formatNumber(record.score * 100, 1, "%");
  if (record.source === "quiver-ai" || record.source === "ai4trade") return formatNumber(record.score, 2, "%");
  const parts = [record.symbol, record.direction].filter(Boolean);
  return parts.length ? parts.map((part, index) => <Fragment key={index}>{index > 0 && " "}<span>{part}</span></Fragment>) : "—";
}

export function SourceCards({ cards, failed, retrying, onRetry, onQuote }: { cards: AgentSourceCard[]; failed: string[]; retrying: string[]; onRetry: (source: string) => void; onQuote: (record: AgentRecord) => void }) {
  return (
    <div className="aw-section aw-sources"><Section variant="region">
      <div className="aw-cards">
        {cards.map((card) => {
          return (
            <article key={card.source} className={`aw-card${card.enabled ? "" : " is-disabled"}`} data-source={card.source}><Section variant="region" title={card.label} actions={<>{card.stale && <span className="ui-badge aw-badge is-stale" data-tone="warn">{ui("待刷新", "Stale")}</span>}<span className="aw-count">{card.count}</span></>}>
              {failed.includes(card.source) && (
                <div className="aw-card-failure">
                  <StateLine kind="error">{ui("明细加载失败，可重试", "Details unavailable; retry")}</StateLine>
                  <Button type="button" variant="outline" size="sm" aria-busy={retrying.includes(card.source)} onClick={() => onRetry(card.source)} aria-label={ui(`重试：${card.label}`, `Retry: ${card.label}`)}>
                    <RefreshCw size={13} />
                    {ui("重试", "Retry")}
                  </Button>
                </div>
              )}
              {card.message ? (
                <StateLine kind="empty">{card.message}</StateLine>
              ) : (
                card.count === 0 && <StateLine kind="empty">{ui("暂无记录，稍后刷新", "No records; refresh later")}</StateLine>
              )}
              {card.top.length > 0 && (
                <ul>
                  {card.top.map((record) => {
                    const agent = neutralLabel(record.agent, "—");
                    return (
                      <li key={record.id}>
                        <span className="aw-card-agent">{agent}</span>
                        <span className="aw-card-value">{rowValue(record)}</span>
                        {record.text && (
                          <Button type="button" variant="ghost" size="icon" className="aw-quote-button" onClick={() => onQuote(record)} aria-label={ui(`查看引文：${agent}`, `View quote: ${agent}`)}>
                            <Quote size={13} />
                          </Button>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
              <div className="aw-foot">
                {card.observedAt && <time dateTime={card.observedAt}>{formatTime(card.observedAt)}</time>}
              </div>
            </Section></article>
          );
        })}
      </div>
    </Section></div>
  );
}
