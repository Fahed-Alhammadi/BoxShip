import { createElement, lazy, type ComponentType, type ComponentProps, type FunctionComponent } from "react";

// React's own component types use `any` for props; a page can have any props.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type AnyComponent = ComponentType<any>;

/** A page's code did not arrive: the network failed, or an update replaced the files this tab knows. */
export class PageLoadError extends Error {
  constructor(cause: unknown) {
    super("the page's code could not be loaded", { cause });
    this.name = "PageLoadError";
  }
}

const RETRY_MS = 500;
/** Pages whose code failed to load, each with what makes it ask again. */
const failed = new Set<() => void>();

/** Lets pages that failed to load try again the next time they are shown (React.lazy remembers a failure for ever). */
export function retryFailedPages(): void {
  failed.forEach((again) => again());
  failed.clear();
}

/**
 * Route-level code splitting for pages with named exports:
 * `lazyPage(() => import("./pages/X"), "X")` loads the module on first render
 * (behind the Suspense fallback in Layout and HostLayout) and keeps its props.
 * A failed load is tried once more, then thrown as PageLoadError for the
 * error boundary around the page.
 */
export function lazyPage<M extends Record<K, AnyComponent>, K extends keyof M>(
  load: () => Promise<M>,
  name: K,
): FunctionComponent<ComponentProps<M[K]>> {
  const make = () =>
    lazy(() =>
      load()
        .catch(async () => {
          await new Promise((r) => setTimeout(r, RETRY_MS));
          return load();
        })
        .then(
          (m) => ({ default: m[name] as AnyComponent }),
          (err: unknown) => {
            failed.add(() => (page = make()));
            throw new PageLoadError(err);
          },
        ),
    );
  let page = make();
  return function LazyPage(props) {
    return createElement(page, props);
  };
}
