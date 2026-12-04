import { ui } from '../../../i18n';
import { Button } from "../../../components/ui/button";
import { Trash2 } from "lucide-react";
import type { JournalEntry } from "../../../lib/api";
import { fmtDate } from "../journalFormat";

// One timeline row: the time in the left rail, the symbol, type and note to its right.
export default function EntryRow({ entry, zh, labels, onDelete }: {
  entry: JournalEntry;
  zh: boolean;
  labels: Record<string, string>;
  onDelete: () => void;
}) {
  return (
    <article className="journal-entry">
      <time className="journal-when" dateTime={entry.created_at}>
        {fmtDate(entry.created_at, zh)}
      </time>
      <div className="journal-entry-body">
        <div className="journal-entry-top">
          <strong>{entry.symbol}</strong>
          <span className="journal-type">
            {labels[entry.entry_type] || entry.entry_type}
          </span>
          <Button variant="ghost" size="icon"
            className="journal-icon journal-delete"
            data-delete-id={entry.id}
            onClick={onDelete}
            disabled={entry.id.startsWith("temp-")}
            aria-label={
              ui(`删除日志 ${entry.symbol}`, `Delete entry ${entry.symbol}`, zh ? "zh" : "en")
            }
          >
            <Trash2 size={15} aria-hidden="true" />
          </Button>
        </div>
        <p>{entry.note}</p>
      </div>
    </article>
  );
}
