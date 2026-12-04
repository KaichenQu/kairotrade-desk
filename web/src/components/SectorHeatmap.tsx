import { ui } from '../i18n';
import { useCallback, useEffect, useId, useMemo, useRef, useState, type CSSProperties } from 'react';
import { ArrowDownRight, ArrowUpRight, Info, Minus, X } from 'lucide-react';
import { fetchMarketHeatmap, type MarketHeatmap } from '../lib/marketHeatmap';
import { SnapshotPendingError } from '../lib/api';
import { useVisibleInterval } from '../lib/useVisibleInterval';
import { useIntradaySparks } from '../lib/useIntradaySparks';
import { MARKETS, type MarketId } from '../lib/markets';
import { MarketRow, MarketTableHead, type MarketRowData } from '../features/markets/MarketRow';
import { Button } from './ui/button';
import { Section } from './ui/Section';
import Skeleton from './ui/Skeleton';
import { StateLine } from './ui/StateLine';
import '../styles/market-heatmap.css';

interface SectorHeatmapProps {
  lang: string;
}

export default function SectorHeatmap({ lang }: SectorHeatmapProps) {
  const zh = lang === 'zh';
  const market: MarketId = 'us';
  const locale = zh ? 'zh-CN' : 'en-US';
  const [data, setData] = useState<MarketHeatmap | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const controller = useRef<AbortController | null>(null);
  const retry = useRef<number | null>(null);
  const load = useCallback(async (attempt = 0) => {
    if (retry.current !== null) window.clearTimeout(retry.current);
    retry.current = null;
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    setLoading(true);
    try {
      const result = await fetchMarketHeatmap(market, current.signal);
      if (current.signal.aborted) return;
      setData(result);
      setError('');
    } catch (failure) {
      if (!current.signal.aborted) {
        // A snapshot still being prepared gets one scheduled retry, shown as loading; any other outcome is a failure.
        const retrying = failure instanceof SnapshotPendingError && attempt === 0;
        setError(retrying ? 'retrying' : 'failed');
        if (retrying)
          retry.current = window.setTimeout(() => { retry.current = null; void load(1); }, failure.retryAfterSeconds * 1000);
      }
    } finally {
      if (!current.signal.aborted) setLoading(false);
    }
  }, [market]);
  useVisibleInterval(() => { if (retry.current === null) void load(); }, data?.status === 'partial' ? 60_000 : 5 * 60 * 1000);
  useEffect(() => {
    void load();
    return () => { controller.current?.abort(); if (retry.current !== null) window.clearTimeout(retry.current); };
  }, [load]);
  const available = data?.sectors.filter(sector => typeof sector.changePct === 'number' && Number.isFinite(sector.changePct)) || [];
  const up = available.filter(sector => sector.changePct! > 0).length;
  const down = available.filter(sector => sector.changePct! < 0).length;
  const latest = available.reduce((time, sector) => sector.asOf && Date.parse(sector.asOf) > Date.parse(time || '1970-01-01') ? sector.asOf : time, '');
  const number = (value: number) => new Intl.NumberFormat(locale, { maximumFractionDigits: 2, minimumFractionDigits: 2 }).format(value);
  const utcTime = new Intl.DateTimeFormat(locale, { timeZone: 'UTC', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false, timeZoneName: 'short' });
  const snapshotTime = latest ? new Intl.DateTimeFormat(locale, { timeZone: MARKETS[market].timezone, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }).format(new Date(latest)) : '';
  const panelId = useId();
  const [selected, setSelected] = useState<string | null>(null);
  const active = data?.sectors.find(sector => sector.id === selected);
  const leaderRows = useMemo<MarketRowData[]>(() => active ? [{ symbol: active.ticker, ticker: active.ticker, name: zh ? active.label : active.labelEn, sparkKey: active.ticker, fund: true, sector: active }, ...(active.leaders ?? []).map(leader => ({ symbol: leader.symbol, ticker: leader.symbol, name: leader.name, sparkKey: leader.symbol }))] : [], [active, zh]);
  const intraday = useIntradaySparks(leaderRows.map(row => row.sparkKey));
  const close = () => { setSelected(null); document.getElementById(`${panelId}-${selected}`)?.focus(); };
  // Bring the list into view on phones, where it opens below six rows of tiles.
  useEffect(() => { if (selected) document.getElementById(panelId)?.scrollIntoView({ block: 'nearest' }); }, [selected, panelId]);
  return <div className="sector-map" aria-busy={loading} onKeyDown={event => { if (event.key === 'Escape' && active) { event.preventDefault(); close(); } }}>
    <Section variant="region" title={ui('板块热力图', 'Sector heatmap', zh ? "zh" : "en")} titleId="sector-map-title">
    <div className="sector-map-summary"><span className="sector-up"><ArrowUpRight size={14} />{up} {ui('上涨', 'up', zh ? "zh" : "en")}</span><span className="sector-down"><ArrowDownRight size={14} />{down} {ui('下跌', 'down', zh ? "zh" : "en")}</span><span>{available.length} / 11</span><span className="sector-snapshot"><span>{data?.stale || error && data ? ui('已过期', 'Stale', zh ? "zh" : "en") : ui('延迟', 'Delayed', zh ? "zh" : "en")}</span>{snapshotTime && <span>{snapshotTime} ET</span>}</span></div>
    {error === 'retrying' && <StateLine kind="loading">{ui('正在加载行情', 'Loading market data', zh ? "zh" : "en")}</StateLine>}
    {(error === 'failed' || data?.status === 'unavailable') && <StateLine kind="error" action={loading ? undefined : { label: ui('重试', 'Retry', zh ? "zh" : "en"), onClick: () => void load() }}>{ui('行情暂不可用', 'Market data unavailable', zh ? "zh" : "en")}</StateLine>}
    {loading && !data && <div className="sector-map-skeleton" role="status" aria-label={ui('正在读取板块行情…', 'Loading sectors…', zh ? "zh" : "en")}>{Array.from({ length: 11 }, (_, index) => <Skeleton key={index} radius="var(--radius-lg)" />)}</div>}
    {data && <div className="sector-map-grid ui-skeleton-reveal">{data.sectors.map(sector => {
      const known = sector.changePct !== null && Number.isFinite(sector.changePct);
      const change = known ? sector.changePct! : 0;
      const tone = !known || change === 0 ? 'flat' : change > 0 ? 'up' : 'down';
      const intensity = known ? 12 + Math.min(Math.abs(change) / 3, 1) * 24 : 0;
      return <button type="button" key={sector.id} id={`${panelId}-${sector.id}`} className={`sector-map-tile is-${tone}`} aria-expanded={selected === sector.id} aria-controls={panelId} onClick={() => setSelected(selected === sector.id ? null : sector.id)} data-ticker={sector.ticker} data-change={known ? change : undefined} style={{ '--sector-intensity': `${intensity}%` } as CSSProperties} aria-label={`${zh ? sector.label : sector.labelEn} ${sector.ticker} ${known ? `${change >= 0 ? '+' : ''}${number(change)}%` : ui('暂无数据', 'Unavailable', zh ? "zh" : "en")}`}>
        <span className="sector-tile-title"><span>{zh ? sector.label : sector.labelEn}</span>{tone === 'up' ? <ArrowUpRight size={16} /> : tone === 'down' ? <ArrowDownRight size={16} /> : <Minus size={16} />}</span>
        <strong>{known ? `${change > 0 ? '+' : ''}${number(change)}%` : '—'}</strong>
        <span className="sector-tile-meta"><span>{sector.ticker}</span><span>{sector.price !== null && Number.isFinite(sector.price) ? number(sector.price) : '—'}</span></span>
        {sector.status === 'stale' && <small>{ui('已过期', 'Stale', zh ? "zh" : "en")}</small>}
      </button>;
    })}</div>}
    {active && <div id={panelId} className="rw-market-table sector-leaders" role="region" aria-labelledby={`${panelId}-title`}>
      <div className="sector-leaders-head"><h3 id={`${panelId}-title`}>{zh ? active.label : active.labelEn}</h3><Button type="button" variant="ghost" size="icon" className="sector-leaders-close" onClick={close} aria-label={ui('收起', 'Close', zh ? "zh" : "en")}><X size={16} /></Button></div>
      <div className="rw-table-scroll"><table><MarketTableHead /><tbody key={active.id} className="rw-market-rows">{leaderRows.map(row => <MarketRow key={row.ticker} row={row} item={intraday.get(row.sparkKey)} />)}</tbody></table></div>
      {leaderRows.some(row => intraday.get(row.sparkKey)?.pending) && <span className="rw-market-state">{ui('行情待更新', 'Quotes not updated', zh ? "zh" : "en")}</span>}
      {leaderRows.some(row => intraday.get(row.sparkKey)?.stale || row.sector?.status === 'stale') && <span className="rw-market-state">{ui('行情已过期', 'Quotes stale', zh ? "zh" : "en")}</span>}
    </div>}
    {!loading && !data && !error && <StateLine kind="empty">{ui('暂无板块行情', 'No sector data', zh ? "zh" : "en")}</StateLine>}
    <div className="sector-map-footer"><span>USD</span><div className="sector-map-legend" aria-label={ui('涨跌色阶', 'Change scale', zh ? "zh" : "en")}><span>−3%</span><i className="legend-down" /><i className="legend-flat" /><i className="legend-up" /><span>+3%</span></div>{data && <details><summary aria-label={ui('更新时间', 'Update times', zh ? "zh" : "en")}><Info size={14} /></summary><ul>{data.sectors.map(sector => <li key={sector.id}><span>{sector.ticker}</span><span>{sector.asOf ? utcTime.format(new Date(sector.asOf)) : ui('未提供时间', 'Time unavailable', zh ? "zh" : "en")}</span></li>)}</ul></details>}</div>
    </Section>
  </div>;
}
