import { useState } from "react";
import { Link, useParams } from "react-router";
import { Check, Copy } from "lucide-react";
import { shortGpuUuid, useGpuInfo, useGpuReadings } from "../../api/gpu";
import type { Gpu, GpuReading } from "../../api/types";
import { formatBytes } from "../../format";
import { ChartSkeleton, LazyTimeSeriesChart } from "../../components/charts/LazyTimeSeriesChart";
import { GpuCard } from "../../components/GpuCard";
import { useLoadFailed } from "../../components/LoadFailed";
import { Figure, StatStrip, type Stat } from "../../components/StatStrip";
import { Badge, Card, ErrorBanner, IconButton, LineSkeleton, PageHeader, panelClass, SkeletonLines } from "../../components/ui";

function CopyId({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <IconButton
      label={done ? "Copied" : label}
      onClick={() => {
        void navigator.clipboard?.writeText(text).then(() => setDone(true));
      }}
    >
      {done ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
    </IconButton>
  );
}

function whole(n: number | null | undefined, unit: string): string | null {
  return n == null ? null : `${Math.round(n)}${unit}`;
}

/** One GPU: what it is, and its readings now. A value it does not report says so; it is never shown as zero. */
function Device({ d, ready, r, waiting }: { d: Gpu; ready: boolean; r: GpuReading | undefined; waiting: boolean }) {
  const memoryPercent = r?.memoryUsed != null && r.memoryTotal ? (r.memoryUsed / r.memoryTotal) * 100 : null;
  const value = (text: string | null) =>
    text === null ? <span className="text-sm font-normal">{waiting ? "Reading…" : "Not reported"}</span> : <Figure text={text} />;
  const fan = whole(r?.fan, " %");
  const stats: Stat[] = [
    { label: "Load", color: "gpu", ...(r?.load != null ? { percent: r.load } : {}), detail: "of the whole GPU", value: value(whole(r?.load, " %")) },
    { label: "Temperature", value: value(whole(r?.temperature, " °C")), detail: waiting ? "" : fan === null ? "Fan not reported" : `Fan ${fan}` },
    {
      label: "Memory",
      color: "mem",
      ...(memoryPercent !== null ? { percent: memoryPercent } : {}),
      value: value(memoryPercent !== null ? whole(memoryPercent, " %") : r?.memoryUsed != null ? formatBytes(r.memoryUsed) : null),
      detail: r?.memoryUsed != null && r.memoryTotal != null ? `${formatBytes(r.memoryUsed)} of ${formatBytes(r.memoryTotal)}` : "",
    },
    { label: "Power", value: value(whole(r?.power, " W")) },
  ];
  return (
    <li className="min-w-0 space-y-3">
      <div>
        <div className="flex flex-wrap items-center gap-x-3">
          <h3 className="text-base font-semibold [overflow-wrap:anywhere]">{d.model || "NVIDIA GPU"}</h3>
          <Badge tone={ready ? "ok" : "warn"}>{ready ? "Ready for containers" : "Not usable by containers"}</Badge>
        </div>
        <div className="flex flex-wrap items-center gap-x-4 text-xs text-muted">
          <span>GPU {d.index}</span>
          {d.busId && (
            <span>
              PCI address <span className="font-mono">{d.busId}</span>
            </span>
          )}
          <span className="inline-flex items-center">
            <span title={d.uuid}>
              ID <span className="font-mono">{shortGpuUuid(d.uuid)}</span>
            </span>
            <CopyId text={d.uuid} label={`Copy the ID of GPU ${d.index}`} />
          </span>
        </div>
      </div>
      <StatStrip label={`Readings of GPU ${d.index}`} stats={stats} footer={<span>{r ? "Read every 10 seconds while this page is open" : waiting ? "Reading the GPU…" : "No live readings"}</span>} />
    </li>
  );
}

/** One set of readings, kept in the page for the charts. */
interface Sample {
  t: number;
  readings: GpuReading[];
}

const CHART_HEIGHT = 110;
const chartGrid = "grid grid-cols-1 gap-4 md:grid-cols-2";

/** The page keeps at most an hour of readings (one every 10 s). */
const MAX_SAMPLES = 360;
/** Readings further apart than this are drawn as a gap (the tab was in the background). */
const GAP_SECONDS = 25;

/**
 * The readings since the page was opened, oldest first. Nothing is stored on
 * the server: the list starts empty on every visit and for every host.
 */
function useGpuSamples(hostId: string, at: number | undefined, readings: GpuReading[]): Sample[] {
  const [state, setState] = useState<{ hostId: string; samples: Sample[] }>({ hostId, samples: [] });
  let samples = state.hostId === hostId ? state.samples : [];
  // A new reading arrived: add it while rendering (no effect, so no extra frame).
  if (at && readings.length > 0 && (samples.length === 0 || samples[samples.length - 1].t < at)) {
    samples = [...samples, { t: at, readings }].slice(-MAX_SAMPLES);
    setState({ hostId, samples });
  }
  return samples;
}

function GpuCharts({ d, samples, named }: { d: Gpu; samples: Sample[]; named: boolean }) {
  const mine = samples.map((s) => s.readings.find((r) => r.uuid === d.uuid));
  const times = samples.map((s) => s.t);
  const to = times[times.length - 1];
  // At least five minutes wide, so the first points do not fill the chart.
  const from = Math.min(times[0], to - 300);
  const common = { times, step: GAP_SECONDS, from, to, height: CHART_HEIGHT };
  const col = (pick: (r: GpuReading) => number | null) => mine.map((r) => (r ? pick(r) : null));
  const has = (values: (number | null)[]) => values.some((v) => v !== null);
  const load = col((r) => r.load);
  const temperature = col((r) => r.temperature);
  const memory = col((r) => r.memoryUsed);
  const power = col((r) => r.power);
  const total = [...mine].reverse().find((r) => r?.memoryTotal)?.memoryTotal ?? undefined;
  return (
    <li>
      {named && (
        <h3 className="mb-2 text-sm font-medium">
          GPU {d.index}
          {d.model ? `, ${d.model}` : ""}
        </h3>
      )}
      <div className={chartGrid}>
        {has(load) && <LazyTimeSeriesChart {...common} color="gpu" title="Load" unit="percent" top={100} series={[{ key: "load", label: "Load", values: load }]} />}
        {has(temperature) && (
          <LazyTimeSeriesChart {...common} color="warm" title="Temperature" unit="number" detail="°C" series={[{ key: "temp", label: "Temperature", values: temperature }]} />
        )}
        {has(memory) && (
          <LazyTimeSeriesChart
            {...common}
            color="mem"
        title="Memory"
            unit="bytes"
            top={total}
            detail={total ? `of ${formatBytes(total)}` : undefined}
            series={[{ key: "mem", label: "Used", values: memory }]}
          />
        )}
        {has(power) && <LazyTimeSeriesChart {...common} color="cpu" title="Power" unit="number" detail="watts" series={[{ key: "power", label: "Power", values: power }]} />}
      </div>
    </li>
  );
}

/** /hosts/:hostId/gpus: the host's GPUs and whether containers can use them. */
export function HostGpusPage() {
  const { hostId = "" } = useParams();
  const q = useGpuInfo(hostId);
  const g = q.data;
  const failed = useLoadFailed(q);
  // Readings are taken only where Docker can hand a GPU to a container.
  const rq = useGpuReadings(hostId, !!g?.available);
  const readings = rq.data?.readings ?? [];
  const samples = useGpuSamples(hostId, rq.data?.at, readings);
  const live = readings.length > 0;
  const waiting = !!g?.available && rq.isPending;
  const note = !g?.available ? "" : (rq.error?.message ?? rq.data?.note ?? "");
  // A host that did not list its GPUs still shows the ones nvidia-smi named.
  const devices: Gpu[] = g?.devices.length ? g.devices : readings.map((r) => ({ index: r.index, uuid: r.uuid, model: "", busId: "" }));
  const n = devices.length;
  const readingOf = (d: Gpu) => readings.find((r) => r.uuid === d.uuid) ?? (g?.devices.length ? undefined : readings.find((r) => r.index === d.index));
  const base = `/hosts/${encodeURIComponent(hostId)}`;

  const access = g?.available
    ? `ready for containers through ${g.runtime ? "the NVIDIA runtime" : "CDI devices"}`
    : "Docker cannot hand a GPU to a container";
  const count = !g ? "" : n > 0 ? `${n} ${n === 1 ? "GPU" : "GPUs"}` : g.source === "host" ? "No GPU found" : "The host did not list its GPUs";

  return (
    <div className="space-y-6">
      <PageHeader title="GPUs" description={g ? (n > 0 || g.available ? `${count}, ${access}` : count) : failed ? undefined : <LineSkeleton className="w-80 max-w-full" />} />
      {q.isPending && !failed && <SkeletonLines rows={3} className={panelClass} />}
      {note && !live ? <ErrorBanner>GPU readings are not available: {note}</ErrorBanner> : null}

      {n > 0 && (
        <ul aria-label="Devices" className={`grid grid-cols-1 gap-6 ${n > 1 ? "xl:grid-cols-2" : ""}`}>
          {devices.map((d) => (
            <Device key={d.uuid} d={d} ready={!!g?.available} r={readingOf(d)} waiting={waiting} />
          ))}
        </ul>
      )}

      {(live || (waiting && n > 0)) && (
        <section aria-labelledby="gpu-history" className="space-y-3">
          <div>
            <h3 id="gpu-history" className="text-base font-semibold">
              Since you opened this page
            </h3>
            <p className="text-xs text-muted">
              {samples.length < 2 ? "The charts appear with the second reading, in a few seconds. " : ""}
              One point every 10 seconds, for up to an hour. The charts are kept in this page only: they start again when you reload or leave.
            </p>
          </div>
          {samples.length < 2 ? (
            <div className={chartGrid}>
              {["Load", "Temperature", "Memory", "Power"].map((t) => (
                <ChartSkeleton key={t} title={t} height={CHART_HEIGHT} />
              ))}
            </div>
          ) : (
            <ul className="space-y-4">
              {devices.map((d) => (
                <GpuCharts key={d.uuid} d={d} samples={samples} named={n > 1} />
              ))}
            </ul>
          )}
        </section>
      )}

      {(!q.isPending || failed) && (
        <div className={`grid grid-cols-1 items-start gap-4 ${n > 0 || g?.available ? "xl:grid-cols-2" : ""}`}>
          <GpuCard hostId={hostId} title="Docker support" devices={false} />
          {(n > 0 || g?.available) && (
            <Card
              title="Giving a container a GPU"
              actions={
                <Link to={`${base}/containers`} className="inline-flex min-h-10 items-center text-sm text-accent hover:underline lg:min-h-0">
                  Open containers
                </Link>
              }
            >
              <div className="max-w-prose space-y-2 text-sm text-muted">
                <p>
                  Choose the GPUs in a container's settings, under GPU. Access does not set memory aside and is not exclusive: several
                  containers can use the same GPU. Changing it replaces the container; its volumes and settings are kept.
                </p>
                <p>The readings are for the whole GPU. BoxShip cannot show which containers are using it, or how much each one takes.</p>
              </div>
            </Card>
          )}
        </div>
      )}
    </div>
  );
}
