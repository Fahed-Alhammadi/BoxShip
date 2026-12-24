// Which queries a change touches, and the one place that fetches them again.
import type { Query, QueryClient } from "@tanstack/react-query";

/** Queries to refresh: every key that starts with `key`. */
export interface Refresh {
  key: readonly unknown[];
  /** Only this key, not the ones below it. */
  exact?: boolean;
  /** Mark as old but do not fetch now (expensive reads: disk use). */
  staleOnly?: boolean;
  /** A further condition on the query. */
  where?: (q: Query) => boolean;
}

/**
 * Never fetched again because something changed: the container form (its spec
 * is read once, on purpose), a volume's open folder and GPU facts (each read
 * starts a helper container) and disk use (slow to measure).
 */
const NEVER = new Set<unknown>(["container-spec", "volume-files", "gpus", "disk-usage", "adopt-preview"]);

/** Everything BoxShip shows about one host's engine. */
export function hostFamilies(hostId: string): Refresh[] {
  return [
    ...["containers", "container", "stacks", "images", "networks", "volumes", "overview"].map((f) => ({ key: [f, hostId] })),
    { key: ["updates", "host", hostId] },
    { key: ["disk-usage", hostId], staleOnly: true },
  ];
}

export function matches(r: Refresh, q: Query): boolean {
  const k = q.queryKey;
  if (r.exact ? k.length !== r.key.length : k.length < r.key.length) return false;
  return r.key.every((part, i) => part === k[i]) && (r.where?.(q) ?? true);
}

/** Changes that arrive within this time become one round of requests. */
export const MERGE_MS = 100;

const waiting = new WeakMap<QueryClient, { list: Refresh[]; timer: ReturnType<typeof setTimeout> }>();

/** Fetches the queries in use that match, after a short wait that merges a burst. */
export function refreshSoon(qc: QueryClient, what: Refresh[], delayMs = MERGE_MS): void {
  if (what.length === 0) return;
  const w = waiting.get(qc);
  if (w) {
    w.list.push(...what);
    return;
  }
  const entry = {
    list: [...what],
    timer: setTimeout(() => {
      waiting.delete(qc);
      flush(qc, entry.list);
    }, delayMs),
  };
  waiting.set(qc, entry);
}

/** Drops what refreshSoon still has waiting. */
export function cancelRefresh(qc: QueryClient): void {
  clearTimeout(waiting.get(qc)?.timer);
  waiting.delete(qc);
}

function flush(qc: QueryClient, list: Refresh[]): void {
  const now = list.filter((r) => !r.staleOnly);
  const later = list.filter((r) => r.staleOnly);
  if (later.length > 0) void qc.invalidateQueries({ predicate: (q) => later.some((r) => matches(r, q)), refetchType: "none" });
  if (now.length === 0) return;
  const predicate = (q: Query) => now.some((r) => matches(r, q));
  // A request under way may have read the state from before the change. It is
  // not cancelled (on a slow host a steady flow of events would then never let
  // one finish); the query is fetched once more after it.
  const busy = new Set(
    qc
      .getQueryCache()
      .findAll({ predicate, type: "active" })
      .filter((q) => q.state.fetchStatus === "fetching")
      .map((q) => q.queryHash),
  );
  void qc.invalidateQueries({ predicate }, { cancelRefetch: false }).then(() => {
    if (busy.size > 0) refreshSoon(qc, [{ key: [], where: (q) => busy.has(q.queryHash) }]);
  });
}

/**
 * Everything on screen, except what is never refreshed by itself (after a gap
 * in the live stream, and "Refresh all"). `since`: what was read after that
 * moment, or is being read now, is new enough.
 */
export function refreshAll(qc: QueryClient, since?: number): Promise<void> {
  return qc.invalidateQueries(
    { predicate: (q) => !NEVER.has(q.queryKey[0]) && (since === undefined || q.state.dataUpdatedAt < since) },
    { cancelRefetch: since === undefined },
  );
}
