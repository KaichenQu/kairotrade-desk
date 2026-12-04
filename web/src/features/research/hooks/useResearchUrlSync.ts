import { useEffect, useRef } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import type { ResearchView, SavedResearch } from '../../../lib/research';
import type { ActiveResearch } from '../../../lib/researchRun';

interface Options {
  view: ResearchView;
  searchParams: URLSearchParams;
  active: ActiveResearch | null;
  running: boolean;
  history: SavedResearch[];
  showSaved: (saved: SavedResearch) => void;
  resetResearch: () => void;
}

// `/research?r=<id>` mirrors the shown saved result.
export function useResearchUrlSync({ view, searchParams, active, running, history, showSaved, resetResearch }: Options) {
  const navigate = useNavigate();
  const { pathname } = useLocation();

  // A run that finishes while this page is open (or after the user comes back) writes its saved id into the URL.
  const seenSaved = useRef(active?.savedId);
  useEffect(() => {
    if (!active?.savedId || active.savedId === seenSaved.current) return;
    seenSaved.current = active.savedId;
    // Both paths: while a route transition is pending they differ, and writing from here would supersede that
    // navigation, losing the 市场 page's route state on the way in and pulling the user back on the way out.
    if (pathname === '/research' && window.location.pathname === '/research') goToResult(active.savedId);
  }, [active?.savedId]);

  // Writes push an entry, keep params the workspace does not own,
  // and drop the consumed draft params (question, agent, symbol) so the restore effect cannot re-apply them.
  const resultInUrl = useRef('');
  function goToResult(id: string) {
    const onResearch = window.location.pathname === '/research';
    const next = new URLSearchParams(onResearch ? window.location.search : undefined);
    if ((next.get('r') || '') === id) return;
    resultInUrl.current = id;
    ['question', 'agent', 'symbol'].forEach(name => next.delete(name));
    if (id) next.set('r', id); else next.delete('r');
    navigate(`/research${next.size ? `?${next}` : ''}`);
  }
  useEffect(() => {
    // Leaving the page keeps the shown result in state; coming back without `r` must not clear it.
    if (view !== 'research') { resultInUrl.current = ''; return; }
    const id = searchParams.get('r') || '';
    const previous = resultInUrl.current;
    resultInUrl.current = id;
    if (id === previous) return;
    if (!id) {
      if (!running && active?.savedId === previous) resetResearch();
      return;
    }
    const saved = history.find(item => item.id === id);
    if (saved) { if (!running && active?.savedId !== id) showSaved(saved); return; }
    const next = new URLSearchParams(searchParams);
    next.delete('r');
    navigate(`/research${next.size ? `?${next}` : ''}`, { replace: true });
  }, [searchParams, view]);

  return { goToResult };
}
