import { useState, type CSSProperties } from 'react';
import { ui } from '../i18n';
import { Button } from './ui/button';
import './ProductLayers.css';

const modules = [
  ['product-markets', () => ui('市场', 'Markets')],
  ['product-desk', () => ui('交易台', 'Desk')],
  ['product-research', () => ui('研究', 'Research')],
  ['product-strategies', () => ui('策略', 'Strategies')],
] as const;

export default function ProductLayers({ defaultOpen = false }: { defaultOpen?: boolean }) {
  const [choice, setChoice] = useState<boolean>();
  const open = choice ?? defaultOpen;
  return <div className="product-layers" data-mk="explode" data-open={open ? '' : undefined}>
    <div className="product-stage" data-mk-stage="" aria-hidden="true">
      {modules.map(([kind, label], index) => <div key={kind} data-mk-layer="" style={{ '--mk-i': index } as CSSProperties} className={`product-layer ${kind}`}><span>{label()}</span><i /><i /><i /></div>)}
    </div>
    <div className="product-legend">
      {modules.map(([kind, label], index) => <span key={kind} data-mk-for={index}>{label()}</span>)}
    </div>
    <Button type="button" variant="outline" className="product-explode-control" aria-expanded={open}
      onClick={() => setChoice(!open)}>{open ? ui('合拢', 'Assemble') : ui('展开', 'Explode')}</Button>
  </div>;
}
