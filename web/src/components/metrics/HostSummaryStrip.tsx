import type { Disk, Host, HostPoint, HostSummary } from "../../api/types";
import { formatBytes } from "../../format";
import { Meter } from "../charts/Meter";
import { formatRate, percentOf } from "../charts/scale";
import { timeAgo } from "../HostStatusBadge";
import { Sparkline } from "../Sparkline";
import { ProcHintInline } from "./common";

// In the main chunk (the home page): meters and Sparkline only, no chart code.

/** The Docker data root's file system (or the first one listed). */
export function mainDisk(disks: Disk[] | null | undefined): Disk | null {
  const list = disks ?? [];
  return list.find((d) => d.path !== "/") ?? list[0] ?? null;
}

/** Disk use of a host: the latest sample's values, else the disk helper's last result. */
export function diskOf(latest: HostPoint | null, disks: Disk[] | null | undefined): { used: number; total: number } | null {
  if (latest?.diskUsed != null && latest.diskTotal) return { used: latest.diskUsed, total: latest.diskTotal };
  const d = mainDisk(disks);
  return d && d.total > 0 ? { used: d.used, total: d.total } : null;
}

/**
 * The metrics part of a host card on the home page: CPU, memory and disk
 * meters, network traffic, a one-hour CPU sparkline, running/stopped counts
 * and a GPU badge. summary is undefined while loading or when the host has
 * no row; an offline host shows its last values greyed. flat drops the
 * rule above it (the hosts list puts it in a column of the host's row).
 */
export function HostSummaryStrip({ host, summary, flat }: { host: Host; summary?: HostSummary; flat?: boolean }) {
  if (!summary) return null;
  const latest = summary.latest;
  const stale = host.status !== "online";
  const disk = diskOf(latest, summary.disk);
  const cpu = (summary.cpu ?? []).filter((v) => Number.isFinite(v));
  const net = latest && (latest.netRx !== null || latest.netTx !== null);

  return (
    <div
      className={`space-y-2 ${flat ? "" : "mt-3 border-t border-line pt-3"} ${stale ? "opacity-70" : ""}`}
      data-testid="host-summary"
    >
      {latest ? (
        <>
          <div className="grid grid-cols-3 gap-3">
            <Meter compact stale={stale} label="CPU" value={latest.cpu} />
            <Meter compact stale={stale} label="Memory" value={percentOf(latest.memUsed, latest.memTotal)} />
            <Meter compact stale={stale} label="Disk" value={disk ? percentOf(disk.used, disk.total) : null} />
          </div>
          <div className="flex items-end justify-between gap-3">
            <p className="text-xs text-muted tabular-nums">
              {net ? (
                <>
                  <span className="sr-only">Network: </span>
                  <span aria-hidden="true">↓</span>
                  <span className="sr-only">in</span> {formatRate(latest.netRx)} · <span aria-hidden="true">↑</span>
                  <span className="sr-only">out</span> {formatRate(latest.netTx)}
                </>
              ) : (
                "Network not measured"
              )}
              {latest.memTotal ? <span className="block">{formatBytes(latest.memTotal)} memory</span> : null}
            </p>
            {cpu.length > 1 && (
              <div className="w-28 shrink-0">
                <Sparkline values={cpu} max={100} label="CPU over the last hour" />
              </div>
            )}
          </div>
        </>
      ) : (
        <p className="text-xs text-muted">{stale ? "No samples stored for this host." : "Waiting for the first sample…"}</p>
      )}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
        <span className="tabular-nums">
          {summary.running} running · {summary.stopped} stopped
        </span>
        {summary.gpus > 0 && (
          <span className="rounded-md border border-line px-1.5 py-px font-medium text-fg">GPU ×{summary.gpus}</span>
        )}
        {stale && latest && <span>Last values from {timeAgo(new Date(latest.t * 1000).toISOString())}</span>}
      </div>
      <ProcHintInline notes={summary.notes} />
    </div>
  );
}
