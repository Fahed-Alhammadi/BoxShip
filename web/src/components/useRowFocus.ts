import { useEffect, useRef, type FocusEvent } from "react";
import { inDialog } from "./useFocusOnLeave";

/**
 * Keeps the keyboard in a list whose rows come, go and switch their buttons
 * off by themselves. When the focused part of a row is gone, the focus moves to
 * the row's name, or to the name of the row that took its place. Without
 * this it falls back to the top of the page.
 *
 * Put the returned props on the `<tbody>`, `data-row={id}` on each row and
 * `data-row-name` on its name link. `ids` are the rows in the order shown.
 */
export function useRowFocus(ids: readonly string[]) {
  const body = useRef<HTMLTableSectionElement>(null);
  const last = useRef<{ id: string; at: number } | null>(null);

  useEffect(() => {
    const was = last.current;
    if (!was) return;
    const at = ids.indexOf(was.id);
    const now = document.activeElement;
    // A button that was switched off keeps the focus for a moment, then loses it.
    if (now && now !== document.body && !now.matches(":disabled")) {
      if (at >= 0) was.at = at;
      return;
    }
    const next = at >= 0 ? was.id : ids[Math.min(was.at, ids.length - 1)];
    const row = [...(body.current?.querySelectorAll<HTMLElement>("[data-row]") ?? [])].find((r) => r.dataset.row === next);
    last.current = null;
    row?.querySelector<HTMLElement>("[data-row-name]")?.focus({ preventScroll: true });
  });

  return {
    ref: body,
    onFocus: (e: FocusEvent) => {
      const id = (e.target as HTMLElement).closest<HTMLElement>("[data-row]")?.dataset.row;
      last.current = id === undefined ? null : { id, at: ids.indexOf(id) };
    },
    // A part that still stands there lost the focus on purpose (a click elsewhere, Tab); one that was removed or switched off did not.
    onBlur: (e: FocusEvent) => {
      const el = e.target as HTMLElement;
      // A dialog has it only until it is closed: then it comes back, or the row is gone.
      if (inDialog(e.relatedTarget)) return;
      if (e.relatedTarget || (el.isConnected && !el.matches(":disabled"))) last.current = null;
    },
  };
}
