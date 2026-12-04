import { createContext, Fragment, useCallback, useContext, useLayoutEffect, useRef, useState, type ReactElement } from 'react';

interface OverlayScope {
  active: boolean;
  register?: (dialog: HTMLDialogElement) => () => void;
}

export const OverlayScopeContext = createContext<OverlayScope | null>(null);
export const inactiveOverlayScope: OverlayScope = { active: false };

export function useOverlayActive() {
  return useContext(OverlayScopeContext)?.active !== false;
}

// Keep a conditional dialog in its original React tree while its closed native element exits.
export function OverlayPresence({ children }: { children: ReactElement | false | null | undefined }) {
  const parentScope = useContext(OverlayScopeContext);
  const next = children || null;
  const [presence, setPresence] = useState({ current: next, retained: next, key: 0 });
  if (presence.current !== next) {
    setPresence({
      current: next,
      retained: next ?? presence.retained,
      // A fresh open also starts with fresh caller state if the previous exit is still running.
      key: presence.key + Number(next !== null && presence.current === null),
    });
  }

  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const register = useCallback((dialog: HTMLDialogElement) => {
    dialogRef.current = dialog;
    return () => { dialogRef.current = null; };
  }, []);
  const open = next !== null;
  useLayoutEffect(() => {
    if (open) return;
    const dialog = dialogRef.current;
    const animations = dialog?.getAnimations() ?? [];
    const remove = () => setPresence(current => current.current || !current.retained
      ? current
      : { ...current, retained: null });
    // A suspended dialog that never opened, or an exit suppressed by reduced motion, has nothing to retain.
    if (!animations.length) {
      remove();
      return;
    }
    let exiting = true;
    void Promise.allSettled(animations.map(animation => animation.finished)).then(() => {
      if (exiting) remove();
    });
    return () => { exiting = false; };
  }, [open]);

  if (!presence.retained) return null;
  return (
    <OverlayScopeContext.Provider value={{ active: open && parentScope?.active !== false, register }}>
      <Fragment key={presence.key}>{presence.retained}</Fragment>
    </OverlayScopeContext.Provider>
  );
}
