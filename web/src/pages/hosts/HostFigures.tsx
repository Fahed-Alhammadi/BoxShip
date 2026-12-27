import type { ComponentType, ReactNode } from "react";
import { Box, RefreshCw, Server, type LucideProps } from "lucide-react";
import type { StateCounts } from "../../api/containers";
import type { Host, HostSummary, UpdatesSummary } from "../../api/types";
import { formatPercent, percentOf } from "../../components/charts/scale";
import { meterTone } from "../../components/charts/Meter";
import { RingGauge } from "../../components/RingGauge";
import { Squircle } from "../../components/Squircle";
import { panelClass } from "../../components/ui";
import { formatBytes } from "../../format";

const card = `flex min-w-0 items-center justify-between gap-3 p-4 ${panelClass}`;

function Count({ label, n, of, note, icon, mark = false }: { label: string; n: ReactNode; of?: number; note: string; icon: ComponentType<LucideProps>; mark?: boolean }) {
  return (
    <div className={card}>
      <dl className="min-w-0">
        <dt className="text-sm text-muted">{label}</dt>
        <dd>
          <span className={`figures block text-2xl font-bold ${mark ? "text-cyan" : ""}`}>
            {n}
            {of !== undefined && (
              <span className="text-base font-medium text-muted">
                <span aria-hidden="true"> / </span>
                <span className="sr-only"> of </span>
                {of}
              </span>
            )}
          </span>
          <span className="figures block text-xs text-muted">{note}</span>
        </dd>
      </dl>
      <Squircle icon={icon} size="lg" className="max-sm:hidden" />
    </div>
  );
}

/** What all hosts together hold: hosts that answer, containers that run, memory, and updates that wait. */
export function HostFigures({ hosts, rows, counts, updates }: { hosts: Host[]; rows: ReadonlyMap<string, HostSummary>; counts: StateCounts[]; updates: UpdatesSummary | undefined }) {
  const online = hosts.filter((h) => h.status === "online");
  const waiting = hosts.filter((h) => h.status === "pending").length;
  const away = hosts.length - online.length - waiting;
  const running = counts.reduce((n, c) => n + c.running, 0);
  const stopped = counts.reduce((n, c) => n + c.stopped, 0);
  // Only hosts that answer now, and only with both figures: a share of something else would mislead.
  const measured = online.flatMap((h) => {
    const l = rows.get(h.id)?.latest;
    return l?.memUsed != null && l.memTotal ? [{ used: l.memUsed, total: l.memTotal }] : [];
  });
  const used = measured.reduce((n, m) => n + m.used, 0);
  const total = measured.reduce((n, m) => n + m.total, 0);
  const share = percentOf(used, total);
  const tone = share === null ? "ok" : meterTone(share);
  const ready = updates ? (updates.total > 0 ? updates.total : updates.hosts.reduce((n, h) => n + h.available, 0)) : null;
  const on = updates?.hosts.filter((h) => h.available > 0).length ?? 0;
  return (
    <section aria-label="All hosts together" data-testid="hosts-totals" className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
      <Count
        icon={Server}
        label="Hosts online"
        n={online.length}
        of={hosts.length}
        note={[waiting > 0 && `${waiting} waiting for the agent`, away > 0 && `${away} not connected`].filter(Boolean).join(", ") || "All connected"}
      />
      <Count icon={Box} label="Containers running" n={counts.length > 0 ? running : "—"} of={counts.length > 0 ? running + stopped : undefined} note={counts.length === 0 ? "Not known yet" : stopped > 0 ? `${stopped} stopped` : "None stopped"} />
      <dl className={`${card} !justify-start`}>
        {share === null ? (
          <>
            <dt className="text-sm text-muted">Memory</dt>
            <dd className="text-sm text-muted">Not measured</dd>
          </>
        ) : (
          <>
            <dt className="order-2 min-w-0">
              <span className="block text-sm font-semibold">Memory</span>
              <span className="figures block text-xs text-muted">
                {formatBytes(used)} of {formatBytes(total)}
              </span>
            </dt>
            <dd className="order-1">
              <RingGauge percent={share} color="disk" tone={tone === "ok" ? undefined : tone}>
                {formatPercent(share)}
              </RingGauge>
            </dd>
          </>
        )}
      </dl>
      <Count icon={RefreshCw} label="Updates ready" n={ready ?? "—"} mark={!!ready} note={!ready ? (ready === 0 ? "All up to date" : "Not known yet") : on === 1 ? "On 1 host" : `On ${on} hosts`} />
    </section>
  );
}
