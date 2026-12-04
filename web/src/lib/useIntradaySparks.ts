import { useEffect, useMemo, useSyncExternalStore } from 'react';
import { fetchQuoteSnapshot, fetchSparkSnapshot } from './api';
import { IntradayStore, type IntradayItem } from './intradayStoreCore';

const store = new IntradayStore({
  spark: (symbols, range) => fetchSparkSnapshot(symbols, range),
  quotes: fetchQuoteSnapshot,
  visible: () => !document.hidden,
});

// A tab opened in the background skips its first refresh; catch up when it becomes visible.
document.addEventListener('visibilitychange', () => { if (!document.hidden) void store.refresh(); });

export type { IntradayItem } from './intradayStoreCore';

export const setIntradayLivePrice = (symbol: string, price: number | null) => store.setLivePrice(symbol, price);

export const retryIntradayQuotes = (symbols: readonly string[]) => store.retryQuotes(symbols);

export function useIntradaySparks(symbols: readonly string[]) {
  const key = symbols.join(',');
  const stable = useMemo(() => symbols, [key]);
  useEffect(() => store.register(stable), [stable]);
  return useIntradaySelection(stable, false).quotes;
}

// Read already fetched quotes without adding symbols to the feed's active set.
export function useIntradaySnapshot(symbols: readonly string[]) {
  return useIntradaySelection(symbols, true);
}

function useIntradaySelection(symbols: readonly string[], includeRefreshTime: boolean) {
  // A tick for a symbol this caller does not show keeps the same map, so the caller does not re-render.
  const select = useMemo(() => {
    let items: (IntradayItem | undefined)[] = [];
    let selected: { quotes: ReadonlyMap<string, IntradayItem>; refreshTime: number | null } = { quotes: new Map(), refreshTime: null };
    return () => {
      const snapshot = store.getSnapshot();
      const next = symbols.map(symbol => snapshot.get(symbol));
      const refreshTime = includeRefreshTime ? store.getRefreshTime() : null;
      if (next.length === items.length && next.every((item, index) => item === items[index])) {
        if (refreshTime !== selected.refreshTime) selected = { ...selected, refreshTime };
        return selected;
      }
      items = next;
      selected = {
        quotes: new Map(symbols.flatMap((symbol, index) => (next[index] ? [[symbol, next[index]] as const] : []))),
        refreshTime,
      };
      return selected;
    };
  }, [symbols, includeRefreshTime]);
  return useSyncExternalStore(store.subscribe, select, select);
}
