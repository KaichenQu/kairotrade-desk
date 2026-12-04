// Chart drawings: what is stored, how a stored point maps to the bars on screen, and the screen shapes each tool draws.
// Points are kept as unix seconds plus price, never as a bar index, so a drawing stays put across 5m / 1h / 1d.

export type Tool = "trend" | "ray" | "hline" | "channel" | "rect" | "fib";
export interface Point { t: number; price: number }
export interface Drawing { id: string; tool: Tool; points: Point[] }
export interface XY { x: number; y: number }

export const TOOL_POINTS: Record<Tool, number> = { trend: 2, ray: 2, hline: 1, channel: 3, rect: 2, fib: 2 };
export const newId = () => `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
export const FIB_LEVELS = [0, 0.236, 0.382, 0.5, 0.618, 0.786, 1, 1.618];

// Daily bars are keyed by their UTC date (Chart.tsx timeFor), so on daily a bar starts at that UTC midnight.
export function barTimes(bars: Array<{ t: number }>, daily: boolean): number[] {
  return bars.map(bar => (daily ? Math.floor(bar.t / 86400) * 86400 : bar.t));
}

// The usual gap between bars; the median skips nights and weekends. It extends the time axis past either end.
// With a single bar there is no gap, so the period's own length (`fallback`) stands in.
export function barStep(times: number[], fallback: number): number {
  const gaps: number[] = [];
  for (let index = 1; index < times.length; index++) if (times[index] > times[index - 1]) gaps.push(times[index] - times[index - 1]);
  if (!gaps.length) return fallback;
  gaps.sort((a, b) => a - b);
  return gaps[Math.floor(gaps.length / 2)];
}

// Fractional bar index of a time: interpolated between the two bars around it, extrapolated by `step` past either end.
// shortcut: the extrapolation ignores nights and weekends, so a point far past the last bar drifts on a timeframe switch; exact for points inside the loaded bars.
export function timeToLogical(t: number, times: number[], step: number): number {
  const last = times.length - 1;
  if (t <= times[0]) return (t - times[0]) / step;
  if (t >= times[last]) return last + (t - times[last]) / step;
  let low = 0, high = last;
  while (high - low > 1) {
    const middle = (low + high) >> 1;
    if (times[middle] <= t) low = middle; else high = middle;
  }
  return low + (t - times[low]) / (times[high] - times[low]);
}

export function logicalToTime(logical: number, times: number[], step: number): number {
  const last = times.length - 1;
  if (logical <= 0) return Math.round(times[0] + logical * step);
  if (logical >= last) return Math.round(times[last] + (logical - last) * step);
  const index = Math.floor(logical);
  return Math.round(times[index] + (logical - index) * (times[index + 1] - times[index]));
}

export function magnetPrice(price: number, bar: { open: number; high: number; low: number; close: number }): number {
  return [bar.open, bar.high, bar.low, bar.close].reduce((best, value) => (Math.abs(value - price) < Math.abs(best - price) ? value : best));
}

// Body drag: every point moves by whole bars and by the same price.
export function translate(points: Point[], bars: number, price: number, times: number[], step: number): Point[] {
  return points.map(point => ({ t: logicalToTime(timeToLogical(point.t, times, step) + bars, times, step), price: point.price + price }));
}

// 0 sits on the second point and 1 on the first; 1.618 extends past the first.
export function fibPrice(points: Point[], ratio: number): number {
  return points[1].price + (points[0].price - points[1].price) * ratio;
}

export interface Shape {
  segments: Array<[number, number, number, number]>;
  fills: XY[][];
  guides: Array<[number, number, number, number]>;
  labels: Array<{ ratio: number; x: number; y: number }>;
  handles: XY[];
}

// Screen shape of a drawing from its projected points; a draft may hold fewer points than its tool needs.
export function shape(tool: Tool, points: XY[], width: number): Shape {
  const result: Shape = { segments: [], fills: [], guides: [], labels: [], handles: points };
  const [a, b, c] = points;
  if (!a) return result;
  if (tool === "hline") { result.segments.push([0, a.y, width, a.y]); return result; }
  if (!b) return result;
  if (tool === "trend" || (tool === "channel" && !c)) result.segments.push([a.x, a.y, b.x, b.y]);
  else if (tool === "ray") {
    const length = Math.hypot(b.x - a.x, b.y - a.y);
    const reach = length ? (width + 100000) / length : 0;
    result.segments.push([a.x, a.y, a.x + (b.x - a.x) * reach, a.y + (b.y - a.y) * reach]);
  } else if (tool === "channel") {
    const onLine = b.x === a.x ? a.y : a.y + ((b.y - a.y) * (c.x - a.x)) / (b.x - a.x);
    const offset = c.y - onLine;
    result.segments.push([a.x, a.y, b.x, b.y], [a.x, a.y + offset, b.x, b.y + offset]);
    result.fills.push([a, b, { x: b.x, y: b.y + offset }, { x: a.x, y: a.y + offset }]);
  } else if (tool === "rect") {
    const corners = [a, { x: b.x, y: a.y }, b, { x: a.x, y: b.y }];
    corners.forEach((corner, index) => { const next = corners[(index + 1) % 4]; result.segments.push([corner.x, corner.y, next.x, next.y]); });
    result.fills.push(corners);
  } else if (tool === "fib") {
    const left = Math.min(a.x, b.x), right = Math.max(a.x, b.x);
    result.guides.push([a.x, a.y, b.x, b.y]);
    for (const ratio of FIB_LEVELS) {
      const y = b.y + (a.y - b.y) * ratio;
      result.segments.push([left, y, right, y]);
      result.labels.push({ ratio, x: left, y });
    }
  }
  return result;
}

function segmentDistance(x: number, y: number, [x1, y1, x2, y2]: [number, number, number, number]): number {
  const dx = x2 - x1, dy = y2 - y1, length = dx * dx + dy * dy;
  const along = length ? Math.max(0, Math.min(1, ((x - x1) * dx + (y - y1) * dy) / length)) : 0;
  return Math.hypot(x - (x1 + along * dx), y - (y1 + along * dy));
}

function inside(x: number, y: number, polygon: XY[]): boolean {
  let hit = false;
  for (let index = 0, previous = polygon.length - 1; index < polygon.length; previous = index++) {
    const p = polygon[index], q = polygon[previous];
    if ((p.y > y) !== (q.y > y) && x < ((q.x - p.x) * (y - p.y)) / (q.y - p.y) + p.x) hit = !hit;
  }
  return hit;
}

// A handle index, "body" for a line or a fill, or null; handles win so a point can be dragged off a line.
export function hitShape(target: Shape, x: number, y: number, tolerance: number): number | "body" | null {
  const handle = target.handles.findIndex(point => Math.hypot(point.x - x, point.y - y) <= tolerance + 2);
  if (handle >= 0) return handle;
  if (target.segments.some(segment => segmentDistance(x, y, segment) <= tolerance)) return "body";
  return target.fills.some(polygon => inside(x, y, polygon)) ? "body" : null;
}

const TOOLS = Object.keys(TOOL_POINTS) as Tool[];
export function parseDrawings(raw: unknown): Drawing[] {
  if (!Array.isArray(raw)) return [];
  return raw.filter((item): item is Drawing => !!item && typeof item.id === "string" && TOOLS.includes(item.tool)
    && Array.isArray(item.points) && item.points.length === TOOL_POINTS[item.tool as Tool]
    && item.points.every((point: Point) => Number.isFinite(point?.t) && Number.isFinite(point?.price)))
    .map(item => ({ id: item.id, tool: item.tool, points: item.points.map(point => ({ t: point.t, price: point.price })) }));
}
