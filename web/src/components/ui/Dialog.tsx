import { useContext, useId, useLayoutEffect, useRef, type PointerEvent, type ReactNode } from 'react';
import { X } from 'lucide-react';
import { useModalDialog } from '../../lib/useModalDialog';
import { ui } from '../../i18n';
import { inactiveOverlayScope, OverlayScopeContext } from './OverlayPresence';

// Bottom-sheet drag (≤600, not xl, not a drawer): docs/design/home.md §8.5.
const SHEET_DRAG_THRESHOLD_PX = 10;
const SHEET_DISMISS_FRACTION = 0.3;
const SHEET_DISMISS_VELOCITY = 600;
const SHEET_VELOCITY_WINDOW_MS = 100;
const SHEET_RUBBER_BAND = 0.55;

export interface DialogProps {
  open: boolean;
  onClose(): void;
  title: string;
  titleHidden?: boolean;
  closeButton?: boolean;
  size?: 'sm' | 'md' | 'lg' | 'xl';
  dismissible?: boolean;
  initialFocus?: string;
  footer?: ReactNode;
  className?: string;
  children?: ReactNode;
  role?: 'dialog' | 'alertdialog';
  'aria-describedby'?: string;
}

export function Dialog({ open, onClose, title, titleHidden, closeButton = true, size = 'md', dismissible = true, initialFocus, footer, className = '', children, role = 'dialog', 'aria-describedby': describedBy }: DialogProps) {
  const id = useId();
  const scope = useContext(OverlayScopeContext);
  const active = open && scope?.active !== false;
  const ref = useModalDialog(active, initialFocus);
  const register = scope?.register;
  const backdropPress = useRef(false);
  const drag = useRef<{ pointer: number; grabY: number; startY: number; y: number; committed: boolean; samples: { time: number; y: number }[] } | null>(null);
  const canDismiss = () => active && dismissible && !ref.current?.querySelector('[data-app-select-content]');
  useLayoutEffect(() => {
    if (ref.current) return register?.(ref.current);
  }, [register, ref]);
  useLayoutEffect(() => {
    const sheet = ref.current;
    const pointer = drag.current?.pointer;
    const header = sheet?.querySelector('.ui-dialog-header');
    if (pointer !== undefined && header?.hasPointerCapture(pointer)) header.releasePointerCapture(pointer);
    drag.current = null;
    backdropPress.current = false;
    sheet?.removeAttribute('data-dragging');
    sheet?.removeAttribute('data-releasing');
    sheet?.style.removeProperty('--sheet-progress');
    // A drag-close leaves its end position inline so the exit fades from there; a new open starts clean.
    if (active) sheet?.style.removeProperty('transform');
  }, [active, ref]);

  const pointerDown = (event: PointerEvent<HTMLElement>) => {
    if (!event.isPrimary || event.button !== 0 || size === 'xl' || className.includes('ui-drawer') || !matchMedia('(max-width: 600px)').matches || (event.target as HTMLElement).closest('button')) return;
    drag.current = { pointer: event.pointerId, grabY: event.clientY, startY: 0, y: 0, committed: false, samples: [] };
  };
  const pointerMove = (event: PointerEvent<HTMLElement>) => {
    const sheet = ref.current, current = drag.current;
    if (!sheet || !current || current.pointer !== event.pointerId) return;
    if (!current.committed) {
      if (Math.abs(event.clientY - current.grabY) < SHEET_DRAG_THRESHOLD_PX) return;
      // Read the live position before data-dragging cancels a running spring-back.
      current.startY = new DOMMatrix(getComputedStyle(sheet).transform).m42;
      sheet.style.transform = `translateY(${current.startY}px)`;
      sheet.removeAttribute('data-releasing');
      sheet.setAttribute('data-dragging', '');
      event.currentTarget.setPointerCapture(event.pointerId);
      current.committed = true;
      current.grabY = event.clientY;
    }
    const height = sheet.getBoundingClientRect().height;
    const raw = current.startY + event.clientY - current.grabY;
    current.y = raw < 0 ? raw * height * SHEET_RUBBER_BAND / (height + SHEET_RUBBER_BAND * Math.abs(raw)) : raw;
    sheet.style.transform = `translateY(${current.y}px)`;
    sheet.style.setProperty('--sheet-progress', String(Math.max(0, Math.min(1, 1 - current.y / height))));
    // Input time, not handler time: a busy main thread must not turn a fast flick into a slow one.
    const now = event.timeStamp;
    current.samples = [...current.samples, { time: now, y: current.y }].filter(sample => now - sample.time <= SHEET_VELOCITY_WINDOW_MS);
  };
  const pointerUp = (event: PointerEvent<HTMLElement>) => {
    const sheet = ref.current, current = drag.current;
    if (!sheet || !current || current.pointer !== event.pointerId) return;
    drag.current = null;
    if (!current.committed) return;
    const height = sheet.getBoundingClientRect().height;
    const now = event.timeStamp;
    const samples = [...current.samples.filter(sample => now - sample.time <= SHEET_VELOCITY_WINDOW_MS), { time: now, y: current.y }];
    const first = samples[0], last = samples[samples.length - 1];
    const velocity = last.time > first.time ? (last.y - first.y) * 1000 / (last.time - first.time) : 0;
    const close = event.type === 'pointerup' && canDismiss() && (current.y >= height * SHEET_DISMISS_FRACTION || (current.y > 0 && velocity >= SHEET_DISMISS_VELOCITY));
    sheet.removeAttribute('data-dragging');
    sheet.style.removeProperty('--sheet-progress');
    if (close) {
      // Reduced motion fades where the finger let go; otherwise the exit carries the sheet off screen.
      if (!matchMedia('(prefers-reduced-motion: reduce)').matches) sheet.style.transform = `translateY(${height}px)`;
      onClose();
      return;
    }
    sheet.setAttribute('data-releasing', '');
    sheet.style.removeProperty('transform');
  };

  return (
    <dialog ref={ref} className={`ui-dialog ${className}`} data-size={size} role={role} aria-modal={active || undefined} aria-labelledby={id} aria-describedby={describedBy} tabIndex={-1}
      onCancel={event => {
        if (event.target !== event.currentTarget) return;
        event.preventDefault();
        if (canDismiss()) onClose();
      }}
      onPointerDown={event => { backdropPress.current = event.target === event.currentTarget; }}
      onPointerCancel={() => { backdropPress.current = false; }}
      onTransitionEnd={event => { if (event.target === event.currentTarget && event.propertyName === 'transform') event.currentTarget.removeAttribute('data-releasing'); }}
      onClick={event => {
        const outside = backdropPress.current && event.target === event.currentTarget;
        backdropPress.current = false;
        if (outside && canDismiss()) onClose();
      }}>
      <header className="ui-dialog-header" onPointerDown={pointerDown} onPointerMove={pointerMove} onPointerUp={pointerUp} onPointerCancel={pointerUp}>
        <h2 id={id} tabIndex={-1} className={titleHidden ? 'ui-visually-hidden' : undefined}>{title}</h2>
        {closeButton && <button className="ui-dialog-close" type="button" data-dialog-close aria-label={ui('关闭', 'Close')} disabled={!dismissible} onClick={onClose}><X aria-hidden="true" /></button>}
      </header>
      <OverlayScopeContext.Provider value={active ? null : inactiveOverlayScope}>
        <div className="ui-dialog-body">{children}</div>
        {footer && <footer className="ui-dialog-footer">{footer}</footer>}
      </OverlayScopeContext.Provider>
    </dialog>
  );
}
export default Dialog;
