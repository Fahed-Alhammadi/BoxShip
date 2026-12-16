import { useHostHistory, useMetricsSummary } from "../../api/metrics";
import type { HostPoint } from "../../api/types";
import { formatBytes } from "../../format";
import { Meter } from "../charts/Meter";
import { formatPercent, percentOf } from "../charts/scale";
import { HistoryOffNote } from "../metrics/common";
import { diskOf } from "../metrics/HostSummaryStrip";
import { ButtonLink } from "../ui";
import { DashCard } from "./KpiCard";

/** Bars drawn at most: one per minute of the hour. */
const MAX_BARS = 60;

/** The last hour of CPU as one bar per sample, newest at the right; named for screen readers. */
export function CpuBars({ points }: { points: HostPoint[] }) {
  const values = points
    .map((p) => p.cpu)
    .filter((v): v is number => v !== null && Number.isFinite(v))
    .slice(-MAX_BARS);
  if (values.length === 0) return null;
  const peak = Math.max(...values);
  // Scale to the busiest minute (at least 10 %), so a quiet host still shows its shape.
  const top = Math.max(10, peak);
  const label = `CPU over the last hour: ${formatPercent(values[0])} at the start, ${formatPercent(values[values.length - 1])} now, peak ${formatPercent(peak)}`;
  return (
    <div>
      <div role="img" aria-label={label} className="flex h-16 items-end gap-[3px] border-b border-line">
        {values.map((v, i) => (
          <span
            key={i}
            className="min-w-0 flex-1 rounded-t-[2px] bg-chart-1"
            style={{ height: `${Math.max(4, (Math.min(v, top) / top) * 100)}%` }}
          />
        ))}
      </div>
      <div aria-hidden="true" className="mt-1 flex justify-between text-xs text-muted">
        <span>−1 hour</span>
        <span>Now</span>
      </div>
    </div>
  );
}

/**
 * Host overview: CPU now with the last hour as bars, memory and disk as
 * meters, and the way to the Resources (metrics) page.
 */
export function HostResourcesCard({ hostId, cpus, memTotal }: { hostId: string; cpus?: number; memTotal?: number }) {
  const summary = useMetricsSummary();
  const history = useHostHistory(hostId, "1h");
  const row = Array.isArray(summary.data?.hosts) ? summary.data.hosts.find((h) => h?.hostId === hostId) : undefined;
  const latest = row?.latest ?? null;
  const disk = row ? diskOf(latest, row.disk) : null;
  const data = history.data && typeof history.data === "object" && !Array.isArray(history.data) ? history.data : undefined;
  const points = Array.isArray(data?.host?.points) ? data.host.points : [];

  let body;
  if (summary.isPending) body = <p className="text-sm text-muted">Reading resource use…</p>;
  else if (summary.error) body = <p className="text-sm text-muted">Resource use is not available: {summary.error.message}</p>;
  else if (!latest)
    body =
      summary.data?.enabled === false ? (
        <HistoryOffNote compact />
      ) : (
        <p className="text-sm text-muted">Waiting for the first sample. Live values are on the Resources page.</p>
      );
  else
    body = (
      <div className="space-y-4">
        <p className="flex flex-wrap items-baseline gap-x-2 border-b border-line pb-3">
          <span className="figures text-base font-bold">{latest.cpu === null ? "—" : `${formatPercent(latest.cpu)} CPU`}</span>
          <span className="text-xs text-muted">· {points.length > 0 ? "1 hour sample" : "no history yet"}</span>
        </p>
        <CpuBars points={points} />
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Meter
            compact
            label="Memory"
            value={percentOf(latest.memUsed, latest.memTotal)}
            detail={latest.memUsed !== null && latest.memTotal ? `${formatBytes(latest.memUsed)} of ${formatBytes(latest.memTotal)}` : "—"}
          />
          <Meter
            compact
            label="Disk"
            value={disk ? percentOf(disk.used, disk.total) : null}
            detail={disk ? `${formatBytes(disk.used)} of ${formatBytes(disk.total)}` : "—"}
          />
        </div>
        {(cpus || memTotal || (row && row.gpus > 0)) && (
          <p className="figures text-xs text-muted">
            {[cpus ? `${cpus} CPUs` : "", memTotal ? `${formatBytes(memTotal)} memory` : "", row && row.gpus > 0 ? `GPU ×${row.gpus}` : ""]
              .filter(Boolean)
              .join(" · ")}
          </p>
        )}
      </div>
    );

  return (
    <DashCard
      id="dash-resources"
      title="Host resources"
      action={
        <ButtonLink to={`/hosts/${encodeURIComponent(hostId)}/metrics`} variant="soft" className="h-10 px-3 lg:h-9">
          Resources
        </ButtonLink>
      }
    >
      {body}
    </DashCard>
  );
}
