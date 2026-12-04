import { useEffect, useId, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import Segmented from '../../components/ui/Segmented';
import { fetchMarketHeatmap, type MarketSector } from '../../lib/marketHeatmap';
import { getLang, ui } from '../../i18n';
import { useIntradaySnapshot, useIntradaySparks, type IntradayItem } from '../../lib/useIntradaySparks';
import { MarketRow, MarketTableHead, price, quotesLoading, signed, type MarketRowData as Row } from './MarketRow';
import StateLine from '../../components/ui/StateLine';
import { useMediaQuery } from '../../lib/useMediaQuery';
import { useAccountAccess } from '../../lib/accountAccess';
import { StatTile, StatTiles } from '../../components/ui/StatTile';
import { Number as QuoteNumber } from '../../components/ui/Number';
import Sparkline from '../../components/Sparkline';
import { useWatchPicks, WatchPickCells, WatchPickHead } from './WatchPicks';

type Tab = 'favorites' | 'positions' | 'indices' | 'futures' | 'sectors';
const TABS: Tab[] = ['favorites', 'positions', 'indices', 'futures', 'sectors'];
export const INDEXES = ['SPY', 'QQQ', 'DIA', 'IWM', 'VTI', 'RSP'];
const MAJOR_INDEXES = INDEXES.slice(0, 4);
const FUTURES = ['CME_MINI:MES1!', 'CME_MINI:MNQ1!', 'COMEX_MINI:MGC1!', 'NYMEX:MCL1!'];
export const INDEX_NAMES: Record<string, string> = { SPY: 'S&P 500 ETF', QQQ: 'Nasdaq 100 ETF', DIA: 'Dow Jones ETF', IWM: 'Russell 2000 ETF', VTI: 'Total Market ETF', RSP: 'S&P 500 Equal Weight ETF' };
const FUTURES_NAMES: Record<string, string> = { 'CME_MINI:MES1!': 'Micro S&P 500', 'CME_MINI:MNQ1!': 'Micro Nasdaq 100', 'COMEX_MINI:MGC1!': 'Micro Gold', 'NYMEX:MCL1!': 'Micro Crude Oil' };
const NO_SECTORS: MarketSector[] = [];
const FUTURES_QUOTES: Record<string, string> = { 'CME_MINI:MES1!': 'MES=F', 'CME_MINI:MNQ1!': 'MNQ=F', 'COMEX_MINI:MGC1!': 'MGC=F', 'NYMEX:MCL1!': 'MCL=F' };
// The market service uses a 30-minute observation window for 5-minute intraday data.
const INTRADAY_OBSERVATION_LAG_MS = 30 * 60_000;
const marketTimeZone = 'America/New_York';
const marketDay = new Intl.DateTimeFormat('en-US', { dateStyle: 'short', timeZone: marketTimeZone });
const marketDate = (asOf: Date) => new Intl.DateTimeFormat(ui('zh-CN', 'en-US'), { dateStyle: 'medium', timeZone: marketTimeZone }).format(asOf);
const marketTime = (asOf: Date) => new Intl.DateTimeFormat(ui('zh-CN', 'en-US'), { timeStyle: 'short', timeZone: marketTimeZone }).format(asOf);

function indexQuoteStatus(item: IntradayItem | undefined, refreshTime: number | null) {
  if (item?.price == null) return;
  const asOf = item.priceAsOf == null ? null : new Date(item.priceAsOf);
  const staleStatus = item.stale && <span className="mh-index-status">{ui('行情已过期', 'Quote stale')}</span>;
  if (asOf == null || !Number.isFinite(asOf.getTime())) {
    return staleStatus || <span className="mh-index-status">{ui('行情时间未知', 'Quote time unavailable')}</span>;
  }
  if (refreshTime == null) return staleStatus;
  // A prior New York date is still the latest observation over weekends and market holidays.
  if (marketDay.format(asOf) !== marketDay.format(refreshTime)) {
    if (staleStatus) return staleStatus;
    const date = marketDate(asOf);
    return <time className="mh-index-status" dateTime={asOf.toISOString()}>{ui(`截至 ${date}`, `As of ${date}`)}</time>;
  }
  // Age controls whether to show the observation time. The feed owns the stale flag.
  if (item.stale || refreshTime - asOf.getTime() > INTRADAY_OBSERVATION_LAG_MS) {
    const time = marketTime(asOf);
    return <time className="mh-index-status" dateTime={asOf.toISOString()}>{ui(`截至美东 ${time}`, `As of ${time} ET`)}</time>;
  }
}

export default function HomeMarketTable({ favorites }: { favorites: string[] }) {
  const id = useId();
  const compact = useMediaQuery('(max-width: 420px)');
  const [searchParams, setSearchParams] = useSearchParams();
  const { authenticated } = useAccountAccess();
  const fromUrl = searchParams.get('market');
  const tab: Tab = TABS.includes(fromUrl as Tab) ? fromUrl as Tab : authenticated && favorites.length ? 'favorites' : 'indices';
  const watch = useWatchPicks(tab === 'positions');
  const picks = watch.picks;
  // A secondary filter: replace, so Back leaves the page instead of stepping through tabs.
  function changeTab(next: Tab) {
    setSearchParams(params => {
      // Draft params were consumed on arrival; keeping them would re-apply them over the user's edits.
      ['question', 'agent', 'symbol'].forEach(name => params.delete(name));
      params.set('market', next);
      return params;
    }, { replace: true });
  }
  // null while the heatmap read is in flight; 'failed' once it rejects, so the 板块 tab never reads as an empty list.
  const [sectorList, setSectorList] = useState<MarketSector[] | null | 'failed'>(null);
  const [sectorAttempt, setSectorAttempt] = useState(0);
  const sectors = Array.isArray(sectorList) ? sectorList : NO_SECTORS;
  const symbols = useMemo(() => tab === 'favorites' ? favorites : tab === 'positions' ? picks.map(pick => pick.symbol) : tab === 'indices' ? INDEXES : tab === 'futures' ? Object.values(FUTURES_QUOTES) : sectors.map(sector => sector.ticker), [tab, favorites, picks, sectors]);
  const intraday = useIntradaySparks(symbols);
  useIntradaySparks(MAJOR_INDEXES); // the index cards show on every tab, so they register their own symbols
  const { quotes: indexSnapshot, refreshTime } = useIntradaySnapshot(MAJOR_INDEXES);
  useEffect(() => {
    const controller = new AbortController();
    setSectorList(null);
    fetchMarketHeatmap('us', controller.signal).then(data => setSectorList(data.sectors), () => { if (!controller.signal.aborted) setSectorList('failed'); });
    return () => controller.abort();
  }, [sectorAttempt]);
  const lang = getLang();
  const rows = useMemo<Row[]>(() => tab === 'favorites'
    ? favorites.map(symbol => ({ symbol, name: '—', ticker: symbol, sparkKey: symbol }))
    : tab === 'positions'
      ? picks.map(pick => ({ symbol: pick.symbol, name: '—', ticker: pick.symbol, sparkKey: pick.symbol, pick }))
    : tab === 'indices'
      ? INDEXES.map(symbol => ({ symbol, name: INDEX_NAMES[symbol], ticker: symbol, sparkKey: symbol, fund: true }))
      : tab === 'futures'
        ? FUTURES.map(ticker => ({ ticker, symbol: ticker.split(':')[1], name: FUTURES_NAMES[ticker], sparkKey: FUTURES_QUOTES[ticker] }))
        : sectors.map(sector => ({ symbol: sector.ticker, ticker: sector.ticker, name: ui(sector.label, sector.labelEn, lang) || sector.ticker, sparkKey: sector.ticker, fund: true, sector })), [tab, favorites, picks, sectors, lang]);
  return <section className="rw-market-table" aria-labelledby={`${id}-title`} aria-busy={rows.some(row => quotesLoading(intraday.get(row.sparkKey)))}>
    <div className="rw-market-head"><h2 id={`${id}-title`}>{ui('行情', 'Markets')}</h2>
      <Segmented label={ui('行情分类', 'Market categories')} size="sm" value={tab} onChange={value => changeTab(value as Tab)}
        items={[{ value: 'favorites', label: compact ? ui('自选', 'Saved') : ui('自选', 'Watchlist') }, { value: 'positions', label: compact ? ui('观察仓', 'Picks') : ui('观察仓', 'Watch picks') }, { value: 'indices', label: ui('指数', 'Indices') }, { value: 'futures', label: ui('期货', 'Futures') }, { value: 'sectors', label: ui('板块', 'Sectors') }]} />
    </div>
    <div className="mh-index-cards" data-mk="spotlight"><StatTiles label={ui('主要指数', 'Major indices')}>{MAJOR_INDEXES.map(symbol => {
      const item = indexSnapshot.get(symbol);
      return <StatTile key={symbol} motion sharedSymbol={symbol} label={symbol} value={<QuoteNumber value={price(item?.price)} digits={7} />} changePct={signed(item?.changePct, '%')}
        direction={item?.changePct == null ? 'flat' : item.changePct > 0 ? 'up' : item.changePct < 0 ? 'down' : 'flat'}
        spark={item?.points && item.points.length > 1 ? <Sparkline points={item.points} slotCount={item.slotCount} changePct={item.changePct} baseline={item.previousClose} /> : undefined}
        status={indexQuoteStatus(item, refreshTime)} href={`/desk?symbol=${encodeURIComponent(symbol)}`} loading={symbols.includes(symbol) && quotesLoading(item)} />;
    })}</StatTiles></div>
    <div className="rw-table-scroll"><table className={tab === 'positions' ? 'rw-market-picks' : undefined}><MarketTableHead extra={tab === 'positions' && <WatchPickHead />} />
    <tbody key={tab} className="rw-market-rows">{rows.map(row => <MarketRow key={row.ticker} row={row} item={intraday.get(row.sparkKey)}
      extra={row.pick && <WatchPickCells pick={row.pick} item={intraday.get(row.sparkKey)} />} />)}</tbody></table>{rows.length === 0 && (tab === 'positions' && watch.list === null
      ? <StateLine kind="loading">{ui('正在读取观察仓…', 'Loading watch picks…')}</StateLine>
      : tab === 'positions' && watch.list === 'failed'
        ? <StateLine kind="error" action={{ label: ui('重试', 'Retry'), onClick: watch.retry }}>{ui('观察仓暂不可用', 'Watch picks unavailable')}</StateLine>
      : tab === 'sectors' && sectorList === null
      ? <StateLine kind="loading">{ui('正在读取板块行情…', 'Loading sectors…')}</StateLine>
      : tab === 'sectors' && sectorList === 'failed'
        ? <StateLine kind="error" action={{ label: ui('重试', 'Retry'), onClick: () => setSectorAttempt(count => count + 1) }}>{ui('行情暂不可用', 'Market data unavailable')}</StateLine>
        : <StateLine kind="empty">{tab === 'favorites' ? ui('暂无自选', 'No watchlist symbols') : tab === 'positions' ? ui('暂无观察仓', 'No watch picks') : '—'}</StateLine>)}</div>
    {rows.some(row => intraday.get(row.sparkKey)?.pending) && <span className="rw-market-state">{ui('行情待更新', 'Quotes not updated')}</span>}
    {rows.some(row => intraday.get(row.sparkKey)?.stale || row.sector?.status === 'stale') && <span className="rw-market-state">{ui('行情已过期', 'Quotes stale')}</span>}
  </section>;
}
