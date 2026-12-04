import { ui } from '../../i18n';
export const ENTRY_TYPES = ["observation", "entry", "exit", "review"] as const;
export type EntryType = (typeof ENTRY_TYPES)[number];
export const SYMBOLS = ["AAPL", "NVDA", "TSLA", "SPY", "MES", "MNQ", "MGC", "MCL"];

export function directionCls(direction: string): string {
  if (direction === "long") return "up";
  if (direction === "short") return "dn";
  return "";
}

export function outcomeCls(outcome: string): string {
  if (outcome === "win") return "up";
  if (outcome === "loss") return "dn";
  if (outcome === "open") return "amber";
  return "";
}

// Local time zone: today shows the time only, other days the short date and time.
export function fmtDate(iso: string, zh: boolean): string {
  const d = new Date(iso);
  const now = new Date();
  const sameDay = d.toDateString() === now.toDateString();
  const time = d.toLocaleTimeString(zh ? "zh-CN" : "en-US", {
    hour: "2-digit",
    minute: "2-digit",
  });
  if (sameDay) return `${ui("今天", "Today", zh ? "zh" : "en")} ${time}`;
  const date = d.toLocaleDateString(zh ? "zh-CN" : "en-US", {
    month: "short",
    day: "numeric",
  });
  return `${date} ${time}`;
}

export const entryLabels = (zh: boolean): Record<string, string> => ({
  observation: ui("观察", "Observation", zh ? "zh" : "en"),
  entry: ui("入场", "Entry", zh ? "zh" : "en"),
  exit: ui("离场", "Exit", zh ? "zh" : "en"),
  review: ui("复盘", "Review", zh ? "zh" : "en"),
});

export const sourceLabels = (zh: boolean): Record<string, string> => ({
  web_form: ui("手动录入", "Manual", zh ? "zh" : "en"),
  freetext: ui("文本导入", "Text import", zh ? "zh" : "en"),
  md_upload: "Markdown",
  csv: "CSV",
  obsidian_sync: ui("笔记同步", "Note sync", zh ? "zh" : "en"),
});
