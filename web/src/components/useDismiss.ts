import { useEffect, type RefObject } from "react";

/**
 * Closes an open menu on a press outside `box`, when the focus moves on to
 * something outside it, or on Escape, which also puts the focus back on
 * `trigger`.
 */
export function useDismiss(
  open: boolean,
  box: RefObject<HTMLElement | null>,
  trigger: RefObject<HTMLElement | null>,
  close: () => void,
): void {
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) close();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      close();
      trigger.current?.focus();
    };
    // Without a next element the window lost the focus, or a part of the menu went away: that is no reason to close.
    const onFocusOut = (e: FocusEvent) => {
      if (e.relatedTarget instanceof Node && !el?.contains(e.relatedTarget)) close();
    };
    const el = box.current;
    el?.addEventListener("focusout", onFocusOut);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      el?.removeEventListener("focusout", onFocusOut);
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open, box, trigger, close]);
}
