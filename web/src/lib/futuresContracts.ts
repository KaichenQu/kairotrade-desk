// Standard CME Group contract specifications for the futures the desk lists.
export interface FuturesContract {
  root: string;
  exchange: 'CME' | 'CBOT' | 'NYMEX' | 'COMEX';
  tickSize: number;
  tickValue: number; // USD per tick
  multiplier: number; // USD per index/price point
  // Regular trading hours, America/New_York, 24h "HH:MM".
  rth: { start: string; end: string };
}

// CL and GC sessions are the reference pit-equivalent day sessions; the contracts trade nearly around the clock.
const EQUITY_RTH = { start: '09:30', end: '16:00' };
const CL_RTH = { start: '09:00', end: '14:30' };
const GC_RTH = { start: '08:20', end: '13:30' };

export const FUTURES_CONTRACTS: Record<string, FuturesContract> = {
  ES: { root: 'ES', exchange: 'CME', tickSize: 0.25, tickValue: 12.5, multiplier: 50, rth: EQUITY_RTH },
  MES: { root: 'MES', exchange: 'CME', tickSize: 0.25, tickValue: 1.25, multiplier: 5, rth: EQUITY_RTH },
  NQ: { root: 'NQ', exchange: 'CME', tickSize: 0.25, tickValue: 5, multiplier: 20, rth: EQUITY_RTH },
  MNQ: { root: 'MNQ', exchange: 'CME', tickSize: 0.25, tickValue: 0.5, multiplier: 2, rth: EQUITY_RTH },
  RTY: { root: 'RTY', exchange: 'CME', tickSize: 0.1, tickValue: 5, multiplier: 50, rth: EQUITY_RTH },
  M2K: { root: 'M2K', exchange: 'CME', tickSize: 0.1, tickValue: 0.5, multiplier: 5, rth: EQUITY_RTH },
  YM: { root: 'YM', exchange: 'CBOT', tickSize: 1, tickValue: 5, multiplier: 5, rth: EQUITY_RTH },
  MYM: { root: 'MYM', exchange: 'CBOT', tickSize: 1, tickValue: 0.5, multiplier: 0.5, rth: EQUITY_RTH },
  CL: { root: 'CL', exchange: 'NYMEX', tickSize: 0.01, tickValue: 10, multiplier: 1000, rth: CL_RTH },
  MCL: { root: 'MCL', exchange: 'NYMEX', tickSize: 0.01, tickValue: 1, multiplier: 100, rth: CL_RTH },
  GC: { root: 'GC', exchange: 'COMEX', tickSize: 0.1, tickValue: 10, multiplier: 100, rth: GC_RTH },
  MGC: { root: 'MGC', exchange: 'COMEX', tickSize: 0.1, tickValue: 1, multiplier: 10, rth: GC_RTH },
};

// Accepts a continuous TradingView root such as `MES1!`, `NQ2!` or `CME_MINI:ES1!`. A bare ticker (AAPL, MESA) is not a contract.
export function futuresContract(symbol: string | null | undefined): FuturesContract | null {
  const match = /^(?:[A-Z0-9_]+:)?([A-Z0-9]+?)\d*!$/.exec((symbol || '').trim().toUpperCase());
  return (match && FUTURES_CONTRACTS[match[1]]) || null;
}

// Fixed micro futures; not equities, so no company logo or favorite star, and they sit outside the SECTORS table (lib/sectors.ts).
// `q` is the Yahoo spelling the quote service prices; the chart symbol `s` (MES1!) is not a Yahoo ticker.
export const DESK_FUTURES: Record<string, { s: string; e: string; q: string }> = {
  'MES': { s: 'MES1!', e: 'CME_MINI', q: 'MES=F' },
  'MNQ': { s: 'MNQ1!', e: 'CME_MINI', q: 'MNQ=F' },
  'MGC': { s: 'MGC1!', e: 'COMEX_MINI', q: 'MGC=F' },
  'MCL': { s: 'MCL1!', e: 'NYMEX', q: 'MCL=F' },
};

export const formatUsd = (value: number) => (Number.isInteger(value) ? `$${value}` : `$${value.toFixed(2)}`);
