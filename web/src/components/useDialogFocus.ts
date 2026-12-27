import { useEffect, useRef, type KeyboardEvent, type RefObject } from "react";

const FOCUSABLE = 'button:not([disabled]), input:not([disabled]), select, textarea, [href], [tabindex]:not([tabindex="-1"])';

/** The dialog on top: the last one in the page (a dialog may open another). */
function isTop(el: HTMLElement | null): boolean {
  const all = document.querySelectorAll('[aria-modal="true"]');
  return !!el && all[all.length - 1] === el;
}

/** Nothing has the focus (its element was removed or disabled). */
function focusLost(): boolean {
  return !document.activeElement || document.activeElement === document.body;
}

/**
 * Keyboard handling of a modal dialog: focus moves in, Tab stays inside,
 * Escape calls `onEscape`, focus returns on close. When the focused element
 * goes away (a form replaced by its result, a button that gets disabled),
 * the dialog itself takes the focus, so that the keys keep working.
 *
 * Put `ref` and `onKeyDown` on the dialog element, with tabIndex={-1}.
 * `first` is a selector for the element to focus at the start.
 */
export function useDialogFocus<T extends HTMLElement>(
  onEscape: () => void,
  first?: string,
): { ref: RefObject<T | null>; onKeyDown: (e: KeyboardEvent) => void } {
  const ref = useRef<T>(null);
  const escape = useRef(onEscape);

  useEffect(() => {
    escape.current = onEscape;
  });

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    const el = ref.current;
    const start = (first ? el?.querySelector<HTMLElement>(first) : null) ?? el?.querySelector<HTMLElement>(FOCUSABLE) ?? el;
    start?.focus();
    // Keys go to the page when nothing has the focus.
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented && focusLost() && isTop(el)) escape.current();
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      // The page is where it was: it must not jump to what had the focus before.
      previous?.focus?.({ preventScroll: true });
    };
    // Only on open and close.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // After each render: the focused element may be gone.
  useEffect(() => {
    if (focusLost() && isTop(ref.current)) ref.current?.focus();
  });

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onEscape();
      return;
    }
    if (e.key !== "Tab") return;
    const items = ref.current?.querySelectorAll<HTMLElement>(FOCUSABLE);
    if (!items || items.length === 0) {
      e.preventDefault();
      return;
    }
    const firstItem = items[0];
    const lastItem = items[items.length - 1];
    const at = document.activeElement;
    if (e.shiftKey && (at === firstItem || at === ref.current)) {
      e.preventDefault();
      lastItem.focus();
    } else if (!e.shiftKey && at === lastItem) {
      e.preventDefault();
      firstItem.focus();
    }
  }

  return { ref, onKeyDown };
}
