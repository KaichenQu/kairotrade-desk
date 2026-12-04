import type { ReactNode } from 'react';
import { TabLinks } from '../../components/ui/Tabs';
import { ui } from '../../i18n';
import '../../styles/strategies.css';

// The route views of /strategies, for PageHeader's tabs slot. The Scan tab is named "Scan" so the library's row link
// stays the one link named 中短线 Scan; `end` sits at the tabs' right end (the Scan legend).
export function StrategyTabs({ end }: { end?: ReactNode }) {
  return <>
    <TabLinks label={ui('策略视图', 'Strategy views')} items={[{ to: '/strategies', label: ui('策略库', 'Library') }, { to: '/strategies/scan', label: ui('Scan', 'Scan') }]} />
    {end}
  </>;
}

export default StrategyTabs;
