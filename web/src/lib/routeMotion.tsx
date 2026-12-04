import { createContext, startTransition, useContext, useLayoutEffect, useState, type ReactNode } from "react";
import { flushSync } from "react-dom";
import { Router, UNSAFE_createBrowserHistory, useLocation } from "react-router-dom";

const sharedSelector = "[data-depth-symbol], [data-depth-strategy]";
const interactiveSelector = "a[href], button";
type Opener = { key: string; occurrence: number };
const reduceMotion = "(prefers-reduced-motion: reduce)";
const snapshotDeadline = 1000;
const strategySnapshotWindow = 80;
type SharedSelection = (source: HTMLElement, target: HTMLElement, update: () => void) => void;
const SharedSelectionContext = createContext<SharedSelection>((_source, _target, update) => update());

export function useSharedSelection() {
  return useContext(SharedSelectionContext);
}

function sharedKey(node: HTMLElement) {
  return node.dataset.depthStrategy != null
    ? `strategy:${node.dataset.depthStrategy}`
    : `symbol:${node.dataset.depthSymbol?.split(":").pop()?.toUpperCase()}`;
}

function sharedElement(node: HTMLElement) {
  // A table row and a detail page both carry the strategy identity.
  return node.querySelector<HTMLElement>("h1, a[href]") ?? node;
}

function frameCapture(page: HTMLElement, direction: "shared" | "back" | "forward") {
  const root = document.documentElement;
  const names = new Map<HTMLElement, string>();
  const name = (element: HTMLElement, value: string) => {
    if (!names.has(element)) names.set(element, element.style.viewTransitionName);
    element.style.viewTransitionName = value;
  };
  const restore = (element: HTMLElement) => {
    const previous = names.get(element);
    if (previous === undefined) return;
    element.style.viewTransitionName = previous;
    names.delete(element);
  };
  const clean = () => {
    for (const element of names.keys()) restore(element);
    delete root.dataset.routeMotion;
    root.style.removeProperty("--route-clip");
    for (const side of ["old", "new"]) {
      for (const edge of ["top", "left", "width"]) root.style.removeProperty(`--route-${side}-${edge}`);
    }
  };
  const capture = (element: HTMLElement, side: "old" | "new") => {
    const { top, left, width } = element.getBoundingClientRect();
    root.style.setProperty(`--route-${side}-top`, `${top}px`);
    root.style.setProperty(`--route-${side}-left`, `${left}px`);
    root.style.setProperty(`--route-${side}-width`, `${width}px`);
    const frame = document.querySelector(".workspace-content")?.getBoundingClientRect();
    const header = document.querySelector(".workspace-header")?.getBoundingClientRect();
    const tabbar = document.querySelector(".workspace-tabbar")?.getBoundingClientRect();
    if (frame) root.style.setProperty("--route-clip", `${Math.max(frame.top, header?.bottom ?? 0)}px ${innerWidth - frame.right}px ${tabbar?.height ? innerHeight - tabbar.top : innerHeight - frame.bottom}px ${frame.left}px`);
    name(element, "route-page");
  };
  root.dataset.routeMotion = direction;
  capture(page, "old");
  return { name, restore, clean, capture };
}

function createRouteRouter() {
  // Use the same history implementation and concurrent updates as BrowserRouter.
  const history = UNSAFE_createBrowserHistory({ v5Compat: true });
  type Update = Parameters<Parameters<typeof history.listen>[0]>[0];
  const initial: Update = { action: history.action, location: history.location, delta: null };
  let visible = initial.location;
  let requested = visible;
  let clicked: HTMLElement | null = null;
  let running: { transition: ViewTransition; finish: () => void; clean: () => void; captureIncoming?: () => boolean } | undefined;
  let focus: { path: string; restore?: Opener } | undefined;
  let focusObserver: MutationObserver | undefined;
  const openers = new Map<string, { from: string; opener: Opener }>();

  const content = () => document.querySelector<HTMLElement>(".route-view");
  const matches = (key: string) => Array.from(content()?.querySelectorAll<HTMLElement>(sharedSelector) ?? [])
    .filter(node => sharedKey(node) === key && node.getClientRects().length > 0);
  const openerElement = (opener: Opener) => matches(opener.key)[opener.occurrence];

  function clearFocus() {
    focus = undefined;
    focusObserver?.disconnect();
    focusObserver = undefined;
  }

  function restoreFocus(location: Update["location"]) {
    if (focus?.path !== location.pathname) return;
    const page = content();
    // Leave focus held by the persistent shell, or deliberately taken by the destination, alone.
    if (!page || (document.activeElement !== document.body && document.activeElement !== page)) {
      clearFocus();
      return;
    }
    const target = focus.restore && openerElement(focus.restore);
    (target ? sharedElement(target) : page).focus({ preventScroll: true });
    if (!focus.restore || target) clearFocus();
    else if (!focusObserver) {
      focusObserver = new MutationObserver(() => restoreFocus(location));
      focusObserver.observe(page, { childList: true, subtree: true });
    }
  }

  function ready(location: Update["location"]) {
    visible = location;
    queueMicrotask(() => {
      if (requested.pathname !== location.pathname) return;
      restoreFocus(location);
      if (running?.captureIncoming?.()) running.finish();
    });
  }

  function interrupt() {
    const current = running;
    if (!current) return;
    running = undefined;
    current.transition.skipTransition();
    current.clean();
    current.finish();
  }

  function track(run: NonNullable<typeof running>) {
    running = run;
    void run.transition.ready.catch(() => {});
    void run.transition.finished.finally(() => {
      run.finish();
      if (running !== run) return;
      running = undefined;
      run.clean();
    }).catch(() => {});
  }

  const selectShared: SharedSelection = (source, target, update) => {
    interrupt();
    const page = content();
    if (!page || !source.isConnected || !target.isConnected || !document.startViewTransition || matchMedia(reduceMotion).matches) {
      update();
      return;
    }
    const frame = frameCapture(page, "shared");
    frame.name(source, "route-shared");
    let pending = true;
    const commit = (sync: boolean) => {
      if (!pending) return;
      pending = false;
      if (!target.isConnected) return;
      if (sync) flushSync(update);
      else update();
    };
    const transition = document.startViewTransition(() => {
      frame.restore(source);
      // Commit both the chart heading and native drawer focus restoration before the new snapshot.
      commit(true);
      if (running?.transition !== transition) return;
      frame.capture(page, "new");
      frame.name(target, "route-shared");
    });
    track({ transition, finish: () => commit(false), clean: frame.clean });
  };

  function listen(setState: (next: Update) => void) {
    const media = matchMedia(reduceMotion);
    const capture = (event: MouseEvent) => {
      if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const control = (event.target as Element | null)?.closest<HTMLElement>(interactiveSelector);
      const marker = control?.closest<HTMLElement>(sharedSelector);
      if (!marker) return;
      clicked = marker;
      // Let the trusted click reach React before expiring its navigation source.
      window.setTimeout(() => { if (clicked === marker) clicked = null; }, 0);
    };
    const onInput = () => {
      if (focusObserver) clearFocus();
      interrupt();
    };
    document.addEventListener("click", capture, true);
    document.addEventListener("pointerdown", onInput, true);
    document.addEventListener("keydown", onInput, true);
    document.addEventListener("wheel", onInput, { capture: true, passive: true });
    media.addEventListener("change", interrupt);

    const unlisten = history.listen(next => {
      const previous = requested;
      requested = next.location;
      const update = () => startTransition(() => setState(next));
      if (previous.pathname === next.location.pathname) {
        // A query-only replacement (such as consuming a linked Desk symbol) keeps the history entry.
        if (next.action === "REPLACE") {
          const entry = openers.get(previous.key);
          if (entry) {
            openers.delete(previous.key);
            openers.set(next.location.key, entry);
          }
        }
        update();
        return;
      }

      interrupt();
      const page = content();
      const marker = clicked;
      clicked = null;
      const back = next.delta != null && next.delta < 0;
      const symbol = new URLSearchParams(next.location.search).get("symbol")?.split(":").pop()?.toUpperCase();
      const strategy = next.location.pathname.match(/^\/strategies\/([^/]+)$/)?.[1];
      const destination = next.location.pathname === "/desk" && symbol
        ? `symbol:${symbol}`
        : strategy && `strategy:${strategy}`;
      // The opener belongs to the history edge that the card created.
      const entry = back ? openers.get(previous.key) : undefined;
      const restore = entry?.from === next.location.key ? entry.opener : undefined;
      const key = restore?.key ?? (marker && sharedKey(marker) === destination ? destination : undefined);
      const source = key ? (restore ? matches(key)[0] : marker) : undefined;
      if (marker && key && next.action === "PUSH") {
        openers.set(next.location.key, { from: previous.key, opener: { key, occurrence: matches(key).indexOf(marker) } });
      }
      clearFocus();
      if (page?.contains(document.activeElement) || restore) focus = { path: next.location.pathname, restore };

      if (!page || visible.pathname === next.location.pathname || !document.startViewTransition || media.matches ||
          ["/login", "/auth/callback"].includes(next.location.pathname)) {
        update();
        return;
      }

      const frame = frameCapture(page, source && key ? "shared" : back ? "back" : "forward");
      if (source && key) frame.name(sharedElement(source), "route-shared");

      let resolve: () => void;
      let settled = false;
      const committed = new Promise<void>(done => { resolve = done; });
      let observer: MutationObserver | undefined;
      let timer: number | undefined;
      let loadingTimer: number | undefined;
      const workspace = document.getElementById("workspace-content");
      const finish = () => {
        settled = true;
        observer?.disconnect();
        window.clearTimeout(timer);
        window.clearTimeout(loadingTimer);
        resolve();
      };
      const captureIncoming = () => {
        if (settled) return false;
        // The existing StateLine reveal marks when the fallback is ready to paint.
        if (workspace?.querySelector(`[data-route-loading=${CSS.escape(next.location.pathname)}][data-ready]`)) {
          transition.skipTransition();
          return true;
        }
        if (visible.pathname !== next.location.pathname) return false;
        const incoming = content();
        if (incoming) frame.capture(incoming, "new");
        if (!source || !key) return true;
        const target = restore ? openerElement(restore) : matches(key)[0];
        if (target) {
          frame.name(sharedElement(target), "route-shared");
          return true;
        }
        const fallback = key.startsWith("strategy:")
          ? incoming?.querySelector<HTMLElement>("[data-depth-strategy-fallback]")?.dataset.depthStrategyFallback
          : undefined;
        if (!fallback) return false;
        if (fallback !== "loading") {
          transition.skipTransition();
          return true;
        }
        // A fast response can still supply the heading or opener. Release before the loader's reveal delay.
        if (loadingTimer === undefined) {
          window.clearTimeout(timer);
          // Animation frames do not run while the browser is holding the old snapshot.
          loadingTimer = window.setTimeout(() => {
            transition.skipTransition();
            finish();
          }, strategySnapshotWindow);
        }
        return false;
      };
      const transition = document.startViewTransition(async () => {
        // History has already changed. A superseding navigation owns the next update.
        if (requested.pathname !== next.location.pathname) return;
        // Commit the navigation outside a React transition so an already revealed Suspense
        // boundary can display its fallback while a new route's chunk is pending.
        if (requested.key === next.location.key) setState(next);
        if (running?.transition !== transition) return;
        // The marker reports from inside Suspense, after the real route and shell scroll layout commit.
        observer = new MutationObserver(() => { if (captureIncoming()) finish(); });
        if (workspace) observer.observe(workspace, {
          childList: true,
          subtree: true,
          attributes: true,
          attributeFilter: ["data-depth-symbol", "data-depth-strategy", "data-depth-strategy-fallback", "data-route-loading", "data-ready"],
        });
        // Release rendering if the route or its shared target never commits.
        timer = window.setTimeout(() => {
          if (visible.pathname !== next.location.pathname) transition.skipTransition();
          finish();
        }, snapshotDeadline);
        await committed;
      });
      track({ transition, finish, clean: frame.clean, captureIncoming });
    });

    return () => {
      unlisten();
      clearFocus();
      interrupt();
      document.removeEventListener("click", capture, true);
      document.removeEventListener("pointerdown", onInput, true);
      document.removeEventListener("keydown", onInput, true);
      document.removeEventListener("wheel", onInput, true);
      media.removeEventListener("change", interrupt);
    };
  }

  return { history, initial, ready, listen, selectShared };
}

export function RouteMotionRouter({ children }: { children: (ready: ReturnType<typeof createRouteRouter>["ready"]) => ReactNode }) {
  const [router] = useState(createRouteRouter);
  const [state, setState] = useState(router.initial);
  useLayoutEffect(() => router.listen(setState), [router]);
  return <Router location={state.location} navigationType={state.action} navigator={router.history}>
    <SharedSelectionContext.Provider value={router.selectShared}>{children(router.ready)}</SharedSelectionContext.Provider>
  </Router>;
}

export function RouteReady({ onReady }: { onReady: ReturnType<typeof createRouteRouter>["ready"] }) {
  const location = useLocation();
  useLayoutEffect(() => onReady(location), [location, onReady]);
  return null;
}
