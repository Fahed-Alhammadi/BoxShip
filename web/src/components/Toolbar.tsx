import { createContext, useLayoutEffect, useRef, type ReactNode } from "react";

/** True inside a Toolbar's bulk slot: BulkBar then stands in the row, not floating. */
export const InToolbar = createContext(false);

/**
 * The row above a list: search first, then filters, inside the list's panel.
 * It stays under the top bar while the list scrolls. `bulk` (a BulkBar) holds
 * the actions for ticked rows at the right: always there, off while no row is
 * ticked, so the list below never moves; on a phone the row then sticks too.
 * `end` stands before it.
 */
export function Toolbar({ bulk, end, children }: { bulk?: ReactNode; end?: ReactNode; children: ReactNode }) {
  const bar = useRef<HTMLDivElement>(null);
  // The table's header stays below this bar: tell the panel how high it is.
  useLayoutEffect(() => {
    const el = bar.current;
    const panel = el?.parentElement;
    if (!el || !panel || typeof ResizeObserver === "undefined") return;
    const watch = new ResizeObserver(() => panel.style.setProperty("--toolbar-h", `${el.offsetHeight}px`));
    watch.observe(el);
    return () => {
      watch.disconnect();
      panel.style.removeProperty("--toolbar-h");
    };
  }, []);
  return (
    <div
      ref={bar}
      data-testid="toolbar"
      className="top-12 z-[12] flex flex-wrap items-center gap-2 border-b border-line bg-surface px-3 py-2 first:rounded-t-lg max-lg:has-data-bulk-on:sticky sm:px-4 lg:sticky"
    >
      {children}
      <div className="ml-auto flex min-w-0 flex-wrap items-center justify-end gap-2 empty:hidden max-sm:w-full">
        {end}
        {bulk && <InToolbar.Provider value={true}>{bulk}</InToolbar.Provider>}
      </div>
    </div>
  );
}
