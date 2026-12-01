import { useRef, type KeyboardEvent, type ReactNode } from "react";
import { useSearchParams } from "react-router";

export interface TabItem<T extends string = string> {
  id: T;
  label: string;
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

/** WAI-ARIA tab list: arrow keys, Home and End move between tabs. */
export function Tabs<T extends string>({ tabs, active, onChange, label, idPrefix = "tab" }: TabsProps<T>) {
  const refs = useRef<(HTMLButtonElement | null)[]>([]);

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
    <div role="tablist" aria-label={label} className="flex gap-5 overflow-x-auto border-b border-line">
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
            className={`-mb-px shrink-0 cursor-pointer border-b-2 px-0.5 py-2.5 text-[13px] font-medium whitespace-nowrap transition-colors ${
              selected ? "border-accent text-fg" : "border-transparent text-muted hover:text-fg"
            }`}
          >
            {t.label}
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
