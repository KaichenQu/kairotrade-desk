import { lazy, Suspense, useState } from 'react';
import { Layers3 } from 'lucide-react';
import { ui } from '../i18n';
import { OverlayPresence } from './ui/OverlayPresence';
import '../styles/options-tool-button.css';

const OptionsWorkbench = lazy(() => import('./OptionsWorkbench'));

export function OptionsToolButton({ symbol, spot }: { symbol?: string; spot?: number }) {
  const [open, setOpen] = useState(false);
  return <>
    <button type="button" className="options-tool-button" title={ui('期权推演', 'Options scenarios')} onClick={() => setOpen(true)}><Layers3 size={15} /><span>{ui('期权推演', 'Options scenarios')}</span></button>
    <OverlayPresence>{open && <Suspense fallback={null}><OptionsWorkbench symbol={symbol} spot={spot} onClose={() => setOpen(false)} /></Suspense>}</OverlayPresence>
  </>;
}
