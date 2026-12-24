import { useCallback, useLayoutEffect, useRef, useState, type ReactNode } from "react";

/**
 * How much room a table has. "wide" is also what a page gets where nothing
 * can be measured (tests).
 */
export type TableMode = "stacked" | "tight" | "wide";

/**
 * The box around a list's table. It measures itself, not the window, so the
 * folded menu counts too:
 * - below `stackBelow` px each row becomes two lines (see index.css:
 *   `data-line`, `data-select`, `data-grow` on the cells);
 * - while the table fits, the header stays in view under the top bar;
 * - a table that does not fit scrolls sideways inside the box, never the page.
 * With a function as child, a page can leave things out in "tight" (below
 * `wideFrom` px) or "stacked".
 */
export function TableFrame({
  stackBelow = 0,
  wideFrom = 0,
  className = "",
  children,
}: {
  stackBelow?: number;
  wideFrom?: number;
  className?: string;
  children: ReactNode | ((mode: TableMode) => ReactNode);
}) {
  const box = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState<{ mode: TableMode; fit: boolean }>({ mode: "wide", fit: false });

  const measure = useCallback(() => {
    const el = box.current;
    if (!el || el.clientWidth === 0) return;
    const w = el.clientWidth;
    const mode: TableMode = w < stackBelow ? "stacked" : w < wideFrom ? "tight" : "wide";
    const inner = el.querySelector("table");
    // One pixel of slack for rounding.
    const fit = mode === "stacked" || !inner || inner.offsetWidth <= w + 1;
    setSize((s) => (s.mode === mode && s.fit === fit ? s : { mode, fit }));
  }, [stackBelow, wideFrom]);

  // After every render (rows may have become wider) and with every resize.
  useLayoutEffect(measure);
  useLayoutEffect(() => {
    if (!box.current || typeof ResizeObserver === "undefined") return;
    const watch = new ResizeObserver(measure);
    watch.observe(box.current);
    return () => watch.disconnect();
  }, [measure]);

  return (
    <div
      ref={box}
      data-stacked={size.mode === "stacked" || undefined}
      data-fit={size.fit || undefined}
      className={`${size.fit ? "" : "overflow-x-auto"} ${className}`}
    >
      {typeof children === "function" ? children(size.mode) : children}
    </div>
  );
}
