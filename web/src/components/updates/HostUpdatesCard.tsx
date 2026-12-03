import { useId } from "react";
import { Link } from "react-router";
import { useUpdatesSummary } from "../../api/updates";
import { formatDate } from "../../format";
import { AccentPill } from "./shared";

/** Host overview: the host's update counts, last and next check, and a link to the Updates tab. */
export function HostUpdatesCard({ hostId }: { hostId: string }) {
  const { data } = useUpdatesSummary();
  const titleId = useId();
  const s = data?.hosts.find((h) => h.hostId === hostId);
  // Nothing until the summary knows this host (the tab shows errors).
  if (!data || !s) return null;
  const page = `/hosts/${encodeURIComponent(hostId)}/updates`;

  return (
    <section aria-labelledby={titleId} className="rounded-lg border border-line bg-surface shadow-xs p-4">
      <div className="mb-3 flex items-center justify-between gap-2">
        <h2 id={titleId} className="text-sm font-semibold">
          <Link to={page} className="hover:text-accent">
            Updates <span aria-hidden="true">›</span>
          </Link>
        </h2>
        {s.available > 0 && <AccentPill>Available</AccentPill>}
      </div>
      <p>
        <span className="text-2xl font-semibold tabular-nums">{s.available}</span>{" "}
        <span className="text-sm text-muted">
          {s.available === 1 ? "container has a newer image" : "containers have a newer image"}
        </span>
      </p>
      <ul className="mt-2 space-y-1 text-sm">
        {s.stacks > 0 && (
          <li>
            {s.stacks} {s.stacks === 1 ? "stack" : "stacks"} with updates
          </li>
        )}
        {s.errors > 0 && (
          <li>
            <Link to={`${page}?show=errors`} className="text-warn hover:underline">
              {s.errors} {s.errors === 1 ? "check" : "checks"} failed
            </Link>
          </li>
        )}
        {s.notCheckable > 0 && (
          <li className="text-muted">
            {s.notCheckable} not checked (pinned, local or built images)
          </li>
        )}
      </ul>
      <p className="mt-3 text-xs text-muted" aria-live="polite">
        {s.running
          ? "Checking now…"
          : data.enabled
            ? `Last check ${formatDate(s.lastRun)}${s.nextRun ? ` · next ${formatDate(s.nextRun)}` : ""}`
            : "Background checks are off. Use Check now on the Updates page."}
      </p>
    </section>
  );
}
