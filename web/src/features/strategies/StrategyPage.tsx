import { useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { ui } from '../../i18n';
import PageHeader from '../../components/ui/PageHeader';
import { Inspector } from '../../components/ui/Inspector';
import { StatTile, StatTiles } from '../../components/ui/StatTile';
import Segmented from '../../components/ui/Segmented';
import StateLine from '../../components/ui/StateLine';
import StrategySignIn from './StrategySignIn';
import { Button } from '../../components/ui/button';
import { useAccountAccess } from '../../lib/accountAccess';
import { ApiError } from '../../lib/apiOrigin';
import { useMoreEnd } from '../../lib/moreEnd';
import {
  DASH, FILTERS, fetchStrategy, directionLabel, formatPrice, hasLicenseNotice, isProvisional, kindLabel, matchesFilter, newYorkTime, parseFilter, patchStrategy, referencePrice, ruleText, statusLabel, unavailableLine,
  type Signal, type SignalFilter, type Strategy, type StrategyDetail, type StrategySource, type Visibility,
} from '../../lib/strategies';
import { DraftBadge, VisibilityBadge, openCountText } from './StrategyLibraryPage';
import { useLoaded } from './useStrategies';
import '../../styles/strategies.css';

const filterLabel = (filter: SignalFilter) => (filter === 'all' ? ui('全部', 'All') : filter === 'open' ? ui('持仓', 'Open') : ui('已结束', 'Ended'));

function LicenseNotice({ source }: { source: StrategySource }) {
  return <span className="strategy-source">
    {!source.copyright && source.author && <span>{ui('作者', 'Author')} {source.author}</span>}
    {source.license && <span>{source.license}</span>}
    {source.copyright && <span>{source.copyright}</span>}
  </span>;
}

// `label` names the figure in the two-line phone row, where the header row is not shown.
function Price({ value, provisional, label }: { value: number | null; provisional: boolean; label: string }) {
  const shown = formatPrice(value);
  return <td data-numeric data-label={label} data-provisional={provisional || undefined} aria-label={provisional ? ui(`预估 ${shown}`, `Provisional ${shown}`) : undefined}>{shown}</td>;
}

function SignalRow({ signal }: { signal: Signal }) {
  const provisional = isProvisional(signal);
  const long = signal.direction === 'long';
  return <tr data-symbol={signal.symbol} data-status={signal.status}>
    <td data-col="symbol"><Link to={`/desk?${new URLSearchParams({ symbol: signal.symbol })}`}>{signal.symbol}</Link></td>
    <td data-col="side"><span className="ui-badge" data-tone={long ? 'up' : 'down'}>{directionLabel(signal.direction)}</span></td>
    <td data-col="time" data-numeric>{newYorkTime(signal.signalAt)}</td>
    <Price value={referencePrice(signal)} provisional={provisional} label={ui('参考价', 'Reference')} />
    <Price value={signal.stopPrice} provisional={provisional} label={ui('止损', 'Stop')} />
    <Price value={signal.targetPrice} provisional={provisional} label={ui('目标', 'Target')} />
    <td data-col="status">{statusLabel(signal.status)}</td>
  </tr>;
}

function Signals({ signals, filter }: { signals: Signal[]; filter: SignalFilter }) {
  const rows = signals.filter(signal => matchesFilter(signal.status, filter));
  const moreEnd = useMoreEnd<HTMLDivElement>();
  return rows.length
    ? <div ref={moreEnd} className="strategy-scroll strategy-scroll-wide" role="region" aria-label={ui('信号表', 'Signals table')} tabIndex={0} data-clip-ok="x">
      <table className="ui-table strategy-table strategy-signals">
        <thead><tr>
          <th>{ui('标的', 'Symbol')}</th>
          <th>{ui('方向', 'Side')}</th>
          <th data-numeric>{ui('信号时间', 'Signal time')} <span className="strategy-unit">ET</span></th>
          <th data-numeric>{ui('参考价', 'Reference')}</th>
          <th data-numeric>{ui('止损', 'Stop')}</th>
          <th data-numeric>{ui('目标', 'Target')}</th>
          <th>{ui('状态', 'Status')}</th>
        </tr></thead>
        <tbody>{rows.map(signal => <SignalRow key={`${signal.symbol}-${signal.signalAt}-${signal.direction}`} signal={signal} />)}</tbody>
      </table>
    </div>
    : <StateLine kind="empty">{signals.length ? ui('没有符合筛选的信号', 'No signals match the filter') : ui('暂无信号', 'No signals yet')}</StateLine>;
}

// The strategy's own numbers; unknown counts stay missing.
function Tiles({ detail }: { detail: StrategyDetail }) {
  const tiles: [string, string][] = [
    [ui('持仓', 'Open'), openCountText(detail.openCount)],
    [ui('信号', 'Signals'), String(detail.signals.length)],
    [ui('标的池', 'Universe'), detail.universeCount == null ? DASH : String(detail.universeCount)],
  ];
  return <StatTiles label={ui('策略统计', 'Strategy statistics')}>{tiles.map(([label, value]) => <StatTile key={label} label={label} value={value} />)}</StatTiles>;
}

const KINDS = ['series', 'entry', 'exit', 'risk'] as const;

// Direction groups (共用 / 多 / 空), and inside each one label per kind followed by its rows.
function Rules({ detail }: { detail: StrategyDetail }) {
  return <>
    {(['both', 'long', 'short'] as const).map(direction => {
      const rules = detail.rules.filter(rule => rule.direction === direction);
      if (!rules.length) return null;
      return <div key={direction} className="strategy-rule-group">
        <span className="ui-badge" data-tone={direction === 'long' ? 'up' : direction === 'short' ? 'down' : undefined}>{directionLabel(direction)}</span>
        {KINDS.map(kind => {
          const ofKind = rules.filter(rule => rule.kind === kind);
          if (!ofKind.length) return null;
          return <div key={kind} className="strategy-rule-kind">
            <span className="strategy-rule-label">{kindLabel(kind)}</span>
            <ul>{ofKind.map((rule, index) => <li key={index} className={kind === 'risk' ? 'strategy-rule-text' : 'strategy-rule-text strategy-code'}>{ruleText(rule)}</li>)}</ul>
          </div>;
        })}
      </div>;
    })}
  </>;
}

// The route stays mounted across slugs (back / forward between two strategies); the key gives each strategy fresh page
// state, so a refusal shown on one is not left on the next.
export default function StrategyPage({ authenticated, onSignIn }: { authenticated: boolean; onSignIn: () => void }) {
  const { slug = '' } = useParams();
  return <StrategyView key={slug} slug={slug} authenticated={authenticated} onSignIn={onSignIn} />;
}

function StrategyView({ slug, authenticated, onSignIn }: { slug: string; authenticated: boolean; onSignIn: () => void }) {
  const navigate = useNavigate();
  const access = useAccountAccess();
  const enabled = authenticated && access.authenticated;
  const { state, retry } = useLoaded(signal => fetchStrategy(slug, signal), slug, enabled);
  const [params, setParams] = useSearchParams();
  const filter = parseFilter(params.get('filter'));
  const changeFilter = (value: string) => setParams(next => { if (value === 'all') next.delete('filter'); else next.set('filter', value); return next; }, { replace: true });
  // The PATCH answer is the updated list object; it overlays the loaded detail until the next load.
  const [patched, setPatched] = useState<Strategy | null>(null);
  const [saving, setSaving] = useState<Visibility | 'activate' | null>(null);
  const [error, setError] = useState('');

  if (!enabled || state.kind === 'signedOut') return <div className="strategy-page" data-depth-strategy-fallback="signedOut">
    <PageHeader />
    <StrategySignIn message={ui('登录后查看策略', 'Sign in to see the strategy')} onSignIn={onSignIn} />
  </div>;
  if (state.kind !== 'ready') return <div className="strategy-page" data-depth-strategy-fallback={state.kind} aria-busy={state.kind === 'loading' || undefined}>
    <PageHeader />
    {state.kind === 'loading' && <StateLine kind="loading">{ui('正在加载策略', 'Loading the strategy')}</StateLine>}
    {state.kind === 'unavailable' && <StateLine kind="empty">{unavailableLine()}</StateLine>}
    {state.kind === 'notFound' && <StateLine kind="empty" action={{ label: ui('返回策略库', 'Back to the library'), onClick: () => navigate('/strategies') }}>{ui('没有找到这个策略', 'Strategy not found')}</StateLine>}
    {state.kind === 'error' && <StateLine kind="error" action={{ label: ui('重试', 'Retry'), onClick: retry }}>{ui('策略加载失败', 'The strategy failed to load')}</StateLine>}
  </div>;

  const detail: StrategyDetail = { ...state.data, ...(patched?.slug === state.data.slug ? patched : {}) };
  const draft = detail.status === 'draft';
  // A 403 keeps its per-action line; another coded refusal shows the server's line. After a 400 or 404 the strategy is
  // loaded again, so a control that no longer applies does not stay.
  const fail = (failure: unknown, forbidden: string, other: string) => {
    const api = failure instanceof ApiError ? failure : null;
    setError(api?.status === 403 ? forbidden : api?.code ? api.message : other);
    if (api?.status === 400 || api?.status === 404) { setPatched(null); retry(); }
  };
  const setVisibility = async (value: string) => {
    if (saving || value === detail.visibility) return;
    setSaving(value as Visibility);
    setError('');
    try { setPatched(await patchStrategy(detail.slug, { visibility: value as Visibility })); }
    catch (failure) { fail(failure, ui('没有权限修改公开范围', 'You cannot change the visibility'), ui('公开范围修改失败，请重试', 'The visibility change failed. Try again')); }
    finally { setSaving(null); }
  };
  const activate = async () => {
    if (saving) return;
    setSaving('activate');
    setError('');
    try { await patchStrategy(detail.slug, { status: 'active' }); setPatched(null); retry(); }
    catch (failure) { fail(failure, ui('没有权限启用', 'You cannot activate this strategy'), ui('启用失败，请重试', 'Activation failed. Try again')); }
    finally { setSaving(null); }
  };

  const actions = <>
    <DraftBadge status={detail.status} />
    {detail.canEdit
      ? <Segmented label={ui('公开范围', 'Visibility')} size="sm" value={saving && saving !== 'activate' ? saving : detail.visibility} onChange={setVisibility}
        items={[{ value: 'public', label: ui('公开', 'Public') }, { value: 'private', label: ui('私密', 'Private') }]} />
      : <VisibilityBadge visibility={detail.visibility} />}
    {draft && detail.canEdit && <Button type="button" aria-busy={saving === 'activate'} onClick={activate}>{ui('启用', 'Activate')}</Button>}
    {error && <span className="strategy-error" role="alert">{error}</span>}
  </>;
  // Signals lead; the definition uses the shared inspector column or sheet.
  return <div className="strategy-page strategy-detail" data-depth-strategy={detail.slug} data-draft={draft || undefined}>
    <PageHeader title={detail.name} actions={actions}
      tabs={draft ? undefined : { label: ui('信号筛选', 'Signal filter'), value: filter, onChange: changeFilter, items: FILTERS.map(value => ({ value, label: filterLabel(value) })) }} />
    <div className="strategy-body">
      {!draft && <div className="strategy-main">
        <Tiles detail={detail} />
        <Signals signals={detail.signals} filter={filter} />
        <div className="strategy-notes">
          <p>{ui('非投资建议', 'Not investment advice')}</p>
          <p>{ui('行情延迟 15 分钟', 'Quotes delayed 15 minutes')}</p>
        </div>
      </div>}
      <Inspector label={ui('策略定义', 'Definition')} className="strategy-inspector" sections={[
        ...(hasLicenseNotice(detail.source) ? [{ id: 'license', title: ui('许可', 'License'), defaultOpen: true, content: <LicenseNotice source={detail.source} /> }] : []),
        { id: 'rules', title: ui('规则', 'Rules'), defaultOpen: draft, content: <Rules detail={detail} /> },
      ]} />
    </div>
  </div>;
}
