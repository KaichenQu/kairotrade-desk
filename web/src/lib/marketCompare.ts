import type { Bar } from './helpers';

export interface CompareHistory { symbol: string; bars: Bar[]; source?: string; delayed?: boolean; asOf?: string }
export interface CompareSeries { symbol: string; points: { day: string; value: number }[]; change: number; maxDrawdown: number }

export function compareHistory(histories: CompareHistory[], sessions: number): CompareSeries[] {
  if (histories.length < 2 || histories.length > 3) return [];
  const values = histories.map(history => {
    const map = new Map<string, number>();
    for (const bar of [...history.bars].sort((a, b) => a.t - b.t)) {
      const date = new Date(bar.t * 1000);
      if (!Number.isFinite(date.getTime()) || !Number.isFinite(bar.close) || bar.close <= 0) continue;
      map.set(date.toISOString().slice(0, 10), bar.close);
    }
    return map;
  });
  const days = [...values[0].keys()].filter(day => values.every(map => map.has(day)))
    .sort().slice(-Math.max(2, Math.min(126, Math.floor(sessions) || 63)));
  if (days.length < 2) return [];
  const result = histories.map((history, index) => {
    const baseline = values[index].get(days[0])!;
    const points = days.map(day => ({ day, value: values[index].get(day)! / baseline * 100 }));
    let peak = 100, maxDrawdown = 0;
    for (const point of points) {
      peak = Math.max(peak, point.value);
      maxDrawdown = Math.min(maxDrawdown, (point.value / peak - 1) * 100);
    }
    return { symbol: history.symbol, points, change: points[points.length - 1].value - 100, maxDrawdown };
  });
  return result.every(item => item.points.every(point => Number.isFinite(point.value)) && Number.isFinite(item.maxDrawdown)) ? result : [];
}
