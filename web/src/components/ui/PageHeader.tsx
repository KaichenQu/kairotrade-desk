import { isValidElement, useLayoutEffect, useRef, type ReactNode } from 'react';
import { useLocation } from 'react-router-dom';
import { routeFor } from '../../routes';
import { Tabs, type TabsProps } from './Tabs';

// The page's large title on the canvas, its actions on the title row, its views as underline tabs right under it.
// `primary` is the page's one main action (one button or link): the right end of the title row from 600, under the title below.
export function PageHeader({ title, actions, primary, tabs, meta, hidden }: { title?: string; actions?: ReactNode; primary?: ReactNode; tabs?: TabsProps | ReactNode; meta?: ReactNode; hidden?: boolean }) {
  const { pathname } = useLocation();
  const heading = title || routeFor(pathname)?.title();
  const h1 = useRef<HTMLHeadingElement>(null);
  // While this h1 is in view under the top bar, `data-page-title-shown` on the scroller fades the top bar's own title
  // out (workspace.css), so the name is printed once; it comes back once the h1 scrolls under the bar.
  useLayoutEffect(() => {
    const content = h1.current?.closest<HTMLElement>('#workspace-content');
    if (hidden || !h1.current || !content) return;
    content.setAttribute('data-page-title-shown', '');
    const bar = parseFloat(getComputedStyle(content).getPropertyValue('--header-h')) || 0;
    const observer = new IntersectionObserver(([entry]) => content.toggleAttribute('data-page-title-shown', entry.isIntersecting), { root: content, rootMargin: `-${bar}px 0px 0px 0px` });
    observer.observe(h1.current);
    return () => { observer.disconnect(); content.removeAttribute('data-page-title-shown'); };
  }, [hidden]);
  return <header className={hidden ? 'ui-visually-hidden' : 'ui-page-header'}>
    <h1 ref={h1}>{heading}</h1>
    {!hidden && actions && <div className="ui-page-actions">{actions}</div>}
    {!hidden && primary && <div className="ui-page-primary">{primary}</div>}
    {!hidden && tabs && <div className="ui-page-tabs">{isTabs(tabs) ? <Tabs {...tabs} /> : tabs}</div>}
    {!hidden && meta && <div className="ui-page-meta">{meta}</div>}
  </header>;
}
const isTabs = (tabs: TabsProps | ReactNode): tabs is TabsProps => typeof tabs === 'object' && tabs !== null && !isValidElement(tabs) && 'items' in tabs;
export default PageHeader;
