import { useCallback, useSyncExternalStore } from "react";

export type Theme = "light" | "dark";

const KEY = "boxship-theme";
const listeners = new Set<() => void>();
let override: Theme | null = null; // used when localStorage is unavailable

function stored(): Theme | null {
  try {
    const v = localStorage.getItem(KEY);
    if (v === "light" || v === "dark") return v;
  } catch {
    // storage blocked: fall through to the in-memory choice
  }
  return override;
}

function system(): Theme {
  return window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

export function currentTheme(): Theme {
  return stored() ?? system();
}

function apply() {
  document.documentElement.dataset.theme = currentTheme();
  listeners.forEach((l) => l());
}

/** Applies the saved or system theme, following system changes until the user picks one. */
export function initTheme(): void {
  apply();
  window.matchMedia?.("(prefers-color-scheme: dark)").addEventListener?.("change", () => {
    if (!stored()) apply();
  });
}

export function useTheme(): [Theme, () => void] {
  const theme = useSyncExternalStore((cb) => {
    listeners.add(cb);
    return () => listeners.delete(cb);
  }, currentTheme);
  const toggle = useCallback(() => {
    const next: Theme = currentTheme() === "dark" ? "light" : "dark";
    override = next;
    try {
      localStorage.setItem(KEY, next);
    } catch {
      // not persisted; the in-memory override still applies for this page view
    }
    apply();
  }, []);
  return [theme, toggle];
}
