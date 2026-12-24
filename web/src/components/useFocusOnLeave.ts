import { useEffect, useRef, type FocusEvent } from "react";

/**
 * For a bar that goes away while it is used (Save, Discard, Clear selection):
 * when it held the focus, the focus moves to what `find` returns, not to the
 * top of the page. `find` gets the element the bar was in. Put the returned
 * props on the bar.
 */
export function useFocusOnLeave(show: boolean, find: (parent: HTMLElement) => HTMLElement | null) {
  const bar = useRef<HTMLDivElement>(null);
  const parent = useRef<HTMLElement | null>(null);
  const held = useRef(false);
  useEffect(() => {
    if (show) {
      parent.current = bar.current?.parentElement ?? null;
      return;
    }
    const was = held.current;
    held.current = false;
    if (!was || !parent.current || (document.activeElement && document.activeElement !== document.body)) return;
    find(parent.current)?.focus({ preventScroll: true });
  });
  return {
    ref: bar,
    onFocus: () => {
      held.current = true;
    },
    // Into a dialog the focus only goes for a while. A button that was switched off did not give it away either.
    onBlur: (e: FocusEvent) => {
      const el = e.target as HTMLElement;
      if (e.relatedTarget ? !inDialog(e.relatedTarget) && !e.currentTarget.contains(e.relatedTarget as Node) : el.isConnected && !el.matches(":disabled"))
        held.current = false;
    },
  };
}

/** Whether something is in an open dialog. */
export function inDialog(el: EventTarget | null): boolean {
  return el instanceof Element && el.closest('[aria-modal="true"]') !== null;
}

/** The heading of the form around `parent`: the nearest one up the page. */
export function headingAbove(parent: HTMLElement): HTMLElement | null {
  for (let el: HTMLElement | null = parent; el; el = el.parentElement) {
    const h = el.querySelector<HTMLElement>("h1, h2, h3");
    if (!h) continue;
    h.tabIndex = -1;
    return h;
  }
  return null;
}
