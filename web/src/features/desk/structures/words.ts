import { ui } from "../../../i18n";
import type { StructureKind, StructurePlan } from "../../../lib/priceAction";

// Every word the 形态 overlay shows, keyed by role. The levels name what a pattern defines and none says to buy or sell:
// the detector's five-year replay found no structure kind beating matched random entries out of sample. Switching the
// overlay back to trading words is an edit to this table alone.
const KINDS: Record<StructureKind, () => string> = {
  three_push_up: () => ui("三推上涨", "Three pushes up"),
  three_push_down: () => ui("三推下跌", "Three pushes down"),
  symmetric_triangle: () => ui("对称三角形", "Symmetrical triangle"),
  ascending_triangle: () => ui("上升三角形", "Ascending triangle"),
  descending_triangle: () => ui("下降三角形", "Descending triangle"),
  double_top: () => ui("双顶", "Double top"),
  double_bottom: () => ui("双底", "Double bottom"),
  ascending_channel: () => ui("上升通道", "Rising channel"),
  descending_channel: () => ui("下降通道", "Falling channel"),
};
// A run of pushes is named by its count, three to five.
const PUSHES: Partial<Record<StructureKind, Array<() => string>>> = {
  three_push_up: [KINDS.three_push_up, () => ui("四推上涨", "Four pushes up"), () => ui("五推上涨", "Five pushes up")],
  three_push_down: [KINDS.three_push_down, () => ui("四推下跌", "Four pushes down"), () => ui("五推下跌", "Five pushes down")],
};

export const WORDS = {
  toggle: () => ui("形态", "Patterns"),
  shortSide: () => ui("空头", "Short side"),
  unavailable: () => ui("形态暂时不可用", "Patterns unavailable"),
  separator: () => ui("，", ", "),
  // The detector may name kinds this client does not know yet: they are still drawn, under the generic word.
  kind: (kind: string, anchors: number) =>
    ((PUSHES as Record<string, Array<() => string> | undefined>)[kind]?.[anchors - 3] ?? (KINDS as Record<string, (() => string) | undefined>)[kind])?.() ?? ui("形态", "Pattern"),
  level: {
    long: { entry: () => ui("突破位", "Breakout"), limit: () => ui("回踩位", "Pullback"), stop: () => ui("失效位", "Invalidation"), target: () => ui("目标位", "Target") },
    short: { entry: () => ui("跌破位", "Breakdown"), limit: () => ui("反弹位", "Bounce"), stop: () => ui("失效位", "Invalidation"), target: () => ui("目标位", "Target") },
  },
  // With both sides drawn, the names the two sides share say whose they are.
  side: { long: () => ui("（多头）", " (long side)"), short: () => ui("（空头）", " (short side)") },
};

export type LevelRole = "entry" | "stop" | "target";
// A limit entry waits back at its line, so it is named for the pullback (or bounce) to it, not a break through it.
export const levelName = (plan: StructurePlan, role: LevelRole, both: boolean) =>
  WORDS.level[plan.side][role === "entry" && plan.limit ? "limit" : role]() + (both && role !== "entry" ? WORDS.side[plan.side]() : "");
