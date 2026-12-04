import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { useTabPill } from './useTabPill';

// `toggle` switches a mode in place; `tabs` (underline) switches a page-level view. Same markup and keys.
// `panel` names the element each item controls: the group becomes a tablist (role="tab", aria-selected, aria-controls,
// id `${panel(value)}-tab` for the panel's aria-labelledby) for views that swap a tabpanel in place.
export function Segmented({ label, items, value, onChange, size = 'md', variant = 'toggle', panel }: { label: string; items: { value: string; label: ReactNode; icon?: ReactNode }[]; value: string; onChange(value: string): void; size?: 'sm' | 'md'; variant?: 'toggle' | 'tabs'; panel?: (value: string) => string }) {
  const ref = useTabPill();
  const previous = useRef(value);
  useLayoutEffect(() => {
    const from = items.findIndex(item => item.value === previous.current);
    const to = items.findIndex(item => item.value === value);
    previous.current = value;
    if (!panel || from === to || from < 0 || to < 0) return;
    const content = document.getElementById(panel(value));
    if (!content?.animate || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const style = getComputedStyle(content);
    const time = /^(\d*\.?\d+)(ms|s)$/.exec(style.getPropertyValue('--mk-dur-3').trim());
    const easing = style.getPropertyValue('--mk-ease-out').trim();
    if (!time || !easing) return;
    const duration = Number(time[1]) * (time[2] === 's' ? 1000 : 1);
    if (!Number.isFinite(duration) || duration <= 0) return;
    try {
      const animation = content.animate([
        { opacity: 0, translate: `${to > from ? 12 : -12}px 0` },
        { opacity: 1, translate: '0 0' },
      ], { duration, easing });
      return () => animation.cancel();
    } catch (error) {
      // WAAPI rejects an invalid easing with TypeError. The panel is already selected.
      if (!(error instanceof TypeError)) throw error;
    }
  }, [value]);
  return <div ref={ref} className="ui-segmented" data-size={size} data-variant={variant} role={panel ? 'tablist' : 'group'} aria-label={label}>
    {items.map((item, index) => <button key={item.value} type="button"
      {...panel ? { role: 'tab', id: `${panel(item.value)}-tab`, 'aria-selected': item.value === value, 'aria-controls': panel(item.value) } : { 'aria-pressed': item.value === value }}
      tabIndex={item.value === value || (!items.some(option => option.value === value) && index === 0) ? 0 : -1}
      onClick={() => onChange(item.value)}
      onKeyDown={event => {
        if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
        event.preventDefault();
        const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 : (index + (event.key === 'ArrowRight' ? 1 : -1) + items.length) % items.length;
        onChange(items[next].value);
        ref.current?.querySelectorAll('button')[next]?.focus();
      }}>{item.icon}{item.label}</button>)}
  </div>;
}
export default Segmented;
