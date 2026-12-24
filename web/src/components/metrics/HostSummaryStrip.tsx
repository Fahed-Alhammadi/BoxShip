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
export function HostSummaryStrip({
  host,
  summary,
  counts,
  flat,
}: {
  host: Host;
  summary?: HostSummary;
  /** The containers as they are now; without it the counts of the last sample show. */
  counts?: { running: number; stopped: number };
  flat?: boolean;
}) {
  if (!summary) return null;
  const latest = summary.latest;
  const stale = host.status !== "online";
  const disk = diskOf(latest, summary.disk);
  const cpu = (summary.cpu ?? []).filter((v) => Number.isFinite(v));
  const net = latest && (latest.netRx !== null || latest.netTx !== null);

  return (
    <div className={`space-y-2 text-xs text-muted ${flat ? "" : "mt-3 border-t border-line pt-3"}`} data-testid="host-summary">
      {latest && (
        <div className="grid grid-cols-3 gap-4">
          <Meter compact stale={stale} label="CPU" value={latest.cpu} />
          <Meter compact stale={stale} label="Memory" value={percentOf(latest.memUsed, latest.memTotal)} />
          <Meter compact stale={stale} label="Disk" value={disk ? percentOf(disk.used, disk.total) : null} />
        </div>
      )}
      <div className="flex items-end justify-between gap-4">
        <div className="figures min-w-0 space-y-0.5">
          {latest ? (
            <p className="flex flex-wrap gap-x-4">
              {net ? (
                <>
                  <span>
                    <span className="sr-only">Network: </span>
                    <span aria-hidden="true">↓</span>
                    <span className="sr-only">in</span> {formatRate(latest.netRx)}
                  </span>
                  <span>
                    <span aria-hidden="true">↑</span>
                    <span className="sr-only">out</span> {formatRate(latest.netTx)}
                  </span>
                </>
              ) : (
                <span>Network not measured</span>
              )}
              {latest.memTotal ? <span>{formatBytes(latest.memTotal)} memory</span> : null}
            </p>
          ) : (
            <p>{stale ? "No samples stored for this host." : "Waiting for the first sample…"}</p>
          )}
          {/* Without a sample a host that is away has no known counts either. */}
          {(latest || !stale) && (
            <p className="flex flex-wrap items-center gap-x-4">
              <span>
                {(counts ?? summary).running} running, {(counts ?? summary).stopped} stopped
              </span>
              {summary.gpus > 0 && <span>GPU ×{summary.gpus}</span>}
              {stale && latest && <span>Last values from {timeAgo(new Date(latest.t * 1000).toISOString())}</span>}
            </p>
          )}
        </div>
        {cpu.length > 1 && (
          <div className={`w-28 shrink-0 ${stale ? "opacity-50" : ""}`}>
            <Sparkline values={cpu} max={100} label="CPU over the last hour" />
          </div>
        )}
      </div>
      <ProcHintInline notes={summary.notes} />
    </div>
  );
}
