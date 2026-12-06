import type { QueryClient } from "@tanstack/react-query";
import { onChange } from "./client";

/**
 * Query families that show engine state (lists, counts, update status).
 * After any change made through the API they are fetched again, so a
 * prune, a removal or an update shows at once, in every place on screen,
 * without a reload. Only queries in use are fetched again.
 */
export const LIVE_FAMILIES = new Set([
  "overview",
  "containers",
  "images",
  "volumes",
  "networks",
  "stacks",
  "updates",
  "disk-usage",
  "hosts",
]);

/** Paths whose success changes nothing on screen (sign-in, settings forms keep their own state). */
const QUIET = /^\/(auth|account)\//;

/**
 * Refreshes the live query families shortly after each change (one
 * refresh for a burst, e.g. a bulk action). Returns a function that stops it.
 */
export function startLiveRefresh(queryClient: QueryClient, delayMs = 150): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined;
  onChange((_method, path) => {
    if (QUIET.test(path)) return;
    clearTimeout(timer);
    timer = setTimeout(() => {
      void queryClient.invalidateQueries({
        predicate: (q) => typeof q.queryKey[0] === "string" && LIVE_FAMILIES.has(q.queryKey[0]),
      });
    }, delayMs);
  });
  return () => {
    clearTimeout(timer);
    onChange(null);
  };
}
