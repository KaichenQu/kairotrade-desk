import { getLang } from "../../../i18n";
import { useEffect, useRef, useState, type RefObject } from "react";
import type { AutoscaleInfo, IChartApi, ISeriesApi, ISeriesPrimitive, ISeriesPrimitivePaneRenderer, ISeriesPrimitivePaneView, SeriesAttachedParameter, SeriesType, Time } from "lightweight-charts";
import type { Bar } from "../../../lib/helpers";
import type { StructurePlan, StructurePoint } from "../../../lib/priceAction";
import type { Series } from "../../../components/Chart";
import { WORDS, levelName, type LevelRole } from "./words";
import type { Patterns } from "./useStructures";
import { barStep, barTimes, type Point, type XY } from "../drawings/model";
import { barScale, patchText, projectPoints } from "../drawings/primitive";

// colors: one per structure, newest first; tint: the opacity of an alive and an ended structure's fill; entry, stop and
// target colour the dashed levels.
export interface StructureStyle { colors: string[]; tint: { alive: number; ended: number }; entry: string; stop: string; target: string; muted: string; surface: string; font: string }
// ink colours a mark's lines, arrows and name, tint its fill. arrows: a three push's pushes, each to its push.
interface Mark { name: string; lines: Array<[Point, Point]>; arrows: Array<[Point, Point]>; label: Point; high: boolean; ink: string; tint: string; fill: Point[] | null }
// An ended structure's lines, arrows and name are drawn at this opacity of its colour.
const ENDED_INK = 0.55;
// An arrow, in CSS pixels so it reads the same at every zoom: its head's length back from the tip and half width, and
// its shaft's width.
const HEAD_LENGTH = 12, HEAD_HALF = 5, SHAFT = 2;
// The head of an arrow from `from` with its tip on `to` (the push bar's extreme), and the shaft's end at its base, so
// the line never runs past the tip; null when the two meet on screen.
function arrowHead(from: XY, to: XY): { base: XY; corners: [XY, XY, XY] } | null {
  const length = Math.hypot(to.x - from.x, to.y - from.y);
  if (!length) return null;
  const ux = (to.x - from.x) / length, uy = (to.y - from.y) / length, back = Math.min(HEAD_LENGTH, length);
  const base = { x: to.x - ux * back, y: to.y - uy * back };
  return { base, corners: [to, { x: base.x - uy * HEAD_HALF, y: base.y + ux * HEAD_HALF }, { x: base.x + uy * HEAD_HALF, y: base.y - ux * HEAD_HALF }] };
}
// A #rrggbb colour at opacity alpha.
const fade = (color: string, alpha: number) => {
  const value = parseInt(color.slice(1), 16);
  return `rgba(${value >> 16}, ${(value >> 8) & 255}, ${value & 255}, ${alpha})`;
};
export interface Level { name: string; price: number; role: LevelRole }
interface LayerState {
  marks: Mark[];
  levels: Level[];
  // The failed-request line, at the levels' place on the last close.
  notice: string | null;
  close: number | null;
  times: number[];
  step: number;
  style: StructureStyle;
}

// Each plan's levels, long first; with both sides shown the names they share say whose they are.
export function planLevels(plans: StructurePlan[]): Level[] {
  const both = plans.length > 1;
  return plans.flatMap(plan => (["entry", "stop", "target"] as const).map(role => ({ name: levelName(plan, role, both), price: plan[role], role })));
}
const levelText = (level: Level, format: (price: number) => string) => `${level.name} ${format(level.price)}`;
interface Box { left: number; top: number; right: number; bottom: number }
// The rectangle patchText fills for text whose baseline is at y.
const textBox = (context: CanvasRenderingContext2D, text: string, x: number, y: number): Box =>
  ({ left: x - 2, top: y - 13, right: x + context.measureText(text).width + 2, bottom: y });
const overlaps = (a: Box, b: Box) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;

// The 形态 overlay: read-only, so it has no hitTest, is not a Drawing and is never saved; 清除全部画线 and 隐藏画线 leave it alone.
class StructureLayer implements ISeriesPrimitive<Time> {
  // Set by update() before the layer is attached.
  state!: LayerState;
  chart: IChartApi | null = null;
  series: ISeriesApi<SeriesType> | null = null;
  private request: (() => void) | null = null;
  // The tint sits behind the candles; lines, levels and names above them.
  private views: ISeriesPrimitivePaneView[] = [
    { zOrder: () => "bottom", renderer: () => ({ draw: target => this.drawTint(target) }) },
    { zOrder: () => "top", renderer: () => ({ draw: target => this.draw(target) }) },
  ];

  attached({ chart, series, requestUpdate }: SeriesAttachedParameter<Time, SeriesType>) {
    this.chart = chart as IChartApi;
    this.series = series;
    this.request = requestUpdate;
  }
  detached() { this.chart = null; this.series = null; this.request = null; }
  paneViews() { return this.views; }
  // The price axis takes in every level, so a target or stop beyond the visible bars is still on the chart.
  autoscaleInfo(): AutoscaleInfo | null {
    const prices = this.state?.levels.map(level => level.price) ?? [];
    return prices.length ? { priceRange: { minValue: Math.min(...prices), maxValue: Math.max(...prices) } } : null;
  }
  update(state: LayerState) { this.state = state; this.request?.(); }

  private drawTint(target: Parameters<ISeriesPrimitivePaneRenderer["draw"]>[0]) {
    const { marks, times, step } = this.state;
    const series = this.series;
    if (!series || !times.length) return;
    target.useMediaCoordinateSpace(({ context }) => {
      marks.forEach(mark => {
        const corners = mark.fill && projectPoints(this.chart, series, mark.fill, times, step);
        if (!corners) return;
        context.fillStyle = mark.tint;
        context.beginPath();
        corners.forEach(({ x, y }, k) => (k ? context.lineTo(x, y) : context.moveTo(x, y)));
        context.closePath();
        context.fill();
      });
    });
  }

  private draw(target: Parameters<ISeriesPrimitivePaneRenderer["draw"]>[0]) {
    const { marks, levels, notice, close, times, step, style } = this.state;
    const scale = barScale(this.chart), series = this.series;
    if (!scale || !series || !times.length) return;
    const width = this.chart?.timeScale().width() ?? 0, format = series.priceFormatter();
    target.useMediaCoordinateSpace(({ context }) => {
      context.font = `11px ${style.font}`;
      context.textBaseline = "bottom";
      context.setLineDash([]);
      context.lineWidth = 1.5;
      marks.forEach(mark => {
        const heads = mark.arrows.flatMap(arrow => {
          const ends = projectPoints(this.chart, series, arrow, times, step), head = ends && arrowHead(ends[0], ends[1]);
          return ends && head ? [{ from: ends[0], ...head }] : [];
        });
        context.strokeStyle = mark.ink;
        context.lineWidth = heads.length ? SHAFT : 1.5;
        context.beginPath();
        for (const line of mark.lines) {
          const ends = projectPoints(this.chart, series, line, times, step);
          if (ends) { context.moveTo(ends[0].x, ends[0].y); context.lineTo(ends[1].x, ends[1].y); }
        }
        for (const { from, base } of heads) { context.moveTo(from.x, from.y); context.lineTo(base.x, base.y); }
        context.stroke();
        if (!heads.length) return;
        context.fillStyle = mark.ink;
        context.beginPath();
        for (const { corners: [tip, left, right] } of heads) { context.moveTo(tip.x, tip.y); context.lineTo(left.x, left.y); context.lineTo(right.x, right.y); context.closePath(); }
        context.fill();
      });
      // Levels run from the last bar to the plot's right edge, where their labels sit, kept 14px apart.
      const last = scale.origin + (times.length - 1) * scale.spacing;
      const rows = levels
        .map(level => ({ level, y: series.priceToCoordinate(level.price) as number | null }))
        .filter((row): row is { level: Level; y: number } => row.y !== null)
        .sort((a, b) => a.y - b.y);
      context.lineWidth = 1;
      context.setLineDash([6, 4]);
      for (const { level, y } of rows) {
        context.strokeStyle = style[level.role];
        context.beginPath();
        context.moveTo(Math.max(last, 0), y);
        context.lineTo(width, y);
        context.stroke();
      }
      context.setLineDash([]);
      // A label sits above its line, so the highest one would reach into the band the price axis keeps clear for the
      // headline, legend and source line floating over the plot; labels start below that band.
      const band = series.priceScale().options().scaleMargins.top * (this.chart?.paneSize().height ?? 0);
      const height = this.chart?.paneSize().height ?? 0;
      const taken: Box[] = [];
      let previous = band;
      for (const { level, y } of rows) {
        const text = levelText(level, price => format.format(price)), top = Math.max(y - 3, previous + 14), x = width - context.measureText(text).width - 6;
        patchText(context, text, x, top, style[level.role], style.surface);
        taken.push(textBox(context, text, x, top));
        previous = top;
      }
      // The newest structure ends by the right edge, where the level labels sit, and a stop often sits at its extreme,
      // where its name is: a name takes the first place by its last anchor that is inside the plot and clear of every label
      // and earlier name (right on its own side, left, then the other side, then left of all labels), and is drawn last so
      // nothing covers it.
      marks.forEach(mark => {
        const at = projectPoints(this.chart, series, [mark.label], times, step)?.[0];
        if (!at) return;
        const wide = context.measureText(mark.name).width, own = mark.high ? at.y - 6 : at.y + 18, other = mark.high ? at.y + 18 : at.y - 6;
        // A narrow plot can leave no room beside the anchor: then the name goes left of every label, still on its row.
        const clear = Math.min(...taken.map(box => box.left)) - wide - 4;
        const places = [[at.x + 6, own], [at.x - 6 - wide, own], [at.x + 6, other], [at.x - 6 - wide, other], [clear, own], [clear, other]] as const;
        const fits = ([x, y]: readonly [number, number]) => {
          const box = textBox(context, mark.name, x, y);
          return box.left >= 0 && box.right <= width && box.top >= 0 && box.bottom <= height && !taken.some(other => overlaps(box, other));
        };
        const [x, y] = places.find(fits) ?? places[0];
        patchText(context, mark.name, x, y, mark.ink, style.surface);
        taken.push(textBox(context, mark.name, x, y));
      });
      const y = notice && close !== null ? series.priceToCoordinate(close) : null;
      if (notice && y != null) patchText(context, notice, width - context.measureText(notice).width - 6, y - 3, style.muted, style.surface);
    });
  }
}

// Daily bars are keyed by their UTC date, so an anchor's time is moved the same way as the bars (barTimes).
const point = (time: number, price: number, daily: boolean): Point => ({ t: daily ? Math.floor(time / 86400) * 86400 : time, price });

// Draws a structures report on the visible main series, re-attached on the daily rebuild and the chart-type switch like the
// drawing layer. Returns the line naming what it drew for screen readers, built from the same words and the series' own
// price format as the canvas labels; null while 形态 is off or nothing has arrived.
export function useStructureLayer({ api, bars, isDaily, chartType, style, patterns, barSeconds }: {
  api: RefObject<Series | null>; bars: Bar[]; isDaily: boolean; chartType: "candles" | "line"; style: StructureStyle;
  patterns: Patterns | undefined; barSeconds: number;
}): string | null {
  const [status, setStatus] = useState<string | null>(null);
  const report = patterns?.report ?? null, failed = patterns?.failed ?? false;
  const layer = useRef(new StructureLayer());
  const attachedTo = useRef<{ chart: IChartApi; series: ISeriesApi<"Candlestick" | "Area"> } | null>(null);
  const render = () => {
    const times = barTimes(bars, isDaily);
    // What starts before the first loaded bar is left out, never placed by guess.
    const first = times[0] ?? Infinity, shown = (at: Point) => at.t >= first;
    const marks = (report?.structures ?? []).flatMap(item => {
      // The label sits on the last anchor, or on the end of the last line when a structure carries no anchors.
      const last = item.anchors[item.anchors.length - 1] ?? item.lines[item.lines.length - 1]?.to;
      if (!last) return [];
      const label = point(last.time, last.price, isDaily);
      const ends = (lines: Array<{ from: StructurePoint; to: StructurePoint }>) => lines
        .map(line => [point(line.from.time, line.from.price, isDaily), point(line.to.time, line.to.price, isDaily)] as [Point, Point])
        .filter(([from, to]) => shown(from) && shown(to));
      // A three push draws all its legs as arrows in place of the lines through its pushes, or its lines when a leg
      // starts before the loaded bars or the answer has no legs (cached before they existed).
      const legs = ends(item.legs ?? []);
      const arrows = legs.length && legs.length === item.legs?.length ? legs : [], lines = arrows.length ? [] : ends(item.lines);
      // Three pushes carry their polygon; the other kinds are tinted between their two lines as drawn.
      const [a, b] = item.lines;
      const fill = (item.fill ?? (b && !item.kind.startsWith("three_push") ? [a.from, a.to, b.to, b.from] : [])).map(at => point(at.time, at.price, isDaily));
      return (lines.length || arrows.length) && shown(label) ? [{
        name: WORDS.kind(item.kind, item.anchors.length), lines, arrows, label, high: "side" in last && last.side === "high", ended: item.ended === true,
        fill: fill.length > 2 && fill.every(shown) ? fill : null,
      }] : [];
    }).map(({ ended, ...mark }, index) => {
      const color = style.colors[index % style.colors.length];
      return { ...mark, ink: ended ? fade(color, ENDED_INK) : color, tint: fade(color, ended ? style.tint.ended : style.tint.alive) };
    });
    const levels = planLevels(report?.plans ?? []);
    // A structure with no plan draws its lines and name and no levels: that absence is the state.
    const notice = failed ? WORDS.unavailable() : null;
    const formatter = series()?.priceFormatter(), format = (price: number) => formatter?.format(price) ?? String(price);
    setStatus(failed ? notice : report ? [...marks.map(mark => mark.name), ...levels.map(level => levelText(level, format))].join(WORDS.separator()) : null);
    layer.current.update({ marks, levels, notice, close: bars[bars.length - 1]?.close ?? null, times, step: barStep(times, barSeconds), style });
  };
  const series = () => (api.current ? (chartType === "line" ? api.current.line : api.current.candles) : null);

  useEffect(() => {
    const main = api.current, target = series();
    if (!main || !target) return;
    const previous = attachedTo.current;
    if (previous?.chart === main.chart && previous.series === target) return;
    if (previous?.chart === main.chart) previous.series.detachPrimitive(layer.current);
    // A rebuilt chart removed the old one without detaching: drop its references so render() never asks it to redraw.
    else layer.current.detached();
    render();
    target.attachPrimitive(layer.current);
    attachedTo.current = { chart: main.chart, series: target };
  }, [isDaily, chartType]);

  const lang = getLang();
  useEffect(() => { render(); }, [report, failed, bars, isDaily, style, lang]);
  return status;
}
