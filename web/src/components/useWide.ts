import { useSyncExternalStore } from "react";

/** Tailwind's `xl`: from here on the settings menu stands beside the page (SettingsFrame). */
const QUERY = "(min-width: 1280px)";

function subscribe(cb: () => void): () => void {
  const m = window.matchMedia?.(QUERY);
  m?.addEventListener("change", cb);
  return () => m?.removeEventListener("change", cb);
}

/** Whether the window is at least 1280 px wide. */
export function useWide(): boolean {
  return useSyncExternalStore(subscribe, () => window.matchMedia?.(QUERY).matches ?? false);
}
