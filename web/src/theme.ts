import { useCallback, useSyncExternalStore } from "react";

/** The theme the page is drawn in. */
export type Theme = "light" | "dark";
/** What the user picked: one of the two, or whatever the device uses. */
export type ThemeChoice = Theme | "system";

export const THEME_CHOICES: readonly ThemeChoice[] = ["dark", "light", "system"];

const KEY = "boxship-theme";
/** BoxShip follows the device (light or dark) until the user picks a theme. */
const DEFAULT_CHOICE: ThemeChoice = "system";
const listeners = new Set<() => void>();
let override: ThemeChoice | null = null; // used when localStorage is unavailable

function stored(): ThemeChoice | null {
  try {
    const v = localStorage.getItem(KEY);
    if (v === "light" || v === "dark" || v === "system") return v;
  } catch {
    // storage blocked: fall through to the in-memory choice
  }
  return override;
}

function system(): Theme {
  return window.matchMedia?.("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

export function currentChoice(): ThemeChoice {
  return stored() ?? DEFAULT_CHOICE;
}

export function currentTheme(): Theme {
  const choice = currentChoice();
  return choice === "system" ? system() : choice;
}

/**
 * The browser's own bar takes the colour of the bar under it. The page has one tag per
 * device theme; both are set, so a theme picked here wins over the device's.
 */
function paintBrowserBar() {
  const color = getComputedStyle(document.documentElement).getPropertyValue("--surface").trim();
  if (!color) return;
  document.querySelectorAll('meta[name="theme-color"]').forEach((m) => m.setAttribute("content", color));
}

function apply() {
  document.documentElement.dataset.theme = currentTheme();
  paintBrowserBar();
  listeners.forEach((l) => l());
}

function save(choice: ThemeChoice) {
  override = choice;
  try {
    localStorage.setItem(KEY, choice);
  } catch {
    // not persisted; the in-memory override still applies for this page view
  }
  apply();
}

/** Applies the saved theme, and follows the device while the choice is "system". */
export function initTheme(): void {
  apply();
  window.matchMedia?.("(prefers-color-scheme: dark)").addEventListener?.("change", () => {
    if (currentChoice() === "system") apply();
  });
}

function subscribe(cb: () => void) {
  listeners.add(cb);
  return () => listeners.delete(cb);
}

/** The theme in use, and a switch between light and dark. */
export function useTheme(): [Theme, () => void] {
  const theme = useSyncExternalStore(subscribe, currentTheme);
  const toggle = useCallback(() => save(currentTheme() === "dark" ? "light" : "dark"), []);
  return [theme, toggle];
}

/** The user's choice (dark, light or system), and how to change it. */
export function useThemeChoice(): [ThemeChoice, (choice: ThemeChoice) => void] {
  const choice = useSyncExternalStore(subscribe, currentChoice);
  return [choice, save];
}
