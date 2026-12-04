import { useEffect, useRef, useState } from 'react';
import type { Fetched } from '../../lib/strategies';
import { useVisibleInterval } from '../../lib/useVisibleInterval';

export type LoadState<T> = { kind: 'loading' } | { kind: 'error' } | Fetched<T>;

// The server publishes a few times a day; once a minute while visible is enough.
export const REFRESH_MS = 60_000;

// Counts up when the tab becomes visible again and once a minute while it stays visible; a hidden tab never refetches.
export function useRefreshTick(enabled: boolean) {
  const [tick, setTick] = useState(0);
  useVisibleInterval(() => { if (enabled) setTick(n => n + 1); }, REFRESH_MS);
  useEffect(() => {
    if (!enabled) return;
    const visible = () => { if (!document.hidden) setTick(n => n + 1); };
    document.addEventListener('visibilitychange', visible);
    return () => document.removeEventListener('visibilitychange', visible);
  }, [enabled]);
  return tick;
}

// A background refresh keeps the shown object when the answer is the same, so nothing re-renders.
export const unchanged = (shown: unknown, next: unknown) => JSON.stringify(shown) === JSON.stringify(next);

// Loads `load(signal)` while `enabled`, again when `key` changes or `retry` is called; a guest never fetches.
// A refresh tick refetches in the background: no loading state, and a failure keeps what is shown.
export function useLoaded<T>(load: (signal: AbortSignal) => Promise<Fetched<T>>, key: string, enabled: boolean) {
  const [state, setState] = useState<LoadState<T>>({ kind: 'loading' });
  const [attempt, setAttempt] = useState(0);
  const tick = useRefreshTick(enabled);
  const shown = useRef(state);
  shown.current = state;
  const answered = useRef('');
  useEffect(() => {
    // Signing out and back in (maybe as someone else) must load with a loading state, not refresh the old answer.
    if (!enabled) { answered.current = ''; return; }
    const request = `${attempt}\0${key}`;
    const background = answered.current === request && shown.current.kind !== 'loading';
    answered.current = request;
    const controller = new AbortController();
    if (!background) setState({ kind: 'loading' });
    load(controller.signal).then(
      result => { if (!controller.signal.aborted) setState(current => background && unchanged(current, result) ? current : result); },
      () => { if (!controller.signal.aborted && !background) setState({ kind: 'error' }); },
    );
    return () => controller.abort();
  }, [key, enabled, attempt, tick]);
  return { state, retry: () => setAttempt(n => n + 1) };
}
