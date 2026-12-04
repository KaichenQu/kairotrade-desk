import { Trash2 } from 'lucide-react';
import { Button } from '../../../components/ui/button';
import type { SavedResearch } from '../../../lib/research';

export interface RecentItem {
  id: string;
  title: string;
  meta: string;
  onOpen: () => void;
  onDelete?: () => void;
  deleteLabel?: string;
}

export function savedResearchItems(history: SavedResearch[], locale: string, open: (saved: SavedResearch) => void): RecentItem[] {
  return history.map(item => ({
    id: item.id,
    title: item.question,
    meta: new Date(item.createdAt).toLocaleDateString(locale),
    onOpen: () => open(item),
  }));
}

// The list of past runs shared by home and the history dialog.
export default function RecentList({ items, disabled = false, disabledWhy = {}, currentId }: {
  items: RecentItem[];
  disabled?: boolean;
  disabledWhy?: { title?: string; 'aria-describedby'?: string };
  /** The saved run on screen, marked in the thread's left column. */
  currentId?: string;
}) {
  return (
    <div className="rw-history-list">
      {items.map(item => (
        <div className="rw-history-row" key={item.id}>
          <button type="button" onClick={item.onOpen} disabled={disabled} aria-current={item.id === currentId || undefined} {...(disabled ? disabledWhy : {})}>
            {/* One line: the question leads, the date sits quiet at the right end. */}
            <span className="rw-history-title">{item.title}</span>
            <small>{item.meta}</small>
          </button>
          {item.onDelete && (
            <Button type="button" variant="ghost" size="icon" aria-label={item.deleteLabel} onClick={item.onDelete}>
              <Trash2 size={15} aria-hidden="true" />
            </Button>
          )}
        </div>
      ))}
    </div>
  );
}
