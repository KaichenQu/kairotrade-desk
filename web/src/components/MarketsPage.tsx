import { useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import ScreenerPane from './ScreenerPane';
import SectorHeatmap from './SectorHeatmap';
import { NewsFlash } from './NewsFlash';
import MarketCompare from './MarketCompare';
import { MacroDataStrip } from './OfficialMarketData';
import ResearchWorkspace from './ResearchWorkspace';
import { useMediaQuery } from '../lib/useMediaQuery';
import { ui } from '../i18n';
import { PageHeader } from './ui/PageHeader';
import { Segmented } from './ui/Segmented';
import '../styles/market-home.css';

interface MarketsPageProps {
  t: (key: string) => string;
  theme: 'light' | 'dark';
  lang: string;
}
type View = 'overview' | 'sectors' | 'screener';

export default function MarketsPage({ t, theme, lang }: MarketsPageProps) {
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = searchParams.get('tab');
  const view: View = tab === 'screener' ? 'screener' : tab === 'sectors' ? 'sectors' : 'overview';
  const compact = useMediaQuery('(max-width: 600px)');
  const [allNews, setAllNews] = useState(false);
  // The sub-view lives in ?tab= so Back returns to the previous one; the default adds no entry.
  const setView = (next: string) => {
    if (next === view) return;
    setSearchParams((current) => {
      const params = new URLSearchParams(current);
      if (next === 'overview') params.delete('tab');
      else params.set('tab', next);
      return params;
    });
  };
  const actions = <>
    <MarketCompare />
    <Segmented label={ui('市场视图', 'Market view')} variant="tabs" value={view} onChange={setView} items={[
      { value: 'overview', label: ui('概览', 'Overview') },
      { value: 'sectors', label: ui('热力图', 'Heatmap') },
      { value: 'screener', label: ui('个股筛选', 'Screener') },
    ]} />
  </>;
  // Phones already name the page in the top bar, so the heading stays for screen readers and the controls take one row.
  const header = compact ? <><PageHeader hidden /><div className="mh-actions">{actions}</div></> : <PageHeader actions={actions} />;
  if (view !== 'overview') return <div className="market-workspace">
    {header}
    <div id="market-view-panel" className="market-main">
      {view === 'sectors' ? <SectorHeatmap lang={lang} /> : <ScreenerPane t={t} theme={theme} lang={lang} />}
    </div>
    <aside className="market-insights"><NewsFlash t={t} /></aside>
  </div>;
  // Phones show the first six headlines; 更多 reveals the rest in place.
  const news = <div className={`mh-section mh-news${compact && !allNews ? ' is-clipped' : ''}`}>
    <NewsFlash t={t} />
    {compact && !allNews && <button type="button" className="ui-button ui-button-ghost ui-button-sm mh-more" onClick={() => setAllNews(true)}>{ui('更多', 'More')}</button>}
  </div>;
  return <div className="market-home" id="market-view-panel">
    {header}
    <ResearchWorkspace view="research" market={{ news, macro: <MacroDataStrip /> }} />
  </div>;
}
