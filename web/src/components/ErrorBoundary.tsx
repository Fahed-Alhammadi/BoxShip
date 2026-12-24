import { Component, type ReactNode } from "react";
import { PageLoadError, retryFailedPages } from "../lazyPage";
import { Button } from "./ui";

/** Seam for tests (reloading a jsdom page is not possible). */
export const pageEnv = { reload: () => window.location.reload() };

interface Props {
  /** Another value (the address) tries again: the next page is not to blame for this one. */
  resetKey?: string;
  children: ReactNode;
}

interface State {
  error: unknown;
  key: string | undefined;
}

/**
 * Keeps the rest of the app when a page breaks: the menu stays, and the page
 * area says what happened. It never reloads by itself, because work that is
 * not saved would be lost.
 */
export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null, key: this.props.resetKey };

  static getDerivedStateFromProps(props: Props, state: State): State | null {
    return props.resetKey === state.key ? null : { error: null, key: props.resetKey };
  }

  static getDerivedStateFromError(error: unknown) {
    return { error };
  }

  componentDidUpdate(before: Props) {
    // On another page now: the one that failed may load the next time it is opened.
    if (before.resetKey !== this.props.resetKey && this.state.error === null) retryFailedPages();
  }

  retry = () => {
    retryFailedPages();
    this.setState({ error: null });
  };

  render() {
    const { error } = this.state;
    if (error === null) return this.props.children;
    const notLoaded = error instanceof PageLoadError;
    return (
      <section role="alert" className="mx-auto max-w-xl space-y-3 rounded-lg border border-line bg-surface p-6 text-sm">
        <h2 className="text-base font-semibold">{notLoaded ? "This page could not be loaded" : "This page stopped working"}</h2>
        <p className="text-muted">
          {notLoaded
            ? "The connection was interrupted, or BoxShip was updated since you opened this tab. Reload to get the current version."
            : "Something on it failed. Try again, or reload BoxShip."}
        </p>
        {!notLoaded && error instanceof Error && <p className="font-mono text-code [overflow-wrap:anywhere] text-muted">{error.message}</p>}
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" onClick={() => pageEnv.reload()}>
            Reload
          </Button>
          <Button onClick={this.retry}>Try again</Button>
        </div>
      </section>
    );
  }
}
