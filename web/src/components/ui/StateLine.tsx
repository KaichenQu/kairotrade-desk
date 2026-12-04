import { useEffect, useRef, useState } from 'react';

export function StateLine({ kind, children, action, routeLoading }: { kind: 'empty' | 'loading' | 'error'; children: string; action?: { label: string; onClick(): void }; routeLoading?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [ready, setReady] = useState(false);
  useEffect(() => {
    setReady(false);
    if (kind !== 'loading' || !ref.current) return;
    // Legacy reduced-motion rules disable all animations, including the CSS delay.
    const delay = parseFloat(getComputedStyle(ref.current).getPropertyValue('--dur-loading-delay'));
    const timer = window.setTimeout(() => setReady(true), delay);
    return () => window.clearTimeout(timer);
  }, [kind]);
  return <div ref={ref} className={`ui-state-line ui-state-${kind}`} data-ready={ready || undefined} data-route-loading={routeLoading} role={kind === 'error' ? 'alert' : 'status'}>
    <span>{children}</span>{action && <button type="button" onClick={action.onClick}>{action.label}</button>}
  </div>;
}
export default StateLine;
