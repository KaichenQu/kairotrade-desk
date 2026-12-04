import { chartInstrument, defaultPeriod, type ChartInstrument } from './chartCache';
import { DESK_FUTURES, futuresContract } from './futuresContracts';
import { deskFuture } from './instrumentKey';
import { tileExchange } from './sectors';
import { KEYS, readJSON } from './storage';

export interface SymbolLookup {
  symbol: string;
  /** Undefined when nothing names one; the desk then opens the US auto market. */
  exchange?: string;
  /** A favourite or a desk future; a merely ticker-shaped query is not. */
  listed: boolean;
}

// The desk's own validator decides what an instrument is. The exchange is the one typed, else a saved favourite's, the watchlist sectors', the desk futures table's, a continuous contract's.
export function lookupSymbol(query: string): SymbolLookup | null {
  const parts = query.trim().toUpperCase().split(':');
  if (parts.length > 2) return null;
  const symbol = parts.pop()!;
  const explicit = parts[0];
  // A desk contract (MES1!) belongs to the table's exchange, whatever exchange was typed with it.
  const contract = Object.values(DESK_FUTURES).find(({ s }) => s === symbol);
  if (!chartInstrument(symbol, contract?.e ?? explicit ?? 'US', defaultPeriod(symbol))) return null;
  const stored = readJSON(KEYS.watchlistFavs, []);
  const favourite = (Array.isArray(stored) ? stored : [])
    .map(entry => String(entry).split(':').reverse())
    .find(([favSymbol]) => favSymbol === symbol);
  // A bare root (MES) means its continuous contract, which is the only symbol the bars path can serve for it.
  const future = deskFuture(symbol, explicit);
  const exchange = contract?.e ?? explicit ?? tileExchange(symbol, favourite?.[1])
    ?? future?.e ?? futuresContract(symbol)?.exchange;
  return { symbol: future?.s ?? symbol, exchange, listed: !!favourite || !!future };
}

// The instrument a `/desk?symbol=` link opens, on its default period.
export function linkedInstrument(query: string): ChartInstrument | null {
  const found = lookupSymbol(query);
  return found && chartInstrument(found.symbol, found.exchange ?? 'US', defaultPeriod(found.symbol));
}
