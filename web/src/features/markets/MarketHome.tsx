import { useEffect, useId, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { ArrowRight, MessageSquare } from 'lucide-react';
import HomeMarketTable from './HomeMarketTable';
import StrategiesBlock from '../strategies/StrategiesBlock';
import Dialog from '../../components/ui/Dialog';
import { Button } from '../../components/ui/button';
import { useMediaQuery } from '../../lib/useMediaQuery';
import { ui } from '../../i18n';

// The blocks only the 市场 page (`/`) shows around the research home; MarketsPage owns them.
export interface MarketBlocks { news: ReactNode; macro: ReactNode }

interface Props {
  market: MarketBlocks;
  /** The research composer alone: the one-line form and the phone sheet hold only this. */
  composer: ReactNode;
  /** The composer with its heading and recent runs as one block; ResearchHome still passes it, the 市场 layout places the parts itself. */
  composerBlock?: ReactNode;
  /** 最近研究, or false when there is no history. */
  recent: ReactNode;
  current?: { running: boolean };
  favorites: string[];
  draftReady: boolean;
}

export default function MarketHome({ market, composer, recent, current, favorites, draftReady }: Props) {
  const askId = useId();
  // On phones the 市场 page keeps the composer in the shared Dialog, which is a bottom sheet at this width.
  const sheet = useMediaQuery('(max-width: 600px)');
  const [sheetOpen, setSheetOpen] = useState(() => draftReady && matchMedia('(max-width: 600px)').matches);
  useEffect(() => { if (draftReady && sheet) setSheetOpen(true); }, [draftReady]);
  useEffect(() => { if (!sheet) setSheetOpen(false); }, [sheet]);

  const currentLink = (className: string) => current && <Link className={className} to="/research">{current.running ? ui('研究进行中', 'Research running') : ui('当前研究', 'Current research')}<ArrowRight size={14} aria-hidden="true" /></Link>;
  const table = <div className="mh-section mh-markets"><HomeMarketTable favorites={favorites} /></div>;
  const macro = <div className="mh-section mh-macro">{market.macro}</div>;
  const strategies = <div className="mh-section mh-strategies"><StrategiesBlock /></div>;
  const history = recent && <div className="mh-section mh-research">{recent}</div>;

  // Phones: quotes, then an inline 研究 button that opens the composer sheet, then the rest.
  if (sheet) return <div className="rw-home">
    {table}
    <div className="mh-ask">
      <Button type="button" variant="outline" size="sm" aria-expanded={sheetOpen} onClick={() => setSheetOpen(true)}><MessageSquare size={14} aria-hidden="true" />{ui('研究', 'Research')}</Button>
      {currentLink('ui-button ui-button-ghost ui-button-sm')}
    </div>
    {market.news}{macro}{strategies}{history}
    <Dialog open={sheetOpen} onClose={() => setSheetOpen(false)} title={ui('研究', 'Research')} className="rw-composer-sheet" initialFocus="#research-question">{composer}</Dialog>
  </div>;
  // Wider: the quotes lead the main column (the tape above already shows the index symbols); the one-line composer heads
  // the right column above 最近研究 and the news.
  // Below 1024 the columns dissolve and the composer follows the quotes (market-home.css).
  return <div className="rw-home mh-grid">
    <div className="mh-main">{table}{macro}{strategies}</div>
    <aside className="mh-rail">
      <section className="mh-section mh-ask" aria-labelledby={askId}>
        <h2 id={askId} className="ui-visually-hidden">{ui('研究', 'Research')}</h2>
        {composer}
        {currentLink('ui-button ui-button-ghost ui-button-sm mh-current')}
      </section>
      {history}
      {market.news}
    </aside>
  </div>;
}
