import { Suspense, useState } from "react";
import { Link, Outlet, useLocation, useParams } from "react-router";
import { useHost } from "../api/hosts";
import { useAuth } from "../auth/context";
import { lazyPage } from "../lazyPage";
import { ErrorBoundary } from "./ErrorBoundary";
import { HostAwayContext, hostAwayKind } from "./hostAway";
import { hostStatusDetail } from "./HostStatusBadge";
import { Unplug } from "lucide-react";
import { PageFallback } from "./PageFallback";
import { useSheet } from "./useSheet";
import { ButtonLink, EmptyState, ErrorBanner, panelClass, WarnNote } from "./ui";

const ContainerSheet = lazyPage(() => import("./ContainerSheet"), "ContainerSheet");

/**
 * Wraps every /hosts/:hostId/* page and says why the host may not answer.
 * Where you are (Hosts › host › area, status) is in the top bar
 * (Layout.tsx); the host's areas are in the sidebar (Sidebar.tsx).
 */
export function HostLayout() {
  const { hostId = "" } = useParams();
  const { pathname } = useLocation();
  const { host, error, data, isFetching } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const settings = `/hosts/${encodeURIComponent(hostId)}/settings`;
  const sheetOpen = useSheet().container !== null;

  // The list was read and does not have this host: removed, or the access was taken away. A list
  // that is being read again may bring it (a host that was just added), so only a finished one counts.
  const [goneId, setGoneId] = useState<string | null>(null);
  if (host && goneId !== null) setGoneId(null);
  if (data && !host && !isFetching && goneId !== hostId) setGoneId(hostId);
  if (data && !host && goneId === hostId) {
    return (
      <div className={panelClass}>
        <h1 className="sr-only">Unknown host</h1>
        <div role="alert">
          <EmptyState icon={<Unplug />} title="This host is not there" action={<ButtonLink to="/">All hosts</ButtonLink>}>
            It was removed, or you do not have access to it.
          </EmptyState>
        </div>
      </div>
    );
  }

  // With a list from before, the bar under the top bar says that the server is away.
  const listError = host ? null : error;
  const away = hostAwayKind(host);
  const notes = Boolean(listError || away || host?.agent?.warning);
  const reason = host && away !== "" && (
    <>
      {hostStatusDetail(host)}
      {isAdmin && (host.status === "refused" || host.status === "pending") && pathname !== settings && (
        <>
          {" "}
          <Link to={settings} className="font-medium underline">
            Host settings
          </Link>
        </>
      )}
    </>
  );

  return (
    <div className="space-y-5">
      <h1 className="sr-only">{host?.name ?? hostId}</h1>
      {notes && (
        <div className="space-y-2">
          {listError && <ErrorBanner>{listError.message}</ErrorBanner>}
          {/* A host that never connected is waited for, not broken. */}
          {reason && (away === "new" ? <WarnNote>{reason}</WarnNote> : <ErrorBanner>{reason}</ErrorBanner>)}
          {host?.agent?.warning && <WarnNote>{host.agent.warning}</WarnNote>}
        </div>
      )}
      {/* Keyed by host: switching hosts starts each page afresh, so a selection or a draft made for one host never carries over to another. */}
      <HostAwayContext value={away}>
        <ErrorBoundary key={hostId} resetKey={pathname}>
          <Suspense fallback={<PageFallback />}>
            <Outlet />
          </Suspense>
        </ErrorBoundary>
        {/* Over the page, and apart from it: a page that fails to load does not take the sheet along. */}
        {sheetOpen && (
          <Suspense fallback={null}>
            <ContainerSheet />
          </Suspense>
        )}
      </HostAwayContext>
    </div>
  );
}
