import { useEffect, type RefObject } from 'react';
import { useMediaQuery } from './useMediaQuery';

// The shell keeps the hit area stationary and applies the attraction to its action glyph.
export function useMagnetic(action: RefObject<HTMLButtonElement | null>, enabled: boolean) {
  const fine = useMediaQuery('(hover: hover) and (pointer: fine) and (prefers-reduced-motion: no-preference)');
  useEffect(() => {
    if (!enabled || !fine) return;
    const glyph = action.current?.querySelector('svg');
    if (!glyph) return;

    let frame = 0, last = 0;
    let x = 0, y = 0, targetX = 0, targetY = 0;
    function follow(now: number) {
      const step = 1 - Math.exp(-(now - last) / 90);
      last = now;
      x += (targetX - x) * step;
      y += (targetY - y) * step;
      const moving = Math.hypot(targetX - x, targetY - y) > .05;
      if (!moving) {
        x = targetX;
        y = targetY;
      }
      glyph!.style.translate = `${x}px ${y}px`;
      frame = moving ? requestAnimationFrame(follow) : 0;
    }
    function aim(nextX = 0, nextY = 0) {
      targetX = nextX;
      targetY = nextY;
      if (frame || (x === nextX && y === nextY)) return;
      last = performance.now();
      frame = requestAnimationFrame(follow);
    }
    function move(event: PointerEvent) {
      if (event.pointerType === 'touch') return aim();
      const { left, top, width, height } = glyph!.getBoundingClientRect();
      const dx = event.clientX - (left + width / 2 - x);
      const dy = event.clientY - (top + height / 2 - y);
      const edge = Math.hypot(Math.max(0, Math.abs(dx) - width / 2), Math.max(0, Math.abs(dy) - height / 2));
      // Use a local radius for the navigation rail’s compact targets.
      const pull = edge <= 16 ? .35 : 0;
      aim(dx * pull, dy * pull);
    }
    const reset = () => aim();
    window.addEventListener('pointermove', move, { passive: true });
    window.addEventListener('blur', reset);
    document.documentElement.addEventListener('pointerleave', reset);
    return () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('blur', reset);
      document.documentElement.removeEventListener('pointerleave', reset);
      cancelAnimationFrame(frame);
      glyph.style.removeProperty('translate');
    };
  }, [action, enabled, fine]);
}
