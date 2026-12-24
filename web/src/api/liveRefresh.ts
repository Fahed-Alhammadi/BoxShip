import type { QueryClient } from "@tanstack/react-query";
import { onChange } from "./client";
import { cancelRefresh, hostFamilies, refreshSoon, type Refresh } from "./refresh";

/** The queries that a successful change at `path` (without /api) may have touched. */
export function refreshesFor(path: string): Refresh[] {
  const [area, id] = path.split("?")[0].split("/").filter(Boolean);
  const hosts: Refresh[] = [{ key: ["hosts"] }, { key: ["updates", "summary"] }, { key: ["metrics", "summary"] }];
  switch (area) {
    // Sign-in and the account pages keep their own state.
    case "auth":
    case "account":
      return [];
    case "hosts":
      if (!id) return hosts;
      return [...hostFamilies(decodeURIComponent(id)), ...hosts, { key: ["host-access"] }];
    case "users":
    case "teams":
      return [{ key: ["users"] }, { key: ["teams"] }, { key: ["host-access"] }];
    case "registries":
      return [{ key: ["registries"] }];
    case "settings":
      return [{ key: ["settings"] }, { key: ["templates"] }, { key: ["updates"] }, { key: ["metrics"] }];
    case "templates":
      return [{ key: ["templates"] }];
    case "metrics":
      return [{ key: ["metrics"] }];
    default:
      // /updates, /agents, /system: BoxShip's own updates, checks of every host, backups.
      return [{ key: ["updates"] }, { key: ["system"] }, { key: ["hosts"] }];
  }
}

/**
 * Refreshes what is on screen shortly after each change made in this tab, so
 * it shows at once also while the live stream is cut. The live stream says
 * the same about changes made elsewhere; both share one merging queue.
 * Returns a function that stops it.
 */
export function startLiveRefresh(queryClient: QueryClient, delayMs?: number): () => void {
  onChange((_method, path) => refreshSoon(queryClient, refreshesFor(path), delayMs));
  return () => {
    onChange(null);
    cancelRefresh(queryClient);
  };
}
