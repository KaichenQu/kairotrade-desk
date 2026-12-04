import { researchMarkdownWithoutSources } from '../lib/researchMarkdown';
import { requireAccount, useAccountAccess } from "../lib/accountAccess";
import ResearchComposer from '../features/research/components/ResearchComposer';
import ResearchConversation from '../features/research/components/ResearchConversation';
import ResearchHome from '../features/research/components/ResearchHome';
import type { MarketBlocks } from '../features/markets/MarketHome';
import HistoryDialog from '../features/research/components/HistoryDialog';
import ConnectionsView from '../features/research/components/ConnectionsView';
import WorkspaceActions from '../features/research/components/WorkspaceActions';
import RecentList, { savedResearchItems } from '../features/research/components/RecentList';
import { useEffect, useState } from 'react';
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import type { ResearchView, SavedResearch } from '../lib/research';
import { setActiveResearch, startResearchRun, stopResearch, useResearchRun } from '../lib/researchRun';
import '../styles/research.css';
import { getLang, ui } from '../i18n';
import { useResearchInterests } from '../lib/researchInterests';
import { SYMBOL_PATTERN } from '../lib/questionSymbols';
import { useResearchProvider } from '../lib/localModel';
import { useCredits } from '../contexts/CreditsContext';
import ConfirmDialog from './ConfirmDialog';
import type { ChartContext } from '../lib/chartContext';
import { coarsePointer } from '../features/research/pointer';
import { researchConfigState } from '../features/research/configState';
import { useResearchCapabilities } from '../features/research/hooks/useResearchCapabilities';
import { useResearchComposer } from '../features/research/hooks/useResearchComposer';
import { useResearchUrlSync } from '../features/research/hooks/useResearchUrlSync';
import StateLine from './ui/StateLine';
import { OverlayPresence } from './ui/OverlayPresence';

// `market` renders the research home inside the 市场 page (`/`); runs started there continue on /research.
export default function ResearchWorkspace({ view = 'research', market }: { view?: ResearchView; market?: MarketBlocks }) {
  const { triggerOutOfCredits } = useCredits();
  const { active, history, storageFailed } = useResearchRun();
  const { favorites: allFavorites } = useResearchInterests();

  const locale = getLang() === 'zh' ? 'zh-CN' : 'en-US';
  const { authenticated, preview } = useAccountAccess();
  const canResearch = authenticated || preview;
  const researchProvider = useResearchProvider();
  const navigate = useNavigate();
  const { pathname, state: routeState } = useLocation();
  const [searchParams] = useSearchParams();
  // On the 市场 page the form stays put (symbol errors and drafts); only a started run leaves for /research.
  function changeView(next: ResearchView) {
    if (market) return;
    if (pathname !== `/${next}`) navigate(`/${next}`);
  }
  const composerState = useResearchComposer({ view, searchParams, history, favorites: allFavorites });
  const {
    question, setQuestion, symbol, setSymbol, setSymbolError,
    setChartContext, inputRef, contextFor, queueFocus, changeSymbol,
  } = composerState;
  const [historyOpen, setHistoryOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState('');
  const running = active?.status === 'running';
  const { capabilities, capabilityError, checking, checkConnections, ...capabilityState } = useResearchCapabilities(canResearch, researchProvider);
  const { goToResult } = useResearchUrlSync({ view, searchParams, active, running, history, showSaved, resetResearch });

  // Owner change: one effect resets every part in this order. The run itself (and its history) is reset by lib/researchRun on the same event.
  useEffect(() => {
    const refresh = () => {
      capabilityState.reset();
      composerState.reset();
      setHistoryOpen(false);
      const params = new URLSearchParams(window.location.search);
      if (params.has('r')) { params.delete('r'); navigate(`${window.location.pathname}${params.size ? `?${params}` : ''}`, { replace: true }); }
      void checkConnections();
    };
    window.addEventListener('kairo-private-owner-change', refresh);
    return () => window.removeEventListener('kairo-private-owner-change', refresh);
  }, []);

  async function startResearch(prompt = question, explicitSymbol?: string) {
    const trimmed = prompt.trim();
    if (!trimmed || trimmed.length > 2000 || running || config.sendBlocked) return;
    let chosenSymbol = (explicitSymbol === undefined ? symbol : explicitSymbol).trim().toUpperCase();
    if (explicitSymbol === undefined && prompt === question) {
      const resolved = composerState.symbolFromQuestion(trimmed, chosenSymbol);
      if (resolved === null) return;
      chosenSymbol = resolved;
    }
    const symbolProblem = chosenSymbol
      ? SYMBOL_PATTERN.test(chosenSymbol) ? '' : ui('请输入有效股票代码，例如 NVDA 或 NASDAQ:AAPL。', 'Enter a valid symbol, for example NVDA or NASDAQ:AAPL.')
      : '';
    if (symbolProblem) {
      setQuestion(trimmed);
      setSymbol(chosenSymbol);
      setSymbolError(symbolProblem);
      changeView('research');
      queueFocus('symbol');
      return;
    }
    if (!authenticated && !preview) {
      // Keep the draft across the sign-in redirect: the return URL restores it through the searchParams effect.
      const draft = new URLSearchParams(pathname === '/research' ? searchParams : undefined);
      draft.set('question', trimmed);
      draft.delete('agent');
      if (chosenSymbol) draft.set('symbol', chosenSymbol); else draft.delete('symbol');
      draft.delete('r');
      requireAccount(false, `/research?${draft}`);
      return;
    }
    // The asked question lives in the result heading; the composer is for the next one.
    setQuestion('');
    setHistoryOpen(false);
    setCopyError('');
    if (market) navigate('/research', { state: { follow: { symbol: chosenSymbol } } });
    else changeView('research');
    if (chosenSymbol) setSymbol(chosenSymbol);
    const context = contextFor(chosenSymbol);
    // The run lives in lib/researchRun, so it keeps going when the user opens another page.
    void startResearchRun(
      {
        question: trimmed,
        ...(researchProvider !== 'server' ? { provider: researchProvider } : {}),
        // With the field empty the server reads the market and these saved symbols instead of one quote.
        ...(chosenSymbol ? { symbol: chosenSymbol } : allFavorites.length ? { watchlist: allFavorites.slice(0, 12) } : {}),
        ...(context ? { chartContext: context } : {}),
      },
      (error) => triggerOutOfCredits(error.balance, error.need, error.balanceUnits, error.needUnits),
    );
  }

  function showSaved(saved: SavedResearch) {
    setActiveResearch({
      question: saved.question,
      answer: saved.answer,
      sources: saved.sources,
      chart: saved.chart,
      phases: [],
      warnings: [],
      status: 'complete',
      savedId: saved.id,
    });
    composerState.load(saved);
    setHistoryOpen(false);
  }
  function openSaved(saved: SavedResearch) {
    if (running) return;
    showSaved(saved);
    goToResult(saved.id);
  }

  function resetResearch() {
    setActiveResearch(null);
    composerState.clear();
    setHistoryOpen(false);
  }
  function newResearch() {
    stopResearch();
    resetResearch();
    setChartContext(null);
    goToResult('');
    changeView('research');
    if (!coarsePointer()) requestAnimationFrame(() => inputRef.current?.focus());
  }

  // Starting over would abort a running answer or drop one that was never saved to recent research.
  const [confirmNew, setConfirmNew] = useState(false);
  function requestNewResearch() {
    if (running || (active?.answer && !history.some(item => item.answer === active.answer))) setConfirmNew(true);
    else newResearch();
  }
  useEffect(() => {
    window.addEventListener('kairo:new-research', requestNewResearch);
    return () => window.removeEventListener('kairo:new-research', requestNewResearch);
  });
  // The sidebar button on another page navigates here with route state: the event has no listener until this page mounts.
  const newResearchFromRoute = (routeState as { newResearch?: boolean } | null)?.newResearch;
  useEffect(() => {
    if (view !== 'research' || !newResearchFromRoute) return;
    navigate('/research', { replace: true, state: null });
    requestNewResearch();
  }, [newResearchFromRoute, view]);

  // The desk's "Ask about this chart" navigates here with the context in route state; clearing it keeps a reload from re-attaching.
  const contextFromRoute = (routeState as { chartContext?: ChartContext; symbol?: string } | null)?.chartContext;
  useEffect(() => {
    if (view !== 'research' || !contextFromRoute) return;
    const routeSymbol = (routeState as { symbol?: string }).symbol?.trim().toUpperCase() || '';
    setChartContext(contextFromRoute);
    if (SYMBOL_PATTERN.test(routeSymbol)) changeSymbol(routeSymbol);
    navigate('/research', { replace: true, state: null });
  }, [contextFromRoute, view]);

  // The follow-up form keeps the symbol from a run started on the market page.
  const followFromRoute = (routeState as { follow?: { symbol: string } } | null)?.follow;
  useEffect(() => {
    if (view !== 'research' || market || !followFromRoute) return;
    const search = new URLSearchParams(window.location.search);
    if (active?.savedId) search.set('r', active.savedId);
    navigate({ pathname: '/research', search: `${search}` }, { replace: true, state: null });
    setSymbol(followFromRoute.symbol);
  }, [followFromRoute, view]);

  async function copyAnswer() {
    if (!active?.answer) return;
    try {
      await navigator.clipboard.writeText(researchMarkdownWithoutSources(active.answer));
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      setCopyError(ui('复制失败，请选择正文后手动复制。', 'Copy failed. Select the answer and copy it manually.'));
    }
  }

  const workspaceActions = (
    <WorkspaceActions historyOpen={historyOpen} historyCount={history.length} onToggleHistory={() => setHistoryOpen((value) => !value)} onNewResearch={requestNewResearch} />
  );
  const config = researchConfigState({ canResearch, researchProvider, checking, capabilityError, capabilities });
  const runningWhy = running ? { title: ui('研究进行中', 'Research in progress'), 'aria-describedby': 'rw-running-reason' } : {};

  const composer = (
    <ResearchComposer
      home={view === 'research' && (!!market || !active)} compact={!!market}
      form={composerState} hasResult={!market && !!active} running={running}
      canResearch={canResearch} researchProvider={researchProvider}
      capabilities={capabilities} capabilityError={capabilityError}
      config={config} onStart={() => void startResearch()}
    />
  );
  const home = (
    <ResearchHome
      composer={composer} market={market} current={market && active ? { running } : undefined}
      favorites={allFavorites} draftReady={Boolean(question.trim())}
      history={history} locale={locale} running={running} runningWhy={runningWhy}
      onOpenSaved={openSaved} onOpenHistory={() => setHistoryOpen(true)}
    />
  );

  return (
    <main className={`research-workspace rw-view-${view}${market ? ' rw-on-markets' : ''}`}>
      <OverlayPresence>{confirmNew && (
        <ConfirmDialog
          title={ui('开始新研究', 'Start new research')}
          body={running
            ? ui('开始新研究会中止当前研究并清空内容', 'A new research run stops the current one and clears its content')
            : ui('结果未保存到最近研究，开始新研究后清除', 'This result is not in recent research; a new run clears it')}
          cancelLabel={ui('继续查看', 'Keep viewing')}
          confirmLabel={ui('开始新研究', 'Start new research')}
          onCancel={() => setConfirmNew(false)}
          onConfirm={() => { setConfirmNew(false); newResearch(); }}
        />
      )}</OverlayPresence>

      <OverlayPresence>{historyOpen && (
        <HistoryDialog open history={history} locale={locale} running={running} runningWhy={runningWhy}
          onOpen={openSaved} onClose={() => setHistoryOpen(false)} />
      )}</OverlayPresence>

      {view === 'research' && market && home}
      {view === 'research' && !market && (
        <div className={`rw-research-body${active ? ' has-result' : ''}`}>
          {!active ? home : (
            <ResearchConversation
              active={active} running={running} copied={copied} onCopy={() => void copyAnswer()}
              onRerun={() => void startResearch(active.question)} composer={composer}
              toolbar={<div className="rw-topline">
                {running && <StateLine kind="loading">{ui('研究进行中', 'Research in progress')}</StateLine>}
                {workspaceActions}
              </div>}
              recent={history.length > 0 && <aside className="rw-thread-recent" aria-labelledby="rw-thread-recent-title">
                <h2 id="rw-thread-recent-title">{ui('最近研究', 'Recent research')}</h2>
                <RecentList items={savedResearchItems(history, locale, openSaved)} disabled={running} disabledWhy={runningWhy} currentId={active.savedId} />
              </aside>}
            />
          )}
        </div>
      )}

      {view === 'connections' && (
        <ConnectionsView capabilities={capabilities} capabilityError={capabilityError} checking={checking}
          canResearch={canResearch} locale={locale} checkConnections={checkConnections} />
      )}
      {(copyError || storageFailed) && (
        <StateLine kind="error">{copyError || ui('存储不可用，记录仅保留到关闭页面', 'Storage unavailable; records last until the page closes')}</StateLine>
      )}
      {running && <span id="rw-running-reason" hidden>{ui('研究进行中', 'Research in progress')}</span>}
      <span className="ui-visually-hidden" role="status" aria-live="polite">
        {running ? ui('研究正在运行', 'Research is running') : active?.status === 'complete' ? ui('研究已完成', 'Research complete') : ''}
      </span>
    </main>
  );
}
