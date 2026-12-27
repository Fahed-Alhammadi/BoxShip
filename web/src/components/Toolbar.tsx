import { useLayoutEffect, useRef, type ReactNode } from "react";

/**
 * The row above a list: search first, then filters, inside the list's panel.
 * It stays under the top bar while the list scrolls. `bulk` is the BulkBar of
 * the list: it floats at the bottom of the window while rows are ticked.
 * `end` stands at the right.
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
    <>
      <div
        ref={bar}
        data-testid="toolbar"
        className="top-(--bar) z-[12] flex flex-wrap items-center gap-2 border-b border-line px-3 py-2.5 first:rounded-t-lg sm:px-4 lg:sticky lg:stick"
      >
        {children}
        {end && <div className="ml-auto flex min-w-0 flex-wrap items-center justify-end gap-2 empty:hidden max-sm:w-full">{end}</div>}
      </div>
      {bulk}
    </>
  );
}
