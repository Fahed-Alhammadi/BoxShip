import { useState } from "react";
import { Link } from "react-router";
import { useHosts } from "../api/hosts";
import { useMetricsSummary } from "../api/metrics";
import type { Host, HostSummary, MetricsSummary, UpdatesHostSummary } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { HostStatusBadge, hostStatusDetail } from "../components/HostStatusBadge";
import { HostYard } from "../components/HostYard";
import { HostSummaryStrip } from "../components/metrics/HostSummaryStrip";
import { HistoryOffNote } from "../components/metrics/common";
import { HostUpdatesBadge } from "../components/updates/HostUpdatesBadge";
import { UpdatesHeaderCount } from "../components/updates/UpdatesHeaderCount";
import { Network, Plus, Server } from "lucide-react";
import { Button, ErrorBanner } from "../components/ui";
import { AddHostDialog } from "./hosts/AddHostDialog";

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

/** "2 of 3 hosts online · 12 of 15 containers running". */
function Totals({ hosts, rows }: { hosts: Host[]; rows: Map<string, HostSummary> }) {
  const online = hosts.filter((h) => h.status === "online").length;
  let running = 0;
  let total = 0;
  for (const r of rows.values()) {
    running += r.running;
    total += r.running + r.stopped;
  }
  return (
    <p className="text-base text-muted tabular-nums" data-testid="hosts-totals">
      <span className="font-medium text-fg">{online}</span> of {hosts.length} {hosts.length === 1 ? "host" : "hosts"} online
      {rows.size > 0 && (
        <>
          {" · "}
          <span className="font-medium text-fg">{running}</span> of {total} containers running
        </>
      )}
    </p>
  );
}

/** One host as a row: who it is, its yard, then its use. Stacks into one column on a phone. */
function HostRow({
  host,
  all,
  summary,
  updates,
}: {
  host: Host;
  all: Host[];
  summary?: HostSummary;
  updates?: UpdatesHostSummary;
}) {
  const same = sameEngineNote(host, all);
  const Icon = host.kind === "agent" ? Network : Server;
  return (
    <Link
      to={`/hosts/${encodeURIComponent(host.id)}`}
      className="grid items-center gap-x-6 gap-y-3 px-4 py-4 transition-colors hover:bg-surface-2 lg:grid-cols-[minmax(0,5fr)_minmax(0,4fr)_minmax(0,6fr)]"
    >
      <div className="min-w-0">
        <div className="flex min-w-0 items-center gap-3">
          <span
            aria-hidden="true"
            className="inline-flex size-9 shrink-0 items-center justify-center rounded-md bg-accent-soft text-accent"
          >
            <Icon className="size-[18px]" />
          </span>
          <div className="min-w-0 flex-1">
            <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
              <span className="truncate text-lg font-bold">{host.name}</span>
              <HostStatusBadge status={host.status} />
              <HostUpdatesBadge summary={updates} />
            </span>
            {host.status === "online" ? (
              <p className="text-xs break-words text-muted">
                Docker {host.engine.version} · {host.engine.os}/{host.engine.arch}
              </p>
            ) : (
              <p className={`text-xs break-words ${host.status === "pending" || host.status === "offline" ? "text-muted" : "text-bad"}`}>
                {hostStatusDetail(host)}
              </p>
            )}
          </div>
        </div>
        {(host.kind === "agent" && host.agent?.hostname) || host.agent?.warning || same ? (
          <div className="mt-1.5 space-y-0.5 pl-12">
            {host.kind === "agent" && host.agent?.hostname && (
              <p className="truncate text-xs text-muted">
                Agent on {host.agent.hostname}
                {host.agent.version ? ` · ${host.agent.version}` : ""}
              </p>
            )}
            {host.agent?.warning && <p className="text-xs text-warn">{host.agent.warning}</p>}
            {same && <p className="text-xs text-muted">{same}</p>}
          </div>
        ) : null}
      </div>
      <div className="min-w-0 empty:hidden lg:empty:block">{host.status === "online" && <HostYard hostId={host.id} mini />}</div>
      <div className="min-w-0 empty:hidden lg:empty:block">
        <HostSummaryStrip host={host} summary={summary} flat />
      </div>
    </Link>
  );
}

export function HostsPage() {
  const { data, error, isPending } = useHosts();
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const [adding, setAdding] = useState(false);
  const metrics = useMetricsSummary();
  const rows = summariesByHost(metrics.data, data ?? []);
  const historyOff = metrics.data?.enabled === false;
  const updates = useUpdatesSummary();

  return (
    <section className="space-y-4">
      <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-3">
        <div className="min-w-0 space-y-0.5">
          <h1 className="font-wide text-2xl leading-tight font-bold tracking-tight sm:text-3xl">Hosts</h1>
          {data && data.length > 0 ? (
            <Totals hosts={data} rows={rows} />
          ) : (
            <p className="text-sm text-muted">Docker engines this server manages.</p>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <UpdatesHeaderCount summary={updates.data} />
          {isAdmin && (
            <Button variant="primary" onClick={() => setAdding(true)}>
              <Plus aria-hidden="true" />
              Add host
            </Button>
          )}
        </div>
      </div>
      {historyOff && <HistoryOffNote compact />}
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && <p className="text-muted">Loading…</p>}
      {data && data.length === 0 && (
        <p className="rounded-lg border border-dashed border-line-strong py-10 text-center text-sm text-muted">
          No hosts yet. An admin can give you access to one.
        </p>
      )}
      {data && data.length > 0 && (
        <ul className="divide-y divide-line overflow-hidden rounded-md border border-line bg-surface">
          {data.map((h) => (
            <li key={h.id} className="min-w-0">
              <HostRow host={h} all={data} summary={rows.get(h.id)} updates={updates.data?.hosts.find((u) => u.hostId === h.id)} />
            </li>
          ))}
        </ul>
      )}
      {adding && <AddHostDialog onClose={() => setAdding(false)} />}
    </section>
  );
}
