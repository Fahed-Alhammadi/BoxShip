import { useState, type ReactNode } from "react";
import { useParams } from "react-router";
import { useHost, useOverview } from "../../api/hosts";
import { LIVE_WINDOW, useHostHistory, useHostLive, useMetricsSummary, type HostLiveState, type LiveSample } from "../../api/metrics";
import type { Disk, MetricsRange } from "../../api/types";
import { formatBytes } from "../../format";
import { Meter } from "../../components/charts/Meter";
import { formatNumber, formatPercent, formatRate, percentOf } from "../../components/charts/scale";
import { GpuCard } from "../../components/GpuCard";
import { everyText } from "../../components/metrics/ContainerHistory";
import { HistoryCharts } from "../../components/metrics/HistoryCharts";
import { clampRange, HistoryOffNote, MetricsNotes, RangePicker, useRetentionHours } from "../../components/metrics/common";
import { mainDisk } from "../../components/metrics/HostSummaryStrip";
import { Sparkline } from "../../components/Sparkline";
import { Button, PageHeader } from "../../components/ui";
import { ContainerTable } from "./ContainerTable";

function Tile({ title, value, detail, children }: { title: string; value: ReactNode; detail?: ReactNode; children?: ReactNode }) {
  return (
    <section className="flex min-w-0 flex-col rounded-lg border border-line bg-surface px-4 py-3.5 shadow-xs">
      <h3 className="text-sm font-medium text-muted">{title}</h3>
      <p className="mt-1 text-2xl leading-8 font-semibold tracking-tight tabular-nums">{value}</p>
      <p className="min-h-4 text-xs text-muted tabular-nums">{detail}</p>
      {children && <div className="mt-auto pt-3">{children}</div>}
    </section>
  );
}

function liveValues(samples: LiveSample[], pick: (s: LiveSample) => number | null): number[] {
  return samples.map(pick).filter((v): v is number => v !== null && Number.isFinite(v));
}

function LiveStatusLine({ live, online, offlineText }: { live: HostLiveState & { retryNow: () => void }; online: boolean; offlineText: string }) {
  let text: ReactNode;
  if (!online) text = offlineText;
  else
    switch (live.status) {
      case "paused":
        text = "Live values are paused while the page is hidden.";
        break;
      case "connecting":
        text = live.latest ? "Reconnecting…" : "Connecting to live values…";
        break;
      case "live":
        text = (
          <>
            <span aria-hidden="true" className="mr-1 inline-block size-2 rounded-full bg-ok align-middle" />
            Live{live.latest?.source === "container" ? " · values from BoxShip's container view" : ""}
          </>
        );
        break;
      case "error":
        text = `Live values failed: ${live.message}`;
        break;
      case "retrying":
        text = `${live.message ? live.message + " " : "Live connection lost. "}Retrying in ${live.retryIn} s.`;
        break;
      default:
        text = "";
    }
  return (
    <p role="status" className="flex min-h-8 flex-wrap items-center justify-end gap-2 text-xs text-muted">
      {text}
      {online && (live.status === "retrying" || live.status === "error") && <Button onClick={live.retryNow}>Retry now</Button>}
    </p>
  );
}

function LiveTiles({ live, disks }: { live: HostLiveState; disks: Disk[] }) {
  const s = live.latest;
  const samples = live.samples;
  const memPct = percentOf(s?.memUsed, s?.memTotal);
  const swapPct = s?.swapTotal ? percentOf(s.swapUsed, s.swapTotal) : null;
  // The Docker data root: live numbers when the sample has them, else the disk helper's last result.
  const main = mainDisk(disks);
  const liveDisk = s?.diskUsed != null && s.diskTotal ? { used: s.diskUsed, total: s.diskTotal } : null;
  const disk = liveDisk ?? main;
  const meters = disks.length
    ? disks.map((d) => ({ label: d === main ? `Docker data (${d.path})` : d.path, ...(d === main && liveDisk ? liveDisk : d) }))
    : liveDisk
      ? [{ label: "Docker data", ...liveDisk }]
      : [];
  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
      <Tile title="CPU" value={formatPercent(s?.cpu)} detail={s?.load1 != null ? `Load ${formatNumber(s.load1)} (1 min)` : ""}>
        <Sparkline values={liveValues(samples, (x) => x.cpu)} max={100} capacity={LIVE_WINDOW} label="Live CPU use" />
      </Tile>
      <Tile
        title="Memory"
        value={s?.memUsed != null ? formatBytes(s.memUsed) : "—"}
        detail={s?.memTotal ? `of ${formatBytes(s.memTotal)} (${formatPercent(memPct)})` : ""}
      >
        <Sparkline values={liveValues(samples, (x) => x.memUsed)} max={s?.memTotal || undefined} capacity={LIVE_WINDOW} label="Live memory use" />
      </Tile>
      <Tile
        title="Network"
        value={
          <>
            <span aria-hidden="true">↓ </span>
            <span className="sr-only">In </span>
            {formatRate(s?.netRx)}
          </>
        }
        detail={
          s && (s.netRx !== null || s.netTx !== null) ? (
            <>
              <span aria-hidden="true">↑ </span>
              <span className="sr-only">Out </span>
              {formatRate(s.netTx)}
            </>
          ) : s ? (
            "Not measured on this host"
          ) : (
            ""
          )
        }
      >
        <Sparkline
          values={liveValues(samples, (x) => (x.netRx === null && x.netTx === null ? null : (x.netRx ?? 0) + (x.netTx ?? 0)))}
          capacity={LIVE_WINDOW}
          label="Live network traffic"
        />
      </Tile>
      <Tile title="Swap" value={s?.swapTotal ? formatBytes(s.swapUsed ?? 0) : s ? "None" : "—"} detail={s?.swapTotal ? `of ${formatBytes(s.swapTotal)}` : ""}>
        {s?.swapTotal ? <Meter compact label="Swap used" value={swapPct} /> : null}
      </Tile>
      <Tile title="Disk" value={disk ? formatBytes(disk.used) : "—"} detail={disk ? `of ${formatBytes(disk.total)}` : "Not measured yet"}>
        <div className="space-y-2">
          {meters.map((d) => (
            <Meter key={d.label} compact label={d.label} value={percentOf(d.used, d.total)} detail={`${formatBytes(d.used)} of ${formatBytes(d.total)}`} />
          ))}
        </div>
      </Tile>
      <Tile title="Running" value={s?.running != null ? `${s.running} ${s.running === 1 ? "container" : "containers"}` : "—"} />
    </div>
  );
}

/** What the host is: system, engine and size, on one line of facts. */
function SystemFacts({ hostId }: { hostId: string }) {
  const info = useOverview(hostId).data?.info;
  if (!info) return null;
  const facts: [string, ReactNode][] = [
    ["System", info.os],
    ["Kernel", info.kernelVersion],
    ["Architecture", info.arch],
    ["Docker", info.serverVersion],
    ["CPUs", info.cpus],
    ["Memory", formatBytes(info.memTotal)],
  ];
  return (
    <dl aria-label="Host system" className="flex flex-wrap gap-x-8 gap-y-2 rounded-lg border border-line bg-surface px-4 py-3 text-sm">
      {facts
        .filter(([, v]) => v !== undefined && v !== null && v !== "")
        .map(([k, v]) => (
          <div key={k} className="min-w-0">
            <dt className="text-xs text-muted">{k}</dt>
            <dd className="figures [overflow-wrap:anywhere]">{v}</dd>
          </div>
        ))}
    </dl>
  );
}

/** /hosts/:hostId/metrics: live tiles, history charts and the container table. */
export function HostMetricsPage() {
  const { hostId = "" } = useParams();
  return <HostMetrics key={hostId} hostId={hostId} />;
}

function HostMetrics({ hostId }: { hostId: string }) {
  const { host } = useHost(hostId);
  // Until the host list arrives the status is unknown: no socket yet, no offline text.
  const online = host?.status === "online";
  const known = host !== undefined;
  const live = useHostLive(hostId, online);
  const retention = useRetentionHours();
  const [picked, setPicked] = useState<MetricsRange>("6h");
  const range = clampRange(picked, retention);
  const history = useHostHistory(hostId, range);
  const summary = useMetricsSummary();
  const enabled = summary.data?.enabled !== false;
  const interval = summary.data?.interval ?? 60;

  const data = history.data && typeof history.data === "object" && !Array.isArray(history.data) ? history.data : undefined;
  const points = Array.isArray(data?.host?.points) ? data.host.points : [];
  const notes = [...(Array.isArray(data?.notes) ? data.notes : []), ...(live.latest?.notes ?? [])];
  const disks = Array.isArray(data?.disk) ? data.disk : [];

  let historyBody: ReactNode;
  if (history.isPending) historyBody = <p className="text-sm text-muted">Loading history…</p>;
  else if (history.error && !data) historyBody = <p className="text-sm text-muted">History is not available: {history.error.message}</p>;
  else if (!data || points.length === 0)
    historyBody = enabled ? (
      <p className="rounded-lg border border-dashed border-line-strong px-3 py-10 text-center text-sm text-muted">
        No history yet. BoxShip samples this host {everyText(interval)}; the charts fill in from the next sample.
      </p>
    ) : null;
  else historyBody = <HistoryCharts data={data} range={range} nowSec={history.dataUpdatedAt / 1000} />;

  return (
    <div className="space-y-5">
      <section className="space-y-3" aria-labelledby="metrics-live">
        <PageHeader
          title="Metrics"
          description="Live use of the whole host, its history, and what each container takes of it."
          actions={
            <LiveStatusLine
              live={live}
              online={online || !known}
              offlineText="The host is offline: live values return when it reconnects. Stored history is below."
            />
          }
        />
        <h3 id="metrics-live" className="sr-only">
          Live values
        </h3>
        <SystemFacts hostId={hostId} />
        <MetricsNotes notes={notes} />
        {(online || !known) && <LiveTiles live={live} disks={disks} />}
      </section>

      <section className="space-y-3" aria-labelledby="metrics-history">
        <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
          <h3 id="metrics-history" className="text-base font-semibold">
            History
          </h3>
          <RangePicker value={range} onChange={setPicked} retentionHours={retention} />
        </div>
        {!enabled && <HistoryOffNote />}
        {historyBody}
      </section>

      <GpuCard hostId={hostId} detailsTo={`/hosts/${encodeURIComponent(hostId)}/gpus`} />
      <ContainerTable hostId={hostId} />
    </div>
  );
}
