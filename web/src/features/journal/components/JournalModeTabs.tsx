import { Tabs } from "../../../components/ui/Tabs";
import { ui } from "../../../i18n";

export type JournalMode = "journal" | "notes";

export default function JournalModeTabs({ zh, mode, changeMode, authed, entriesCount, notesCount }: {
  zh: boolean;
  mode: JournalMode;
  changeMode: (mode: JournalMode) => void;
  authed: boolean | null;
  // Already formatted ("12" or "50+").
  entriesCount: string;
  notesCount: string;
}) {
  return <div className="journal-mode"><Tabs label={ui("复盘类型", "Journal mode")} value={mode} onChange={value => changeMode(value as JournalMode)} items={[
    { value: "journal", label: ui("日志", "Entries") + (authed ? ` ${entriesCount}` : "") },
    { value: "notes", label: ui("交易笔记", "Trade notes") + (authed ? ` ${notesCount}` : "") },
  ]} /></div>;
}
