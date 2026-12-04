import { createContext, useContext, useId, useRef, useState, type PointerEvent, type ReactNode } from 'react';
import { ChevronDown } from 'lucide-react';

// A press that moves less than this is a tap on the grabber; more, and its direction opens or closes the sheet.
const GRAB_DRAG_PX = 24;

const OpenSheet = createContext<() => void>(() => {});

export interface InspectorSectionSpec { id: string; title: string; defaultOpen?: boolean; content: ReactNode }

// Secondary detail: a right column (its page's grid track sets the width; sticky under the header) from 1180, a bottom sheet below 1180 that
// peeks with its grabber and first section head. The element itself scrolls in both modes; `className` is the caller's hook.
export function Inspector({ label, className = '', sections, children }: { label: string; className?: string; sections?: InspectorSectionSpec[]; children?: ReactNode }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const grab = useRef<{ pointer: number; y: number } | null>(null);
  const dragged = useRef(false);
  const pointerDown = (event: PointerEvent<HTMLButtonElement>) => {
    if (!event.isPrimary) return;
    grab.current = { pointer: event.pointerId, y: event.clientY };
    dragged.current = false;
    // Keep the pointer while it drags off the 44 px grabber.
    event.currentTarget.setPointerCapture(event.pointerId);
  };
  const pointerUp = (event: PointerEvent<HTMLButtonElement>) => {
    const start = grab.current;
    grab.current = null;
    if (!start || start.pointer !== event.pointerId) return;
    const moved = event.clientY - start.y;
    if (Math.abs(moved) < GRAB_DRAG_PX) return;
    // A drag decides by direction; the click that follows it must not toggle back.
    dragged.current = true;
    setOpen(moved < 0);
  };
  return <aside id={id} className={`ui-inspector ${className}`} aria-label={label} data-open={open || undefined}>
    <button type="button" className="ui-inspector-grabber" aria-label={label} aria-expanded={open} aria-controls={id}
      onPointerDown={pointerDown} onPointerUp={pointerUp} onPointerCancel={() => { grab.current = null; }}
      onClick={event => { if (dragged.current && event.detail > 0) dragged.current = false; else setOpen(value => !value); }} />
    <OpenSheet.Provider value={() => setOpen(true)}>
      {sections?.map(section => <InspectorSection key={section.id} title={section.title} defaultOpen={section.defaultOpen}>{section.content}</InspectorSection>)}
      {children}
    </OpenSheet.Provider>
  </aside>;
}

// One collapsible section; opening it below 1180 also raises the sheet. `defaultOpen` keeps a section open that is open today.
export function InspectorSection({ title, defaultOpen, children }: { title: string; defaultOpen?: boolean; children: ReactNode }) {
  const openSheet = useContext(OpenSheet);
  // Mounting an open <details> fires one native toggle; that one is not the user's and leaves the sheet in peek.
  const mounting = useRef(Boolean(defaultOpen));
  return <details className="ui-inspector-section" open={defaultOpen} onToggle={event => {
    if (mounting.current) { mounting.current = false; return; }
    if (event.currentTarget.open) openSheet();
  }}>
    <summary className="ui-disclosure ui-inspector-head"><span>{title}</span><ChevronDown size={16} aria-hidden="true" /></summary>
    <div className="ui-inspector-body">{children}</div>
  </details>;
}
export default Inspector;
