import { useEffect, useRef, type RefObject } from "react";

/**
 * Whether the calling page is still on screen, for work that ends later: only
 * then may it move the user to another page.
 */
export function useMounted(): RefObject<boolean> {
  const mounted = useRef(false);
  useEffect(() => {
    // Set here too: StrictMode runs the cleanup once right after mounting.
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  return mounted;
}
