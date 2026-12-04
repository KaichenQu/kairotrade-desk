import { getLang } from '../../i18n';
import { useEffect, useRef, useState } from 'react';
import { fetchScan, type ScanRun } from '../../lib/scan';
import { unchanged, useRefreshTick } from './useStrategies';

export type ScanState =
  | { kind: 'loading' }
  | { kind: 'unavailable' }
  | { kind: 'error' }
  | { kind: 'ready'; run: ScanRun };

// Loads one run (latest when `date` is null) while `enabled`; a guest never fetches. A refresh tick refetches the
// same date in the background (an intraday run can be replaced by its final run): no loading state, and a failure keeps what is shown.
export function useScan(date: string | null, enabled: boolean) {
  const [state, setState] = useState<ScanState>({ kind: 'loading' });
  const [attempt, setAttempt] = useState(0);
  const tick = useRefreshTick(enabled);
  const lang = getLang();
  const shown = useRef(state);
  shown.current = state;
  const answered = useRef<{ date: string | null; attempt: number; lang: typeof lang } | null>(null);
  useEffect(() => {
    // Signing out and back in (maybe as someone else) must load with a loading state, not refresh the old answer.
    if (!enabled) { answered.current = null; return; }
    const last = answered.current;
    answered.current = { date, attempt, lang };
    const current = shown.current;
    const sameAttempt = last?.attempt === attempt && last.lang === lang;
    // The page swaps an unlisted ?date for the served one; that run is already here. A retry always refetches.
    if (date && sameAttempt && last?.date !== date && current.kind === 'ready' && current.run.date === date) return;
    const background = sameAttempt && last?.date === date && current.kind !== 'loading';
    const controller = new AbortController();
    if (!background) setState({ kind: 'loading' });
    fetchScan(date, controller.signal).then(
      result => {
        if (controller.signal.aborted) return;
        const next: ScanState = result.status === 'unavailable' ? { kind: 'unavailable' } : { kind: 'ready', run: result };
        setState(shownState => background && unchanged(shownState, next) ? shownState : next);
      },
      () => { if (!controller.signal.aborted && !background) setState({ kind: 'error' }); },
    );
    return () => controller.abort();
  }, [date, enabled, attempt, tick, lang]);
  return { state, retry: () => setAttempt(n => n + 1) };
}
