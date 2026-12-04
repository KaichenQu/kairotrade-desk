import type { Bar } from './helpers';

export function normalizeChartBar(value: unknown): Bar | null {
  if (!value || typeof value !== 'object') return null;
  const bar = value as Record<string, unknown>;
  const rawTime = bar.t ?? bar.time;
  const t =
    typeof rawTime === 'number'
      ? Math.floor(rawTime > 1e11 ? rawTime / 1000 : rawTime)
      : typeof rawTime === 'string'
        ? Math.floor(Date.parse(rawTime) / 1000)
        : NaN;
  const { open, high, low, close } = bar;
  if (
    !Number.isFinite(t) ||
    ![open, high, low, close].every((value) => typeof value === 'number' && Number.isFinite(value))
  )
    return null;
  return {
    t,
    open: open as number,
    high: high as number,
    low: low as number,
    close: close as number,
    volume: typeof bar.volume === 'number' && Number.isFinite(bar.volume) ? bar.volume : 0,
  };
}
