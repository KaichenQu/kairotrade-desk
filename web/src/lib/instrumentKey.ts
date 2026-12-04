import { DESK_FUTURES } from './futuresContracts';
import { US_EXCHANGES, tileExchange } from './sectors';

// A desk future named by `symbol`: its contract (MES1!) under any exchange, or its root (MES) with no exchange or the
// table's own. A root under another exchange (NYSEARCA:MGC, an ETF) is that listing, not the future.
export function deskFuture(symbol: string, exchange?: string) {
  return Object.entries(DESK_FUTURES).find(([root, { s, e }]) => symbol === s || (symbol === root && (exchange === undefined || exchange === e)))?.[1];
}

// The name browser storage keeps per-instrument data under (`<exchange>:<symbol>`), one per ticker however the desk
// reached it (a typed NASDAQ:DELL, a link, a reload that restores NYSE:DELL): a desk future under its contract, a US
// listing under its watchlist exchange or else the US auto market, anything else as given.
export function instrumentKey(instrument: string): string {
  const [exchange, symbol] = instrument.split(':');
  const future = deskFuture(symbol, exchange);
  if (future) return `${future.e}:${future.s}`;
  return US_EXCHANGES.includes(exchange) ? `${tileExchange(symbol) ?? 'US'}:${symbol}` : instrument;
}

// The saved instruments that are other spellings of `name`, by the same rule, so the two cannot disagree.
export const aliasesOf = (name: string, saved: string[]) => saved.filter(each => each !== name && instrumentKey(each) === name);
