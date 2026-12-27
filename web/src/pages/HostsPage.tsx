import { useState } from "react";
import { Link } from "react-router";
import { useStateCounts, type StateCounts } from "../api/containers";
import { useHosts } from "../api/hosts";
import { useMetricsSummary } from "../api/metrics";
import type { Host, HostSummary, MetricsSummary, UpdatesHostSummary } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { HostStatusBadge, hostStatusDetail } from "../components/HostStatusBadge";
import { useChangedRows } from "../components/liveRows";
import { HostSummaryStrip } from "../components/metrics/HostSummaryStrip";
import { HistoryOffNote } from "../components/metrics/common";
import { HostUpdatesBadge } from "../components/updates/HostUpdatesBadge";
import { UpdatesHeaderCount } from "../components/updates/UpdatesHeaderCount";
import { Network, Plus, Server, Terminal } from "lucide-react";
import { LoadFailed } from "../components/LoadFailed";
import { Squircle } from "../components/Squircle";
import { StackPills } from "../components/StackCards";
import { HostFigures } from "./hosts/HostFigures";
import { Button, ButtonLink, EmptyState, NotRefreshed, PageHeader, panelClass, SkeletonLines } from "../components/ui";
import { AddHostDialog } from "./hosts/AddHostDialog";

const hostSign = (h: Host) => `${h.name}|${h.status}`;

function sameEngineNote(h: Host, all: Host[]): string {
  const names = (h.sameEngineAs ?? []).map((id) => all.find((o) => o.id === id)?.name ?? id);
  return names.length ? `Same Docker engine as ${names.join(", ")}` : "";
}

/** Summary rows by host id, for the listed hosts only (a malformed answer gives none). */
export function summariesByHost(m: MetricsSummary | undefined, hosts: Host[]): Map<string, HostSummary> {
  const listed = new Set(hosts.map((h) => h.id));
  const out = new Map<string, HostSummary>();
  const rows = m && Array.isArray(m.hosts) ? m.hosts : [];
  for (const r of rows) if (r && listed.has(r.hostId)) out.set(r.hostId, r);
  return out;
}

/** One host as a row: who it is, its stacks, then its use. Stacks into one column on a phone. */
function HostRow({
  host,
  all,
  summary,
  counts,
  updates,
  isAdmin,
}: {
  host: Host;
  all: Host[];
  summary?: HostSummary;
  counts?: StateCounts;
  updates?: UpdatesHostSummary;
  isAdmin: boolean;
}) {
  const same = sameEngineNote(host, all);
  const Icon = host.kind === "agent" ? Network : Server;
  const online = host.status === "online";
  const agent = host.kind === "agent" ? host.agent : undefined;
  return (
    <div
      className={`relative grid items-center gap-x-8 gap-y-3.5 px-4 py-4 transition hover:border-control sm:px-5 xl:grid-cols-[minmax(0,5fr)_minmax(0,5fr)_minmax(0,7fr)] ${panelClass}`}
    >
      <div className="flex min-w-0 items-start gap-3">
        <Squircle icon={Icon} size="lg" color={online ? (host.kind === "agent" ? "sky" : "blue") : host.status === "pending" ? "orange" : host.status === "offline" ? "slate" : "red"} />
        <div className="min-w-0 flex-1 text-xs text-muted">
          <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
            <Link
              to={`/hosts/${encodeURIComponent(host.id)}`}
              className="truncate text-base font-semibold text-fg after:absolute after:inset-0 after:rounded-lg focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-accent"
            >
              {host.name}
            </Link>
            <HostStatusBadge status={host.status} />
            <HostUpdatesBadge summary={updates} />
          </span>
          {host.status === "online" ? (
            <p className="figures break-words">
              Docker {host.engine.version}, {host.engine.os}/{host.engine.arch}
            </p>
          ) : (
            <p className={`break-words ${host.status === "pending" || host.status === "offline" ? "" : "text-bad"}`}>{hostStatusDetail(host)}</p>
          )}
          {agent?.hostname && (
            <p className="truncate">
              Agent on {agent.hostname}
              {agent.version ? `, ${agent.version}` : ""}
            </p>
          )}
          {host.agent?.warning && <p className="text-warn">{host.agent.warning}</p>}
          {same && <p>{same}</p>}
        </div>
      </div>
      <div className="min-w-0 empty:hidden xl:empty:block">{online && <StackPills hostId={host.id} />}</div>
      <div className="min-w-0 empty:hidden xl:empty:block">
        {host.status !== "pending" ? (
          <HostSummaryStrip host={host} summary={summary} counts={counts} flat />
        ) : (
          isAdmin && (
            <div className="relative flex xl:justify-end">
              <ButtonLink to={`/hosts/${encodeURIComponent(host.id)}/settings`}>
                <Terminal aria-hidden="true" />
                Set up the agent
              </ButtonLink>
            </div>
          )
        )}
      </div>
    </div>
  );
}

export function HostsPage() {
  const hosts = useHosts();
  const { data, error, isPending, dataUpdatedAt } = hosts;
  const changed = useChangedRows(data, hostSign);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const [adding, setAdding] = useState(false);
  const metrics = useMetricsSummary();
  const rows = summariesByHost(metrics.data, data ?? []);
  // From the lists the rows load anyway; a host that is away has only its last sample.
  const counts = useStateCounts((data ?? []).filter((h) => h.status === "online").map((h) => h.id));
  const historyOff = metrics.data?.enabled === false;
  const updates = useUpdatesSummary();
  // Hosts that never connected come last; the others keep their place when one goes away for a moment.
  const ordered = [...(data ?? [])].sort((a, b) => Number(a.status === "pending") - Number(b.status === "pending"));

  return (
    <section className="space-y-4">
      <PageHeader
        as="h1"
        title="Hosts"
        description="Docker engines this server manages."
        actions={
          <>
            <UpdatesHeaderCount summary={updates.data} />
            {isAdmin && (
              <Button variant="primary" onClick={() => setAdding(true)}>
                <Plus aria-hidden="true" />
                Add host
              </Button>
            )}
          </>
        }
      />
      {historyOff && <HistoryOffNote compact />}
      {data ? (
        <NotRefreshed error={error} at={dataUpdatedAt} />
      ) : (
        error && (
          <div className={panelClass}>
            <LoadFailed q={hosts} what="hosts" />
          </div>
        )
      )}
      {isPending && !error && <SkeletonLines rows={3} className={panelClass} />}
      {data && data.length === 0 && (
        <div className={panelClass}>
          <EmptyState icon={<Server />} title="No hosts yet">
            An admin can give you access to one.
          </EmptyState>
        </div>
      )}
      {data && data.length > 0 && (
        <HostFigures hosts={data} rows={rows} counts={data.flatMap((h) => counts.get(h.id) ?? rows.get(h.id) ?? [])} updates={updates.data} />
      )}
      {data && data.length > 0 && (
        <ul className="space-y-3">
          {ordered.map((h) => (
            <li key={h.id} data-live={changed.has(h.id) || undefined} className="min-w-0 rounded-lg">
              <HostRow isAdmin={isAdmin} host={h} all={data} summary={rows.get(h.id)} counts={counts.get(h.id)} updates={updates.data?.hosts.find((u) => u.hostId === h.id)} />
            </li>
          ))}
        </ul>
      )}
      {adding && <AddHostDialog onClose={() => setAdding(false)} />}
    </section>
  );
}
