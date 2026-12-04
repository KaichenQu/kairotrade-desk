export interface MotionKitApi {
  version: string;
  reduced: boolean;
  init(root?: ParentNode): void;
  register(name: string, init: (element: HTMLElement) => void): void;
  number(element: HTMLElement, value: string): void;
  explode(element: HTMLElement, expanded: boolean | number): void;
  toast(message: string, options?: { type?: 'success' | 'error'; duration?: number }): void;
  feedback<T>(element: HTMLElement, promise: Promise<T>): Promise<T>;
  error(element: HTMLElement, message: string): void;
  flip(element: HTMLElement, update: () => void): void;
  shared(from: HTMLElement, to: HTMLElement, update: () => void): void;
  page(update: () => void): void;
}

declare global { interface Window { MotionKit?: MotionKitApi } }

const tiltSelector = '[data-mk~="tilt"]';
const spotlightSelector = '[data-mk~="spotlight"]';
const pointerSelector = `${tiltSelector}, ${spotlightSelector}`;
const spotSelector = '[data-mk-spot]';

export function configureMotionKit(): void {
  // Take over before DOMContentLoaded. The kit's one-shot init cannot detach these effects.
  window.MotionKit?.register('tilt', () => {});
  window.MotionKit?.register('spotlight', () => {});
}

function pointerPosition(element: HTMLElement, event: PointerEvent, origin = element) {
  const bounds = origin.getBoundingClientRect();
  const x = event.clientX - bounds.left;
  const y = event.clientY - bounds.top;
  element.style.setProperty('--mk-x', `${x}px`);
  element.style.setProperty('--mk-y', `${y}px`);
  return { x, y, width: bounds.width, height: bounds.height };
}

function clearPointerPosition(element: HTMLElement) {
  element.style.removeProperty('--mk-x');
  element.style.removeProperty('--mk-y');
}

function bindPointerEffect(element: HTMLElement) {
  const tilt = element.matches(tiltSelector);
  const spotlight = element.matches(spotlightSelector);
  // The decorative plate cannot receive pointer input. Use the fixed card for events and coordinates.
  const hitTarget = element.hasAttribute('data-mk-backplate') ? element.closest<HTMLElement>(spotSelector) ?? element : element;
  const max = Number(element.dataset.mkMax) || 10;
  const rotation = [0, 0];
  let target = [0, 0], frame = 0, last = 0;

  function follow(now: number) {
    frame = 0;
    if (!element.isConnected) return;
    const step = 1 - Math.exp(-(now - last) / 100);
    last = now;
    let moving = false;
    for (let axis = 0; axis < rotation.length; axis++) {
      const delta = target[axis] - rotation[axis];
      if (Math.abs(delta) > .01) {
        rotation[axis] += delta * step;
        moving = true;
      } else {
        rotation[axis] = target[axis];
      }
    }
    element.style.setProperty('--mk-rx', `${rotation[0].toFixed(2)}deg`);
    element.style.setProperty('--mk-ry', `${rotation[1].toFixed(2)}deg`);
    if (moving) frame = requestAnimationFrame(follow);
  }
  function aim(rx: number, ry: number) {
    target = [rx, ry];
    if (frame) return;
    last = performance.now();
    frame = requestAnimationFrame(follow);
  }
  function enter(event: PointerEvent) {
    if (event.pointerType !== 'touch') element.style.setProperty('--mk-on', '1');
  }
  function move(event: PointerEvent) {
    if (event.pointerType === 'touch') return;
    // After re-enabling, the pointer may already be inside the element.
    if (element.style.getPropertyValue('--mk-on') !== '1') element.style.setProperty('--mk-on', '1');
    if (tilt) {
      const { x, y, width, height } = pointerPosition(element, event, hitTarget);
      if (width && height) aim((.5 - y / height) * 2 * max, (x / width - .5) * 2 * max);
    }
    if (spotlight) element.querySelectorAll<HTMLElement>(spotSelector).forEach(spot => pointerPosition(spot, event));
  }
  function leave(event: PointerEvent) {
    if (event.pointerType === 'touch') return;
    element.style.setProperty('--mk-on', '0');
    if (tilt) aim(0, 0);
  }

  hitTarget.addEventListener('pointerenter', enter);
  hitTarget.addEventListener('pointermove', move, { passive: true });
  hitTarget.addEventListener('pointerleave', leave);
  return (glare: Set<Element>) => {
    hitTarget.removeEventListener('pointerenter', enter);
    hitTarget.removeEventListener('pointermove', move);
    hitTarget.removeEventListener('pointerleave', leave);
    cancelAnimationFrame(frame);
    element.style.removeProperty('--mk-on');
    if (tilt) {
      clearPointerPosition(element);
      element.style.removeProperty('--mk-rx');
      element.style.removeProperty('--mk-ry');
      if (element.isConnected) glare.add(element);
    }
    if (spotlight) {
      element.querySelectorAll<HTMLElement>(spotSelector).forEach(spot => {
        clearPointerPosition(spot);
        if (spot.isConnected) glare.add(spot);
      });
    }
  };
}

function clearGlareTransitions(glare: Set<Element>) {
  if (!glare.size) return;
  // A preference change cuts the kit's pseudo-element fade short without changing its duration token.
  for (const animation of document.getAnimations()) {
    const effect = animation.effect;
    if ('transitionProperty' in animation && animation.transitionProperty === 'opacity' &&
        effect instanceof KeyframeEffect && effect.target && glare.has(effect.target) &&
        (effect.pseudoElement === '::before' || effect.pseudoElement === '::after')) {
      animation.cancel();
    }
  }
}

export function mountMotionKit(root: HTMLElement): () => void {
  const kit = window.MotionKit;
  if (!kit) return () => {};
  const body = document.body;
  const media = matchMedia('(hover: hover) and (pointer: fine) and (prefers-reduced-motion: no-preference)');
  const active = new Map<HTMLElement, ReturnType<typeof bindPointerEffect>>();
  // Reading .matches while a frame is pending can consume a change before Chromium dispatches it.
  let pointerAllowed = media.matches;

  function detachPointers(all: boolean) {
    const glare = new Set<Element>();
    for (const [element, detach] of active) {
      if (!all && body.contains(element)) continue;
      detach(glare);
      active.delete(element);
    }
    clearGlareTransitions(glare);
  }
  function syncPointers() {
    detachPointers(!pointerAllowed);
    if (!pointerAllowed) return;
    body.querySelectorAll<HTMLElement>(pointerSelector).forEach(element => {
      if (!active.has(element)) active.set(element, bindPointerEffect(element));
    });
  }
  function onPointerChange(event: MediaQueryListEvent) {
    pointerAllowed = event.matches;
    syncPointers();
  }

  kit.init(root);
  syncPointers();
  media.addEventListener('change', onPointerChange);
  // React may mount lazy routes and portals later. Init only fresh hosts; kit edits its own children.
  const observer = new MutationObserver(records => {
    const parents = new Set<ParentNode>();
    let pointersChanged = false;
    for (const record of records) {
      for (const node of record.addedNodes) {
        if (!(node instanceof HTMLElement)) continue;
        if (node.classList.contains('mk-ripple')) {
          // The pinned ripple removes itself on animationend, which suppression and cancellation skip.
          const [animation] = node.getAnimations();
          const remove = () => node.remove();
          if (animation) void animation.finished.then(remove, remove);
          else remove();
          continue;
        }
        if (node.matches('[data-mk]') || node.querySelector('[data-mk]')) parents.add(node.parentElement || root);
        if (node.matches(pointerSelector) || node.querySelector(pointerSelector)) pointersChanged = true;
      }
      for (const node of record.removedNodes) {
        if (!(node instanceof HTMLElement) || body.contains(node)) continue;
        if (node.matches(pointerSelector) || node.querySelector(pointerSelector)) pointersChanged = true;
        if (node.matches(spotSelector)) clearPointerPosition(node);
        node.querySelectorAll<HTMLElement>(spotSelector).forEach(clearPointerPosition);
      }
    }
    parents.forEach(parent => kit.init(parent));
    if (pointersChanged) syncPointers();
  });
  // One body observer includes the app and portals without duplicate callbacks.
  observer.observe(body, { childList: true, subtree: true });
  return () => {
    observer.disconnect();
    media.removeEventListener('change', onPointerChange);
    detachPointers(true);
  };
}

export function motionKit(): MotionKitApi | undefined { return window.MotionKit; }
