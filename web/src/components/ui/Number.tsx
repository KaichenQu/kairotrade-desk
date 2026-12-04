import { useLayoutEffect, useRef } from 'react';

export function Number({ value, digits, className }: { value: string | number; digits?: number; className?: string }) {
  const text = String(value);
  const missing = text === '—';
  const previous = useRef<string>();
  const figure = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    // A keyed figure can roll on each update while keeping the complete current quote readable.
    if (previous.current !== undefined && previous.current !== '—' && !missing && previous.current !== text) {
      figure.current?.setAttribute('data-number-change', '');
    }
    previous.current = text;
  }, [text, missing]);
  return <span className={`ui-motion-number${className ? ` ${className}` : ''}`} style={digits === undefined ? undefined : { minWidth: `${digits}ch` }}
    role={missing ? undefined : 'img'} aria-label={missing ? undefined : text}>
    <span key={text} ref={figure} aria-hidden={!missing || undefined}>{text}</span>
  </span>;
}
