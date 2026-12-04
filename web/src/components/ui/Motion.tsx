import { useId, useRef, useState, type ReactNode } from 'react';
import { motionKit } from '../../lib/motionKit';

export function Accordion({ title, children, open = false }: { title: ReactNode; children: ReactNode; open?: boolean }) {
  const [expanded, setExpanded] = useState(open);
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  return <div className="ui-accordion" data-open={expanded ? '' : undefined}>
    <button ref={trigger} type="button" aria-expanded={expanded} aria-controls={id} onClick={() => {
      if (expanded && panel.current?.contains(document.activeElement)) trigger.current?.focus();
      setExpanded(!expanded);
    }}>{title}</button>
    <div ref={panel} id={id} className="ui-accordion-panel" aria-hidden={!expanded || undefined} {...(!expanded ? { inert: '' } : {})}><div>{children}</div></div>
  </div>;
}

export function toast(message: string, type?: 'success' | 'error') {
  motionKit()?.toast(message, type ? { type } : {});
}

export function feedback<T>(button: HTMLElement, operation: Promise<T>): Promise<T> {
  const kit = motionKit();
  if (!kit) return operation;
  return kit.feedback(button, operation).then(value => {
    // The kit hides the spinner on success, but its pseudo-element would keep spinning.
    for (const animation of button.getAnimations({ subtree: true })) {
      if (animation instanceof CSSAnimation && animation.animationName === 'mk-spin') animation.cancel();
    }
    return value;
  }, failure => {
    button.querySelector('.mk-status')?.remove();
    throw failure;
  });
}

export function fieldError(field: HTMLElement, message: string) {
  motionKit()?.error(field, message);
}
