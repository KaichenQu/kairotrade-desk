import { Button } from "./ui/button";
import { MemoryRouter, useInRouterContext, useSearchParams } from "react-router-dom";
import { PageHeader } from "./ui/PageHeader";
import { Section } from "./ui/Section";
import { StateLine } from "./ui/StateLine";
import { OverlayPresence } from "./ui/OverlayPresence";
import { getNoteLabels } from "../lib/journal";
import JournalNoteImport from "./JournalNoteImport";
import JournalStats from "./JournalStats";
import ConfirmDialog from "./ConfirmDialog";
import { ui } from "../i18n";
import { useEffect, useLayoutEffect, useState, useMemo, useRef } from "react";
import { Plus } from "lucide-react";
import { fetchJournal, fetchTradeNotes, type JournalEntry, type TradeNote } from "../lib/api";
import { entryLabels as entryLabelsFor, sourceLabels as sourceLabelsFor } from "../features/journal/journalFormat";
import JournalModeTabs from "../features/journal/components/JournalModeTabs";
import JournalFilters from "../features/journal/components/JournalFilters";
import JournalListFooter from "../features/journal/components/JournalListFooter";
import { usePagedList } from "../features/journal/hooks/usePagedList";
import { useJournalAuth } from "../features/journal/hooks/useJournalAuth";
import { useJournalComposer } from "../features/journal/hooks/useJournalComposer";
import { useJournalDelete } from "../features/journal/hooks/useJournalDelete";
import JournalEditor from "../features/journal/components/JournalEditor";
import EntryRow from "../features/journal/components/EntryRow";
import NoteRow from "../features/journal/components/NoteRow";

interface JournalPageProps {
  lang: string;
  onSignIn?: () => void;
  authenticated?: boolean;
}

const fetchEntries = (limit: number, offset: number) =>
  fetchJournal(limit, offset).then((result) => ({ rows: result.entries, hasMore: result.hasMore }));
const fetchNotes = (limit: number, offset: number) =>
  fetchTradeNotes(undefined, limit, offset).then((result) => ({ rows: result.notes, hasMore: result.hasMore }));

function JournalWorkspace({ lang, onSignIn, authenticated }: JournalPageProps) {
  const zh = lang === "zh";

  // Hook order is effect order: auth check, entries load, notes load, delete focus, sign-out reset.
  const authed = useJournalAuth(authenticated);
  // Ids ("kind:id") being deleted or deleted in this mount; a late list response must not bring them back.
  const gone = useRef(new Set<string>());
  const journal = usePagedList<JournalEntry>({ kind: "entry", authed, gone, fetchPage: fetchEntries });
  const composer = useJournalComposer({ zh, setEntries: journal.setItems, reload: journal.load });
  const tradeNotes = usePagedList<TradeNote>({ kind: "note", authed, gone, fetchPage: fetchNotes });
  const [statsTick, setStatsTick] = useState(0);

  const [params, setParams] = useSearchParams();
  const workspaceMode = params.get("tab") === "notes" ? "notes" : "journal";
  const [editorOpen, setEditorOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [typeFilter, setTypeFilter] = useState("all");
  const [directionFilter, setDirectionFilter] = useState("all");
  const entries = journal.items;
  const notes = tradeNotes.items;
  const visibleEntries = useMemo(
    () =>
      entries.filter(
        (entry) =>
          (typeFilter === "all" || entry.entry_type === typeFilter) &&
          `${entry.symbol} ${entry.note}`
            .toLowerCase()
            .includes(query.trim().toLowerCase()),
      ),
    [entries, typeFilter, query],
  );
  const visibleNotes = useMemo(
    () =>
      notes.filter(
        (item) =>
          (directionFilter === "all" || item.direction === directionFilter) &&
          `${item.symbol_base} ${item.symbol_raw} ${item.analysis_type || ""}`
            .toLowerCase()
            .includes(query.trim().toLowerCase()),
      ),
    [notes, directionFilter, query],
  );
  const { confirming, setConfirming, confirmDelete, deleting } = useJournalDelete({
    gone,
    entries: { ...journal, visible: visibleEntries },
    notes: { ...tradeNotes, visible: visibleNotes },
    onNoteDeleted: () => setStatsTick((n) => n + 1),
  });
  useEffect(() => {
    if (authed === false) {
      journal.setItems([]);
      tradeNotes.setItems([]);
      setEditorOpen(false);
    }
  }, [authed]);
  useLayoutEffect(() => {
    document.getElementById("journal-records-title")?.setAttribute("tabindex", "-1");
  });
  // The sheet follows the list in the DOM, so opening it moves focus into it.
  useEffect(() => {
    if (!editorOpen) return;
    const sheet = document.getElementById(workspaceMode === "journal" ? "journal-editor" : "journal-note-editor");
    sheet?.setAttribute("tabindex", "-1");
    sheet?.focus({ preventScroll: true });
  }, [editorOpen, workspaceMode]);
  const entryLabels = entryLabelsFor(zh);
  const { directions: directionLabels, outcomes: outcomeLabels } =
    getNoteLabels(zh);
  const sourceLabels = sourceLabelsFor(zh);
  const isJournal = workspaceMode === "journal";
  const current = isJournal ? journal : tradeNotes;
  const currentLoading = current.loading;
  const currentError = current.error;
  const loadFailed = current.failed;
  const hasMore = current.more;
  const countLabel = (n: number, more: boolean) => (more ? `${n}+` : String(n));
  const rowsCount = isJournal ? visibleEntries.length : visibleNotes.length;
  const loadedCount = isJournal ? entries.length : notes.length;
  const changeMode = (mode: "journal" | "notes") => {
    if (mode === workspaceMode) return;
    setParams(previous => {
      const next = new URLSearchParams(previous);
      next.set("tab", mode); return next;
    });
    setQuery("");
    setEditorOpen(false);
  };

  return (
    <div className="journal-page">
      {/* Mode tabs are underline tabs directly under the title; the new-entry action stays at the right of the title row. */}
      <PageHeader
        primary={authed ? <Button className="journal-primary" onClick={() => setEditorOpen(value => !value)} aria-expanded={editorOpen} aria-controls={isJournal ? "journal-editor" : "journal-note-editor"}><Plus size={16} aria-hidden="true" />{isJournal ? ui("写日志", "New entry") : ui("导入笔记", "Import notes")}</Button> : undefined}
        tabs={<JournalModeTabs zh={zh} mode={workspaceMode} changeMode={changeMode} authed={authed} entriesCount={countLabel(entries.length, journal.more)} notesCount={countLabel(notes.length, tradeNotes.more)} />}
      />
      <section
        id="journal-content"
        aria-label={ui("复盘记录", "Journal records")}
        className="journal-content"
      >
        {authed === null ? (
          <StateLine kind="loading">{ui("正在验证账户…", "Checking account…")}</StateLine>
        ) : !authed ? (
          <div className="journal-signin"><Section variant="region" title={ui("登录后保存复盘", "Sign in to save your journal")} titleId="journal-signin-title">
            <Button className="journal-primary" onClick={onSignIn}>{ui("登录", "Sign in")}</Button>
          </Section></div>
        ) : (
          // Notes: statistic tiles across the top, the timeline in the main column, grouped statistics in the inspector
          // from 1180 (after the timeline below it). The editor sheet docks at the bottom of the main column.
          <div className={`journal-workspace${isJournal ? "" : " has-stats"}`}>
            <div
              className="journal-records"
              aria-labelledby="journal-records-title"
            >
              <Section variant="region" title={isJournal ? ui("日志记录", "Entries") : ui("交易笔记", "Trade notes")} titleId="journal-records-title">
              <JournalFilters
                zh={zh}
                isJournal={isJournal}
                query={query}
                setQuery={setQuery}
                typeFilter={typeFilter}
                setTypeFilter={setTypeFilter}
                directionFilter={directionFilter}
                setDirectionFilter={setDirectionFilter}
                entryLabels={entryLabels}
                directionLabels={directionLabels}
              />
              {currentError && <StateLine kind="error">{currentError}</StateLine>}
              {loadFailed && <div className="journal-load-error"><StateLine kind="error" action={{ label: ui("重试", "Retry"), onClick: () => { if (!currentLoading) void current.load(); } }}>{isJournal ? ui("无法加载日志，稍后重试", "Entries unavailable; try again") : ui("无法加载交易笔记，稍后重试", "Trade notes unavailable; try again")}</StateLine></div>}
              {currentLoading && loadedCount === 0 ? <>
                <StateLine kind="loading">{ui("加载中…", "Loading…")}</StateLine>
                <div className="journal-skeleton" aria-hidden="true">{[0, 1, 2, 3].map(index => <span key={index} className="ui-skeleton" />)}</div>
              </> : rowsCount === 0 && !currentError && !loadFailed ? <StateLine kind="empty" action={!loadedCount ? { label: isJournal ? ui("写日志", "Write an entry") : ui("导入笔记", "Import notes"), onClick: () => setEditorOpen(true) } : undefined}>{loadedCount ? ui("未找到匹配记录，可修改筛选", "No matches; change the filter") : isJournal ? ui("暂无日志", "No entries yet") : ui("暂无交易笔记", "No trade notes yet")}</StateLine> : null}
              <div className={`journal-record-list${rowsCount > 0 ? ' ui-skeleton-reveal' : ''}`}>
                {isJournal
                  ? visibleEntries.map((entry) => (
                      <EntryRow key={entry.id} entry={entry} zh={zh} labels={entryLabels} onDelete={() => setConfirming({ kind: "entry", id: entry.id })} />
                    ))
                  : visibleNotes.map((item) => (
                      <NoteRow
                        key={item.id}
                        item={item}
                        zh={zh}
                        directionLabels={directionLabels}
                        outcomeLabels={outcomeLabels}
                        sourceLabels={sourceLabels}
                        onDelete={() => setConfirming({ kind: "note", id: item.id })}
                      />
                    ))}
              </div>
              {loadedCount > 0 && (
                <JournalListFooter
                  zh={zh}
                  rowsCount={rowsCount}
                  loadedCount={loadedCount}
                  hasMore={hasMore}
                  loading={currentLoading}
                  onLoadMore={() => void current.load(true)}
                />
              )}
            </Section></div>
            {editorOpen && isJournal && (
              <JournalEditor zh={zh} isJournal={isJournal} labels={entryLabels} composer={composer} onClose={() => setEditorOpen(false)} />
            )}
            <JournalNoteImport
              zh={zh}
              visible={editorOpen && !isJournal}
              onClose={() => setEditorOpen(false)}
              onImported={() => {
                setStatsTick((n) => n + 1);
                return tradeNotes.load();
              }}
            />
            {/* After the list and sheet in the DOM so Tab follows the visual order; CSS `order` lifts the tiles (not focusable) to the top. */}
            {!isJournal && <JournalStats zh={zh} refresh={statsTick} />}
          </div>
        )}
      </section>
      <OverlayPresence>{confirming && (
        <ConfirmDialog
          title={confirming.kind === "entry" ? ui("删除这条日志？", "Delete this entry?") : ui("删除这条笔记？", "Delete this note?")}
          body={confirming.kind === "entry" ? ui("日志删除后无法恢复。", "A deleted entry cannot be recovered.") : ui("笔记删除后无法恢复。", "A deleted note cannot be recovered.")}
          tone="danger"
          busy={deleting}
          cancelLabel={ui("取消", "Cancel")}
          confirmLabel={ui("删除", "Delete")}
          onCancel={() => setConfirming(null)}
          onConfirm={() => void confirmDelete()}
        />
      )}</OverlayPresence>
    </div>
  );
}

export default function JournalPage(props: JournalPageProps) {
  const routed = useInRouterContext();
  // Standalone embeds use the same URL-backed workspace without requiring an outer app router.
  return routed ? <JournalWorkspace {...props} /> : <MemoryRouter initialEntries={["/journal"]}><JournalWorkspace {...props} /></MemoryRouter>;
}
