import { ui } from '../i18n';
export const NOTE_DIRECTIONS = ["long", "short", "neutral"] as const;

export function getNoteLabels(zh: boolean): {
  directions: Record<string, string>;
  outcomes: Record<string, string>;
} {
  return {
    directions: {
      long: ui("做多", "Long", zh ? "zh" : "en"),
      short: ui("做空", "Short", zh ? "zh" : "en"),
      neutral: ui("中性", "Neutral", zh ? "zh" : "en"),
    },
    outcomes: {
      open: ui("持仓中", "Open", zh ? "zh" : "en"),
      win: ui("盈利", "Win", zh ? "zh" : "en"),
      loss: ui("亏损", "Loss", zh ? "zh" : "en"),
      breakeven: ui("保本", "Breakeven", zh ? "zh" : "en"),
      unknown: ui("未知", "Unknown", zh ? "zh" : "en"),
    },
  };
}
