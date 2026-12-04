import { ui } from "../i18n";
import type { IndicatorLine } from "./indicators";

// lib/indicators.ts stays free of display copy; the legend and the preview translate its stable line keys here.
const LINE_LABELS: Record<string, () => string> = {
  signal: () => ui("信号线", "Signal"),
  histogram: () => ui("柱状图", "Histogram"),
  upper: () => ui("布林上轨", "Upper band"),
  middle: () => ui("布林中轨", "Middle band"),
  lower: () => ui("布林下轨", "Lower band"),
};

export function lineLabel(line: IndicatorLine): string {
  return LINE_LABELS[line.key]?.() ?? (line.label || ui("公式", "Formula"));
}
