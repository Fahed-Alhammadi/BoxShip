import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { useSearchParams } from "react-router";

export interface TabItem<T extends string = string> {
  id: T;
  label: string;
  /** How many things the tab holds, when that is known. */
  count?: number;
}

/**
 * The active tab kept in the URL query (`?tab=` by default), so tabs survive
 * a reload and can be linked to. Unknown values fall back to the first tab.
 * Other query parameters are kept when the tab changes.
 */
export function useTabParam<T extends string>(ids: readonly T[], param = "tab"): [T, (id: T) => void] {
  const [params, setParams] = useSearchParams();
  const raw = params.get(param);
  const active = (ids as readonly string[]).includes(raw ?? "") ? (raw as T) : ids[0];
  const setActive = (id: T) => {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (id === ids[0]) next.delete(param);
        else next.set(param, id);
        return next;
      },
      { replace: true },
    );
  };
  return [active, setActive];
}

interface TabsProps<T extends string> {
  tabs: readonly TabItem<T>[];
  active: T;
  onChange: (id: T) => void;
  /** Accessible name of the tab list. */
  label: string;
  /** id prefix linking tabs to the panel (TabPanel with the same prefix). */
  idPrefix?: string;
}

const FADE_PX = 32;

/** Fades the edges behind which there are more tabs. */
function fade(more: string): string {
  const left = more === "right" ? "black 0" : `transparent 0, black ${FADE_PX}px`;
  const right = more === "left" ? "black 100%" : `black calc(100% - ${FADE_PX}px), transparent 100%`;
  return `linear-gradient(to right, ${left}, ${right})`;
}

/** WAI-ARIA tab list: arrow keys, Home and End move between tabs. */
export function Tabs<T extends string>({ tabs, active, onChange, label, idPrefix = "tab" }: TabsProps<T>) {
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const list = useRef<HTMLDivElement>(null);
  // On which sides more tabs are out of sight: that edge fades.
  const [more, setMore] = useState("");
  const measure = useCallback(() => {
    const el = list.current;
    if (!el) return;
    const before = el.scrollLeft > 2;
    const after = el.scrollWidth - el.clientWidth - el.scrollLeft > 2;
    setMore(before && after ? "both" : before ? "left" : after ? "right" : "");
  }, []);
  useEffect(() => {
    const el = list.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    // Its own width, and that of the tabs (a count that arrives).
    const watch = new ResizeObserver(measure);
    watch.observe(el);
    for (const tab of el.children) watch.observe(tab);
    return () => watch.disconnect();
  }, [measure, tabs.length]);
  // The current tab is in view, with a bit of the next one. Only the row scrolls, never the page.
  useEffect(() => {
    const el = list.current;
    const tab = el?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!el || !tab) return;
    const room = FADE_PX + 8;
    const left = tab.offsetLeft - el.offsetLeft;
    if (left - room < el.scrollLeft) el.scrollLeft = left - room;
    else if (left + tab.offsetWidth + room > el.scrollLeft + el.clientWidth) el.scrollLeft = left + tab.offsetWidth + room - el.clientWidth;
  }, [active]);

  function onKeyDown(e: KeyboardEvent, i: number) {
    let next = -1;
    if (e.key === "ArrowRight") next = (i + 1) % tabs.length;
    else if (e.key === "ArrowLeft") next = (i - 1 + tabs.length) % tabs.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = tabs.length - 1;
    if (next < 0) return;
    e.preventDefault();
    onChange(tabs[next].id);
    refs.current[next]?.focus();
  }

  return (
    <div
      ref={list}
      role="tablist"
      aria-label={label}
      onScroll={measure}
      data-more={more || undefined}
      style={more ? { maskImage: fade(more) } : undefined}
      className="flex w-fit max-w-full gap-0.5 overflow-x-auto rounded-full border border-line bg-surface-2 p-1"
    >
      {tabs.map((t, i) => {
        const selected = t.id === active;
        return (
          <button
            key={t.id}
            ref={(el) => {
              refs.current[i] = el;
            }}
            type="button"
            role="tab"
            id={`${idPrefix}-${t.id}`}
            aria-selected={selected}
            aria-controls={`${idPrefix}-panel`}
            tabIndex={selected ? 0 : -1}
            onClick={() => onChange(t.id)}
            onKeyDown={(e) => onKeyDown(e, i)}
            className={`h-9 shrink-0 cursor-pointer rounded-full px-4 text-sm font-semibold whitespace-nowrap transition-colors focus-visible:-outline-offset-2 lg:h-8 ${
              selected ? "bg-solid text-fg shadow-sm ring-1 ring-line-strong" : "text-muted hover:text-fg"
            }`}
          >
            {t.label}
            {t.count !== undefined && (
              <>
                {" "}
                <span className="figures ml-0.5 text-xs text-muted">{t.count}</span>
              </>
            )}
          </button>
        );
      })}
    </div>
  );
}

/** The panel shown for the active tab. */
export function TabPanel({ active, idPrefix = "tab", children }: { active: string; idPrefix?: string; children: ReactNode }) {
  return (
    <div role="tabpanel" id={`${idPrefix}-panel`} aria-labelledby={`${idPrefix}-${active}`} className="pt-4">
      {children}
    </div>
  );
}
