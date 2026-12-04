import { useLayoutEffect, useRef } from 'react';

export function useTabPill() {
  const ref = useRef<HTMLDivElement>(null);
  // Run after every render so the marker and observed children follow selection and label changes.
  useLayoutEffect(() => {
    const group = ref.current!;
    const items = [...group.querySelectorAll<HTMLElement>(':scope > :is(button, a)')];
    const place = () => {
      const selected = items.find(item => item.matches('[aria-pressed="true"], [aria-selected="true"], [aria-current="page"]'));
      group.toggleAttribute('data-pill-ready', !!selected?.offsetWidth);
      if (!selected) return;
      const trackWidth = Math.max(group.clientWidth, ...items.map(item => item.offsetLeft + item.offsetWidth));
      group.style.setProperty('--ui-pill-track', `${trackWidth}px`);
      group.style.setProperty('--ui-pill-x', `${selected.offsetLeft}px`);
      group.style.setProperty('--ui-pill-end', `${trackWidth - selected.offsetLeft - selected.offsetWidth}px`);
    };
    place();
    const resize = new ResizeObserver(place);
    resize.observe(group);
    items.forEach(item => resize.observe(item));
    // NavLink can update from router context without rendering its parent.
    const selection = new MutationObserver(place);
    selection.observe(group, { subtree: true, attributes: true, attributeFilter: ['aria-current', 'aria-pressed', 'aria-selected'] });
    return () => {
      resize.disconnect();
      selection.disconnect();
    };
  });
  return ref;
}
