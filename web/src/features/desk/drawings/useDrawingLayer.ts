import { useEffect, useRef, type RefObject } from "react";
import type { IChartApi, ISeriesApi } from "lightweight-charts";
import type { Bar } from "../../../lib/helpers";
import type { Series } from "../../../components/Chart";
import { barStep, barTimes, logicalToTime, magnetPrice, newId, TOOL_POINTS, translate, type Drawing, type Point, type Tool } from "./model";
import { DrawingLayer, type LayerStyle } from "./primitive";

// A mouse right-click on the plot: the drawing under it, else none; the price of the spot (magnet applied) or of a horizontal line, with its axis text.
export interface MenuRequest { x: number; y: number; id: string | null; price: { point: Point; text: string } | null }

export interface DrawingProps {
  drawings: Drawing[];
  // Hidden drawings are neither drawn nor hit.
  hidden: boolean;
  tool: Tool | null;
  magnet: boolean;
  selected: string | null;
  // The period's length in seconds: the bar step when only one bar is loaded.
  barSeconds: number;
  onChange: (next: Drawing[]) => void;
  // Adds a drawing and selects it: a placed tool's last point, and the menu's 在 P 画水平线 and 复制一份.
  onAdd: (drawing: Drawing) => void;
  onSelect: (id: string | null) => void;
  // Removes the selected drawing; shared with the toolbar's 删除.
  onDelete: () => void;
  // The tool's last point is placed, or Esc cancelled it: the toolbar goes back to the cursor.
  onToolDone: () => void;
  onMenu: (request: MenuRequest) => void;
}
interface Drag { id: string; part: number | "body"; logical: number; price: number; original: Drawing; pointer: number }

const editable = (target: EventTarget | null) => target instanceof HTMLElement && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName));

// Draws the instrument's drawings on the visible main series and turns pointer input on the plot into placing, selecting and dragging them.
export function useDrawingLayer({ api, host, bars, isDaily, chartType, style, props }: {
  api: RefObject<Series | null>; host: RefObject<HTMLDivElement>; bars: Bar[]; isDaily: boolean; chartType: "candles" | "line"; style: LayerStyle; props: DrawingProps;
}) {
  const layer = useRef(new DrawingLayer());
  const attachedTo = useRef<{ chart: IChartApi; series: ISeriesApi<"Candlestick" | "Area"> } | null>(null);
  const draft = useRef<Drawing | null>(null);
  const drag = useRef<Drag | null>(null);
  // The dragged drawing's live points; saved through onChange on release.
  const preview = useRef<Drawing[] | null>(null);
  // Set on the pointerdown the drawing layer takes, so the library never sees that press start a pan.
  const owned = useRef(false);
  const times = barTimes(bars, isDaily);
  const step = barStep(times, props.barSeconds);
  const latest = useRef({ props, bars, times, step, style });
  latest.current = { props, bars, times, step, style };

  const render = () => {
    const { props, times, step, style } = latest.current;
    layer.current.update({ drawings: props.hidden ? [] : preview.current ?? props.drawings, draft: draft.current, selected: props.selected, placing: !!props.tool, times, step, style });
  };
  const tool = props.tool;
  const series = () => (api.current ? (chartType === "line" ? api.current.line : api.current.candles) : null);

  // Re-attached on the daily chart rebuild and when the chart type switches series, as the session levels are.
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

  useEffect(() => { render(); }, [props.drawings, props.hidden, props.selected, tool, bars, isDaily, style]);


  // While a tool is active the plot does not pan or zoom, also on touch; a drag turns the same off for its duration.
  const lock = (on: boolean) => {
    const chart = api.current?.chart;
    if (!chart || !host.current) return;
    chart.applyOptions({ handleScroll: !on, handleScale: !on, kineticScroll: { touch: !on } });
    host.current.style.touchAction = on ? "none" : "";
  };
  useEffect(() => {
    draft.current = null;
    lock(!!tool);
    render();
  }, [tool, isDaily]);

  useEffect(() => {
    const element = host.current;
    if (!element) return;
    // The last press's pointer type: a contextmenu after a touch long-press is left to the browser.
    let pointerType = "mouse";
    const local = (event: MouseEvent) => {
      const box = element.getBoundingClientRect(), chart = api.current?.chart;
      const x = event.clientX - box.left, y = event.clientY - box.top;
      if (!chart || x < 0 || y < 0 || x > chart.timeScale().width() || y > chart.paneSize().height) return null;
      return { x, y };
    };
    // A point under the pointer, on the nearest bar; with the magnet, the price snaps to that bar's nearest OHLC.
    const pointAt = (x: number, y: number, magnet: boolean): { point: Point; logical: number } | null => {
      const { bars, times, step } = latest.current;
      const logical = layer.current.logicalAt(x), price = layer.current.series?.coordinateToPrice(y);
      if (logical === null || price == null || !times.length) return null;
      const index = Math.round(logical), bar = bars[index];
      return { point: { t: logicalToTime(index, times, step), price: magnet && bar ? magnetPrice(price, bar) : price }, logical };
    };
    const moveDraft = (point: Point) => {
      const current = draft.current;
      if (current) draft.current = { ...current, points: [...current.points.slice(0, -1), point] };
    };
    const down = (event: PointerEvent) => {
      pointerType = event.pointerType;
      // A second finger during a drag is left out: the drag follows only the pointer that started it.
      if (drag.current) return;
      owned.current = false;
      // A macOS ctrl+click arrives as a primary press before its contextmenu: it neither drags nor places.
      const props = latest.current.props, at = event.button === 0 && !event.ctrlKey ? local(event) : null;
      if (!at) return;
      if (props.tool) {
        owned.current = true;
        return;
      }
      const found = layer.current.hit(at.x, at.y, event.pointerType === "mouse" ? 6 : 14);
      if (!found) { if (props.selected) props.onSelect(null); return; }
      const original = props.drawings.find(item => item.id === found.id)!;
      const start = pointAt(at.x, at.y, false);
      if (!start) return;
      owned.current = true;
      drag.current = { id: found.id, part: found.part, logical: start.logical, price: start.point.price, original, pointer: event.pointerId };
      element.setPointerCapture(event.pointerId);
      lock(true);
      if (props.selected !== found.id) props.onSelect(found.id);
    };
    const dragged = (event: PointerEvent): Drawing[] | null => {
      const current = drag.current, { props, times, step } = latest.current;
      if (!current) return null;
      const box = element.getBoundingClientRect();
      const at = pointAt(event.clientX - box.left, event.clientY - box.top, props.magnet && current.part !== "body");
      if (!at) return null;
      const points = current.part === "body"
        ? translate(current.original.points, Math.round(at.logical - current.logical), at.point.price - current.price, times, step)
        : current.original.points.map((point, index) => (index === current.part ? at.point : point));
      return props.drawings.map(item => (item.id === current.id ? { ...item, points } : item));
    };
    const move = (event: PointerEvent) => {
      const props = latest.current.props;
      if (drag.current) {
        if (event.pointerId !== drag.current.pointer) return;
        const next = dragged(event);
        if (next) { preview.current = next; render(); }
        return;
      }
      if (!props.tool || !draft.current) return;
      const at = local(event), found = at && pointAt(at.x, at.y, props.magnet);
      if (found) { moveDraft(found.point); render(); }
    };
    const up = (event: PointerEvent) => {
      const props = latest.current.props;
      if (drag.current) {
        if (event.pointerId !== drag.current.pointer) return;
        const next = dragged(event) ?? preview.current;
        drag.current = null;
        preview.current = null;
        owned.current = false;
        if (!props.tool) lock(false);
        if (next) props.onChange(next);
        return;
      }
      if (!owned.current || !props.tool) return;
      owned.current = false;
      const at = local(event), found = at && pointAt(at.x, at.y, props.magnet);
      if (!found) return;
      const tool = props.tool, current = draft.current;
      const points = current ? [...current.points.slice(0, -1), found.point] : [found.point];
      if (points.length >= TOOL_POINTS[tool]) {
        const drawing = { id: current?.id ?? newId(), tool, points };
        draft.current = null;
        props.onAdd(drawing);
        props.onToolDone();
        return;
      }
      // The next point starts where this one is and follows the pointer.
      draft.current = { id: current?.id ?? newId(), tool, points: [...points, found.point] };
      render();
    };
    // Drops a drag without saving: Esc, the browser cancelling the pointer, lost capture, or the window losing focus mid-drag.
    const cancel = () => {
      if (!drag.current) return;
      drag.current = null;
      preview.current = null;
      owned.current = false;
      if (!latest.current.props.tool) lock(false);
      render();
    };
    const cancelPointer = (event: PointerEvent) => { if (event.pointerId === drag.current?.pointer) cancel(); };
    // Esc and a right-click drop the drag or the placement in progress; false when there was none.
    const abort = () => {
      const props = latest.current.props;
      if (drag.current) cancel();
      else if (props.tool || draft.current) {
        draft.current = null;
        render();
        props.onToolDone();
      } else return false;
      return true;
    };
    const contextMenu = (event: MouseEvent) => {
      if (pointerType !== "mouse") return;
      // A right-click anywhere on the chart, axes included, ends a drag or a placement and opens nothing.
      if (abort()) { event.preventDefault(); return; }
      const at = local(event), { props, times } = latest.current, series = layer.current.series;
      if (!at || !times.length || !series) return;
      event.preventDefault();
      const format = (price: number) => series.priceFormatter().format(price);
      const found = layer.current.hit(at.x, at.y, 6);
      if (found) {
        const line = props.drawings.find(item => item.id === found.id)!;
        if (props.selected !== found.id) props.onSelect(found.id);
        const point = line.tool === "hline" ? line.points[0] : null;
        props.onMenu({ x: event.clientX, y: event.clientY, id: found.id, price: point && { point, text: format(point.price) } });
        return;
      }
      const spot = pointAt(at.x, at.y, props.magnet);
      if (!spot) return;
      props.onMenu({ x: event.clientX, y: event.clientY, id: null, price: { point: spot.point, text: format(spot.point.price) } });
    };
    // Capture-phase stops on the host keep a press the layer took from reaching the library's own listeners.
    const swallow = (event: Event) => {
      if (!owned.current) return;
      event.stopPropagation();
      if (event.type === "touchmove" && event.cancelable) event.preventDefault();
    };
    // Delete and Backspace act only with focus on the page body or inside the chart frame, so keys meant for other controls never delete.
    const frame = element.closest(".studio-chart-frame") ?? element;
    const key = (event: KeyboardEvent) => {
      const props = latest.current.props;
      if (editable(event.target)) return;
      if (event.key === "Escape") abort();
      else if ((event.key === "Delete" || event.key === "Backspace") && props.selected && !drag.current
        && (event.target === document.body || (event.target instanceof Node && frame.contains(event.target)))) {
        event.preventDefault();
        props.onDelete();
      }
    };
    const options = { capture: true, passive: false };
    element.addEventListener("pointerdown", down, true);
    element.addEventListener("pointermove", move, true);
    element.addEventListener("pointerup", up, true);
    element.addEventListener("pointercancel", cancelPointer, true);
    element.addEventListener("lostpointercapture", cancelPointer);
    element.addEventListener("contextmenu", contextMenu);
    for (const type of ["mousedown", "touchstart", "touchmove"]) element.addEventListener(type, swallow, options);
    window.addEventListener("keydown", key);
    window.addEventListener("blur", cancel);
    return () => {
      element.removeEventListener("pointerdown", down, true);
      element.removeEventListener("pointermove", move, true);
      element.removeEventListener("pointerup", up, true);
      element.removeEventListener("pointercancel", cancelPointer, true);
      element.removeEventListener("lostpointercapture", cancelPointer);
      element.removeEventListener("contextmenu", contextMenu);
      for (const type of ["mousedown", "touchstart", "touchmove"]) element.removeEventListener(type, swallow, options);
      window.removeEventListener("keydown", key);
      window.removeEventListener("blur", cancel);
    };
  }, []);
}
