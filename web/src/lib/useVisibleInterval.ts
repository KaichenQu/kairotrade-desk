import { useEffect, useRef } from "react";

// Runs `callback` every `ms` while the page is visible; ticks that fall in a hidden tab are skipped.
export function useVisibleInterval(callback: () => void, ms: number) {
  const latest = useRef(callback);
  latest.current = callback;
  useEffect(() => {
    const id = window.setInterval(() => {
      if (!document.hidden) latest.current();
    }, ms);
    return () => window.clearInterval(id);
  }, [ms]);
}
