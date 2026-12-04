import { useLayoutEffect, useRef, type ReactNode } from 'react';

// The docked composer's container on /research (the composer is the caller's): a glass capsule that sticks to the bottom
// of the content column, above the tab bar below 1024. Place it last in the column so the thread scrolls under it. It
// writes its height plus its 16 px gap to --dock-clearance on #workspace-content, which keeps focus targets above it.
export function ComposerDock({ children, visible = true }: { children: ReactNode; visible?: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const dock = ref.current, content = document.getElementById('workspace-content');
    if (!dock || !content) return;
    const write = () => content.style.setProperty('--dock-clearance', `${dock.getBoundingClientRect().height + parseFloat(getComputedStyle(dock).getPropertyValue('--space-4'))}px`);
    const observer = new ResizeObserver(write);
    observer.observe(dock);
    return () => { observer.disconnect(); content.style.removeProperty('--dock-clearance'); };
  }, [visible]);
  if (!visible) return null;
  return <div ref={ref} className="ui-composer-dock material-float" data-overlay-ok>{children}</div>;
}
export default ComposerDock;
