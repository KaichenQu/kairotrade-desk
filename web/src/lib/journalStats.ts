import { ui, type Lang } from '../i18n';
// Shape of GET /api/journal/stats (internal/accounts/journal_stats.go). Rates are 0..1; null means no closed notes.
export interface StatGroup {
  key: string;
  count: number;
  winRate: number | null;
  avgRR: number | null;
}

export interface JournalStats {
  total: number;
  closed: number;
  winRate: number | null;
  avgRR: number | null;
  expectancyPlanned: number | null;
  byWeekday: StatGroup[];
  byDirection: StatGroup[];
  byAnalysisType: StatGroup[];
  bySymbol: StatGroup[];
  confidenceCalibration: { bucket: string; count: number; winRate: number | null }[];
  generatedAt: string;
  // The server reads a bounded number of recent notes; when more exist, window names what was counted.
  truncated: boolean;
  window?: { notes: number; oldestNoteDate?: string };
}

export type GroupKind = "byWeekday" | "byDirection" | "byAnalysisType" | "bySymbol";

const WEEKDAYS: Record<string, (lang?: Lang) => string> = {
  mon: (lang) => ui("周一", "Mon", lang),
  tue: (lang) => ui("周二", "Tue", lang),
  wed: (lang) => ui("周三", "Wed", lang),
  thu: (lang) => ui("周四", "Thu", lang),
  fri: (lang) => ui("周五", "Fri", lang),
  sat: (lang) => ui("周六", "Sat", lang),
  sun: (lang) => ui("周日", "Sun", lang),
};
const DIRECTIONS: Record<string, (lang?: Lang) => string> = {
  long: (lang) => ui("做多", "Long", lang),
  short: (lang) => ui("做空", "Short", lang),
  neutral: (lang) => ui("中性", "Neutral", lang),
};

export const GROUP_TITLES: Record<GroupKind, (lang?: Lang) => string> = {
  byWeekday: (lang) => ui("星期", "Weekday", lang),
  byDirection: (lang) => ui("方向", "Direction", lang),
  byAnalysisType: (lang) => ui("分析类型", "Analysis type", lang),
  bySymbol: (lang) => ui("标的", "Symbol", lang),
};

export function groupLabel(kind: GroupKind, key: string, zh: boolean): string {
  const table = kind === "byWeekday" ? WEEKDAYS : kind === "byDirection" ? DIRECTIONS : null;
  if (table?.[key]) return table[key](zh ? "zh" : "en");
  if (kind === "byAnalysisType" && key === "unknown") return ui("未标注", "Unlabelled", zh ? "zh" : "en");
  return key;
}

export function formatRate(value: number | null): string {
  return value === null ? "—" : `${(value * 100).toFixed(1)}%`;
}

export function formatRR(value: number | null): string {
  return value === null ? "—" : value.toFixed(2);
}

export function formatR(value: number | null): string {
  return value === null ? "—" : `${value > 0 ? "+" : ""}${value.toFixed(2)}R`;
}

// analysis_type and symbol come from user notes: keep them inside one markdown cell.
export function tableCell(text: string): string {
  return text.replace(/\|/g, "\\|").replace(/\s*[\r\n]+\s*/g, " ");
}

// The AI review receives this aggregate table only, never individual notes.
export function statsTable(stats: JournalStats, zh: boolean): string {
  const lines = [
    ui(`总笔数 ${stats.total}；已结束 ${stats.closed}；胜率 ${formatRate(stats.winRate)}；平均计划盈亏比 ${formatRR(stats.avgRR)}；计划期望值 ${formatR(stats.expectancyPlanned)}`, `Notes ${stats.total}; closed ${stats.closed}; win rate ${formatRate(stats.winRate)}; avg planned R:R ${formatRR(stats.avgRR)}; planned expectancy ${formatR(stats.expectancyPlanned)}`, zh ? "zh" : "en"),
  ];
  for (const kind of Object.keys(GROUP_TITLES) as GroupKind[]) {
    if (!stats[kind].length) continue;
    lines.push("", `| ${GROUP_TITLES[kind](zh ? "zh" : "en")} | ${ui("笔数 | 胜率 | 平均盈亏比", "Notes | Win rate | Avg R:R", zh ? "zh" : "en")} |`, "|---|---|---|---|");
    for (const g of stats[kind]) lines.push(`| ${tableCell(groupLabel(kind, g.key, zh))} | ${g.count} | ${formatRate(g.winRate)} | ${formatRR(g.avgRR)} |`);
  }
  if (stats.confidenceCalibration.length) {
    lines.push("", `| ${ui("信心 | 笔数 | 胜率", "Confidence | Notes | Win rate", zh ? "zh" : "en")} |`, "|---|---|---|");
    for (const c of stats.confidenceCalibration) lines.push(`| ${c.bucket} | ${c.count} | ${formatRate(c.winRate)} |`);
  }
  return lines.join("\n");
}

export function reviewPrompt(stats: JournalStats, zh: boolean): string {
  return ui(`以下是我的交易笔记汇总统计（胜率只计已结束笔记；盈亏比与期望值为计划值，不是实际成交结果）。请用中文点评：样本量是否足够、哪些分组表现明显偏离整体、信心是否与胜率一致，并给出三条可执行的复盘改进。不要虚构统计表之外的数据。\n\n${statsTable(stats, true)}`, `Below are aggregate statistics of my trade notes (win rate counts closed notes only; R:R and expectancy are planned, not realized). Review in English: whether the sample is large enough, which groups deviate clearly from the overall figures, whether confidence matches win rate, and three actionable improvements. Do not invent data beyond this table.\n\n${statsTable(stats, false)}`, zh ? "zh" : "en");
}
