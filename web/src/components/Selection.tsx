import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { X } from "lucide-react";
import { Button } from "./ui";

const boxClass = "size-4 cursor-pointer align-middle accent-[var(--accent)] disabled:cursor-not-allowed";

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
    <th className="w-10 py-2.5 pr-0 pl-4">
      <input
        ref={ref}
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
    <td className="w-10 py-2 pr-0 pl-4">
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

/**
 * The bar above a list while rows are ticked: how many, the actions for
 * them (children) and a way out. While `progress` is set, the actions are
 * replaced by how far the running one has got.
 */
export function BulkBar({
  selection,
  noun,
  progress,
  children,
}: {
  selection: Selection;
  /** [singular, plural], e.g. ["container", "containers"]. */
  noun: readonly [string, string];
  progress?: BulkProgress | null;
  children: ReactNode;
}) {
  const n = selection.ids.length;
  if (n === 0 && !progress) return null;
  return (
    <div
      role="region"
      aria-label="Selected items"
      className="sticky top-17 z-10 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-md border border-accent/40 bg-accent-soft px-3 py-2 text-sm"
    >
      {progress ? (
        <p role="status" className="font-semibold">
          {progress.label}: {progress.done} of {progress.total}…
        </p>
      ) : (
        <>
          <p className="font-semibold">
            {n} {n === 1 ? noun[0] : noun[1]} selected
          </p>
          <div className="flex flex-wrap items-center gap-2">{children}</div>
          <Button variant="ghost" className="ml-auto" onClick={selection.clear}>
            <X aria-hidden="true" />
            Clear selection
          </Button>
        </>
      )}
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
  async function run<T>(label: string, done: string, items: readonly T[], name: (item: T) => string, work: (item: T) => Promise<unknown>) {
    if (items.length === 0 || progress) return;
    setProgress({ label, done: 0, total: items.length });
    report({ notice: null, error: null });
    try {
      const r = await runBulk(items, name, work, (n) => setProgress({ label, done: n, total: items.length }));
      report(bulkOutcome(done, noun, r));
    } finally {
      setProgress(null);
      selection.clear();
      onSettled();
    }
  }
  return { progress, run, busy: progress !== null };
}
