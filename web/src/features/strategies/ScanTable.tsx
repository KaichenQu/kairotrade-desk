import { useId, useState, type CSSProperties } from 'react';
import { Link } from 'react-router-dom';
import { ChevronDown } from 'lucide-react';
import { languageTag, ui } from '../../i18n';
import CompanyLogo from '../../components/CompanyLogo';
import Skeleton from '../../components/ui/Skeleton';
import { useCredits } from '../../contexts/CreditsContext';
import { formatLevel, ladderGeometry, shareCount } from '../../lib/scanLadder';
import type { CommentModel, ScanCandidate } from '../../lib/scan';
import ScanMotion from './ScanMotion';
import '../../styles/strategies.css';

const FLAG = new Map([
  ['earnings', () => ui('财报', 'Earnings')],
  ['wide_stop', () => ui('止损宽', 'Wide stop')],
  ['minute_aggregate', () => ui('分钟线', 'Minute data')],
]);
const qualityName = (filled: number) => [ui('低', 'low'), ui('中', 'medium'), ui('高', 'high')][filled - 1];
const join = (items: string[]) => items.join(ui('、', ', '));
const DASH = '—';

export function Legend() {
  return <span className="scan-legend">
    <span><i className="scan-legend-dot" aria-hidden="true" />{ui('现价', 'Price')}</span>
    <span><i className="scan-legend-tick" aria-hidden="true" />{ui('不追价', 'No chase')}</span>
  </span>;
}

// The tier that wrote the comments; the lower one opens the plans dialog.
export function ModelChip({ model }: { model: CommentModel | null }) {
  const { openTopUp } = useCredits();
  if (model === 'kairo-high') return <span className="ui-badge" data-tone="accent">kairo-high</span>;
  if (model === 'kairo-low') return <button type="button" className="ui-badge scan-badge-button" aria-label={ui('kairo-low，升级到 kairo-high', 'kairo-low, upgrade to kairo-high')} onClick={() => openTopUp()}>kairo-low</button>;
  return null;
}

type Vars = CSSProperties & Record<`--${string}`, string>;
const pct = (value: number) => `${value}%`;

function Ladder({ row }: { row: ScanCandidate }) {
  const g = ladderGeometry(row);
  const f = (value: number) => formatLevel(value, row.decimals);
  const style: Vars = { '--entry': pct(g.entry), '--stop': pct(g.stop), '--target': pct(g.target), '--nc': pct(g.noChase), '--sl': pct(g.stopLabel), '--tl': pct(g.targetLabel), ...(g.price == null ? {} : { '--px': pct(g.price) }) };
  const beyond = (clipped: boolean) => (clipped ? ui('（超出刻度）', ' (beyond the scale)') : '');
  const label = ui(
    `止损 ${f(row.stop)}${beyond(g.stopClipped)}，入场 ${f(row.entry)}，不追价 ${f(row.noChase)}，目标 ${f(row.target1)}${beyond(g.targetClipped)}${row.price == null ? '' : ui(`，现价 ${f(row.price)}`, `, price ${f(row.price)}`)}`,
    `Stop ${f(row.stop)}${beyond(g.stopClipped)}, entry ${f(row.entry)}, no chase ${f(row.noChase)}, target ${f(row.target1)}${beyond(g.targetClipped)}${row.price == null ? '' : `, price ${f(row.price)}`}`,
  );
  return <div className="scan-lad" role="img" aria-label={label} style={style}>
    <span className="scan-risk" /><span className="scan-gain" /><span className="scan-nc" /><span className="scan-axis" />
    {g.stopClipped && <span className="scan-cut scan-cut-s" />}
    {g.targetClipped && <span className="scan-cut scan-cut-t" />}
    {g.price != null && <span className="scan-px" />}
    <span className="scan-lb scan-lb-s">{f(row.stop)}</span>
    <span className="scan-lb scan-lb-t">{f(row.target1)}</span>
    <span className="scan-lb scan-lb-e">{f(row.entry)}</span>
  </div>;
}

// Schematic for the head row: a 5 % stop and its 2R target.
const HEAD = ladderGeometry({ entry: 100, stop: 95, target1: 110, noChase: 100, price: null });
function HeadLadder() {
  const style: Vars = { '--entry': pct(HEAD.entry), '--stop': pct(HEAD.stop), '--target': pct(HEAD.target), '--sl': pct(HEAD.stopLabel), '--tl': pct(HEAD.targetLabel) };
  return <div className="scan-lad" aria-hidden="true" style={style}>
    <span className="scan-risk" /><span className="scan-gain" /><span className="scan-axis" />
    <span className="scan-lb scan-lb-s">{ui('止损', 'Stop')}</span>
    <span className="scan-lb scan-lb-t">{ui('目标', 'Target')}</span>
    <span className="scan-lb scan-lb-e">{ui('入场', 'Entry')}</span>
  </div>;
}

function Change({ value }: { value: number | null }) {
  if (value == null) return <>{DASH}</>;
  const shown = Math.abs(value).toFixed(1);
  // Zero, or a value that rounds to it, has no direction: no arrow, no sign, neutral colour.
  if (Number(shown) === 0) return <>{shown}%</>;
  return <span className={value > 0 ? 'scan-up' : 'scan-dn'}><span aria-hidden="true">{value > 0 ? '▲' : '▼'} </span><span className="ui-visually-hidden">{value > 0 ? '+' : '−'}</span>{shown}%</span>;
}

function Quality({ value }: { value: ScanCandidate['quality'] }) {
  // A grade outside A / B / C reads as absent.
  const filled = value === 'A' ? 3 : value === 'B' ? 2 : value === 'C' ? 1 : 0;
  if (!filled) return <>{DASH}</>;
  return <span className="scan-q" role="img" aria-label={ui(`质量 ${qualityName(filled)}`, `Quality ${qualityName(filled)}`)}>
    {[1, 2, 3].map(bar => <i key={bar} className={bar <= filled ? 'is-filled' : undefined} />)}
  </span>;
}

function Detail({ row, shares }: { row: ScanCandidate; shares: number | undefined }) {
  const f = (value: number) => formatLevel(value, row.decimals);
  // A third entry marks model-written Chinese text (S8), shown as it arrives in both UI languages.
  const language = languageTag();
  type Item = [string, string, (typeof language)?];
  const items: Item[] = [
    ...(row.price == null ? [] : [[ui('现价', 'Price'), f(row.price)] as Item]),
    [ui('入场', 'Entry'), f(row.entry)],
    [ui('不追价', 'No chase'), f(row.noChase)],
    [ui('止损', 'Stop'), f(row.stop)],
    ['R', `${f(row.r)} (${row.rPct.toFixed(2)}%)`],
    [ui('目标 1', 'Target 1'), f(row.target1)],
    [ui('最长持有', 'Max hold'), ui(`${row.maxHoldDays} 日`, `${row.maxHoldDays} days`)],
    ...(shares == null ? [] : [[ui('股数', 'Shares'), String(shares)] as Item]),
    ...(row.catalyst ? [[ui('催化', 'Catalyst'), row.catalyst, language] as Item] : []),
    ...(row.riskFlags.length ? [[ui('风险', 'Risks'), join(row.riskFlags), language] as Item] : []),
  ];
  // The model comment leads the expansion; the levels follow as a quiet grid.
  return <div className="scan-detail-body">
    {row.comment && <p lang={language}>{row.comment}</p>}
    <dl>{items.map(([term, value, lang]) => <div key={term}><dt>{term}</dt><dd lang={lang}>{value}</dd></div>)}</dl>
  </div>;
}

function BodyRow({ row, account, compact }: { row: ScanCandidate; account: number | null; compact: boolean }) {
  const [open, setOpen] = useState(false);
  const detailId = useId();
  const shares = shareCount(account, row.r, row.entry);
  return <>
    <div className="scan-row scan-row-body" role="row" data-ticker={row.ticker} data-open={open || undefined}>
      <div className="c-tk" role="cell">
        <CompanyLogo symbol={row.ticker} />
        <span className="c-tk-id">
          <span className="c-tk-line">
            <Link to={`/desk?${new URLSearchParams({ symbol: row.ticker })}`}>{row.ticker}</Link>
            {row.flags.map(flag => {
              const name = FLAG.get(flag);
              return name ? <span key={flag} className="ui-badge" data-tone="warn">{name()}</span> : <span key={flag} className="ui-badge">{flag}</span>;
            })}
          </span>
          {row.name && <span className="c-tk-name" title={row.name}>{row.name}</span>}
        </span>
      </div>
      <div className="c-px scan-num" role="cell">{row.price == null ? DASH : formatLevel(row.price, row.decimals)}</div>
      <div className="c-chg scan-num" role="cell"><Change value={row.changePct} /></div>
      <div className="c-rv scan-num" role="cell">{row.rvol == null ? DASH : `${row.rvol.toFixed(1)}×`}</div>
      <div className="c-lad" role="cell"><Ladder row={row} /></div>
      {!compact && <div className="c-sh scan-num" role="cell">{shares ?? DASH}</div>}
      <div className="c-q" role="cell">
        <Quality value={row.quality} />
        {/* After the ladder in the DOM, so its ::after paints above the ladder's positioned marks. */}
        <button type="button" className="scan-toggle" aria-expanded={open} aria-controls={detailId} aria-label={ui(`${row.ticker} 详情`, `${row.ticker} details`)} onClick={() => setOpen(!open)} />
      </div>
      {/* The comment itself opens in the expansion; this cell keeps the comment column's place and shows the chevron. */}
      {!compact && <div className="c-note" role="cell"><ChevronDown className="scan-chev" size={16} aria-hidden="true" /></div>}
    </div>
    <div className="scan-detail" role="row" id={detailId} hidden={!open}>
      <div role="cell">{open && <Detail row={row} shares={shares} />}</div>
    </div>
  </>;
}

function HeadRow({ compact, commentModel }: { compact: boolean; commentModel: CommentModel | null }) {
  return <div className="scan-row scan-row-head" role="row">
    <div className="c-tk" role="columnheader">{ui('标的', 'Symbol')}</div>
    <div className="c-chg scan-num" role="columnheader">{ui('涨幅', 'Change')}</div>
    <div className="c-rv scan-num" role="columnheader">{ui('量比', 'RVOL')}</div>
    <div className="c-lad" role="columnheader"><span className="ui-visually-hidden">{ui('价位', 'Levels')}</span><HeadLadder /></div>
    {!compact && <div className="c-sh scan-num" role="columnheader">{ui('股数', 'Shares')}</div>}
    <div className="c-q" role="columnheader">{ui('质量', 'Quality')}</div>
    {!compact && <div className="c-note" role="columnheader">{ui('点评', 'Comment')}<ModelChip model={commentModel} /></div>}
  </div>;
}

const GROUPS = [
  { setup: 'A', name: () => ui('动量', 'Momentum') },
  { setup: 'B', name: () => ui('回踩', 'Pullback') },
] as const;

// `compact` (home): no shares or comment column and no group rows.
export function ScanTable({ rows, account = null, compact = false, commentModel = null }: { rows: ScanCandidate[]; account?: number | null; compact?: boolean; commentModel?: CommentModel | null }) {
  const label = ui('中短线 Scan', 'Swing scan');
  return <ScanMotion rows={rows} compact={compact} label={label}>
    <HeadRow compact={compact} commentModel={commentModel} />
    {compact
      ? rows.map(row => <BodyRow key={row.ticker} row={row} account={account} compact />)
      : GROUPS.flatMap(({ setup, name }) => {
        const group = rows.filter(row => row.setup === setup);
        if (!group.length) return [];
        return [
          <div key={`group-${setup}`} className="scan-group" role="row"><div role="cell"><b>{name()}</b><span>{ui(`最长 ${group[0].maxHoldDays} 日`, `Max ${group[0].maxHoldDays} days`)}</span></div></div>,
          ...group.map(row => <BodyRow key={row.ticker} row={row} account={account} compact={false} />),
        ];
      })}
  </ScanMotion>;
}

// Shaped like a body row: logo, symbol, ladder, price; never a number.
export function ScanSkeleton({ compact = false, rows = 5 }: { compact?: boolean; rows?: number }) {
  return <div className={`scan${compact ? ' scan-compact' : ''}`} aria-hidden="true">
    <HeadRow compact={compact} commentModel={null} />
    {Array.from({ length: rows }, (_, index) => <div key={index} className="scan-row scan-row-skeleton">
      <div className="c-tk"><Skeleton width="28px" height="28px" radius="var(--logo-plate-radius)" /><Skeleton width="64px" /></div>
      <div className="c-px"><Skeleton width="56px" /></div>
      <div className="c-lad"><Skeleton width="auto" /></div>
    </div>)}
  </div>;
}

export default ScanTable;
