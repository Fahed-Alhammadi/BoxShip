/** Shown while a lazily loaded page's code arrives: the grey outline of a page. */
export function PageFallback() {
  return (
    <div aria-busy="true" aria-label="Loading page" role="status" className="space-y-4">
      <div className="h-7 w-44 animate-pulse rounded-md bg-idle-bg" />
      <div className="h-24 w-full animate-pulse rounded-lg bg-idle-bg" />
      <div className="h-64 w-full animate-pulse rounded-lg bg-idle-bg" />
    </div>
  );
}
