import { useState } from 'react';
import { companyLogoFile, hasBrandLogo } from '../lib/companyLogos';
import { SECTOR_GLYPHS } from '../lib/sectorGlyphs';
import SectorGlyph from './SectorGlyph';
import '../styles/company-logo.css';

export default function CompanyLogo({ symbol }: { symbol: string }) {
  const [failedSymbol, setFailedSymbol] = useState<string | null>(null);
  const ticker = symbol.toUpperCase();
  const file = companyLogoFile(ticker);
  const available = file !== null && failedSymbol !== ticker;
  return (
    <span className={`wl-company-logo${available ? '' : ' wl-company-monogram'}`} aria-hidden="true">
      {available ? (
        <img
          src={`/companies/${file}`}
          alt=""
          width={30}
          height={30}
          loading="lazy"
          decoding="async"
          draggable={false}
          onError={() => setFailedSymbol(ticker)}
        />
      ) : SECTOR_GLYPHS[ticker] ? <SectorGlyph d={SECTOR_GLYPHS[ticker]} /> : ticker.slice(0, 2)}
    </span>
  );
}


export function BrandLogo({ file, monogram, size }: { file: string; monogram: string; size: number }) {
  const [failedFile, setFailedFile] = useState<string | null>(null);
  return file && hasBrandLogo(file) && failedFile !== file ? (
    <img
      src={`/brands/${file}`}
      alt=""
      width={size}
      height={size}
      onError={() => setFailedFile(file)}
    />
  ) : <span className="bc-monogram">{monogram}</span>;
}
