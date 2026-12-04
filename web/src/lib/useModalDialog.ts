import { useLayoutEffect, useRef } from 'react';

const FOCUSABLE = 'button:not(:disabled),input:not(:disabled):not([type="hidden"]),select:not(:disabled),textarea:not(:disabled),a[href],[tabindex]:not([tabindex="-1"])';

// The owner keeps `open`; this effect owns modal focus and its single restore path.
export function useModalDialog(open: boolean, initialFocus?: string) {
  const ref = useRef<HTMLDialogElement>(null);
  const focusSelector = useRef(initialFocus);
  focusSelector.current = initialFocus;
  useLayoutEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    if (!open) {
      dialog.inert = true;
      dialog.setAttribute('aria-hidden', 'true');
      return;
    }
    dialog.inert = false;
    dialog.removeAttribute('aria-hidden');
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    dialog.showModal();
    const target = (focusSelector.current && dialog.querySelector<HTMLElement>(focusSelector.current))
      || dialog.querySelector<HTMLElement>('input:not(:disabled):not([type="hidden"]),textarea:not(:disabled),select:not(:disabled),[data-app-select]:not(:disabled)')
      || dialog.querySelector<HTMLElement>('[data-dialog-close]');
    target?.focus();
    const trap = (event: KeyboardEvent) => {
      if (event.key !== 'Tab' || event.defaultPrevented || dialog.querySelector('[data-app-select-content]')) return;
      const items = [...dialog.querySelectorAll<HTMLElement>(FOCUSABLE)].filter(item => item.tabIndex >= 0 && item.checkVisibility() && !item.closest('[inert],[aria-hidden="true"]'));
      const first = items[0] || dialog;
      const last = items[items.length - 1] || dialog;
      if (event.shiftKey && (document.activeElement === first || !dialog.contains(document.activeElement))) {
        event.preventDefault(); last.focus();
      } else if (!event.shiftKey && (document.activeElement === last || !dialog.contains(document.activeElement))) {
        event.preventDefault(); first.focus();
      }
    };
    dialog.addEventListener('keydown', trap);
    return () => {
      dialog.removeEventListener('keydown', trap);
      dialog.close();
      dialog.inert = true;
      dialog.setAttribute('aria-hidden', 'true');
      if (previous?.isConnected && document.activeElement !== previous) previous.focus();
    };
  }, [open]);
  return ref;
}
