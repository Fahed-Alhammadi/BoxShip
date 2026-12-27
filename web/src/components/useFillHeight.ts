import { useLayoutEffect, useRef, type RefObject } from "react";

/** The room below the last panel of a page (the padding of `main`). */
const BELOW = 24;
/** On a phone the panel may be higher than what is left of the first screen: the page scrolls to it. */
const PHONE_SHARE = 0.65;

/**
 * Makes a panel (logs, a console, a long document) as high as what is left of
 * the window below it, so that it scrolls inside and the page does not.
 * `min` is its smallest height in px.
 */
export function useFillHeight<T extends HTMLElement>(min = 384): RefObject<T | null> {
  const ref = useRef<T>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const place = () => {
      // In a sheet over the page: down to the sheet's own edge.
      const sheet = el.closest<HTMLElement>("[data-sheet-body]");
      if (sheet) {
        const top = el.getBoundingClientRect().top + sheet.scrollTop;
        el.style.height = `${Math.round(Math.max(min, sheet.getBoundingClientRect().bottom - top - BELOW))}px`;
        return;
      }
      const top = el.getBoundingClientRect().top + window.scrollY;
      const least = window.innerWidth < 640 ? Math.max(min, window.innerHeight * PHONE_SHARE) : min;
      el.style.height = `${Math.round(Math.max(least, window.innerHeight - top - BELOW))}px`;
    };
    place();
    window.addEventListener("resize", place);
    // A banner above it that comes or goes moves the panel.
    const watch = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(place);
    watch?.observe(document.body);
    return () => {
      window.removeEventListener("resize", place);
      watch?.disconnect();
    };
  }, [min]);
  return ref;
}
