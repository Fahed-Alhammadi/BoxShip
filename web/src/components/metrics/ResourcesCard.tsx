import type { ReactNode } from "react";
import { Link } from "react-router";
import { ChevronRight } from "lucide-react";
import { useMetricsSummary } from "../../api/metrics";
import type { HostPoint } from "../../api/types";
import { formatBytes } from "../../format";
import { Meter } from "../charts/Meter";
import { formatNumber, formatPercent, formatRate, percentOf } from "../charts/scale";
import { Sparkline } from "../Sparkline";
import { HistoryOffNote, ProcHintInline } from "./common";
import { diskOf } from "./HostSummaryStrip";

function numbers(points: HostPoint[] | undefined, pick: (p: HostPoint) => number | null): number[] {
  return (points ?? []).map(pick).filter((v): v is number => v !== null && Number.isFinite(v));
}

/** One resource: its meter or figure, and how it moved over the range in view. */
function Cell({ children, trend: all, label, max, tone = "text-chart-1", show = true }: { children: ReactNode; trend: number[]; label: string; max?: number; tone?: string; show?: boolean }) {
  const trend = show ? all : [];
  return (
    <div className="min-w-0 space-y-2">
      {children}
      {trend.length > 1 && (
        <Sparkline values={trend} max={max} label={label} tone={tone} />
      )}
    </div>
  );
}

/**
 * Host Overview: current CPU, memory, disk and network with a link to the
 * Metrics page, one under the other. `points` (the history in view) adds a
 * trend under each when `trends` is set.
 */
export function ResourcesCard({ hostId, points, trends = false }: { hostId: string; points?: HostPoint[]; trends?: boolean }) {
  const q = useMetricsSummary();
  const metricsPath = `/hosts/${encodeURIComponent(hostId)}/metrics`;
  const row = Array.isArray(q.data?.hosts) ? q.data.hosts.find((h) => h?.hostId === hostId) : undefined;
  const latest = row?.latest ?? null;
  const disk = row ? diskOf(latest, row.disk) : null;

  let body;
  if (q.isPending) {
    body = <p className="text-sm text-muted">Reading resource use…</p>;
  } else if (q.error) {
    body = <p className="text-sm text-muted">Resource use is not available: {q.error.message}</p>;
  } else if (!latest) {
    body =
      q.data?.enabled === false ? (
        <HistoryOffNote compact />
      ) : (
        <p className="text-sm text-muted">Waiting for the first sample. Live values are on the Metrics page.</p>
      );
  } else {
    const measured = !(latest.netRx === null && latest.netTx === null);
    body = (
      <div className="space-y-4">
        <div className={trends ? "grid grid-cols-1 gap-x-8 gap-y-5 sm:grid-cols-2 xl:grid-cols-4" : "grid grid-cols-1 gap-y-5"}>
          <Cell show={trends} trend={numbers(points, (p) => p.cpu)} max={100} label="CPU over the range">
            <Meter
              label="CPU"
              value={latest.cpu}
              detail={latest.cpu === null ? "—" : `${formatPercent(latest.cpu)}${latest.load1 !== null ? ` · load ${formatNumber(latest.load1)}` : ""}`}
            />
          </Cell>
          <Cell show={trends} trend={numbers(points, (p) => p.memUsed)} max={latest.memTotal ?? undefined} label="Memory over the range" tone="text-chart-2">
            <Meter
              label="Memory"
              value={percentOf(latest.memUsed, latest.memTotal)}
              detail={latest.memUsed !== null && latest.memTotal ? `${formatBytes(latest.memUsed)} of ${formatBytes(latest.memTotal)}` : "—"}
            />
          </Cell>
          <Cell show={trends} trend={numbers(points, (p) => p.diskUsed)} max={disk?.total} label="Disk over the range">
            <Meter
              label="Disk"
              value={disk ? percentOf(disk.used, disk.total) : null}
              detail={disk ? `${formatBytes(disk.used)} of ${formatBytes(disk.total)}` : "—"}
            />
          </Cell>
          <Cell
            show={trends}
            trend={measured ? numbers(points, (p) => (p.netRx === null && p.netTx === null ? null : (p.netRx ?? 0) + (p.netTx ?? 0))) : []}
            label="Network over the range"
            tone="text-chart-2"
          >
            <div className="flex items-baseline justify-between gap-2 text-sm">
              <span className="text-muted">Network</span>
              {measured && (
                <span className="figures truncate font-medium">
                  ↓ {formatRate(latest.netRx)} · ↑ {formatRate(latest.netTx)}
                </span>
              )}
            </div>
            {!measured && <p className="text-xs text-muted">Network not measured on this host.</p>}
          </Cell>
        </div>
        <p className="figures text-xs text-muted">
          {row?.running ?? 0} running
          {row && row.gpus > 0 ? ` · GPU ×${row.gpus}` : ""}
        </p>
        <ProcHintInline notes={row?.notes} />
      </div>
    );
  }

  return (
    <section className="min-w-0 rounded-lg border border-line bg-surface">
      <div className="flex min-h-14 items-center border-b border-line px-5 py-3">
        <h2 className="text-base font-semibold">
          <Link to={metricsPath} className="inline-flex items-center gap-1 hover:text-accent">
            Resources <ChevronRight aria-hidden="true" className="size-4 text-muted" />
          </Link>
        </h2>
      </div>
      <div className="p-5">{body}</div>
    </section>
  );
}
