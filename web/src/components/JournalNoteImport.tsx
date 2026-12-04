import { Section } from "./ui/Section";
import { Segmented } from "./ui/Segmented";
import { StateLine } from "./ui/StateLine";
import { Button } from "./ui/button";
import { ui } from "../i18n";
import { errorMessage } from "../lib/errorCopy";
import { NOTE_DIRECTIONS, getNoteLabels } from "../lib/journal";
import { useCallback, useState } from "react";
import { Upload, X } from "lucide-react";
import {
  importNotes,
  NeedCreditsError,
  type ImportNotesResult,
} from "../lib/api";
import { Select, SelectOption } from "./ui/Select";

const IMPORT_TABS = ["file", "paste", "form"] as const;
const OUTCOMES = ["open", "win", "loss", "breakeven", "unknown"] as const;
const MAX_NOTE_FILE_BYTES = 2 * 1024 * 1024;

function readFileAsText(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ""));
    reader.onerror = () =>
      reject(reader.error || new Error("File read failed"));
    reader.readAsText(file);
  });
}

// Empty-string inputs stay unset rather than coercing to 0.
function parseNum(v: string): number | undefined {
  const t = v.trim();
  if (!t) return undefined;
  const n = Number(t);
  return Number.isFinite(n) ? n : undefined;
}

interface JournalNoteImportProps {
  zh: boolean;
  visible: boolean;
  onClose: () => void;
  onImported: () => Promise<void>;
}

export default function JournalNoteImport({
  zh,
  visible,
  onClose,
  onImported,
}: JournalNoteImportProps) {
  const [importTab, setImportTab] =
    useState<(typeof IMPORT_TABS)[number]>("file");
  const [importing, setImporting] = useState(false);
  const [importResult, setImportResult] = useState<ImportNotesResult | null>(
    null,
  );
  const [importError, setImportError] = useState("");

  const [pasteText, setPasteText] = useState("");

  const [formSymbol, setFormSymbol] = useState("");
  const [formDate, setFormDate] = useState("");
  const [formDirection, setFormDirection] =
    useState<(typeof NOTE_DIRECTIONS)[number]>("long");
  const [formEntry, setFormEntry] = useState("");
  const [formStop, setFormStop] = useState("");
  const [formTarget, setFormTarget] = useState("");
  const [formRR, setFormRR] = useState("");
  const [formOutcome, setFormOutcome] =
    useState<(typeof OUTCOMES)[number]>("open");
  const [formConfidence, setFormConfidence] = useState("");
  const [formNote, setFormNote] = useState("");
  const [formErrors, setFormErrors] = useState<Record<string, string>>({});

  // Shared by all three import paths. Returns whether anything was imported
  // so callers know whether to clear their own draft state.
  const runImport = useCallback(
    async (body: Record<string, unknown>): Promise<boolean> => {
      setImporting(true);
      setImportError("");
      setImportResult(null);
      try {
        const result = await importNotes(body);
        setImportResult(result);
        if (result.imported.length > 0) onImported();
        return result.imported.length > 0;
      } catch (err) {
        if (err instanceof NeedCreditsError) {
          // The note-import 402 sends only balance/need, never the *Units fields.
          const balance = `${err.balance * 10} Kits`;
          const need = `${err.need * 10} Kits`;
          setImportError(
            ui(`额度不足，可用 ${balance}，需要 ${need}`, `Insufficient credits, available ${balance}, required ${need}`, zh ? "zh" : "en"),
          );
        } else {
          setImportError(err instanceof Error ? err.message : String(err));
        }
        return false;
      } finally {
        setImporting(false);
      }
    },
    [onImported, zh],
  );

  const handleFileChange = useCallback(
    async (e: React.ChangeEvent<HTMLInputElement>) => {
      const file = e.target.files?.[0];
      e.target.value = ""; // allow re-selecting the same file next time
      if (!file) return;
      if (file.size > MAX_NOTE_FILE_BYTES) {
        setImportError(ui("文件超过 2MB。", "File too large (max 2MB).", zh ? "zh" : "en"));
        return;
      }
      const lower = file.name.toLowerCase();
      const type = lower.endsWith(".md")
        ? "md_upload"
        : lower.endsWith(".csv")
          ? "csv"
          : null;
      if (!type) {
        setImportError(
          ui("仅支持 .md 或 .csv 文件。", "Only .md or .csv files are supported.", zh ? "zh" : "en"),
        );
        return;
      }
      try {
        const raw = await readFileAsText(file);
        await runImport({ type, raw, filename: file.name });
      } catch (err) {
        setImportError(err instanceof Error ? err.message : String(err));
      }
    },
    [runImport, zh],
  );

  const handlePasteImport = useCallback(async () => {
    const raw = pasteText.trim();
    if (!raw || importing) return;
    const ok = await runImport({ type: "freetext", raw });
    if (ok) setPasteText("");
  }, [pasteText, importing, runImport]);

  const handleFormImport = useCallback(async () => {
    const symbol = formSymbol.trim();
    const note = formNote.trim();
    if (!symbol || importing) return;
    const errors: Record<string, string> = {};
    for (const [key, value] of [["entry", formEntry], ["stop", formStop], ["target", formTarget], ["rr", formRR]])
      if (value.trim() && parseNum(value) === undefined) errors[key] = ui("请输入数字", "Enter a number", zh ? "zh" : "en");
    if (formConfidence.trim() && !/^[1-5]$/.test(formConfidence.trim()))
      errors.confidence = ui("请输入 1 到 5 的整数", "Enter a whole number from 1 to 5", zh ? "zh" : "en");
    setFormErrors(errors);
    if (Object.keys(errors).length) return;
    const ok = await runImport({
      type: "web_form",
      symbol,
      date: formDate || undefined,
      direction: formDirection,
      entry_price: parseNum(formEntry),
      stop_loss: parseNum(formStop),
      take_profit: parseNum(formTarget),
      risk_reward: parseNum(formRR),
      outcome: formOutcome,
      confidence: formConfidence.trim() ? Number(formConfidence) : undefined,
      note,
    });
    if (ok) {
      setFormSymbol("");
      setFormDate("");
      setFormEntry("");
      setFormStop("");
      setFormTarget("");
      setFormRR("");
      setFormConfidence("");
      setFormNote("");
      setFormErrors({});
    }
  }, [
    formSymbol,
    formDate,
    formDirection,
    formEntry,
    formStop,
    formTarget,
    formRR,
    formOutcome,
    formConfidence,
    formNote,
    importing,
    runImport,
    zh,
  ]);

  const { directions: directionLabels, outcomes: outcomeLabels } =
    getNoteLabels(zh);
  return (
    <div
      id="journal-note-editor"
      className="journal-editor material-float"
      hidden={!visible}
    >
      <Section variant="region" title={ui("导入笔记", "Import notes")} titleId="journal-note-editor-title" actions={<Button variant="ghost" size="icon" aria-label={ui("关闭编辑区", "Close editor")} disabled={importing} onClick={onClose}><X size={17} aria-hidden="true" /></Button>}>
      <fieldset className="journal-import-tabs" disabled={importing}><Segmented label={ui("导入方式", "Import method")} value={importTab} onChange={value => { if (!importing) setImportTab(value as typeof importTab); }} items={[
        { value: "file", label: ui("文件", "File") }, { value: "paste", label: ui("粘贴", "Paste") }, { value: "form", label: ui("表单", "Form") },
      ]} /></fieldset>
      <div
        id="journal-import-panel"
        role="region"
        aria-label={ui("笔记导入", "Note import")}
      >
        {importTab === "file" && (
          <div className="journal-file">
            <label className="journal-filepick">
              <Upload size={23} />
              <span>
                {importing
                  ? ui("导入中…", "Importing…", zh ? "zh" : "en")
                  : ui("选择 .md / .csv 文件", "Choose .md / .csv file", zh ? "zh" : "en")}
              </span>
              <input
                type="file"
                aria-label={ui("选择笔记文件", "Choose notes file", zh ? "zh" : "en")}
                accept=".md,.csv"
                onChange={handleFileChange}
                disabled={importing}
              />
            </label>
            <p>{ui(".md / .csv，最大 2 MB", ".md / .csv, up to 2 MB")}</p>
          </div>
        )}
        {importTab === "paste" && (
          <div className="journal-paste">
            <label htmlFor="journal-paste">
              {ui("交易记录", "Trade notes", zh ? "zh" : "en")}
            </label>
            <textarea
              id="journal-paste"
              value={pasteText}
              onChange={(event) => setPasteText(event.target.value)}
              disabled={importing}
              placeholder={
                ui("粘贴交易记录", "Paste trade notes")
              }
            />
            <div className="journal-editor-footer">
              <Button
                className="journal-primary"
                onClick={() => void handlePasteImport()}
                aria-busy={importing} disabled={!pasteText.trim()}
              >
                {importing
                  ? ui("导入中…", "Importing…", zh ? "zh" : "en")
                  : ui("导入", "Import", zh ? "zh" : "en")}
              </Button>
            </div>
          </div>
        )}
        {importTab === "form" && (
          <form
            className="journal-note-form"
            noValidate
            onSubmit={(event) => {
              event.preventDefault();
              void handleFormImport();
            }}
          >
            <div className="journal-form-grid">
              <label>
                {ui("标的", "Symbol", zh ? "zh" : "en")}
                <input
                  value={formSymbol}
                  onChange={(event) => setFormSymbol(event.target.value)}
                  placeholder="NVDA"
                  disabled={importing}
                  required
                />
              </label>
              <label>
                {ui("日期", "Date", zh ? "zh" : "en")}
                <input
                  type="date"
                  value={formDate}
                  onChange={(event) => setFormDate(event.target.value)}
                  disabled={importing}
                />
              </label>
              <label>
                {ui("方向", "Direction", zh ? "zh" : "en")}
                <Select
                  aria-label={ui("方向", "Direction", zh ? "zh" : "en")}
                  value={formDirection}
                  onValueChange={(selectedValue) =>
                    setFormDirection(
                      selectedValue as (typeof NOTE_DIRECTIONS)[number],
                    )
                  }
                  disabled={importing}
                >
                  {NOTE_DIRECTIONS.map((direction) => (
                    <SelectOption key={direction} value={direction}>
                      {directionLabels[direction]}
                    </SelectOption>
                  ))}
                </Select>
              </label>
              <label>
                {ui("结果", "Outcome", zh ? "zh" : "en")}
                <Select
                  aria-label={ui("结果", "Outcome", zh ? "zh" : "en")}
                  value={formOutcome}
                  onValueChange={(selectedValue) =>
                    setFormOutcome(selectedValue as (typeof OUTCOMES)[number])
                  }
                  disabled={importing}
                >
                  {OUTCOMES.map((outcome) => (
                    <SelectOption key={outcome} value={outcome}>
                      {outcomeLabels[outcome]}
                    </SelectOption>
                  ))}
                </Select>
              </label>
              {[
                ["entry", ui("入场", "Entry", zh ? "zh" : "en"), formEntry, setFormEntry],
                ["stop", ui("止损", "Stop", zh ? "zh" : "en"), formStop, setFormStop],
                ["target", ui("目标", "Target", zh ? "zh" : "en"), formTarget, setFormTarget],
                ["rr", ui("盈亏比", "Risk / reward", zh ? "zh" : "en"), formRR, setFormRR],
                [
                  "confidence",
                  ui("信心 1–5", "Confidence 1–5", zh ? "zh" : "en"),
                  formConfidence,
                  setFormConfidence,
                ],
              ].map(([key, label, value, setter]) => (
                <label key={String(key)}>
                  {String(label)}
                  <input
                    {...(key === "confidence" ? { type: "number", min: 1, max: 5, step: 1 } : { inputMode: "decimal" as const })}
                    value={String(value)}
                    onChange={(event) => {
                      (setter as (value: string) => void)(event.target.value);
                      setFormErrors((current) => ({ ...current, [String(key)]: "" }));
                    }}
                    disabled={importing}
                    aria-label={String(label)}
                    aria-invalid={Boolean(formErrors[String(key)])}
                    aria-describedby={formErrors[String(key)] ? `journal-form-error-${key}` : undefined}
                  />
                  {formErrors[String(key)] && (
                    <div id={`journal-form-error-${key}`}><StateLine kind="error">{formErrors[String(key)]}</StateLine></div>
                  )}
                </label>
              ))}
            </div>
            <label htmlFor="journal-form-note">{ui("备注", "Note", zh ? "zh" : "en")}</label>
            <textarea
              id="journal-form-note"
              value={formNote}
              onChange={(event) => setFormNote(event.target.value)}
              disabled={importing}
            />
            <div className="journal-editor-footer">

              <Button
                type="submit"
                className="journal-primary"
                aria-busy={importing} disabled={!formSymbol.trim()}
              >
                {importing
                  ? ui("导入中…", "Importing…", zh ? "zh" : "en")
                  : ui("导入", "Import", zh ? "zh" : "en")}
              </Button>
            </div>
          </form>
        )}
      </div>
      {importResult && (
        <div className="journal-import-result" role="status">
          <span>
            {ui(`已导入 ${importResult.imported.length}`, `Imported ${importResult.imported.length}`, zh ? "zh" : "en")}
          </span>
          <span>
            {ui(`已跳过 ${importResult.skipped.length}`, `Skipped ${importResult.skipped.length}`, zh ? "zh" : "en")}
          </span>
          {importResult.charged > 0 && (
            <span>
              {ui(`已扣 ${importResult.charged * 10} Kits`, `Charged ${importResult.charged * 10} Kits`, zh ? "zh" : "en")}
            </span>
          )}
          {importResult.errors.length > 0 && (
            <details>
              <summary>
                {ui(`错误 ${importResult.errors.length}`, `Errors ${importResult.errors.length}`, zh ? "zh" : "en")}
              </summary>
              <ul>
                {importResult.errors.map((error, index) => (
                  <li key={index}>{errorMessage(undefined, error.message, 422)}</li>
                ))}
              </ul>
            </details>
          )}
        </div>
      )}
      {importError && (
        <StateLine kind="error">{importError}</StateLine>
      )}
      </Section>
    </div>
  );
}
