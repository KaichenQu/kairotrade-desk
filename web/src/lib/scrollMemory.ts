export type NavigationKind = "POP" | "PUSH" | "REPLACE";

// Back and Forward return to the offset saved for that entry; a push to another page starts at the top. A replace
// (URL sync, a sub-view kept in the query) and a link to a hash keep the current offset. null leaves the scroller alone.
export function scrollTarget(kind: NavigationKind, saved: number | undefined, pathChanged: boolean, hash: string): number | null {
  if (kind === "POP") return saved ?? null;
  return kind === "PUSH" && pathChanged && !hash ? 0 : null;
}

export interface ScrollEntry { key: string; path: string; hash: string }

// Offsets per history entry. `save` records the current entry's offset; `enter` moves to the next entry and returns
// the offset to apply there, or null.
export function scrollMemory(first: ScrollEntry) {
  const offsets = new Map<string, number>();
  let entry = first;
  let held: { top: number } | null = null;
  return {
    // While a restore is running the browser clamps scrollTop on the still-short page; that value is not the user's.
    save: (top: number) => { offsets.set(entry.key, held ? held.top : top); },
    // Marks `top` as the current entry's offset until the returned release runs (pass it to holdScroll as onStop).
    hold(top: number) {
      const mine = held = { top };
      return () => { if (held === mine) held = null; };
    },
    enter(kind: NavigationKind, next: ScrollEntry, current: number) {
      const previous = entry;
      entry = next;
      if (previous.key === next.key) return null;
      // A replace takes over the entry's slot in history, so Back to it must find the offset it had.
      if (kind === "REPLACE") offsets.set(next.key, offsets.get(previous.key) ?? current);
      return scrollTarget(kind, offsets.get(next.key), previous.path !== next.path, next.hash);
    },
  };
}

export const HOLD_MS = 10_000;
export const USER_INPUT = ["wheel", "touchstart", "keydown", "pointerdown"] as const;

// A page grows after the route commits (lazy code, then its data), so the offset is re-applied each frame until the
// page is tall enough. User input, a scroll the page did not explain by changing height, the returned cancel (the next
// navigation) or HOLD_MS end it first.
export function holdScroll(
  scroller: Pick<HTMLElement, "scrollTop" | "scrollHeight" | "clientHeight" | "addEventListener" | "removeEventListener">,
  top: number,
  frame: (step: () => void) => number = requestAnimationFrame,
  cancel: (id: number) => void = cancelAnimationFrame,
  now: () => number = () => performance.now(),
  onStop: () => void = () => {},
) {
  const until = now() + HOLD_MS;
  let id = 0;
  let left = NaN;
  let height = NaN;
  const stop = () => {
    cancel(id);
    onStop();
    for (const type of USER_INPUT) scroller.removeEventListener(type, stop);
  };
  const step = () => {
    if (scroller.scrollTop !== left && scroller.scrollHeight === height) return stop();
    scroller.scrollTop = top;
    if (scroller.scrollHeight - scroller.clientHeight >= top || now() >= until) return stop();
    left = scroller.scrollTop;
    height = scroller.scrollHeight;
    id = frame(step);
  };
  for (const type of USER_INPUT) scroller.addEventListener(type, stop, { passive: true });
  step();
  return stop;
}
