import { ui } from '../../../i18n';
import { useCallback, useState, type Dispatch, type KeyboardEvent, type SetStateAction } from "react";
import { createJournalEntry, type JournalEntry } from "../../../lib/api";
import { proseSymbol } from "../../../lib/questionSymbols";
import type { EntryType } from "../journalFormat";

// The new-entry form. Adding prepends a temporary row at once and swaps in the server row (or rolls back and
// restores the draft on failure), then reloads page 1.
export function useJournalComposer({ zh, setEntries, reload }: {
  zh: boolean;
  setEntries: Dispatch<SetStateAction<JournalEntry[]>>;
  reload: () => Promise<void>;
}) {
  const [symbol, setSymbol] = useState("MES");
  const [entryType, setEntryType] = useState<EntryType>("observation");
  const [note, setNote] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [composeError, setComposeError] = useState("");
  const [symbolError, setSymbolError] = useState("");

  const handleAdd = useCallback(async () => {
    const text = note.trim();
    if (!text || submitting) return;
    const code = proseSymbol(symbol);
    if (!code) {
      setSymbolError(ui("请输入有效代码，例如 NVDA 或 BRK.B。", "Enter a valid symbol, e.g. NVDA or BRK.B.", zh ? "zh" : "en"));
      return;
    }
    setSubmitting(true);
    setComposeError("");

    // Optimistic prepend with a temporary row, rolled back on failure — same
    // pattern as App.tsx's handleJournalToggle (mutate now, revert in catch).
    const tempId = `temp-${Date.now()}`;
    const optimistic: JournalEntry = {
      id: tempId,
      symbol: code,
      entry_type: entryType,
      note: text,
      created_at: new Date().toISOString(),
    };
    setEntries((prev) => [optimistic, ...prev]);
    setNote("");

    try {
      const saved = await createJournalEntry({
        symbol: code,
        entry_type: entryType,
        note: text,
      });
      // Swap the temp row for the server row (real id + canonical timestamp).
      setEntries((prev) => prev.map((e) => (e.id === tempId ? saved : e)));
      void reload();
    } catch (err) {
      setEntries((prev) => prev.filter((e) => e.id !== tempId)); // revert
      setNote(text); // restore the draft so it isn't lost
      setComposeError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  }, [note, symbol, entryType, submitting, zh, reload]);

  const onComposerKeyDown = (e: KeyboardEvent) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      handleAdd();
    }
  };

  return {
    symbol, setSymbol, entryType, setEntryType, note, setNote, submitting, composeError, symbolError, setSymbolError,
    handleAdd, onComposerKeyDown,
  };
}

export type JournalComposer = ReturnType<typeof useJournalComposer>;
