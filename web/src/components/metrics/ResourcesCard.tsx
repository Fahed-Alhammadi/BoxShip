import { Link } from "react-router";
import { useMetricsSummary } from "../../api/metrics";
import { formatBytes } from "../../format";
import { Meter } from "../charts/Meter";
import { formatNumber, formatRate, percentOf } from "../charts/scale";
import { HistoryOffNote, ProcHintInline } from "./common";
import { diskOf } from "./HostSummaryStrip";

/** Host Overview: current CPU, memory and disk meters with a link to the Metrics tab. */
export function ResourcesCard({ hostId }: { hostId: string }) {
  const q = useMetricsSummary();
  const metricsPath = `/hosts/${encodeURIComponent(hostId)}/metrics`;
  const row = Array.isArray(q.data?.hosts) ? q.data.hosts.find((h) => h?.hostId === hostId) : undefined;
  const latest = row?.latest ?? null;
  const disk = row ? diskOf(latest, row.disk) : null;

  let body;
  if (q.isPending) {
    body = <p className="text-sm text-muted">Loading…</p>;
  } else if (q.error) {
    body = <p className="text-sm text-muted">Resource use is not available: {q.error.message}</p>;
  } else if (!latest) {
    body =
      q.data?.enabled === false ? (
        <HistoryOffNote compact />
      ) : (
        <p className="text-sm text-muted">Waiting for the first sample. Live values are on the Metrics tab.</p>
      );
  } else {
    body = (
      <div className="space-y-3">
        <Meter
          label="CPU"
          value={latest.cpu}
          detail={latest.cpu === null ? "—" : `${formatNumber(latest.cpu)} %${latest.load1 !== null ? ` · load ${formatNumber(latest.load1)}` : ""}`}
        />
        <Meter
          label="Memory"
          value={percentOf(latest.memUsed, latest.memTotal)}
          detail={latest.memUsed !== null && latest.memTotal ? `${formatBytes(latest.memUsed)} of ${formatBytes(latest.memTotal)}` : "—"}
        />
        <Meter
          label="Disk"
          value={disk ? percentOf(disk.used, disk.total) : null}
          detail={disk ? `${formatBytes(disk.used)} of ${formatBytes(disk.total)}` : "—"}
        />
        <p className="text-xs text-muted tabular-nums">
          Network {latest.netRx === null && latest.netTx === null ? "not measured" : `↓ ${formatRate(latest.netRx)} · ↑ ${formatRate(latest.netTx)}`}
          {" · "}
          {row?.running ?? 0} running
          {row && row.gpus > 0 ? ` · GPU ×${row.gpus}` : ""}
        </p>
        <ProcHintInline notes={row?.notes} />
      </div>
    );
  }

  return (
    <section className="rounded-lg border border-line bg-surface shadow-xs p-4">
      <h2 className="mb-3 text-sm font-semibold">
        <Link to={metricsPath} className="hover:text-accent">
          Resources <span aria-hidden="true">›</span>
        </Link>
      </h2>
      {body}
    </section>
  );
}
