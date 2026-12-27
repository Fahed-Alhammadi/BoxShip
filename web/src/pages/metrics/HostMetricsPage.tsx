import { useState, type ReactNode } from "react";
import { useParams } from "react-router";
import { ChartNoAxesCombined } from "lucide-react";
import { useHost, useOverview } from "../../api/hosts";
import { LIVE_WINDOW, useHostHistory, useHostLive, useMetricsSummary, type HostLiveState, type LiveSample } from "../../api/metrics";
import type { Disk, HostPoint, MetricsRange } from "../../api/types";
import { formatBytes } from "../../format";
import { hostAwayKind } from "../../components/hostAway";
import { HourTrace } from "../../components/dashboard/LiveStrip";
import { maxOf } from "../../components/charts/path";
import { ChartSkeleton } from "../../components/charts/LazyTimeSeriesChart";
import { Meter, meterTone } from "../../components/charts/Meter";
import { formatNumber, formatPercent, formatRate, percentOf } from "../../components/charts/scale";
import { GpuCard } from "../../components/GpuCard";
import { everyText } from "../../components/metrics/ContainerHistory";
import { HistoryCharts } from "../../components/metrics/HistoryCharts";
import { clampRange, HistoryOffNote, MetricsNotes, RangePicker, useRetentionHours } from "../../components/metrics/common";
import { mainDisk } from "../../components/metrics/HostSummaryStrip";
import { Sparkline } from "../../components/Sparkline";
import { Figure, StatStrip, type Stat } from "../../components/StatStrip";
import { EmptyState, LineSkeleton, NotRefreshed, PageHeader, panelClass } from "../../components/ui";
import { ContainerTable } from "./ContainerTable";

function liveValues(samples: LiveSample[], pick: (s: LiveSample) => number | null): number[] {
  return samples.map(pick).filter((v): v is number => v !== null && Number.isFinite(v));
}

function LiveStatusLine({ live, online, offlineText, traces }: { live: HostLiveState & { retryNow: () => void }; online: boolean; offlineText: string; traces: boolean }) {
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
        text = `Live, the lines show ${traces ? "the last hour" : "what arrived since you opened this page"}${live.latest?.source === "container" ? " · values from BoxShip's container view" : ""}`;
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
    <>
      <span role="status">{text}</span>
      {online && (live.status === "retrying" || live.status === "error") && (
        <button
          type="button"
          onClick={live.retryNow}
          className="-my-1.5 inline-flex min-h-10 cursor-pointer items-center font-medium text-accent hover:underline lg:my-0 lg:min-h-0"
        >
          Retry now
        </button>
      )}
    </>
  );
}

const toneOf = (pct: number | null): Stat["tone"] => {
  const t = pct === null ? "ok" : meterTone(pct);
  return t === "ok" ? undefined : t;
};

/** The host now: CPU, memory, disk and network, each with its last hour (or, without history, with a line that grows while the page is open). What is not measured says so. */
function LiveFigures({ hostId, live, online, known, disk, offlineText }: { hostId: string; live: HostLiveState & { retryNow: () => void }; online: boolean; known: boolean; disk: { used: number; total: number } | null; offlineText: string }) {
  const hour = useHostHistory(hostId, "1h");
  const past = Array.isArray(hour.data?.host?.points) ? hour.data.host.points : [];
  // While the host is away: its last stored values, drawn quieter.
  const s: HostPoint | null = online ? live.latest : (past[past.length - 1] ?? null);
  const samples = online ? live.samples : [];
  const waiting = !s && online && live.status !== "error";
  const memPct = percentOf(s?.memUsed, s?.memTotal);
  const diskPct = disk ? percentOf(disk.used, disk.total) : null;
  const step = hour.data?.host?.step ?? 60;
  const traces = past.length > 1;
  // The height of the line stays free until there is one, so that nothing jumps.
  const line = (pick: (x: HostPoint) => number | null, what: string, max?: number) => {
    if (hour.isPending) return <div className="h-10" />;
    if (!traces) return <Sparkline tone="block" values={liveValues(samples, pick)} max={max} capacity={LIVE_WINDOW} label={`Live ${what}`} />;
    const top = max ?? maxOf([past.map(pick)]) * 1.1;
    return <HourTrace points={past} step={step} series={[pick]} top={top} label={`${what[0].toUpperCase()}${what.slice(1)} over the last hour`} />;
  };
  const value = (v: ReactNode | null) => (waiting ? <span aria-hidden="true">…</span> : v);
  const stats: Stat[] = [
    {
      label: "CPU",
      percent: s?.cpu ?? null,
      color: "cpu",
      value: value(s?.cpu != null ? formatPercent(s.cpu) : null),
      detail: s?.load1 != null ? `Load ${formatNumber(s.load1)} (1 min)` : "",
      tone: toneOf(s?.cpu ?? null),
      chart: line((x) => x.cpu, "CPU use", 100),
    },
    {
      label: "Memory",
      ...(memPct !== null || waiting ? { percent: memPct } : {}),
      color: "mem",
      value: value(s?.memUsed != null ? memPct !== null ? formatPercent(memPct) : <Figure text={formatBytes(s.memUsed)} /> : null),
      detail: s?.memUsed != null && s.memTotal ? `${formatBytes(s.memUsed)} of ${formatBytes(s.memTotal)}` : "",
      tone: toneOf(memPct),
      chart: line((x) => x.memUsed, "memory use", s?.memTotal || undefined),
    },
    {
      label: "Disk",
      percent: diskPct,
      color: "disk",
      value: disk ? formatPercent(diskPct) : value(null),
      detail: disk ? `${formatBytes(disk.used)} of ${formatBytes(disk.total)}` : "",
      tone: toneOf(diskPct),
      chart: line((x) => percentOf(x.diskUsed, x.diskTotal), "disk use", 100),
    },
    {
      label: "Network",
      color: "net",
      value: value(
        s && (s.netRx !== null || s.netTx !== null) ? (
          <>
            <span aria-hidden="true">↓ </span>
            <span className="sr-only">In </span>
            <Figure text={formatRate(s.netRx)} />
          </>
        ) : null,
      ),
      detail:
        s && s.netTx !== null ? (
          <>
            <span aria-hidden="true">↑ </span>
            <span className="sr-only">Out </span>
            {formatRate(s.netTx)}
          </>
        ) : (
          ""
        ),
      chart: line((x) => (x.netRx === null && x.netTx === null ? null : (x.netRx ?? 0) + (x.netTx ?? 0)), "network traffic"),
    },
  ];
  return <StatStrip label="Live values" stats={stats} stale={!online && known} footer={
        <>
          <LiveStatusLine live={live} online={online} offlineText={s ? `Last stored values. ${offlineText}` : offlineText} traces={traces} />
          {online && s?.running != null && (
            <span className="figures">
              {s.running} {s.running === 1 ? "container" : "containers"} running
            </span>
          )}
        </>
      } />;
}

/** What the four figures leave out: swap and every file system. */
function MoreFigures({ live, disks, main, liveDisk, waiting }: { live: LiveSample | null; waiting: boolean; disks: Disk[]; main: Disk | null; liveDisk: { used: number; total: number } | null }) {
  // Docker's folder on the system disk: two paths with the same figures are one disk, so one line.
  const root = disks.find((d) => d.path === "/");
  const same = main && root && main !== root && main.used === root.used && main.total === root.total;
  const meters = disks.length
    ? disks
        .filter((d) => !(same && d === root))
        .map((d) => ({
          label: d === main ? (same ? "Disk / (also Docker data)" : `Docker data (${d.path})`) : `Disk ${d.path}`,
          ...(d === main && liveDisk ? liveDisk : d),
        }))
    : liveDisk
      ? [{ label: "Docker data", ...liveDisk }]
      : [];
  // As high as with swap and two file systems, until all of it is known.
  const room = waiting ? "min-h-32 sm:min-h-[5.625rem] xl:min-h-[3.25rem]" : "";
  if (!live && meters.length === 0) {
    return waiting ? <div aria-hidden="true" className={`${room} ${panelClass}`} /> : null;
  }
  return (
    <section aria-label="More values" className={`grid content-start gap-x-8 gap-y-3 px-4 py-3 ${room} sm:grid-cols-[repeat(auto-fit,minmax(17rem,1fr))] ${panelClass}`}>
      {live && (
        <Meter
          compact
          label="Swap"
          value={live.swapTotal ? percentOf(live.swapUsed, live.swapTotal) : null}
          detail={live.swapTotal ? `${formatBytes(live.swapUsed ?? 0)} of ${formatBytes(live.swapTotal)}` : "None"}
        />
      )}
      {meters.map((d) => (
        <Meter key={d.label} compact label={d.label} value={percentOf(d.used, d.total)} detail={`${formatBytes(d.used)} of ${formatBytes(d.total)}`} />
      ))}
    </section>
  );
}

/** What the host is, on one line: system, engine and size. */
function useSystemLine(hostId: string): ReactNode {
  const q = useOverview(hostId);
  const i = q.data?.info;
  if (!i) return q.isPending ? <LineSkeleton className="w-80 max-w-full" /> : "Live use of the whole host, its history, and what each container takes of it.";
  return [
    i.os,
    i.kernelVersion && `Kernel ${i.kernelVersion}`,
    i.arch,
    i.serverVersion && `Docker ${i.serverVersion}`,
    i.cpus && `${i.cpus} ${i.cpus === 1 ? "CPU" : "CPUs"}`,
    i.memTotal && `${formatBytes(i.memTotal)} memory`,
  ]
    .filter(Boolean)
    .join(" · ");
}

/** /hosts/:hostId/metrics: live figures, history charts and the container table. */
export function HostMetricsPage() {
  const { hostId = "" } = useParams();
  return <HostMetrics key={hostId} hostId={hostId} />;
}

function HostMetrics({ hostId }: { hostId: string }) {
  const { host } = useHost(hostId);
  // Until the host list arrives the status is unknown: no socket yet, no offline text.
  const online = host?.status === "online";
  const away = hostAwayKind(host);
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
  if (history.isPending)
    historyBody = (
      <div role="status" className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <span className="sr-only">Loading history…</span>
        {["CPU", "Memory", "Disk", "Network"].map((t) => (
          <ChartSkeleton key={t} title={t} />
        ))}
      </div>
    );
  else if (history.error && !data) historyBody = <p className="text-sm text-muted">History is not available: {history.error.message}</p>;
  else if (!data || points.length === 0)
    historyBody = enabled ? (
      <section className={panelClass}>
        <EmptyState icon={<ChartNoAxesCombined />}>
          {away === ""
            ? `No history yet. BoxShip samples this host ${everyText(interval)}; the charts fill in from the next sample.`
            : away === "new"
              ? "Shows up once the agent connects."
              : "There is no history of this host for the chosen time."}
        </EmptyState>
      </section>
    ) : null;
  else
    historyBody = (
      <>
        <NotRefreshed error={history.error} at={history.dataUpdatedAt} />
        <HistoryCharts data={data} range={range} nowSec={history.dataUpdatedAt / 1000} />
      </>
    );

  // The Docker data root: live numbers when the sample has them, else the disk helper's last result.
  const now = online ? live.latest : null;
  const main = mainDisk(disks);
  const liveDisk = now?.diskUsed != null && now.diskTotal ? { used: now.diskUsed, total: now.diskTotal } : null;
  const system = useSystemLine(hostId);

  return (
    <div className="space-y-6">
      <section className="space-y-4">
        <PageHeader title="Resources" description={system} />
        <LiveFigures
          hostId={hostId}
          live={live}
          online={online || !known}
          known={known}
          disk={liveDisk ?? main}
          offlineText={
            away === "new"
              ? "Live values start once the agent connects."
              : `The host is offline: live values return when it reconnects.${points.length > 0 ? " Stored history is below." : ""}`
          }
        />
        <MoreFigures live={now} disks={disks} main={main} liveDisk={liveDisk} waiting={history.isPending || (!now && (online || !known) && live.status !== "error" && live.status !== "retrying")} />
        <MetricsNotes notes={notes} />
      </section>

      <section className="space-y-3" aria-labelledby="metrics-history">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 id="metrics-history" className="text-base font-semibold">
            History
          </h3>
          <RangePicker value={range} onChange={setPicked} retentionHours={retention} />
        </div>
        {!enabled && <HistoryOffNote />}
        {historyBody}
      </section>

      <ContainerTable hostId={hostId} />
      <GpuCard hostId={hostId} detailsTo={`/hosts/${encodeURIComponent(hostId)}/gpus`} />
    </div>
  );
}
