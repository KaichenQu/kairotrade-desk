import { useId, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ArrowRight } from 'lucide-react';
import MarketHome, { type MarketBlocks } from '../../markets/MarketHome';
import PageHeader from '../../../components/ui/PageHeader';
import Section from '../../../components/ui/Section';
import { Button } from '../../../components/ui/button';
import RecentList, { savedResearchItems } from './RecentList';
import { ui } from '../../../i18n';
import type { SavedResearch } from '../../../lib/research';

interface Props {
  composer: ReactNode;
  market?: MarketBlocks;
  // The conversation kept in lib/researchRun, reachable again from the 市场 page.
  current?: { running: boolean };
  favorites: string[];
  draftReady: boolean;
  history: SavedResearch[];
  locale: string;
  running: boolean;
  runningWhy: { title?: string; 'aria-describedby'?: string };
  onOpenSaved: (saved: SavedResearch) => void;
  onOpenHistory: () => void;
}

export default function ResearchHome({ composer, market, current, favorites, draftReady, history, locale, running, runningWhy, onOpenSaved: openSaved, onOpenHistory }: Props) {
  const recentId = useId();
  const recent = history.length > 0 && (
    <Section variant="plain" title={ui('最近研究', 'Recent research')} actions={
      <Button type="button" variant="ghost" size="sm" onClick={onOpenHistory}>{ui('全部记录', 'All history')}<ArrowRight size={13} aria-hidden="true" /></Button>
    }>
      <RecentList items={savedResearchItems(history.slice(0, 3), locale, openSaved)} disabled={running} disabledWhy={runningWhy} />
    </Section>
  );
  const composerBlock = <div className="rw-home-composer">
    <div className="rw-home-head"><h2>{ui('研究', 'Research')}</h2>
      {current && <Link className="ui-button ui-button-ghost ui-button-sm" to="/research">{current.running ? ui('研究进行中', 'Research running') : ui('当前研究', 'Current research')}<ArrowRight size={14} aria-hidden="true" /></Link>}
    </div>
    {composer}
    {recent}
  </div>;

  // /research with no conversation: the saved runs are the page's content, the composer the input above them; the market blocks live on /.
  if (!market) return <div className="rw-home rw-home-solo">
    <PageHeader hidden />
    <h2 className="ui-visually-hidden">{ui('研究', 'Research')}</h2>
    {composer}
    {history.length > 0 && <section className="rw-solo-recent" aria-labelledby={recentId}>
      <header className="rw-solo-recent-head">
        <h2 id={recentId}>{ui('最近研究', 'Recent research')}</h2>
        {/* The dialog keeps the count, delete and undo. */}
        <Button type="button" variant="ghost" size="sm" onClick={onOpenHistory}>{ui('全部记录', 'All history')}<ArrowRight size={13} aria-hidden="true" /></Button>
      </header>
      <RecentList items={savedResearchItems(history, locale, openSaved)} disabled={running} disabledWhy={runningWhy} />
    </section>}
  </div>;

  return <MarketHome market={market} composer={composer} composerBlock={composerBlock} recent={recent} current={current} favorites={favorites} draftReady={draftReady} />;
}
