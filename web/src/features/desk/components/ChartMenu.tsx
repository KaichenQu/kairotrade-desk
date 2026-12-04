import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";

export interface MenuItem { label: string; run: () => void; disabled?: boolean }
interface Props {
  // Viewport coordinates of the right-click.
  x: number;
  y: number;
  label: string;
  items: MenuItem[];
  onClose: () => void;
}

const EDGE = 4;
const clamp = (value: number, high: number) => Math.max(EDGE, Math.min(value, high - EDGE));

// The plot's right-click menu: opens at the pointer inside the chart canvas; Esc, Tab, a press elsewhere or the wheel close it.
export default function ChartMenu({ x, y, label, items, onClose }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const enabled = items.flatMap((item, index) => (item.disabled ? [] : [index]));
  const [active, setActive] = useState(enabled[0] ?? -1);
  const close = useRef(onClose);
  close.current = onClose;

  // Positioned against the canvas and moved inward where it would cross its edge.
  useLayoutEffect(() => {
    const menu = ref.current!, frame = (menu.offsetParent as HTMLElement).getBoundingClientRect();
    menu.style.left = `${clamp(x - frame.left, frame.width - menu.offsetWidth)}px`;
    menu.style.top = `${clamp(y - frame.top, frame.height - menu.offsetHeight)}px`;
  }, [x, y]);
  useEffect(() => { ref.current?.querySelectorAll<HTMLElement>('[role="menuitem"]')[active]?.focus(); }, [active]);
  useEffect(() => {
    const outside = (event: Event) => { if (!ref.current?.contains(event.target as Node)) close.current(); };
    const wheel = () => close.current();
    window.addEventListener("pointerdown", outside, true);
    window.addEventListener("wheel", wheel, { capture: true, passive: true });
    return () => {
      window.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("wheel", wheel, { capture: true });
    };
  }, []);

  const run = (item: MenuItem) => {
    if (item.disabled) return;
    onClose();
    item.run();
  };
  const key = (event: KeyboardEvent) => {
    // Keys stay in the menu: the chart's Delete and Esc handlers listen on the window.
    event.stopPropagation();
    const at = enabled.indexOf(active), last = enabled.length - 1;
    const next = event.key === "ArrowDown" ? enabled[at >= last ? 0 : at + 1] : event.key === "ArrowUp" ? enabled[at <= 0 ? last : at - 1]
      : event.key === "Home" ? enabled[0] : event.key === "End" ? enabled[last] : null;
    if (next != null) { event.preventDefault(); setActive(next); }
    else if (event.key === "Enter" || event.key === " ") { event.preventDefault(); if (items[active]) run(items[active]); }
    else if (event.key === "Escape" || event.key === "Tab") { event.preventDefault(); onClose(); }
  };
  return (
    // data-overlay-ok: the menu floats over the plot and the drawing strip by design (layout guard).
    <div ref={ref} className="studio-menu" role="menu" aria-label={label} data-overlay-ok onKeyDown={key} onContextMenu={event => event.preventDefault()}>
      {items.map((item, index) => (
        <button
          key={item.label}
          type="button"
          role="menuitem"
          tabIndex={index === active ? 0 : -1}
          aria-disabled={item.disabled || undefined}
          onClick={() => run(item)}
          onPointerMove={() => { if (!item.disabled && index !== active) setActive(index); }}
        >
          {item.label}
        </button>
      ))}
    </div>
  );
}
