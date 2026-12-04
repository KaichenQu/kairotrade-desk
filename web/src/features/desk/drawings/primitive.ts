import type { IChartApi, ISeriesApi, ISeriesPrimitive, ISeriesPrimitiveAxisView, ISeriesPrimitivePaneRenderer, ISeriesPrimitivePaneView, Logical, SeriesAttachedParameter, SeriesType, Time } from "lightweight-charts";
import { fibPrice, hitShape, shape, timeToLogical, type Drawing, type Point, type Shape, type XY } from "./model";

// surface: the chart's panel colour, behind handles, fib labels and the axis label text.
export interface LayerStyle { line: string; fill: string; surface: string; font: string }
export interface LayerState {
  drawings: Drawing[];
  // The drawing being placed, its last point following the pointer.
  draft: Drawing | null;
  selected: string | null;
  placing: boolean;
  times: number[];
  step: number;
  style: LayerStyle;
}

// Bar spacing from two whole logicals: logicalToCoordinate returns 0 for a fractional one.
export function barScale(chart: IChartApi | null): { origin: number; spacing: number } | null {
  const time = chart?.timeScale();
  const origin = time?.logicalToCoordinate(0 as Logical), next = time?.logicalToCoordinate(1 as Logical);
  return origin == null || next == null ? null : { origin, spacing: next - origin };
}
// Stored points on screen; null while the chart or a price is not ready.
export function projectPoints(chart: IChartApi | null, series: ISeriesApi<SeriesType> | null, points: Point[], times: number[], step: number): XY[] | null {
  const scale = barScale(chart);
  if (!scale || !series || !times.length) return null;
  const result: XY[] = [];
  for (const point of points) {
    const y = series.priceToCoordinate(point.price);
    if (y === null) return null;
    result.push({ x: scale.origin + timeToLogical(point.t, times, step) * scale.spacing, y });
  }
  return result;
}
// Text whose left edge is x and baseline y, on a patch of the panel colour so candles under it do not swallow it.
export function patchText(context: CanvasRenderingContext2D, text: string, x: number, y: number, ink: string, surface: string) {
  context.fillStyle = surface;
  context.fillRect(x - 2, y - 13, context.measureText(text).width + 4, 13);
  context.fillStyle = ink;
  context.fillText(text, x, y);
}

// One primitive on the visible main series draws every drawing of the instrument; the library redraws it on each scroll and zoom.
export class DrawingLayer implements ISeriesPrimitive<Time> {
  // Set by update() before the layer is attached.
  state!: LayerState;
  chart: IChartApi | null = null;
  series: ISeriesApi<SeriesType> | null = null;
  private request: (() => void) | null = null;
  private axis: ISeriesPrimitiveAxisView[] = [];
  private views: ISeriesPrimitivePaneView[] = [{ zOrder: () => "top", renderer: () => ({ draw: target => this.draw(target) }) }];

  attached({ chart, series, requestUpdate }: SeriesAttachedParameter<Time, SeriesType>) {
    this.chart = chart as IChartApi;
    this.series = series;
    this.request = requestUpdate;
  }
  detached() { this.chart = null; this.series = null; this.request = null; }
  paneViews() { return this.views; }
  priceAxisViews() { return this.axis; }

  update(state: LayerState) {
    this.state = state;
    // A horizontal line names its price on the axis; the array is rebuilt only here, as the library caches it by reference.
    this.axis = [...state.drawings, ...(state.draft ? [state.draft] : [])].filter(item => item.tool === "hline").map(item => ({
      coordinate: () => this.series?.priceToCoordinate(item.points[0].price) ?? -100,
      text: () => this.series?.priceFormatter().format(item.points[0].price) ?? "",
      textColor: () => this.state.style.surface,
      backColor: () => this.state.style.line,
    }));
    this.request?.();
  }

  logicalAt(x: number): number | null {
    const scale = barScale(this.chart);
    return scale && scale.spacing ? (x - scale.origin) / scale.spacing : null;
  }
  shapeOf(drawing: Drawing): Shape | null {
    const points = projectPoints(this.chart, this.series, drawing.points, this.state.times, this.state.step);
    return points && shape(drawing.tool, points, this.chart?.timeScale().width() ?? 0);
  }
  // The top-most drawing under the point, with the handle index or "body".
  hit(x: number, y: number, tolerance: number): { id: string; part: number | "body" } | null {
    for (const drawing of [...this.state.drawings].reverse()) {
      const target = this.shapeOf(drawing);
      const part = target && hitShape(target, x, y, tolerance);
      if (part !== null) return { id: drawing.id, part };
    }
    return null;
  }
  // Only sets the cursor; selection and drags run on the chart's own pointer listeners (useDrawingLayer).
  hitTest(x: number, y: number) {
    if (this.state.placing) return { externalId: "drawing-placing", zOrder: "top" as const, cursorStyle: "crosshair" };
    const found = this.hit(x, y, 6);
    return found && { externalId: found.id, zOrder: "top" as const, cursorStyle: found.part === "body" ? "move" : "pointer" };
  }

  private draw(target: Parameters<ISeriesPrimitivePaneRenderer["draw"]>[0]) {
    const { drawings, draft, selected, style } = this.state;
    target.useMediaCoordinateSpace(({ context }) => {
      for (const drawing of draft ? [...drawings, draft] : drawings) {
        const target = this.shapeOf(drawing);
        if (!target) continue;
        const active = drawing.id === selected || drawing === draft;
        context.fillStyle = style.fill;
        for (const polygon of target.fills) {
          context.beginPath();
          polygon.forEach((point, index) => (index ? context.lineTo(point.x, point.y) : context.moveTo(point.x, point.y)));
          context.closePath();
          context.fill();
        }
        context.strokeStyle = style.line;
        context.lineWidth = active ? 2 : 1.5;
        context.setLineDash([]);
        context.beginPath();
        for (const [x1, y1, x2, y2] of target.segments) { context.moveTo(x1, y1); context.lineTo(x2, y2); }
        context.stroke();
        if (target.guides.length) {
          context.lineWidth = 1;
          context.setLineDash([4, 4]);
          context.beginPath();
          for (const [x1, y1, x2, y2] of target.guides) { context.moveTo(x1, y1); context.lineTo(x2, y2); }
          context.stroke();
          context.setLineDash([]);
        }
        if (target.labels.length && drawing.points.length >= 2) {
          const format = this.series?.priceFormatter();
          context.font = `11px ${style.font}`;
          context.textBaseline = "bottom";
          for (const label of target.labels) {
            patchText(context, `${label.ratio}  ${format?.format(fibPrice(drawing.points, label.ratio)) ?? ""}`, Math.max(label.x, 0) + 4, label.y - 2, style.line, style.surface);
          }
        }
        if (active) {
          context.fillStyle = style.surface;
          context.lineWidth = 1.5;
          for (const point of target.handles) {
            context.fillRect(point.x - 4, point.y - 4, 8, 8);
            context.strokeRect(point.x - 4, point.y - 4, 8, 8);
          }
        }
      }
    });
  }
}
