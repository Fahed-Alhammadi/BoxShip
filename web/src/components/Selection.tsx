import { useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { X } from "lucide-react";
import { toast } from "../toast";
import { InToolbar } from "./Toolbar";
import { inDialog } from "./useFocusOnLeave";
import { useMounted } from "./useMounted";
import { Button } from "./ui";

const boxClass = "size-4 cursor-pointer align-middle disabled:cursor-not-allowed";

export interface Selection {
  /** Chosen rows that are on screen now, in the order shown. */
  ids: string[];
  has: (id: string) => boolean;
  toggle: (id: string) => void;
  /** All rows on screen are chosen. */
  all: boolean;
  /** Some, but not all. */
  some: boolean;
  toggleAll: () => void;
  clear: () => void;
}

/**
 * Which rows of a list are ticked. Only rows in `visible` count: a row that a
 * search or filter hides, or that is gone from the host, is never acted on.
 */
export function useSelection(visible: readonly string[]): Selection {
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const ids = useMemo(() => visible.filter((id) => picked.has(id)), [visible, picked]);
  const toggle = useCallback((id: string) => {
    setPicked((old) => {
      const next = new Set(old);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }, []);
  const clear = useCallback(() => setPicked(new Set()), []);
  const all = visible.length > 0 && ids.length === visible.length;
  const toggleAll = () => setPicked(all ? new Set() : new Set(visible));
  return { ids, has: (id) => picked.has(id), toggle, all, some: ids.length > 0 && !all, toggleAll, clear };
}

/** Header cell with the "select all" box. `noun` is the plural, e.g. "containers". */
export function SelectAllCell({ selection, noun, disabled }: { selection: Selection; noun: string; disabled?: boolean }) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = selection.some;
  }, [selection.some]);
  return (
    <th scope="col" className="h-9 w-10 pr-0 pl-4">
      <input
        ref={ref}
        data-select-all=""
        type="checkbox"
        className={boxClass}
        aria-label={`Select all ${noun}`}
        checked={selection.all}
        disabled={disabled}
        onChange={selection.toggleAll}
      />
    </th>
  );
}

/** Row cell with the row's box. Without `id` the row cannot be chosen and the cell stays empty. */
export function SelectCell({ selection, id, name }: { selection: Selection; id?: string; name: string }) {
  return (
    <td data-select="" data-line="1" className="h-10 w-10 pr-0 pl-4">
      {id !== undefined && (
        <input
          type="checkbox"
          className={boxClass}
          aria-label={`Select ${name}`}
          checked={selection.has(id)}
          onChange={() => selection.toggle(id)}
        />
      )}
    </td>
  );
}

/** The list's "select all" box; where rows take two lines it is out of sight, so the first row's box. */
function selectAllBox(bar: HTMLElement): HTMLElement | null {
  const list = bar.closest("section");
  return list?.querySelector<HTMLElement>(list.querySelector("[data-stacked]") ? "[data-select] input" : "[data-select-all]") ?? null;
}

/**
 * The actions for the ticked rows of a list (children), how many there are
 * and a way out. As the `bulk` of a Toolbar the buttons always show, joined to
 * one group, and are off while nothing is ticked; on its own it is a bar that
 * floats at the bottom of the window while rows are ticked. While `progress`
 * is set, it says how far the running action has got.
 */
export function BulkBar(props: BulkBarProps) {
  const inToolbar = useContext(InToolbar);
  const show = props.selection.ids.length > 0 || Boolean(props.progress);
  if (inToolbar) return <BulkGroup {...props} />;
  if (!show) return null;
  return (
    <FloatingBar>
      <BulkBarBody {...props} />
    </FloatingBar>
  );
}

/** The bulk actions in a Toolbar: how many rows are ticked, then the buttons side by side. */
function BulkGroup({ selection, noun, progress, children }: BulkBarProps) {
  const n = selection.ids.length;
  const on = n > 0 || Boolean(progress);
  // The buttons switch off when the selection goes: the keyboard then goes on at the list's own box.
  const bar = useRef<HTMLDivElement>(null);
  const held = useRef(false);
  useEffect(() => {
    if (on) {
      // Not the other way round: a button that switches off while its action runs drops the focus.
      if (bar.current?.contains(document.activeElement)) held.current = true;
      return;
    }
    const at = document.activeElement;
    if (held.current && bar.current && (!at || at === document.body || bar.current.contains(at))) selectAllBox(bar.current)?.focus({ preventScroll: true });
    held.current = false;
  });
  return (
    <div
      ref={bar}
      onFocus={() => {
        held.current = true;
      }}
      onBlur={(e) => {
        const el = e.target as HTMLElement;
        const next = e.relatedTarget;
        if (next ? !e.currentTarget.contains(next) && !inDialog(next) : el.isConnected && !el.matches(":disabled")) held.current = false;
      }}
      role="group"
      aria-label="Selected items"
      data-bulk-on={on ? "" : undefined}
      className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 text-sm max-sm:w-full"
    >
      {progress ? (
        <p role="status" className="figures font-medium">
          {progress.label}: {progress.done} of {progress.total}…
        </p>
      ) : (
        n > 0 && (
          <p className="figures flex items-center gap-1 font-medium">
            <span>
              {n} {n === 1 ? noun[0] : noun[1]} selected
            </span>
            <button
              type="button"
              aria-label="Clear selection"
              title="Clear selection"
              onClick={selection.clear}
              className="inline-flex size-10 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-idle-bg hover:text-fg lg:size-7"
            >
              <X aria-hidden="true" className="size-4" />
            </button>
          </p>
        )
      )}
      <fieldset
        disabled={!on || Boolean(progress)}
        className="flex min-w-0 max-sm:w-full [&>.btn]:-ml-px [&>.btn]:rounded-none [&>.btn:first-child]:ml-0 [&>.btn:first-child]:rounded-l-md [&>.btn:focus-visible]:z-[1] [&>.btn:last-child]:rounded-r-md max-sm:[&>.btn]:flex-1 max-sm:[&>.btn]:px-1 max-sm:[&>.btn>svg]:hidden"
      >
        <legend className="sr-only">Actions for the ticked {noun[1]}</legend>
        {children}
      </fieldset>
    </div>
  );
}

interface BulkBarProps {
  selection: Selection;
  /** [singular, plural], e.g. ["container", "containers"]. */
  noun: readonly [string, string];
  progress?: BulkProgress | null;
  children: ReactNode;
}

function BulkBarBody({ selection, noun, progress, children }: BulkBarProps) {
  const n = selection.ids.length;
  if (progress)
    return (
      <p role="status" className="figures font-medium">
        {progress.label}: {progress.done} of {progress.total}…
      </p>
    );
  return (
    <>
      <p className="figures font-medium">
        {n} {n === 1 ? noun[0] : noun[1]} selected
      </p>
      <div className="order-2 flex flex-wrap items-center gap-2 max-sm:w-full max-sm:[&>.btn]:flex-1 max-sm:[&>.btn]:px-1 max-lg:[&>.btn>svg]:hidden sm:order-none">{children}</div>
      <Button variant="ghost" className="order-1 ml-auto sm:order-none" onClick={selection.clear}>
        <X aria-hidden="true" />
        <span className="sm:max-md:sr-only">Clear selection</span>
      </Button>
    </>
  );
}

/** The bar at the bottom of the window, centred on the page. */
function FloatingBar({ children }: { children: ReactNode }) {
  const bar = useRef<HTMLDivElement>(null);
  // Room below the list, so that its last rows can be scrolled clear of the bar.
  useEffect(() => {
    const el = bar.current;
    const main = el?.closest("main");
    if (!el || !main) return;
    const before = main.style.paddingBottom;
    main.style.paddingBottom = "8rem";
    // Centred on the page, not on the window: the side menu would cover it.
    const place = () => {
      const page = main.getBoundingClientRect();
      el.style.left = `${Math.max(0, page.left) + 12}px`;
      el.style.right = `${Math.max(0, document.documentElement.clientWidth - page.right) + 12}px`;
    };
    place();
    const watch = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(place);
    watch?.observe(main);
    return () => {
      watch?.disconnect();
      main.style.paddingBottom = before;
    };
  }, []);
  return (
    <div
      ref={bar}
      role="region"
      aria-label="Selected items"
      className="fixed inset-x-3 bottom-3 z-20 !my-0 mx-auto flex w-fit flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-accent/40 bg-surface px-4 py-2.5 text-sm shadow-pop sm:bottom-5"
    >
      {children}
    </div>
  );
}

export interface BulkProgress {
  label: string;
  done: number;
  total: number;
}

export interface BulkResult {
  ok: number;
  failed: { name: string; error: string }[];
}

/**
 * Runs `work` on each item, one after the other (an engine handles them in
 * order anyway, and one failure must not stop the rest).
 */
export async function runBulk<T>(
  items: readonly T[],
  name: (item: T) => string,
  work: (item: T) => Promise<unknown>,
  onProgress?: (done: number) => void,
): Promise<BulkResult> {
  const result: BulkResult = { ok: 0, failed: [] };
  for (const [i, item] of items.entries()) {
    onProgress?.(i);
    try {
      await work(item);
      result.ok++;
    } catch (err) {
      result.failed.push({ name: name(item), error: err instanceof Error ? err.message : String(err) });
    }
  }
  return result;
}

/** "Removed 3 images." and, for the ones that failed, one line each. */
export function bulkOutcome(done: string, noun: readonly [string, string], r: BulkResult): { notice: string | null; error: string | null } {
  const notice = r.ok > 0 ? `${done} ${r.ok} ${r.ok === 1 ? noun[0] : noun[1]}.` : null;
  const error =
    r.failed.length > 0
      ? `${r.failed.length} ${r.failed.length === 1 ? noun[0] : noun[1]} failed. ${r.failed.map((f) => `${f.name}: ${f.error}`).join(" · ")}`
      : null;
  return { notice, error };
}

/** Runs bulk actions for a page: tracks progress, then reports and clears the selection. */
export function useBulk(
  selection: Selection,
  noun: readonly [string, string],
  report: (outcome: { notice: string | null; error: string | null }) => void,
  onSettled: () => void,
) {
  const [progress, setProgress] = useState<BulkProgress | null>(null);
  const mounted = useMounted();
  async function run<T>(label: string, done: string, items: readonly T[], name: (item: T) => string, work: (item: T) => Promise<unknown>) {
    if (items.length === 0 || progress) return;
    setProgress({ label, done: 0, total: items.length });
    report({ notice: null, error: null });
    try {
      const r = await runBulk(items, name, work, (n) => setProgress({ label, done: n, total: items.length }));
      const outcome = bulkOutcome(done, noun, r);
      if (mounted.current) report(outcome);
      else {
        // The user has moved on: say it where they are now.
        if (outcome.notice) toast(outcome.notice);
        if (outcome.error) toast(outcome.error, { tone: "bad" });
      }
    } finally {
      setProgress(null);
      selection.clear();
      onSettled();
    }
  }
  return { progress, run, busy: progress !== null };
}
