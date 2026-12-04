import { useEffect, useState } from 'react';
import { ui } from '../../i18n';
import { apiJSON } from '../../lib/apiOrigin';
import { INTRADAY_SYMBOL } from '../../lib/intradayStoreCore';
import type { IntradayItem } from '../../lib/useIntradaySparks';
import Skeleton from '../../components/ui/Skeleton';
import { quotesLoading, signed, tone, type WatchPick } from './MarketRow';

const NO_PICKS: WatchPick[] = [];
const isPick = (value: unknown): value is WatchPick => {
  const pick = value as WatchPick;
  return typeof pick?.symbol === 'string' && INTRADAY_SYMBOL.test(pick.symbol) && typeof pick.date === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(pick.date)
    && typeof pick.close === 'number' && Number.isFinite(pick.close) && pick.close > 0;
};

/** list: null while the first read is in flight, 'failed' when it failed. Read only while the tab is open. */
export function useWatchPicks(active: boolean) {
  const [list, setList] = useState<WatchPick[] | null | 'failed'>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    setList(current => Array.isArray(current) ? current : null);
    apiJSON<{ picks?: unknown }>('/api/watch-picks', { signal: controller.signal }).then(data => {
      if (!Array.isArray(data.picks)) throw new Error('Invalid watch picks');
      setList(data.picks.filter(isPick));
    }).catch(() => { if (!controller.signal.aborted) setList('failed'); });
    return () => controller.abort();
  }, [active, attempt]);
  return { list, picks: Array.isArray(list) ? list : NO_PICKS, retry: () => setAttempt(count => count + 1) };
}

export function WatchPickHead() {
  return <><th scope="col">{ui('入选日', 'Picked')}</th><th scope="col">{ui('入选以来', 'Since pick')}</th></>;
}

export function WatchPickCells({ pick, item }: { pick: WatchPick; item?: IntradayItem }) {
  const last = item?.price;
  // From the pick session's close to the observed last price; no last price leaves the cell empty.
  const since = typeof last === 'number' && Number.isFinite(last) ? (last - pick.close) / pick.close * 100 : null;
  return <>
    <td className="rw-market-num"><time dateTime={pick.date}><span className="rw-pick-year">{pick.date.slice(0, 5)}</span>{pick.date.slice(5)}</time></td>
    <td className={`rw-market-num ${tone(since)}`}>{quotesLoading(item) ? <Skeleton width="56px" height="16px" /> : <span className="rw-market-value">{signed(since, '%')}</span>}</td>
  </>;
}
