// Short messages about something that finished, shown in one place whatever
// page is open (components/ToastArea.tsx). Kept outside React, so an
// operation can report its end after the user has left the page it began on.
import { useSyncExternalStore } from "react";

export interface Toast {
  id: number;
  tone: "ok" | "bad";
  text: string;
  /** Only read aloud: the page already shows what happened. */
  quiet?: boolean;
  /** Where to look at the result. */
  link?: { to: string; label: string };
}

/** A success goes away by itself; a failure stays until it is closed. */
export const TOAST_MS = 6_000;
/** The oldest gives way: a long list of messages helps nobody. */
const MAX_SHOWN = 4;

let toasts: readonly Toast[] = [];
let lastId = 0;
const listeners = new Set<() => void>();

function set(next: readonly Toast[]): void {
  toasts = next;
  listeners.forEach((l) => l());
}

export function toast(text: string, opts: { tone?: Toast["tone"]; link?: Toast["link"]; quiet?: boolean } = {}): void {
  const t: Toast = { id: ++lastId, tone: opts.tone ?? "ok", text, link: opts.link, quiet: opts.quiet };
  // One that is only read aloud never takes the place of one that is seen.
  const seen = [...toasts, t].filter((x) => !x.quiet).slice(-MAX_SHOWN);
  const quiet = [...toasts, t].filter((x) => x.quiet).slice(-MAX_SHOWN);
  set([...seen, ...quiet]);
  if (t.tone === "ok") setTimeout(() => dismissToast(t.id), TOAST_MS);
}

export function dismissToast(id: number): void {
  if (toasts.some((t) => t.id === id)) set(toasts.filter((t) => t.id !== id));
}

/** Removes every message (sign-out, tests). */
export function clearToasts(): void {
  if (toasts.length > 0) set([]);
}

export function useToasts(): readonly Toast[] {
  return useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => toasts,
  );
}
