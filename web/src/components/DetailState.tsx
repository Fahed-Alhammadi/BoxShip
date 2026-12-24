import { ApiError } from "../api/client";
import { ButtonLink, NotRefreshed } from "./ui";

interface Answer {
  data: unknown;
  error: Error | null;
  dataUpdatedAt: number;
}

/** The thing on this page was there and is not any more: the engine answers 404 to a refresh. */
export function isGone(q: Answer): boolean {
  return q.data !== undefined && q.error instanceof ApiError && q.error.status === 404;
}

/**
 * Under the header of a detail page whose data is already on screen: says
 * that the thing was removed meanwhile, or that a refresh failed. What was
 * read last stays below it.
 */
export function DetailState({ q, noun, list, all }: { q: Answer; noun: string; list: string; all: string }) {
  if (q.data === undefined) return null;
  if (!isGone(q)) return <NotRefreshed error={q.error} at={q.dataUpdatedAt} />;
  return (
    <div role="alert" className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-line bg-surface px-4 py-3 text-sm">
      <span>This {noun} was removed. Below is its last known state.</span>
      <ButtonLink to={list}>{all}</ButtonLink>
    </div>
  );
}
