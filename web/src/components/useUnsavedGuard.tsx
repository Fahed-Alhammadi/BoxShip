import { useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { UNSAFE_NavigationContext, useLocation, type Navigator } from "react-router";
import { setPopHandler } from "../popGuard";
import { ConfirmDialog } from "./ConfirmDialog";

/** react-router's position in the history, kept in history.state. */
function historyIndex(): number | null {
  const idx = (window.history.state as { idx?: unknown } | null)?.idx;
  return typeof idx === "number" ? idx : null;
}

/** Sends pushes to another page through `ask`; returns the way back. Same-page links (tabs, anchors) pass. */
function interceptPush(navigator: Navigator, isHere: (path: string) => boolean, ask: (go: () => void) => void): () => void {
  const push = navigator.push;
  navigator.push = (to, state, opts) => {
    const path = typeof to === "string" ? to.replace(/[?#].*$/, "") : (to.pathname ?? "");
    if (path === "" || isHere(path)) push.call(navigator, to, state, opts);
    else ask(() => push.call(navigator, to, state, opts));
  };
  return () => {
    navigator.push = push;
  };
}

/**
 * Asks before unsaved work is left behind: links and other navigation in the
 * app, the browser's back and forward buttons, and closing or reloading the
 * tab. (react-router's own blocker needs a data router.)
 *
 * Render `dialog`. Call `release()` right before the page itself navigates on
 * purpose, e.g. after removing the thing being edited.
 */
export function useUnsavedGuard(dirty: boolean, what: string): { dialog: ReactNode; release: () => void } {
  const { navigator } = useContext(UNSAFE_NavigationContext);
  const { pathname } = useLocation();
  const [leave, setLeave] = useState<{ go: () => void } | null>(null);
  const released = useRef(false);

  useEffect(() => {
    if (!dirty) return;
    released.current = false;
    let at = historyIndex();
    let returning = false;
    const path = window.location.pathname;
    const ask = (go: () => void) => {
      if (released.current) go();
      else setLeave({ go });
    };
    const restorePush = interceptPush(navigator, (p) => p === pathname, ask);
    const onPop = (e: PopStateEvent) => {
      if (returning) {
        returning = false;
        e.stopImmediatePropagation();
        return;
      }
      if (released.current) return;
      const now = historyIndex();
      if (window.location.pathname === path) {
        at = now ?? at;
        return;
      }
      // The browser has moved already: go back to where the page is, then ask.
      e.stopImmediatePropagation();
      const delta = at !== null && now !== null && now !== at ? now - at : -1;
      returning = true;
      window.history.go(-delta);
      ask(() => window.history.go(delta));
    };
    const onUnload = (e: BeforeUnloadEvent) => {
      if (!released.current) e.preventDefault();
    };
    setPopHandler(onPop);
    window.addEventListener("beforeunload", onUnload);
    return () => {
      restorePush();
      setPopHandler(null);
      window.removeEventListener("beforeunload", onUnload);
    };
  }, [dirty, navigator, pathname]);

  return {
    release: () => {
      released.current = true;
    },
    dialog: leave && (
      <ConfirmDialog
        title="Leave without saving?"
        confirmLabel="Leave"
        cancelLabel="Stay"
        danger
        onCancel={() => setLeave(null)}
        onConfirm={() => {
          released.current = true;
          setLeave(null);
          leave.go();
        }}
      >
        <p>Your changes to {what} are not saved and will be lost.</p>
      </ConfirmDialog>
    ),
  };
}

/** Tells the page's guard whether the form called `form` has unsaved changes. */
export type ReportDirty = (form: string, dirty: boolean) => void;

/**
 * useUnsavedGuard for a page with several forms: there is one guard, since
 * only one can hold the back button, and each form reports to it with
 * useReportDirty.
 */
export function useFormsGuard(what: string): ReturnType<typeof useUnsavedGuard> & { report: ReportDirty } {
  const [dirty, setDirty] = useState<readonly string[]>([]);
  const report = useCallback<ReportDirty>(
    (form, on) => setDirty((list) => (list.includes(form) === on ? list : on ? [...list, form] : list.filter((f) => f !== form))),
    [],
  );
  return { ...useUnsavedGuard(dirty.length > 0, what), report };
}

export function useReportDirty(report: ReportDirty, form: string, dirty: boolean): void {
  useEffect(() => {
    report(form, dirty);
    return () => report(form, false);
  }, [report, form, dirty]);
}
