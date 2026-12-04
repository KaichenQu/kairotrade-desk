import { useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ui } from '../../i18n';
import PageHeader from '../../components/ui/PageHeader';
import Section from '../../components/ui/Section';
import StateLine from '../../components/ui/StateLine';
import StrategySignIn from './StrategySignIn';
import { Button } from '../../components/ui/button';
import { useAccountAccess } from '../../lib/accountAccess';
import { useMoreEnd } from '../../lib/moreEnd';
import { DASH, fetchStrategies, newYorkTime, unavailableLine, type Strategy } from '../../lib/strategies';
import { ImportDialog } from './ImportDialog';
import { StrategyTabs } from './StrategyTabs';
import { useLoaded } from './useStrategies';
import '../../styles/strategies.css';

export function VisibilityBadge({ visibility }: { visibility: Strategy['visibility'] }) {
  return <span className="ui-badge">{visibility === 'public' ? ui('公开', 'Public') : ui('私密', 'Private')}</span>;
}

export function DraftBadge({ status }: { status: Strategy['status'] }) {
  return status === 'draft' ? <span className="ui-badge" data-tone="warn">{ui('草稿', 'Draft')}</span> : null;
}

// The count is unknown when the API leaves it out.
export const openCountText = (count: number | null | undefined) => (count == null ? DASH : String(count));

// One hairline row: name and badges, then timeframe as a quiet line; the open count is the heavy number.
function Row({ to, name, timeframe, open, lastBar, badges, slug }: { to: string; name: string; timeframe: string; open: string; lastBar: string; badges?: ReactNode; slug?: string }) {
  return <tr className="strategy-row" data-depth-strategy={slug}>
    <td data-col="name"><span className="strategy-name"><Link to={to}>{name}</Link>{badges}</span></td>
    <td data-col="timeframe">{timeframe}</td>
    <td data-col="open" data-numeric>{open}</td>
    <td data-col="bar" data-numeric>{lastBar}</td>
  </tr>;
}

export default function StrategyLibraryPage({ authenticated, onSignIn }: { authenticated: boolean; onSignIn: () => void }) {
  const access = useAccountAccess();
  const enabled = authenticated && access.authenticated;
  const { state, retry } = useLoaded(fetchStrategies, 'list', enabled);
  const [importing, setImporting] = useState(false);
  const opener = useRef<HTMLElement | null>(null);
  const moreEnd = useMoreEnd<HTMLDivElement>();
  const closeImport = () => { setImporting(false); opener.current?.focus(); };

  if (!enabled || state.kind === 'signedOut') return <div className="strategy-page ui-page-list" data-depth-strategy-fallback="signedOut">
    <PageHeader tabs={<StrategyTabs />} />
    <StrategySignIn message={ui('登录后查看策略', 'Sign in to see the strategies')} onSignIn={onSignIn} />
  </div>;

  const list = state.kind === 'ready' ? state.data : null;
  return <div className="strategy-page ui-page-list" data-depth-strategy-fallback={state.kind === 'ready' ? undefined : state.kind}>
    <PageHeader primary={list?.canImport && <Button type="button" onClick={event => { opener.current = event.currentTarget; setImporting(true); }}>{ui('导入策略', 'Import strategy')}</Button>} tabs={<StrategyTabs />} />
    <nav className="strategy-leads" data-mk="spotlight" aria-label={ui('策略', 'Strategies')}>
      <Link to="/strategies/scan" className="strategy-lead" data-mk="tilt hover" data-mk-max="4" data-mk-spot="">
        <strong>{ui('中短线 Scan', 'Swing scan')}</strong><span>{ui('日线', 'Daily')}</span>
      </Link>
      {list?.strategies.slice(0, 2).map(strategy => <Link key={strategy.slug} to={`/strategies/${encodeURIComponent(strategy.slug)}`}
        className="strategy-lead" data-depth-strategy={strategy.slug} data-mk="tilt hover" data-mk-max="4" data-mk-spot="">
        <strong>{strategy.name}</strong><span>{strategy.timeframe}</span>
      </Link>)}
    </nav>
    <div aria-busy={state.kind === 'loading' || undefined}>
      <Section variant="region">
        <div ref={moreEnd} className="strategy-scroll" role="region" aria-label={ui('策略列表', 'Strategy list')} tabIndex={0} data-clip-ok="x">
          <table className="ui-table strategy-table strategy-list">
            <thead><tr>
              <th data-col="name">{ui('名称', 'Name')}</th>
              <th data-col="timeframe">{ui('周期', 'Timeframe')}</th>
              <th data-col="open" data-numeric>{ui('持仓', 'Open')}</th>
              <th data-col="bar" data-numeric>{ui('最近 K 线', 'Last bar')} <span className="strategy-unit">ET</span></th>
            </tr></thead>
            <tbody>
              <Row to="/strategies/scan" name={ui('中短线 Scan', 'Swing scan')} timeframe={ui('日线', 'Daily')} open={DASH} lastBar={DASH} />
              {list?.strategies.map(strategy => <Row key={strategy.slug} slug={strategy.slug} to={`/strategies/${encodeURIComponent(strategy.slug)}`} name={strategy.name} timeframe={strategy.timeframe}
                open={openCountText(strategy.openCount)} lastBar={newYorkTime(strategy.lastBarAt)}
                badges={<><VisibilityBadge visibility={strategy.visibility} /><DraftBadge status={strategy.status} /></>} />)}
            </tbody>
          </table>
        </div>
        {state.kind === 'loading' && <StateLine kind="loading">{ui('正在加载策略', 'Loading strategies')}</StateLine>}
        {state.kind === 'unavailable' && <StateLine kind="empty">{unavailableLine()}</StateLine>}
        {state.kind === 'error' && <StateLine kind="error" action={{ label: ui('重试', 'Retry'), onClick: retry }}>{ui('策略加载失败', 'Strategies failed to load')}</StateLine>}
      </Section>
    </div>
    {list?.canImport && <ImportDialog open={importing} onClose={closeImport} />}
  </div>;
}
