export interface IndicativeOptionContract {
  symbol: string;
  expiration: string;
  type: 'call' | 'put';
  strike: number;
  multiplier: number | null;
  bid: number | null;
  ask: number | null;
  quoteTime: string | null;
  iv: number | null;
  gamma: number | null;
  openInterest: number | null;
  openInterestDate: string | null;
}

export interface IndicativeOptionChain {
  symbol: string;
  indicative: true;
  fetchedAt: string;
  partial: boolean;
  expirations: string[];
  contracts: IndicativeOptionContract[];
}

export interface GammaLevel {
  strike: number;
  call: number;
  put: number;
  net: number;
}

export function gammaByStrike(contracts: IndicativeOptionContract[], spot: number): GammaLevel[] {
  if (!Number.isFinite(spot) || spot <= 0) return [];
  const levels = new Map<number, GammaLevel>();
  for (const contract of contracts) {
    const { strike, gamma, openInterest, multiplier, type } = contract;
    if (!Number.isFinite(strike) || strike <= 0 || gamma === null || !Number.isFinite(gamma) || gamma < 0 ||
      openInterest === null || !Number.isFinite(openInterest) || openInterest < 0 ||
      multiplier === null || !Number.isFinite(multiplier) || multiplier <= 0 ||
      (type !== 'call' && type !== 'put')) continue;
    const exposure = gamma * openInterest * multiplier * spot * spot * .01;
    if (!Number.isFinite(exposure)) continue;
    const level = levels.get(strike) || { strike, call: 0, put: 0, net: 0 };
    if (type === 'call') level.call += exposure;
    else level.put += exposure;
    level.net = level.call - level.put;
    levels.set(strike, level);
  }
  return [...levels.values()].sort((a, b) => a.strike - b.strike);
}

export interface ChainRow {
  strike: number;
  call?: IndicativeOptionContract;
  put?: IndicativeOptionContract;
}

const mid = (contract?: IndicativeOptionContract) =>
  contract && contract.bid !== null && contract.ask !== null && Number.isFinite(contract.bid) && Number.isFinite(contract.ask) ? (contract.bid + contract.ask) / 2 : null;

// The `each` strikes at or below the anchor and the `each` above it, from rows sorted ascending by strike.
// spotIndex is where a real spot falls in the returned rows (the divider goes before rows[spotIndex]); null without a real spot.
export function nearStrikeRows<T extends ChainRow>(rows: T[], spot: number, each = 4): { rows: T[]; spotIndex: number | null } {
  const hasSpot = Number.isFinite(spot) && spot > 0;
  let anchor = spot;
  if (!hasSpot) {
    // Put-call parity: call mid equals put mid near the forward, so the closest pair only picks a viewport.
    let best = Infinity;
    for (const row of rows) {
      const call = mid(row.call), put = mid(row.put);
      if (call === null || put === null) continue;
      const gap = Math.abs(call - put);
      if (gap < best) { best = gap; anchor = row.strike; }
    }
    if (best === Infinity) return { rows, spotIndex: null };
  }
  const split = rows.filter(row => row.strike <= anchor).length;
  const start = Math.max(0, split - each);
  return { rows: rows.slice(start, split + each), spotIndex: hasSpot ? split - start : null };
}
