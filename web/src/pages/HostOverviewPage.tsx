import { useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { Box, CircleArrowUp, Layers, Package, RefreshCw } from "lucide-react";
import { api } from "../api/client";
import { useContainerList } from "../api/containers";
import { hostPath, useHost, useOverview, type DiskUsage, type DiskUsageRow } from "../api/hosts";
import { useHostHistory, useMetricsSummary } from "../api/metrics";
import { useStacks } from "../api/stacks";
import type { MetricsRange } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { formatBytes } from "../format";
import { ContainersCard } from "../components/dashboard/ContainersCard";
import { Dot, KpiCard } from "../components/dashboard/KpiCard";
import { RecentActivity } from "../components/dashboard/RecentActivity";
import { timeAgo } from "../components/HostStatusBadge";
import { clampRange, RangePicker, useRetentionHours } from "../components/metrics/common";
import { everyText } from "../components/metrics/ContainerHistory";
import { column, timeWindow } from "../components/metrics/ContainerHistory";
import { LazyTimeSeriesChart } from "../components/charts/LazyTimeSeriesChart";
import { ResourcesCard } from "../components/metrics/ResourcesCard";
import { concerns } from "../components/NeedsAttention";
import { HostUpdatesCard } from "../components/updates/HostUpdatesCard";
import { Button, Card, ErrorBanner, PageHeader } from "../components/ui";

const diskQuery = (hostId: string, refresh: number) => ({
  queryKey: ["disk-usage", hostId, refresh],
  queryFn: () => api.get<DiskUsage>(`${hostPath(hostId)}/disk-usage${refresh ? "?refresh=1" : ""}`),
  staleTime: 60_000,
});

/** The four figures at the top: containers, stacks, images and updates. */
function Figures({ hostId, base }: { hostId: string; base: string }) {
  const info = useOverview(hostId).data;
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const stacks = useStacks(hostId);
  const disk = useQuery(diskQuery(hostId, 0));
  const updates = useUpdatesSummary();

  const trouble = Array.isArray(list.data) ? concerns(list.data).length : 0;
  const managed = Array.isArray(stacks.data?.stacks) ? stacks.data.stacks : null;
  const external = Array.isArray(stacks.data?.external) ? stacks.data.external.length : 0;
  const deployed = managed?.filter((s) => s.status !== "not-deployed").length ?? 0;
  const failed = managed?.filter((s) => s.lastError !== "").length ?? 0;
  const up = updates.data?.hosts.find((h) => h.hostId === hostId);

  const states: [string, number, string][] = info
    ? [
        ["running", info.info.running, "bg-ok"],
        ["paused", info.info.paused, "bg-warn"],
        ["stopped", info.info.stopped, "bg-box-idle"],
      ]
    : [];

  return (
    <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
      <KpiCard title="Containers" to={`${base}/containers`} icon={Box} value={info?.info.containers ?? null}>
        <ul className="flex flex-wrap gap-x-3 gap-y-1">
          {states
            .filter(([k, n]) => n > 0 || k !== "paused")
            .map(([k, n, c]) => (
              <li key={k} className="flex items-center gap-1.5">
                <Dot className={c} />
                <Link to={`${base}/containers?state=${k}`}>
                  {n} {k}
                </Link>
              </li>
            ))}
          {trouble > 0 && (
            <li className="flex items-center gap-1.5 text-bad">
              <Dot className="bg-bad" />
              {trouble} in trouble
            </li>
          )}
        </ul>
      </KpiCard>
      <KpiCard title="Stacks" to={`${base}/stacks`} icon={Layers} value={managed ? managed.length : null}>
        {stacks.error ? (
          "Stacks are not available on this host."
        ) : managed ? (
          <ul className="flex flex-wrap gap-x-3 gap-y-1">
            <li className="flex items-center gap-1.5">
              <Dot className="bg-ok" />
              {deployed} deployed
            </li>
            {failed > 0 && (
              <li className="flex items-center gap-1.5 text-bad">
                <Dot className="bg-bad" />
                {failed} failed
              </li>
            )}
            {external > 0 && <li>{external} not managed here</li>}
          </ul>
        ) : null}
      </KpiCard>
      <KpiCard title="Images" to={`${base}/images`} icon={Package} value={info?.info.images ?? null}>
        {disk.data ? `${formatBytes(disk.data.images.size)} on disk, ${formatBytes(disk.data.images.reclaimable)} not in use` : info ? "Measuring size…" : null}
      </KpiCard>
      <KpiCard
        title="Updates"
        to={`${base}/updates`}
        icon={CircleArrowUp}
        value={up ? up.available : null}
        tone={up && up.available > 0 ? "text-warn" : ""}
      >
        {!updates.data
          ? null
          : !up
            ? "This host has not been checked yet."
            : up.running
              ? "Checking now…"
              : !updates.data.enabled
                ? "Background checks are off."
                : up.lastRun
                  ? `Checked ${timeAgo(up.lastRun)}`
                  : "Not checked yet."}
      </KpiCard>
    </div>
  );
}

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v || "—"}</dd>
        </div>
      ))}
    </dl>
  );
}

const diskRows: [keyof DiskUsage, string][] = [
  ["images", "Images"],
  ["containers", "Containers"],
  ["volumes", "Volumes"],
  ["buildCache", "Build cache"],
];

const diskColors = ["bg-chart-1", "bg-chart-2", "bg-ok", "bg-box-idle"];

function DiskUse({ hostId }: { hostId: string }) {
  const [refresh, setRefresh] = useState(0);
  const q = useQuery(diskQuery(hostId, refresh));
  const total = q.data ? diskRows.reduce((n, [k]) => n + q.data[k].size, 0) : 0;
  const row = (r: DiskUsageRow) => (
    <>
      <td className="px-3 py-2 tabular-nums">{r.count}</td>
      <td className="px-3 py-2 tabular-nums">{r.active}</td>
      <td className="px-3 py-2 tabular-nums">{formatBytes(r.size)}</td>
      <td className="px-3 py-2 tabular-nums">{formatBytes(r.reclaimable)}</td>
    </>
  );
  return (
    <section className="min-w-0 rounded-lg border border-line bg-surface">
      <div className="flex min-h-14 items-center justify-between gap-2 border-b border-line px-5 py-3">
        <h2 className="text-base font-semibold">Storage</h2>
        <Button onClick={() => setRefresh((n) => n + 1)} disabled={q.isFetching}>
          Refresh
        </Button>
      </div>
      {q.error && (
        <div className="p-5">
          <ErrorBanner>{q.error.message}</ErrorBanner>
        </div>
      )}
      {q.isPending && (
        <p role="status" className="p-5 text-sm text-muted">
          Measuring disk use, this can take a few seconds…
        </p>
      )}
      {q.data && total > 0 && (
        <div className="space-y-2 px-5 pt-5">
          <div aria-hidden="true" className="flex h-2 gap-px overflow-hidden rounded-full bg-idle-bg">
            {diskRows.map(([key], i) =>
              q.data[key].size > 0 ? <span key={key} className={diskColors[i]} style={{ width: `${(q.data[key].size / total) * 100}%` }} /> : null,
            )}
          </div>
          <p className="figures text-xs text-muted">{formatBytes(total)} used by Docker on this host</p>
        </div>
      )}
      {q.data && (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[28rem] text-left text-sm">
            <thead className="border-b border-line text-xs text-muted">
              <tr>
                <th className="px-5 py-2.5 font-medium">Type</th>
                <th className="px-3 py-2 font-medium">Total</th>
                <th className="px-3 py-2 font-medium">Active</th>
                <th className="px-3 py-2 font-medium">Size</th>
                <th className="px-3 py-2 font-medium">Reclaimable</th>
              </tr>
            </thead>
            <tbody>
              {diskRows.map(([key, label]) => (
                <tr key={key} className="border-t border-line">
                  <th scope="row" className="px-5 py-2.5 font-medium">
                    <span aria-hidden="true" className={`mr-2 inline-block size-2 rounded-xs ${diskColors[diskRows.findIndex(([k]) => k === key)]}`} />
                    {label}
                  </th>
                  {row(q.data[key])}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

/** The host's CPU over the range in view, as one large chart; the other series are on the Metrics page. */
function Usage({ hostId, range, onRange }: { hostId: string; range: MetricsRange; onRange: (r: MetricsRange) => void }) {
  const retention = useRetentionHours();
  const history = useHostHistory(hostId, range);
  const summary = useMetricsSummary();
  const data = history.data && typeof history.data === "object" && !Array.isArray(history.data) ? history.data : undefined;
  const points = Array.isArray(data?.host?.points) ? data.host.points : [];
  const latest = summary.data?.hosts?.find((h) => h?.hostId === hostId)?.latest ?? null;

  let body: ReactNode;
  if (history.isPending) body = <p className="text-sm text-muted">Reading history…</p>;
  else if (history.error && !data) body = <p className="text-sm text-muted">History is not available: {history.error.message}</p>;
  else if (!data || points.length === 0)
    body = (
      <p className="rounded-lg border border-dashed border-line-strong px-3 py-8 text-center text-sm text-muted">
        No history yet. BoxShip samples this host {everyText(summary.data?.interval ?? 60)}; the chart fills in from the next sample.
      </p>
    );
  else {
    const step = data.host?.step ?? 60;
    const { from, to } = timeWindow(points, step, range, history.dataUpdatedAt / 1000);
    body = (
      <LazyTimeSeriesChart
        bare
        title="CPU"
        detail="of all CPUs"
        unit="percent"
        top={100}
        height={200}
        times={points.map((p) => p.t)}
        step={step}
        from={from}
        to={to}
        series={[{ key: "cpu", label: "CPU", values: column(points, "cpu") }]}
      />
    );
  }

  if (summary.data?.enabled === false) return null; // the Resources card says how to turn it on
  return (
    <Card
      as="h2"
      title={
        <span className="flex items-baseline gap-3">
          Resource usage
          {latest?.cpu != null && <span className="figures text-sm font-normal text-muted">CPU {Math.round(latest.cpu)} % now</span>}
        </span>
      }
      actions={<RangePicker value={range} onChange={onRange} retentionHours={retention} />}
      className="min-w-0"
    >
      {body}
    </Card>
  );
}

export function HostOverviewPage() {
  const { hostId = "" } = useParams();
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const qc = useQueryClient();
  const { host } = useHost(hostId);
  const { data, error, isPending, dataUpdatedAt, isFetching } = useOverview(hostId);
  const retention = useRetentionHours();
  const [picked, setPicked] = useState<MetricsRange>("6h");
  const range = clampRange(picked, retention);
  const history = useHostHistory(hostId, range).data;
  const points = history && !Array.isArray(history) && Array.isArray(history.host?.points) ? history.host.points : undefined;

  return (
    <div className="space-y-6">
      <PageHeader
        title="Overview"
        description={
          data
            ? `Docker ${data.info.serverVersion} on ${data.info.os}, ${data.info.cpus} CPUs, ${formatBytes(data.info.memTotal)} memory.`
            : undefined
        }
        actions={
          <>
            {dataUpdatedAt > 0 && (
              <span className="figures text-xs text-muted">
                Updated {new Date(dataUpdatedAt).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" })}
              </span>
            )}
            <Button onClick={() => void qc.invalidateQueries()} disabled={isFetching}>
              <RefreshCw aria-hidden="true" className="size-4" strokeWidth={1.75} />
              Refresh all
            </Button>
          </>
        }
      />
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && <p className="text-sm text-muted">Reading the host…</p>}
      {data && <Figures hostId={hostId} base={base} />}
      <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-[minmax(0,5fr)_minmax(0,3fr)]">
        <Usage hostId={hostId} range={range} onRange={setPicked} />
        <ResourcesCard hostId={hostId} points={points} />
      </div>
      <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-2">
        <HostUpdatesCard hostId={hostId} />
        <RecentActivity hostId={hostId} online={host?.status === "online"} />
      </div>
      <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-[minmax(0,5fr)_minmax(0,3fr)]">
        <ContainersCard hostId={hostId} />
        {data && (
          <Card as="h2" title="Engine">
            <Facts
              rows={[
                ["Docker", data.info.serverVersion],
                ["API", data.info.apiVersion],
                ["OS", data.info.os],
                ["Kernel", data.info.kernelVersion],
                ["Architecture", data.info.arch],
                ["CPUs", data.info.cpus],
                ["Memory", formatBytes(data.info.memTotal)],
                ["Storage driver", data.info.storageDriver],
                ["Root dir", <span className="font-mono text-code">{data.info.dockerRootDir}</span>],
                [
                  "Volumes",
                  <Link to={`${base}/volumes`} className="text-accent hover:underline">
                    <span>{data.volumes}</span>
                  </Link>,
                ],
                [
                  "Networks",
                  <Link to={`${base}/networks`} className="text-accent hover:underline">
                    <span>{data.networks}</span>
                  </Link>,
                ],
              ]}
            />
          </Card>
        )}
      </div>
      <DiskUse hostId={hostId} />
    </div>
  );
}
