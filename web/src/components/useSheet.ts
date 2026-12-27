import { useCallback, type MouseEvent } from "react";
import { useSearchParams } from "react-router";

/** What the container sheet shows; the page of the container has a few more tabs. */
export const SHEET_TABS = ["overview", "logs", "stats", "console", "inspect"] as const;
export type SheetTab = (typeof SHEET_TABS)[number];

/** `?inspect=<name>` opens the sheet, `?view=` picks its tab: a sheet survives a reload, can be linked to, and the browser's Back closes it. */
const WHO = "inspect";
const VIEW = "view";

export interface Sheet {
  /** The container in the sheet, by its name; null while it is closed. */
  container: string | null;
  tab: SheetTab;
  open: (container: string, tab?: SheetTab) => void;
  setTab: (tab: SheetTab) => void;
  /** The same container under another name (it was renamed). */
  rename: (container: string) => void;
  close: () => void;
}

/** The container sheet of a host's pages (ContainerSheet, drawn by HostLayout): what is open in it, and how to open another. */
export function useSheet(): Sheet {
  const [params, setParams] = useSearchParams();
  const raw = params.get(VIEW);
  const change = useCallback(
    (container: string | null, tab: SheetTab, replace: boolean) =>
      setParams(
        (old) => {
          const next = new URLSearchParams(old);
          next.delete(WHO);
          next.delete(VIEW);
          if (container) next.set(WHO, container);
          if (container && tab !== "overview") next.set(VIEW, tab);
          return next;
        },
        { replace },
      ),
    [setParams],
  );
  const container = params.get(WHO);
  const tab = SHEET_TABS.find((t) => t === raw) ?? "overview";
  return {
    container,
    tab,
    open: (name, t = "overview") => change(name, t, false),
    setTab: (t) => change(container, t, true),
    rename: (name) => change(name, tab, true),
    close: () => change(null, "overview", true),
  };
}

/** A plain click: one that would open a new tab or window is left to the browser. */
export function plainClick(e: MouseEvent): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && !e.defaultPrevented;
}
