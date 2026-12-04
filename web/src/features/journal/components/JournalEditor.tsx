import { Section } from "../../../components/ui/Section";
import { StateLine } from "../../../components/ui/StateLine";
import { ui } from "../../../i18n";
import { Button } from "../../../components/ui/button";
import { X } from "lucide-react";
import { Select, SelectOption } from "../../../components/ui/Select";
import { ENTRY_TYPES, SYMBOLS, type EntryType } from "../journalFormat";
import type { JournalComposer } from "../hooks/useJournalComposer";

export default function JournalEditor({ zh, isJournal, labels, composer, onClose }: {
  zh: boolean;
  isJournal: boolean;
  labels: Record<string, string>;
  composer: JournalComposer;
  onClose: () => void;
}) {
  const { symbol, setSymbol, entryType, setEntryType, note, setNote, submitting, composeError, symbolError, setSymbolError, handleAdd, onComposerKeyDown } = composer;
  return (
    <div
      id="journal-editor"
      className="journal-editor material-float"
    >
      <Section variant="region" title={isJournal ? ui("新日志", "New entry") : ui("导入笔记", "Import notes")} titleId="journal-editor-title" actions={<Button variant="ghost" size="icon" aria-label={ui("关闭编辑区", "Close editor")} onClick={onClose}><X size={17} aria-hidden="true" /></Button>}>
      <form
        className="journal-compose"
        onSubmit={(event) => {
          event.preventDefault();
          void handleAdd();
        }}
      >
        <div className="journal-field-row">
          <div className="journal-symbol-field">
            <label htmlFor="journal-symbol">{ui("标的", "Symbol")}</label>
            <div className="journal-symbol-controls">
              <input id="journal-symbol" aria-label={ui("标的", "Symbol")} value={symbol} onChange={event => { setSymbol(event.target.value.toUpperCase()); setSymbolError(""); }} maxLength={25} autoComplete="off" aria-invalid={Boolean(symbolError)} aria-describedby={symbolError ? "journal-symbol-error" : undefined} />
              <Select aria-label={ui("常用标的", "Common symbols")} placeholder={ui("常用", "Common")} value="" onValueChange={value => { setSymbol(value); setSymbolError(""); }}>
                {SYMBOLS.map(item => <SelectOption key={item} value={item}>{item}</SelectOption>)}
              </Select>
            </div>
            {symbolError && <div id="journal-symbol-error"><StateLine kind="error">{symbolError}</StateLine></div>}
          </div>
          <label>
            {ui("类型", "Type", zh ? "zh" : "en")}
            <Select
              aria-label={ui("类型", "Type", zh ? "zh" : "en")}
              value={entryType}
              onValueChange={(selectedValue) =>
                setEntryType(
                  selectedValue as EntryType,
                )
              }
            >
              {ENTRY_TYPES.map((type) => (
                <SelectOption key={type} value={type}>
                  {labels[type]}
                </SelectOption>
              ))}
            </Select>
          </label>
        </div>
        <label htmlFor="journal-draft">
          {ui("日志内容", "Entry", zh ? "zh" : "en")}
        </label>
        <textarea
          id="journal-draft"
          value={note}
          onChange={(event) => setNote(event.target.value)}
          onKeyDown={onComposerKeyDown}
          placeholder={
            ui("记录观察、交易依据或复盘结论…", "Observations, trade context or review…", zh ? "zh" : "en")
          }
        />
        {composeError && (
          <StateLine kind="error">{composeError}</StateLine>
        )}
        <div className="journal-editor-footer">
          <span>⌘ / Ctrl + Enter</span>
          <Button type="submit" className="journal-primary" aria-busy={submitting} disabled={!note.trim()}>
            {submitting ? ui("保存中…", "Saving…") : ui("添加日志", "Save entry")}
          </Button>
        </div>
      </form>
      </Section>
    </div>
  );
}
