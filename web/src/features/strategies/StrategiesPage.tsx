import { useEffect, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { ui } from '../../i18n';
import PageHeader from '../../components/ui/PageHeader';
import Section from '../../components/ui/Section';
import StateLine from '../../components/ui/StateLine';
import StrategySignIn from './StrategySignIn';
import { Button } from '../../components/ui/button';
import { useAccountAccess } from '../../lib/accountAccess';
import { KEYS, readRaw, writeRaw } from '../../lib/storage';
import { accountDigits } from '../../lib/scanLadder';
import type { ScanRun } from '../../lib/scan';
import { Legend, ScanSkeleton, ScanTable } from './ScanTable';
import { StrategyTabs } from './StrategyTabs';
import { useScan } from './useScan';

const ISO_DATE = /^\d{4}-\d{2}-\d{2}$/;
const monthDay = (iso: string) => { const [, month, day] = iso.split('-'); return `${Number(month)}/${Number(day)}`; };

// `date` labels the stepper: the requested date while it loads, else the served `run.date`.
function Stepper({ run, date, onDate }: { run: ScanRun; date: string; onDate: (date: string) => void }) {
  const index = run.dates.includes(date) ? run.dates.indexOf(date) : run.dates.indexOf(run.date);
  // `dates` is newest first: the previous day is the next entry.
  const older = index >= 0 ? run.dates[index + 1] : undefined;
  const newer = index > 0 ? run.dates[index - 1] : undefined;
  return <span className="scan-step">
    <Button type="button" variant="ghost" size="icon" aria-label={ui('前一日', 'Previous day')} disabled={!older} onClick={() => older && onDate(older)}><ChevronLeft size={16} aria-hidden="true" /></Button>
    <span className="scan-step-date">{monthDay(date)}{run.date === date && <span>{run.phase === 'final' ? ui('定稿', 'Final') : ui('盘中', 'Intraday')}</span>}</span>
    <Button type="button" variant="ghost" size="icon" aria-label={ui('后一日', 'Next day')} disabled={!newer} onClick={() => newer && onDate(newer)}><ChevronRight size={16} aria-hidden="true" /></Button>
  </span>;
}

function Footer({ run }: { run: ScanRun }) {
  // The count covers every exclusion; the capped list only names examples.
  const lockedCount = run.excludedCounts?.locked ?? 0;
  const locked = run.excluded.filter(item => item.reason === 'locked').map(item => item.ticker);
  return <Section variant="region" title={ui('离场', 'Exit')}>
    <ul className="scan-rules">
      <li>{ui('到目标 1 卖一半，止损移到成本价', 'At target 1 sell half and move the stop to cost')}</li>
      <li>{ui('收盘跌破 SMA10 或到最长持有日，其余离场', 'Exit the rest on a close below SMA10 or on the last hold day')}</li>
      <li>{ui('每笔风险 ≤ 账户 1%，股数 = 账户 × 1% ÷ R，不超过账户 ÷ 入场价', 'Risk per trade ≤ 1% of the account; shares = account × 1% ÷ R, at most account ÷ entry')}</li>
    </ul>
    <div className="scan-notes">
      {lockedCount > 0 && <p className="scan-note">{ui(`已排除 ${lockedCount} 只锁价股${locked.length ? ui(`：${locked.join(ui('、', ', '))}`, `: ${locked.join(', ')}`) : ''}`, `Excluded ${lockedCount} locked-price stocks${locked.length ? `: ${locked.join(', ')}` : ''}`)}</p>}
      {run.feed === 'delayed_sip' && <p className="scan-note">{ui('行情延迟 15 分钟', 'Quotes delayed 15 minutes')}</p>}
      <p className="scan-note">{ui('非投资建议', 'Not investment advice')}</p>
    </div>
  </Section>;
}

export default function StrategiesPage({ authenticated, onSignIn }: { authenticated: boolean; onSignIn: () => void }) {
  const access = useAccountAccess();
  const [params, setParams] = useSearchParams();
  const param = params.get('date');
  // A malformed ?date never reaches the API; the effect below drops it from the URL.
  const requested = param && ISO_DATE.test(param) ? param : null;
  const { state, retry } = useScan(requested, authenticated && access.authenticated);
  // The header keeps the last run while the next date loads, so the stepper keeps its focus.
  const [run, setRun] = useState<ScanRun | null>(null);
  useEffect(() => {
    if (param && !requested) setParams(next => { next.delete('date'); return next; }, { replace: true });
  }, [param, requested, setParams]);
  // Runs only when a new state arrives, so `requested` is the date that state answered. An unlisted date is
  // answered with the nearest earlier run: the URL then names the served date.
  useEffect(() => {
    if (state.kind !== 'ready') return;
    setRun(state.run);
    if (requested && state.run.date !== requested) setParams(next => { next.set('date', state.run.date); return next; }, { replace: true });
  }, [state]);
  const [account, setAccount] = useState(() => readRaw(KEYS.scanAccount) || '');
  const changeAccount = (value: string) => {
    const digits = accountDigits(value);
    setAccount(digits);
    writeRaw(KEYS.scanAccount, digits);
  };
  // A chosen date always refetches, even when it is the date already shown.
  const stepTo = (date: string) => { setParams(next => { next.set('date', date); return next; }); retry(); };

  if (!authenticated) return <div className="scan-page ui-page-list">
    <PageHeader tabs={<StrategyTabs />} />
    <StrategySignIn message={ui('登录后查看 Scan', 'Sign in to see the scan')} onSignIn={onSignIn} />
  </div>;

  // A ready state shows its own run at once: waiting for the effect above would add the stepper one commit after the
  // table, and at phone width it wraps and pushes the rows down.
  const shownRun = state.kind === 'ready' ? state.run : run;
  const actions = <>
    {shownRun && <Stepper run={shownRun} date={state.kind === 'loading' && requested ? requested : shownRun.date} onDate={stepTo} />}
    <label className="scan-account">{ui('账户 $', 'Account $')}<input className="ui-input" inputMode="numeric" autoComplete="off" maxLength={12} value={account} onChange={event => changeAccount(event.target.value)} /></label>
  </>;
  const ready = state.kind === 'ready' ? state.run : null;
  return <div className="scan-page ui-page-list">
    <PageHeader actions={actions} tabs={<StrategyTabs end={<Legend />} />} />
    <div className="scan-list" aria-busy={state.kind === 'loading' || undefined}>
      {state.kind === 'loading' && <ScanSkeleton />}
      {state.kind === 'unavailable' && <StateLine kind="empty">{ui('Scan 暂未开放', 'The scan is not available yet')}</StateLine>}
      {state.kind === 'error' && <StateLine kind="error" action={{ label: ui('重试', 'Retry'), onClick: retry }}>{ui('Scan 加载失败', 'The scan failed to load')}</StateLine>}
      {ready && (ready.candidates.length
        ? <ScanTable rows={ready.candidates} account={Number(account) || null} commentModel={ready.commentModel} />
        : <StateLine kind="empty">{ui('当日没有候选', 'No candidates on this day')}</StateLine>)}
    </div>
    {ready && <Footer run={ready} />}
  </div>;
}
