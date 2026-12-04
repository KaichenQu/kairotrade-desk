import { useCallback, useMemo, useSyncExternalStore } from 'react';

// A wide, short window (a half-screen laptop, browser zoom): the shell keeps its rail and the desk moves its tool row under
// the plot. CSS cannot read this constant, so workspace.css, tokens.css and chart-studio.css repeat it verbatim
// (tests/unit/css-tokens.test.js holds them equal).
export const SHORT_WINDOW = "(min-width: 681px) and (max-height: 660px)";

// The desk's column layout, from 1180px; chart-studio.css repeats it.
export const WIDE = "(min-width: 1180px)";
// The desk's phone rules: a phone, or one segment of a book-folded screen up to 1040px wide. chart-studio.css repeats it
// verbatim (tests/unit/css-tokens.test.js holds them equal).
export const PHONE_DESK = "(max-width: 680px), (horizontal-viewport-segments: 2) and (max-width: 1040px)";

export function useMediaQuery(query: string) {
  const media = useMemo(() => window.matchMedia(query), [query]);
  const subscribe = useCallback((notify: () => void) => {
    media.addEventListener('change', notify);
    return () => media.removeEventListener('change', notify);
  }, [media]);
  return useSyncExternalStore(subscribe, () => media.matches);
}
