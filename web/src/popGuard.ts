// The browser's back and forward buttons, before react-router sees them.
// Listeners on window run in the order they were added, so main.tsx imports
// this file ahead of the router: a page added later could not hold it back.

type PopHandler = (e: PopStateEvent) => void;

let handler: PopHandler | null = null;

window.addEventListener("popstate", (e) => handler?.(e));

/** Sets the one handler that sees popstate first (null removes it). It may stop the event. */
export function setPopHandler(h: PopHandler | null): void {
  handler = h;
}
