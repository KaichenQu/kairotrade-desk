import CompanyLogo from '../../components/CompanyLogo';
import SectorGlyph from '../../components/SectorGlyph';
import { SECTOR_GLYPHS } from '../../lib/sectorGlyphs';

const ETF_ISSUERS: Record<string, string> = {
  SPY: 'spdr', DIA: 'spdr', QQQ: 'invesco', RSP: 'invesco', IWM: 'ishares', VTI: 'vanguard',
  XLK: 'spdr', XLF: 'spdr', XLV: 'spdr', XLE: 'spdr', XLY: 'spdr', XLP: 'spdr',
  XLI: 'spdr', XLB: 'spdr', XLU: 'spdr', XLRE: 'spdr', XLC: 'spdr',
};

export default function MarketSymbolBadge({ symbol, fund = false }: { symbol: string; fund?: boolean }) {
  const ticker = symbol.split(':').pop()?.toUpperCase() || symbol;
  const future = /(?:1!|=F)$/.test(ticker);
  const issuer = future ? 'futures' : ETF_ISSUERS[ticker] || (fund ? 'fund' : null);
  return <span className="rw-market-art" aria-hidden="true">
    {issuer ? <span className="rw-market-badge" data-issuer={issuer}>{SECTOR_GLYPHS[ticker] ? <SectorGlyph d={SECTOR_GLYPHS[ticker]} /> : ticker.replace(/(?:1!|=F)$/, '').slice(0, 3)}</span> : <CompanyLogo symbol={ticker} />}
  </span>;
}
