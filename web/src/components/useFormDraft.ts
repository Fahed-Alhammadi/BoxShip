import { useState } from "react";

type Value = string | boolean;

interface Edit {
  value: Value;
  /** The server's value when the user first touched the field. */
  base: Value;
}

/**
 * A form over values the server owns. Only the fields the user touched are
 * kept, laid over the current server values: a refetch updates every other
 * field on screen and never the user's own text, and a save sends only what
 * the user changed. A touched field whose server value changed meanwhile is
 * a conflict: the form asks (ChangedMeanwhile) instead of choosing.
 */
export function useFormDraft<T extends { [K in keyof T]: Value }>(server: T) {
  type Edits = { [K in keyof T]?: Edit };
  const [edits, setEdits] = useState<Edits>({});
  const keys = Object.keys(server) as (keyof T)[];
  // The server has the user's value now (saved here or elsewhere): the edit is done.
  if (keys.some((k) => edits[k]?.value === server[k])) {
    setEdits(Object.fromEntries(Object.entries(edits).filter(([k, e]) => (e as Edit).value !== server[k as keyof T])) as Edits);
  }
  const value = { ...server };
  for (const k of keys) if (edits[k]) value[k] = edits[k].value as T[typeof k];
  const changed = keys.filter((k) => value[k] !== server[k]);
  const conflicts = changed.filter((k) => edits[k] && edits[k].base !== server[k]);

  const set = (patch: Partial<T>) =>
    setEdits((old) => {
      const next = { ...old };
      for (const k of Object.keys(patch) as (keyof T)[]) {
        const v = patch[k] as Value;
        // The same as on the server: nothing to keep, the field follows it again.
        if (v === server[k]) delete next[k];
        else next[k] = { value: v, base: old[k]?.base ?? server[k] };
      }
      return next;
    });

  return {
    /** What the form shows. */
    value,
    /** Fields that differ from the server's values: what a save sends. */
    changed,
    dirty: changed.length > 0,
    conflicts,
    set,
    /** Forgets every edit. */
    reset: () => setEdits({}),
    /**
     * After a save: `sent` is what the form held when it was sent, `now` the
     * server's answer. What the user typed in the meantime stays.
     */
    saved: (sent: T, now: T) =>
      setEdits((old) => {
        const next: Edits = {};
        for (const k of keys) {
          const e = old[k];
          if (e && e.value !== sent[k]) next[k] = { value: e.value, base: now[k] };
        }
        return next;
      }),
    /** Conflicts: take the server's values. */
    takeTheirs: () =>
      setEdits((old) => {
        const next = { ...old };
        for (const k of conflicts) delete next[k];
        return next;
      }),
    /** Conflicts: keep the user's values; the next save writes them. */
    keepMine: () =>
      setEdits((old) => {
        const next = { ...old };
        for (const k of conflicts) next[k] = { value: old[k]!.value, base: server[k] };
        return next;
      }),
  };
}

/** The picked fields of an object, e.g. the changed ones for a save. */
export function pick<T extends object, K extends keyof T>(v: T, keys: readonly K[]): Partial<T> {
  const out: Partial<T> = {};
  for (const k of keys) out[k] = v[k];
  return out;
}
