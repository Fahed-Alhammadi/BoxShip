/** Shown while a lazily loaded page's code arrives: a few skeleton bars. */
export function PageFallback() {
  return (
    <div aria-busy="true" aria-label="Loading page" role="status" className="space-y-3 py-2">
      <div className="h-5 w-40 animate-pulse rounded bg-idle-bg" />
      <div className="h-4 w-full max-w-md animate-pulse rounded bg-idle-bg" />
      <div className="h-4 w-full max-w-sm animate-pulse rounded bg-idle-bg" />
    </div>
  );
}
