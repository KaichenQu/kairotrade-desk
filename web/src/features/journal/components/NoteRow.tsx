import { ui } from '../../../i18n';
import { Button } from "../../../components/ui/button";
import { Trash2 } from "lucide-react";
import type { TradeNote } from "../../../lib/api";
import { directionCls, outcomeCls } from "../journalFormat";

// One timeline row: the note date in the left rail; symbol, direction and outcome, then the planned levels with
// the risk / reward as the heaviest figure.
export default function NoteRow({ item, zh, directionLabels, outcomeLabels, sourceLabels, onDelete }: {
  item: TradeNote;
  zh: boolean;
  directionLabels: Record<string, string>;
  outcomeLabels: Record<string, string>;
  sourceLabels: Record<string, string>;
  onDelete: () => void;
}) {
  return (
    <article
      className="journal-entry journal-note"
    >
      <time className="journal-when" dateTime={item.note_date || undefined}>{item.note_date || "—"}</time>
      <div className="journal-entry-body">
        <div className="journal-entry-top">
          <strong>{item.symbol_base}</strong>
          <span
            className={`journal-direction ${directionCls(item.direction)}`}
          >
            {directionLabels[item.direction] || item.direction}
          </span>
          <span
            className={`journal-outcome ${outcomeCls(item.outcome)}`}
          >
            {outcomeLabels[item.outcome] || item.outcome}
          </span>
          <Button variant="ghost" size="icon"
            className="journal-icon journal-delete"
            data-delete-id={item.id}
            onClick={onDelete}
            aria-label={
              ui(`删除笔记 ${item.symbol_base}`, `Delete note ${item.symbol_base}`, zh ? "zh" : "en")
            }
          >
            <Trash2 size={15} aria-hidden="true" />
          </Button>
        </div>
        <dl className="journal-note-levels">
          {([
            ["entry", ui("入场", "Entry", zh ? "zh" : "en"), item.entry_price],
            ["stop", ui("止损", "Stop", zh ? "zh" : "en"), item.stop_loss],
            ["target", ui("目标", "Target", zh ? "zh" : "en"), item.take_profit],
            ["rr", ui("盈亏比", "R/R", zh ? "zh" : "en"), item.risk_reward],
            ["confidence", ui("信心", "Confidence", zh ? "zh" : "en"), item.confidence],
          ] as const)
            .filter(
              ([, , value]) =>
                value !== null && value !== undefined,
            )
            .map(([key, label, value]) => (
              <div key={key} className={key === "rr" ? "is-lead" : undefined}>
                <dt>{label}</dt>
                <dd>{value}</dd>
              </div>
            ))}
        </dl>
        <span className="journal-source">
          <span>{sourceLabels[item.source] || item.source}</span>
          {item.analysis_type && <span>{item.analysis_type}</span>}
        </span>
      </div>
    </article>
  );
}
