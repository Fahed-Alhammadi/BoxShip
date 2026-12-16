import { Suspense } from "react";
import { Link, Outlet, useParams } from "react-router";
import { useHost } from "../api/hosts";
import { useAuth } from "../auth/context";
import { hostStatusDetail } from "./HostStatusBadge";
import { PageFallback } from "./PageFallback";
import { ErrorBanner } from "./ui";

/**
 * Wraps every /hosts/:hostId/* page and says why the host may not answer.
 * Where you are (Hosts › host › area, status) is in the top bar
 * (Layout.tsx); the host's areas are in the sidebar (Sidebar.tsx).
 */
export function HostLayout() {
  const { hostId = "" } = useParams();
  const { host, error } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const base = `/hosts/${encodeURIComponent(hostId)}`;

  const notes = Boolean(error || (host && host.status !== "online") || host?.agent?.warning);

  return (
    <div className="space-y-5">
      <h1 className="sr-only">{host?.name ?? hostId}</h1>
      {notes && (
        <div className="space-y-2">
          {error && <ErrorBanner>{error.message}</ErrorBanner>}
          {host && host.status !== "online" && (
            <ErrorBanner>
              {hostStatusDetail(host)}
              {isAdmin && (host.status === "refused" || host.status === "pending") && (
                <>
                  {" "}
                  <Link to={`${base}/settings`} className="font-medium underline">
                    Host settings
                  </Link>
                </>
              )}
            </ErrorBanner>
          )}
          {host?.agent?.warning && (
            <p role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
              {host.agent.warning}
            </p>
          )}
        </div>
      )}
      {/* Keyed by host: switching hosts starts each page afresh, so a selection or a draft made for one host never carries over to another. */}
      <Suspense key={hostId} fallback={<PageFallback />}>
        <Outlet />
      </Suspense>
    </div>
  );
}
