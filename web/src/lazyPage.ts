import { lazy, type ComponentType, type LazyExoticComponent } from "react";

// React's own component types use `any` for props; a page can have any props.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type AnyComponent = ComponentType<any>;

/**
 * Route-level code splitting for pages with named exports:
 * `lazyPage(() => import("./pages/X"), "X")` loads the module on first render
 * (behind the Suspense fallback in Layout and HostLayout) and keeps its props.
 */
export function lazyPage<M extends Record<K, AnyComponent>, K extends keyof M>(
  load: () => Promise<M>,
  name: K,
): LazyExoticComponent<M[K]> {
  return lazy(() => load().then((m) => ({ default: m[name] })));
}
