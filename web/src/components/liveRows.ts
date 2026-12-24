// What a list needs when its rows change by themselves: mark what changed,
// keep the rows still while the user works with them, and know which row is
// waiting for its own action.
import { useCallback, useEffect, useState } from "react";

/** How long a changed row stays marked (the length of the fade in index.css). */
export const MARK_MS = 1_500;

const NONE: ReadonlySet<string> = new Set();

/**
 * The rows that appeared or changed since the last answer, for
 * `data-live` on the row; each is marked for a moment. `rows` is the whole
 * list, not the filtered one (a filter is not a change), and undefined until
 * it has loaded: the first answer marks nothing. `sign` sums up what counts
 * as a change; pass a function defined outside the component.
 */
export function useChangedRows<T extends { id: string }>(rows: readonly T[] | undefined, sign: (row: T) => string): ReadonlySet<string> {
  const [seen, setSeen] = useState<{ rows: readonly T[] | undefined; signs: ReadonlyMap<string, string> | null; marked: ReadonlySet<string> }>({
    rows: undefined,
    signs: null,
    marked: NONE,
  });
  if (rows && rows !== seen.rows) {
    const signs = new Map(rows.map((r) => [r.id, sign(r)]));
    const fresh = seen.signs ? [...signs].filter(([id, s]) => seen.signs!.get(id) !== s).map(([id]) => id) : [];
    setSeen({ rows, signs, marked: fresh.length > 0 ? new Set([...seen.marked, ...fresh]) : seen.marked });
  }
  const { marked } = seen;
  useEffect(() => {
    if (marked.size === 0) return;
    const t = setTimeout(() => setSeen((s) => (s.marked === marked ? { ...s, marked: NONE } : s)), MARK_MS);
    return () => clearTimeout(t);
  }, [marked]);
  return marked;
}

const sameList = (a: readonly string[], b: readonly string[]) => a.length === b.length && a.every((x, i) => x === b[i]);

/**
 * The IDs to show, in order. While `hold` is set (a menu is open, rows are
 * ticked) rows stay where they are, also one that a filter or the sorting
 * would now move or hide; new rows go to the end and only rows that are
 * gone (`exists`) leave. A new `view` (the user changed a filter or the
 * sorting) always applies at once.
 */
export function useHeldOrder(ids: readonly string[], exists: (id: string) => boolean, hold: boolean, view: string): readonly string[] {
  const [last, setLast] = useState<{ view: string; ids: readonly string[] }>({ view, ids });
  let next = ids;
  if (hold && last.view === view) {
    const kept = last.ids.filter(exists);
    const had = new Set(kept);
    next = [...kept, ...ids.filter((id) => !had.has(id))];
  }
  if (last.view === view && sameList(last.ids, next)) return last.ids;
  setLast({ view, ids: next });
  return next;
}

/**
 * Every ID that was in `ids` since the user chose this `view` (the filters).
 * A list filtered by state keeps these rows: one that is stopped while "Only
 * running" is on stays where it is and can be started again.
 */
export function useSeenRows(ids: readonly string[], view: string): ReadonlySet<string> {
  const [seen, setSeen] = useState<{ view: string; ids: ReadonlySet<string> }>({ view, ids: new Set(ids) });
  if (seen.view === view && ids.every((id) => seen.ids.has(id))) return seen.ids;
  const next = new Set(seen.view === view ? [...seen.ids, ...ids] : ids);
  setSeen({ view, ids: next });
  return next;
}

/** Which rows wait for an action, with the word to show ("Stopping…"). Other rows stay usable. */
export function usePendingRows(): {
  pending: ReadonlyMap<string, string>;
  begin: (ids: readonly string[], label: string) => void;
  end: (id: string) => void;
} {
  const [pending, setPending] = useState<ReadonlyMap<string, string>>(new Map());
  const begin = useCallback(
    (ids: readonly string[], label: string) => setPending((p) => new Map([...p, ...ids.map((id) => [id, label] as const)])),
    [],
  );
  const end = useCallback(
    (id: string) =>
      setPending((p) => {
        const n = new Map(p);
        n.delete(id);
        return n;
      }),
    [],
  );
  return { pending, begin, end };
}
