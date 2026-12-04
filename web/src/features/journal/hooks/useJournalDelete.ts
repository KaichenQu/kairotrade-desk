import { useEffect, useRef, useState, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { deleteJournalEntry, deleteTradeNote, type JournalEntry, type TradeNote } from "../../../lib/api";
import type { RemovedKind } from "./usePagedList";

type Removed = { kind: RemovedKind; id: string; item: unknown };
interface List<T> {
  items: T[];
  visible: T[];
  setItems: Dispatch<SetStateAction<T[]>>;
  setError: (message: string) => void;
  load: () => Promise<void>;
}

// Delete asks first, then sends the DELETE at once and drops the row; a failed DELETE puts back only
// its own row, in the server's display order. The busy guard blocks another confirmation until reload settles.
// The focus plan lists candidate rows nearest first and is applied once the page-1 reload has rendered (`ready`),
// because that reload can unmount a row that was on a later page.
export function useJournalDelete({ gone, entries, notes, onNoteDeleted }: {
  gone: MutableRefObject<Set<string>>;
  entries: List<JournalEntry>;
  notes: List<TradeNote>;
  onNoteDeleted: () => void;
}) {
  const [deleting, setDeleting] = useState(false);
  const pending = useRef(false);
  const focusAfter = useRef<{ ids: string[]; ready: boolean } | null>(null);
  const [, setFocusTick] = useState(0);
  useEffect(() => {
    const plan = focusAfter.current;
    if (!plan?.ready) return;
    focusAfter.current = null;
    const button = plan.ids.map((id) => document.querySelector<HTMLElement>(`[data-delete-id="${CSS.escape(id)}"]:not(:disabled)`)).find(Boolean);
    (button ?? document.getElementById("journal-records-title"))?.focus();
  });
  const [confirming, setConfirming] = useState<{ kind: RemovedKind; id: string } | null>(null);
  const restore = (row: Removed) => {
    // Server order: journal created_at desc; notes note_date desc (null first), created_at desc.
    const key = (item: unknown) => {
      const x = item as { created_at: string; note_date?: string | null };
      return row.kind === "entry" ? x.created_at : (x.note_date ?? "\uffff") + "|" + x.created_at;
    };
    const put = <T extends { id: string }>(list: T[]) => {
      if (list.some((item) => item.id === row.id)) return list;
      const at = list.findIndex((item) => key(item) < key(row.item));
      const next = [...list];
      next.splice(at < 0 ? next.length : at, 0, row.item as T);
      return next;
    };
    if (row.kind === "entry") entries.setItems(put);
    else notes.setItems(put);
  };
  const confirmDelete = async () => {
    if (!confirming || pending.current) return;
    const { kind, id } = confirming;
    const item = kind === "entry" ? entries.items.find((x) => x.id === id) : notes.items.find((x) => x.id === id);
    if (!item) { setConfirming(null); return; }
    pending.current = true;
    setDeleting(true);
    const row: Removed = { kind, id, item };
    // The optimistic row is gone when the modal closes:
    // hand focus to the nearest enabled delete button (next rows first, optimistic temp- rows are disabled), else the list heading.
    const shown: { id: string }[] = kind === "entry" ? entries.visible : notes.visible;
    const at = shown.findIndex((x) => x.id === id);
    const plan = { ids: [...shown.slice(at + 1), ...shown.slice(0, at).reverse()].filter((x) => !x.id.startsWith("temp-")).map((x) => x.id), ready: false };
    focusAfter.current = plan;
    gone.current.add(`${kind}:${id}`);
    if (kind === "entry") entries.setItems((prev) => prev.filter((x) => x.id !== id));
    else notes.setItems((prev) => prev.filter((x) => x.id !== id));
    try {
      await (kind === "entry" ? deleteJournalEntry : deleteTradeNote)(id);
      if (kind === "note") onNoteDeleted();
      await (kind === "entry" ? entries.load() : notes.load());
    } catch (err) {
      gone.current.delete(`${kind}:${id}`);
      restore(row);
      const message = err instanceof Error ? err.message : String(err);
      if (kind === "entry") entries.setError(message);
      else notes.setError(message);
    }
    pending.current = false;
    setDeleting(false);
    setConfirming(null);
    plan.ready = true;
    if (focusAfter.current === plan) setFocusTick((n) => n + 1);
  };

  return { confirming, setConfirming, confirmDelete, deleting };
}
