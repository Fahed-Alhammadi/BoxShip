import { Suspense } from "react";
import { Link, NavLink, Outlet, useParams } from "react-router";
import { useHost } from "../api/hosts";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { HostStatusBadge, hostStatusDetail } from "./HostStatusBadge";
import { PageFallback } from "./PageFallback";
import { ErrorBanner } from "./ui";

interface Tab {
  to: string;
  label: string;
  end?: boolean;
}

const tabs: Tab[] = [
  { to: "", label: "Overview", end: true },
  { to: "metrics", label: "Metrics" },
  { to: "containers", label: "Containers" },
  { to: "stacks", label: "Stacks" },
  { to: "images", label: "Images" },
  { to: "updates", label: "Updates" },
  { to: "networks", label: "Networks" },
  { to: "volumes", label: "Volumes" },
  { to: "templates", label: "Templates" },
  { to: "events", label: "Events" },
];

const settingsTab: Tab = { to: "settings", label: "Settings" };

/** Wraps every /hosts/:hostId/* page: host name, status and the area tabs (Settings for admins). */
export function HostLayout() {
  const { hostId = "" } = useParams();
  const { host, error } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const shown = isAdmin ? [...tabs, settingsTab] : tabs;
  const updates = useUpdatesSummary();
  const updateCount = updates.data?.hosts.find((h) => h.hostId === hostId)?.available ?? 0;

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <div className="flex flex-wrap items-center gap-2">
          <Link to="/" className="text-sm text-muted hover:text-fg">
            Hosts
          </Link>
          <span aria-hidden="true" className="text-muted">
            /
          </span>
          <h1 className="text-lg font-semibold">{host?.name ?? hostId}</h1>
          {host && <HostStatusBadge status={host.status} />}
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
          <p role="note" className="rounded-md border border-warn bg-warn-bg px-3 py-2 text-sm text-warn">
            {host.agent.warning}
          </p>
        )}
        <nav aria-label="Host sections" className="-mx-4 overflow-x-auto px-4">
          <ul className="flex min-w-max gap-1 border-b border-line">
            {shown.map((t) => (
              <li key={t.label}>
                <NavLink
                  to={t.to ? `${base}/${t.to}` : base}
                  end={t.end}
                  className={({ isActive }) =>
                    `-mb-px block border-b-2 px-3 py-2 text-sm font-medium whitespace-nowrap ${
                      isActive ? "border-accent text-fg" : "border-transparent text-muted hover:text-fg"
                    }`
                  }
                >
                  {t.label}
                  {t.to === "updates" && updateCount > 0 && (
                    <span className="ml-1.5 rounded-full bg-accent px-1.5 py-0.5 text-xs font-semibold text-accent-fg">
                      <span className="sr-only">: </span>
                      {updateCount}
                    </span>
                  )}
                </NavLink>
              </li>
            ))}
          </ul>
        </nav>
      </div>
      <Suspense fallback={<PageFallback />}>
        <Outlet />
      </Suspense>
    </div>
  );
}
