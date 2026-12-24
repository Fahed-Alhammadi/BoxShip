import { createContext, useLayoutEffect, useRef, type ReactNode } from "react";

/** True inside a Toolbar's bulk slot: BulkBar then draws itself as a bar in place, not floating. */
export const InToolbar = createContext(false);

/**
 * The row above a list: search first, then filters, inside the list's panel.
 * It stays under the top bar while the list scrolls. `bulk` (a BulkBar) lies
 * over the tools in the same cell once rows are ticked, so the list below
 * never moves; on a phone the bar then sticks too. `end` sits at the right.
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
      className="group/toolbar top-12 z-[12] grid rounded-t-lg border-b border-line bg-surface max-lg:has-data-bulk:sticky lg:sticky"
    >
      <div className="col-start-1 row-start-1 flex min-w-0 flex-wrap items-center gap-2 px-3 py-2 sm:px-4 group-has-data-bulk/toolbar:invisible">
        {children}
        {end && <div className="ml-auto flex items-center gap-2">{end}</div>}
      </div>
      {bulk && (
        <div className="col-start-1 row-start-1 grid min-w-0 empty:hidden">
          <InToolbar.Provider value={true}>{bulk}</InToolbar.Provider>
        </div>
      )}
    </div>
  );
}
