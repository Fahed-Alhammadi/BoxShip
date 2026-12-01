import { Suspense } from "react";
import { Link, Outlet, useParams } from "react-router";
import { ChevronRight } from "lucide-react";
import { useHost } from "../api/hosts";
import { useAuth } from "../auth/context";
import { HostStatusBadge, hostStatusDetail } from "./HostStatusBadge";
import { PageFallback } from "./PageFallback";
import { ErrorBanner } from "./ui";

/**
 * Wraps every /hosts/:hostId/* page: where you are (Hosts › host, status,
 * engine) and why the host may not answer. The host's areas are in the
 * sidebar (Sidebar.tsx, HostNav).
 */
export function HostLayout() {
  const { hostId = "" } = useParams();
  const { host, error } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const engine = host?.engine;

  return (
    <div className="space-y-5">
      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b border-line pb-3">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-[13px]">
            <Link to="/" className="text-muted hover:text-fg">
              Hosts
            </Link>
            <ChevronRight aria-hidden="true" className="size-3.5 text-muted" />
            <h1 className="truncate font-semibold">{host?.name ?? hostId}</h1>
            {host && (
              <span className="ml-1">
                <HostStatusBadge status={host.status} />
              </span>
            )}
          </div>
          {engine?.version && (
            <p className="text-xs text-muted">
              Docker {engine.version} on {engine.os}/{engine.arch}
              {host?.kind === "agent" ? ", via agent" : ""}
            </p>
          )}
        </div>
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
      <Suspense fallback={<PageFallback />}>
        <Outlet />
      </Suspense>
    </div>
  );
}
