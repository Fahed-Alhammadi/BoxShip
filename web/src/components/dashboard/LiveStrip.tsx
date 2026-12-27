import { useId, type ReactNode } from "react";
import { useHostHistory, useHostLive, useMetricsSummary } from "../../api/metrics";
import type { HostPoint } from "../../api/types";
import { formatBytes } from "../../format";
import { meterTone } from "../charts/Meter";
import { areaPath, linePath, maxOf } from "../charts/path";
import { formatPercent, formatRate, percentOf } from "../charts/scale";
import { timeAgo } from "../HostStatusBadge";
import { HistoryOffNote, ProcHintInline } from "../metrics/common";
import { diskOf } from "../metrics/HostSummaryStrip";
import { Figure, StatStrip, type Stat } from "../StatStrip";

const HOUR = 3600;
const BOX = { width: 300, height: 40 };

type Pick = (p: HostPoint) => number | null;

/** The last hour of one or two series as lines, the newest at the right. A gap in the data is a gap in the line. */
export function HourTrace({
  points,
  step,
  series,
  top,
  label,
}: {
  points: HostPoint[];
  step: number;
  series: Pick[];
  /** The value at the upper edge. */
  top: number;
  label: string;
}) {
  const times = points.map((p) => p.t);
  const to = times[times.length - 1];
  const shade = useId();
  // Room for the line's own width at the top and at the foot.
  const frame = { from: to - HOUR, to, top: top > 0 ? top : 1, width: BOX.width, height: BOX.height - 3 };
  return (
    <svg role="img" aria-label={label} viewBox={`0 -2 ${BOX.width} ${BOX.height}`} preserveAspectRatio="none" className="block h-10 w-full">
      <defs>
        <linearGradient id={shade} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="currentColor" stopOpacity="0.32" />
          <stop offset="1" stopColor="currentColor" stopOpacity="0.02" />
        </linearGradient>
      </defs>
      {series.map((pick, i) => {
        const values = points.map(pick);
        return (
          <g key={i} className={i === 0 ? undefined : "text-chart-2"}>
            {i === 0 && <path d={areaPath(times, values, step, frame)} fill={`url(#${shade})`} />}
            <path
              d={linePath(times, values, step, frame)}
              fill="none"
              stroke="currentColor"
              strokeWidth={i === 0 ? 2 : 1.5}
              strokeDasharray={i === 0 ? undefined : "3 3"}
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          </g>
        );
      })}
    </svg>
  );
}

/**
 * The figures at the top of the dashboard: CPU, memory, disk and
 * network now, each with its last hour. Figures come from the live socket and,
 * until it answers, from the last stored sample. What is not measured says so.
 */
export function LiveStrip({ hostId, online, cpus }: { hostId: string; online: boolean; cpus?: number }) {
  const summary = useMetricsSummary();
  const history = useHostHistory(hostId, "1h");
  const live = useHostLive(hostId, online);
  const row = Array.isArray(summary.data?.hosts) ? summary.data.hosts.find((h) => h?.hostId === hostId) : undefined;
  const stored = row?.latest ?? null;
  const now = online ? live.latest : null;
  const off = summary.data?.enabled === false;

  const data = history.data && typeof history.data === "object" && !Array.isArray(history.data) ? history.data.host : undefined;
  const points = Array.isArray(data?.points) ? data.points : [];
  const step = data?.step ?? 60;

  const pick = (k: Exclude<keyof HostPoint, "t">) => now?.[k] ?? stored?.[k] ?? null;
  const cpu = pick("cpu");
  const memUsed = pick("memUsed");
  const memTotal = pick("memTotal");
  const mem = percentOf(memUsed, memTotal);
  const disk = diskOf(now, null) ?? (row ? diskOf(stored, row.disk) : null);
  const diskPct = disk ? percentOf(disk.used, disk.total) : null;
  const rx = pick("netRx");
  const tx = pick("netTx");

  const known = now !== null || stored !== null;
  const waiting = !known && (summary.isPending || (online && live.status !== "error"));
  const tone = (pct: number | null): Stat["tone"] => {
    const t = pct === null ? "ok" : meterTone(pct);
    return t === "ok" ? undefined : t;
  };
  const trace = (series: Pick[], what: string, text: (v: number) => string, fixedTop?: number, floor = 0): ReactNode => {
    const all = series.map((s) => points.map(s));
    const has = (v: number | null): v is number => v !== null && Number.isFinite(v);
    // Room for the line while the history is on its way, so that the page does not jump.
    if (!all.some((s) => s.filter(has).length > 1)) return history.isPending ? <div className="h-10" /> : undefined;
    const peak = maxOf(all);
    return (
      <HourTrace
        points={points}
        step={step}
        series={series}
        top={fixedTop ?? Math.max(floor, peak * 1.1)}
        label={`${what} over the last hour, at most ${text(peak)}`}
      />
    );
  };
  const peakCpu = maxOf([points.map((p) => p.cpu), [cpu]]); // the figure beside it may be newer than the last point

  const value = (v: ReactNode | null) => (waiting ? <span aria-hidden="true">…</span> : v);
  const stats: Stat[] = [
    {
      label: "CPU",
      percent: cpu,
      color: "cpu",
      value: value(cpu === null ? null : formatPercent(cpu)),
      tone: tone(cpu),
      detail: [cpus ? `${cpus} CPUs` : "", points.length > 1 && peakCpu > 0 ? `peak ${formatPercent(peakCpu)}` : ""].filter(Boolean).join(", "),
      // At least 10 % high, so that a quiet host does not look busy.
      chart: trace([(p) => p.cpu], "CPU", formatPercent, undefined, 10),
    },
    {
      label: "Memory",
      percent: mem,
      color: "mem",
      value: value(mem === null ? null : formatPercent(mem)),
      tone: tone(mem),
      detail: memUsed !== null && memTotal ? `${formatBytes(memUsed)} of ${formatBytes(memTotal)}` : "",
      chart: trace([(p) => percentOf(p.memUsed, p.memTotal)], "Memory", formatPercent, 100),
    },
    {
      label: "Disk",
      percent: diskPct,
      color: "disk",
      value: value(diskPct === null ? null : formatPercent(diskPct)),
      tone: tone(diskPct),
      detail: disk ? `${formatBytes(disk.used)} of ${formatBytes(disk.total)}` : "",
      chart: trace([(p) => percentOf(p.diskUsed, p.diskTotal)], "Disk", formatPercent, 100),
    },
    {
      label: "Network",
      color: "net",
      value: value(
        rx === null && tx === null ? null : (
          <>
            <span aria-hidden="true">↓ </span>
            <span className="sr-only">in </span>
            <Figure text={formatRate(rx)} />
          </>
        ),
      ),
      detail:
        tx === null ? (
          ""
        ) : (
          <>
            <span aria-hidden="true">↑ </span>
            <span className="sr-only">out </span>
            {formatRate(tx)}
          </>
        ),
      chart: trace([(p) => p.netRx, (p) => p.netTx], "Network traffic", formatRate),
    },
  ];

  const anyTrace = !history.isPending && stats.some((s) => s.chart);
  let note = "";
  if (!online && stored) note = `Last values, from ${timeAgo(new Date(stored.t * 1000).toISOString())}`;
  else if (summary.error && !summary.data && !now) note = `Resource use is not available: ${summary.error.message}`;
  else if (anyTrace) note = "The lines show the last hour. Network: solid is in, dashed is out";
  else if (!off && !waiting && !history.isPending) note = "The lines appear once there is some history";
  else if (waiting) note = "Waiting for the first sample";

  return (
    <div className="space-y-2">
      <StatStrip
        label="Host resources"
        stats={stats}
        stale={!online}
        footer={!off && note}
      />
      {off && (
        <HistoryOffNote compact />
      )}
      <ProcHintInline notes={row?.notes} />
    </div>
  );
}
