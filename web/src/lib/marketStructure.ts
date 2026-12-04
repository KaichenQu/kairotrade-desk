import { computeATR, ema, type Bar } from './helpers';

export interface ElderRay {
  ema13: number;
  bullPower: number;
  bearPower: number;
  history: { t: number; bull: number; bear: number }[];
}

export interface MarketStructure {
  available: boolean;
  reason?: 'insufficient_data' | 'invalid_data' | 'unordered_data' | 'missing_bars';
  windowBars: number;
  upBars: number | null;
  downBars: number | null;
  flatBars: number | null;
  upVolume: number | null;
  downVolume: number | null;
  neutralVolume: number | null;
  volumeAvailable: boolean;
  rangeLow: number | null;
  rangeHigh: number | null;
  rangePositionPercent: number | null;
  returnPercent: number | null;
  ema20: number | null;
  lastPrice: number | null;
  trend: 'up' | 'down' | 'mixed' | 'insufficient';
  asOf: string | null;
  provisional: true;
  atr14: { atr: number; pct: number } | null;
  elderRay: ElderRay | null;
}

// Counts and volume buckets describe candle bodies, never order aggressors or
// money flow. Time spacing alone cannot identify missing exchange-session bars.
export function buildMarketStructure(
  bars: readonly Bar[],
  { expectedIntervalSeconds }: { expectedIntervalSeconds?: number } = {},
): MarketStructure {
  const empty: MarketStructure = {
    available: false, windowBars: Array.isArray(bars) ? Math.min(bars.length, 20) : 0,
    upBars: null, downBars: null, flatBars: null,
    upVolume: null, downVolume: null, neutralVolume: null, volumeAvailable: false,
    rangeLow: null, rangeHigh: null, rangePositionPercent: null, returnPercent: null,
    ema20: null, lastPrice: null, trend: 'insufficient', asOf: null,
    provisional: true, atr14: null, elderRay: null,
  };
  if (!Array.isArray(bars) || (expectedIntervalSeconds !== undefined && (!Number.isFinite(expectedIntervalSeconds) || expectedIntervalSeconds <= 0))) {
    return { ...empty, reason: 'invalid_data' };
  }
  for (let index = 0; index < bars.length; index++) {
    const bar = bars[index];
    if (!bar || !Number.isInteger(bar.t) || bar.t <= 0 || !Number.isFinite(new Date(bar.t * 1000).getTime())
      || ![bar.open, bar.high, bar.low, bar.close].every(value => typeof value === 'number' && Number.isFinite(value))
      || bar.low <= 0 || bar.high < bar.low || bar.low > Math.min(bar.open, bar.close) || bar.high < Math.max(bar.open, bar.close)) {
      return { ...empty, reason: 'invalid_data' };
    }
    if (index > 0 && bar.t <= bars[index - 1].t) return { ...empty, reason: 'unordered_data' };
    if (index > 0 && expectedIntervalSeconds !== undefined && bar.t - bars[index - 1].t !== expectedIntervalSeconds) return { ...empty, reason: 'missing_bars' };
  }
  if (bars.length < 20) return { ...empty, reason: 'insufficient_data' };

  const window = bars.slice(-20);
  const last = window[window.length - 1];
  const rangeLow = Math.min(...window.map(bar => bar.low));
  const rangeHigh = Math.max(...window.map(bar => bar.high));
  const returnPercent = (last.close / window[0].open - 1) * 100;
  const rangePositionPercent = rangeHigh > rangeLow ? (last.close - rangeLow) / (rangeHigh - rangeLow) * 100 : null;
  const averages = ema(bars.map(bar => bar.close), 20);
  const ema20 = averages[averages.length - 1];
  const previousEma = averages[averages.length - 2];
  // Wilder ATR over the full series, matching the chart footer; seeding it inside the window would differ.
  const atr14 = computeATR(bars as Bar[], 14);
  if (![returnPercent, ema20, previousEma, rangeHigh - rangeLow].every(Number.isFinite)
    || (rangePositionPercent !== null && !Number.isFinite(rangePositionPercent))
    || (atr14 && ![atr14.atr, atr14.pct].every(Number.isFinite))) return { ...empty, reason: 'invalid_data' };

  // Share the chart's first-close EMA seed. Do not emit the first 12 warm-up
  // points, and never use a later close to calculate an earlier pressure value.
  const elderAverages = ema(bars.map(bar => bar.close), 13);
  const elderStart = Math.max(12, bars.length - 20);
  const elderHistory = bars.slice(elderStart).map((bar, offset) => ({
    t: bar.t,
    bull: bar.high - elderAverages[elderStart + offset],
    bear: bar.low - elderAverages[elderStart + offset],
  }));
  const ema13 = elderAverages[elderAverages.length - 1];
  const elderRay: ElderRay | null = Number.isFinite(ema13)
    && elderHistory.every(point => Number.isFinite(point.bull) && Number.isFinite(point.bear))
    ? { ema13, bullPower: last.high - ema13, bearPower: last.low - ema13, history: elderHistory }
    : null;

  let upBars = 0, downBars = 0, flatBars = 0;
  let upVolume = 0, downVolume = 0, neutralVolume = 0;
  const validVolumes = window.every(bar => typeof bar.volume === 'number' && Number.isFinite(bar.volume) && bar.volume >= 0);
  for (const bar of window) {
    if (bar.close > bar.open) { upBars++; if (validVolumes) upVolume += bar.volume; }
    else if (bar.close < bar.open) { downBars++; if (validVolumes) downVolume += bar.volume; }
    else { flatBars++; if (validVolumes) neutralVolume += bar.volume; }
  }
  const totalVolume = upVolume + downVolume + neutralVolume;
  const volumeAvailable = validVolumes && Number.isFinite(totalVolume) && totalVolume > 0;
  return {
    available: true, windowBars: 20, upBars, downBars, flatBars,
    upVolume: volumeAvailable ? upVolume : null,
    downVolume: volumeAvailable ? downVolume : null,
    neutralVolume: volumeAvailable ? neutralVolume : null,
    volumeAvailable, rangeLow, rangeHigh, rangePositionPercent, returnPercent,
    ema20, lastPrice: last.close,
    trend: last.close > ema20 && ema20 > previousEma ? 'up' : last.close < ema20 && ema20 < previousEma ? 'down' : 'mixed',
    asOf: new Date(last.t * 1000).toISOString(), provisional: true, atr14, elderRay,
  };
}
