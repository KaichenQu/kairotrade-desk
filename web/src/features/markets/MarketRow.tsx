import { memo, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import type { MarketSector } from '../../lib/marketHeatmap';
import { ui } from '../../i18n';
import type { IntradayItem } from '../../lib/useIntradaySparks';
import MarketSymbolBadge from './MarketSymbolBadge';
import Sparkline from '../../components/Sparkline';
import Skeleton from '../../components/ui/Skeleton';
import '../../styles/market-table.css';

// The server's daily picks (GET /api/watch-picks, internal/market/watch_picks.go): the last 10 sessions, newest first.
export type WatchPick = { symbol: string; date: string; close: number };
export type MarketRowData = { symbol: string; name: string; ticker: string; sparkKey: string; fund?: boolean; sector?: MarketSector; pick?: WatchPick };
export function price(value: number | null | undefined) { return typeof value === 'number' && Number.isFinite(value) ? value.toLocaleString(ui("zh-CN", "en-US"), { minimumFractionDigits: 2, maximumFractionDigits: 2 }) : '—'; }
export function signed(value: number | null | undefined, suffix = '') { return typeof value === 'number' && Number.isFinite(value) ? `${value > 0 ? '+' : ''}${price(value)}${suffix}` : '—'; }
export function tone(value: number | null | undefined) { return typeof value === 'number' && Number.isFinite(value) ? value > 0 ? 'is-up' : value < 0 ? 'is-down' : 'is-flat' : 'is-missing'; }
// Nothing has answered for this symbol yet: no bars, no quote and no failure. A failed or empty answer shows —.
export function quotesLoading(item: IntradayItem | undefined) { return !item || (item.pending && item.price == null && item.quote == null && !item.quoteError); }

// extra: cells a category adds after the shared five columns (观察仓: pick date, since pick).
export function MarketTableHead({ extra }: { extra?: ReactNode }) {
  return <thead><tr><th scope="col">{ui('代码 / 名称', 'Symbol / Name')}</th><th scope="col">{ui('走势', 'Trend')}</th><th scope="col">{ui('最新', 'Last')}</th><th scope="col">{ui('涨跌', 'Change')}</th><th scope="col">{ui('涨跌幅', 'Change %')}</th>{extra}</tr></thead>;
}

export const MarketRow = memo(function MarketRow({ row, item, extra }: { row: MarketRowData; item?: IntradayItem; extra?: ReactNode }) {
  const current = item?.price;
  const change = item?.change;
  const changePct = item?.changePct;
  const direction = changePct ?? change;
  const changeTone = tone(direction);
  const loading = quotesLoading(item);
  const spark = item?.points && item.points.length > 1 ? <Sparkline points={item.points} slotCount={item.slotCount} changePct={direction} baseline={item.previousClose} /> : null;
  return <tr><td><Link className="rw-market-symbol" data-depth-symbol={row.symbol} to={`/desk?symbol=${encodeURIComponent(row.ticker)}`}><MarketSymbolBadge symbol={row.symbol} fund={row.fund} /><span><strong>{row.symbol}</strong><small>{row.name}</small></span></Link></td>
    <td className="rw-market-spark">{loading && !spark ? <Skeleton width="64px" height="24px" /> : <span className="ui-skeleton-reveal">{spark ?? '—'}</span>}</td>
    <td className="rw-market-num rw-market-last">{loading ? <Skeleton width="64px" height="16px" /> : <span className="rw-market-value ui-skeleton-reveal">{price(current)}</span>}</td>
    <td className={`rw-market-num rw-desktop-cell ${changeTone}`}>{loading ? <Skeleton width="48px" height="16px" /> : <span key={change ?? 'missing'} className="rw-market-value">{signed(change)}</span>}</td>
    <td className={`rw-market-num ${changeTone}`}>{loading ? <Skeleton width="56px" height="16px" /> : <span key={changePct ?? 'missing'} className="rw-market-value">{signed(changePct, '%')}</span>}</td>{extra}</tr>;
});
