import { useCallback, useRef } from 'react';

// Callback ref for a sideways scroll box: data-more-end is set while content lies past its right edge, and the rule in
// ui.css fades that edge. Updates on scroll and when the box or its children resize.
export function useMoreEnd<T extends HTMLElement>() {
  const detach = useRef<() => void>();
  return useCallback((node: T | null) => {
    detach.current?.();
    detach.current = undefined;
    if (!node) return;
    // One pixel of slack: a zoomed page can stop scrollLeft a fraction short of the end.
    const update = () => node.toggleAttribute('data-more-end', node.scrollLeft + node.clientWidth < node.scrollWidth - 1);
    // No measuring here: reading the box during React's commit forces a layout that pushed the desk's mount effects (its
    // first /api/bars request) one frame later. The observer's first callback, after layout and before paint, sets it.
    const observer = new ResizeObserver(update);
    observer.observe(node);
    for (const child of node.children) observer.observe(child);
    node.addEventListener('scroll', update, { passive: true });
    detach.current = () => { observer.disconnect(); node.removeEventListener('scroll', update); };
  }, []);
}
