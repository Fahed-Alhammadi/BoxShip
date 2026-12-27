import { useId, useState } from "react";
import { rangeSeconds, useContainerHistory, useMetricsSummary } from "../../api/metrics";
import type { MetricsRange } from "../../api/types";
import { formatBytes } from "../../format";
import { ChartSkeleton, LazyTimeSeriesChart } from "../charts/LazyTimeSeriesChart";
import { NotRefreshed, panelClass } from "../ui";
import { clampRange, HistoryOffNote, RangePicker, useRetentionHours } from "./common";

/** Values of one field across points (missing → null). */
export function column<T extends { t: number }>(points: T[], key: keyof T): (number | null)[] {
  return points.map((p) => {
    const v = p[key];
    return typeof v === "number" && Number.isFinite(v) ? v : null;
  });
}

/** The chart's time window: the range ending at the newest point or at "now", whichever is later. */
export function timeWindow(points: { t: number }[], step: number, range: MetricsRange, nowSec: number): { from: number; to: number } {
  const last = points.length ? points[points.length - 1].t + Math.max(step, 0) : 0;
  const to = Math.max(last, Math.floor(nowSec));
  return { from: to - rangeSeconds(range), to };
}

/** "every minute" / "every 30 s". */
export function everyText(seconds: number): string {
  if (seconds > 0 && seconds % 60 === 0) return seconds === 60 ? "every minute" : `every ${seconds / 60} minutes`;
  return `every ${seconds || 60} s`;
}

/**
 * Container detail, Stats tab, under the live panel: the container's history
 * (range picker; CPU, memory, network and block I/O charts), by container
 * name so it survives recreate.
 */
export function ContainerHistory({ hostId, name }: { hostId: string; name: string }) {
  const id = useId();
  const retention = useRetentionHours();
  const [picked, setPicked] = useState<MetricsRange>("1h");
  const range = clampRange(picked, retention);
  const q = useContainerHistory(hostId, name, range);
  const summary = useMetricsSummary();
  const enabled = summary.data?.enabled !== false;
  const interval = summary.data?.interval ?? 60;

  const points = Array.isArray(q.data?.points) ? q.data.points : [];
  const step = q.data?.step ?? interval;
  const times = points.map((p) => p.t);
  const { from, to } = timeWindow(points, step, range, q.dataUpdatedAt / 1000);
  const common = { times, step, from, to };

  let body;
  if (q.isPending) {
    body = (
      <div role="status" className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <span className="sr-only">Loading history…</span>
        {["CPU", "Memory", "Network", "Block I/O"].map((t) => (
          <ChartSkeleton key={t} title={t} />
        ))}
      </div>
    );
  } else if (q.error && !q.data) {
    body = <p className="text-sm text-muted">History is not available: {q.error.message}</p>;
  } else if (points.length < 2) {
    body = enabled ? (
      <p className={`${panelClass} px-4 py-8 text-center text-sm text-muted`}>
        No history yet. BoxShip samples running containers {everyText(interval)}; the charts appear after two samples.
      </p>
    ) : (
      <HistoryOffNote />
    );
  } else {
    const lastLimit = [...points].reverse().find((p) => p.memLimit)?.memLimit;
    body = (
      <div className="space-y-3">
        {!enabled && <HistoryOffNote />}
        <NotRefreshed error={q.error} at={q.dataUpdatedAt} />
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <LazyTimeSeriesChart {...common} color="cpu" title="CPU" unit="percent" detail="100 % = one full CPU" series={[{ key: "cpu", label: "CPU", values: column(points, "cpu") }]} />
          <LazyTimeSeriesChart
            {...common}
            color="mem"
        title="Memory"
            unit="bytes"
            detail={lastLimit ? `limit ${formatBytes(lastLimit)}` : undefined}
            series={[{ key: "mem", label: "Used", values: column(points, "memUsed") }]}
          />
          <LazyTimeSeriesChart
            {...common}
            color="net"
        title="Network"
            unit="rate"
            series={[
              { key: "rx", label: "In", values: column(points, "netRx") },
              { key: "tx", label: "Out", values: column(points, "netTx") },
            ]}
          />
          <LazyTimeSeriesChart
            {...common}
            color="disk"
        title="Block I/O"
            unit="rate"
            series={[
              { key: "r", label: "Read", values: column(points, "blkRead") },
              { key: "w", label: "Write", values: column(points, "blkWrite") },
            ]}
          />
        </div>
      </div>
    );
  }

  return (
    <section aria-labelledby={id} className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 id={id} className="text-base font-semibold">
          History
        </h3>
        <RangePicker value={range} onChange={setPicked} retentionHours={retention} />
      </div>
      {body}
    </section>
  );
}
