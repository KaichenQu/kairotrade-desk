import { NavLink } from 'react-router-dom';
import { useTabPill } from './useTabPill';
import { Segmented } from './Segmented';
import { useMoreEnd } from '../../lib/moreEnd';

export type TabsProps = Omit<Parameters<typeof Segmented>[0], 'variant'>;

// Page-level views as underline tabs: Segmented's markup and keys (role="group", aria-pressed, roving tabindex), on one
// line that scrolls sideways when it does not fit and fades its far edge while more lies past it.
export function Tabs(props: TabsProps) {
  const more = useMoreEnd<HTMLDivElement>();
  return <div ref={more} className="ui-tabs" data-clip-ok="x"><Segmented {...props} variant="tabs" /></div>;
}

// The same tabs when each view is its own route: a labelled nav of links, aria-current="page" on the current one.
export function TabLinks({ label, items }: { label: string; items: { to: string; label: string }[] }) {
  const more = useMoreEnd<HTMLElement>();
  const pill = useTabPill();
  return <nav ref={more} className="ui-tabs" data-clip-ok="x" aria-label={label}>
    <div ref={pill} className="ui-segmented" data-variant="tabs">
      {items.map(item => <NavLink key={item.to} to={item.to} end>{item.label}</NavLink>)}
    </div>
  </nav>;
}
export default Tabs;
