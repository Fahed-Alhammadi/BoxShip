import { useLayoutEffect } from "react";
import { NavigationType, useLocation, useNavigationType } from "react-router";

/** Navigation state for an address that changes while the page stays the same (a container that was replaced). */
export const KEEP_SCROLL = { keepScroll: true } as const;

/**
 * Another page starts at its top. Back and forward are left to the browser,
 * and a new query or hash is not another page: tabs and the Server page's
 * sections use them.
 */
export function useScrollReset(): void {
  const { pathname, state } = useLocation();
  const type = useNavigationType();
  useLayoutEffect(() => {
    if (type === NavigationType.Pop || (state as { keepScroll?: boolean } | null)?.keepScroll) return;
    if (window.scrollY > 0) window.scrollTo(0, 0);
    // Only another address counts, not another kind of navigation to the same one.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pathname]);
}
