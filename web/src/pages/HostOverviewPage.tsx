import { useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api } from "../api/client";
import { hostPath, useOverview, type DiskUsage, type DiskUsageRow } from "../api/hosts";
import { formatBytes } from "../format";
import { GpuCard } from "../components/GpuCard";
import { ResourcesCard } from "../components/metrics/ResourcesCard";
import { HostUpdatesCard } from "../components/updates/HostUpdatesCard";
import { Button, ErrorBanner } from "../components/ui";

function Card({ title, children, to }: { title: string; children: ReactNode; to?: string }) {
  return (
    <section className="rounded-lg border border-line bg-surface p-4 shadow-xs">
      <h2 className="mb-3 text-sm font-semibold">
        {to ? (
          <Link to={to} className="hover:text-accent">
            {title} <span aria-hidden="true">›</span>
          </Link>
        ) : (
          title
        )}
      </h2>
      {children}
    </section>
  );
}

/** One cell of the count strip: a label linking to the list, then the number. */
function Stat({ label, to, value, children }: { label: string; to: string; value: number; children?: ReactNode }) {
  return (
    <div className="min-w-0 px-5 py-4">
      <Link to={to} className="text-[13px] font-medium text-muted hover:text-accent">
        {label} <span aria-hidden="true">›</span>
      </Link>
      <p className="mt-1">
        <span className="text-[28px] leading-8 font-semibold tracking-tight tabular-nums">{value}</span>
      </p>
      {children}
    </div>
  );
}

/** Running / paused / stopped as one proportional bar plus the three filtered links. */
function ContainerSplit({ base, running, paused, stopped }: { base: string; running: number; paused: number; stopped: number }) {
  const total = Math.max(1, running + paused + stopped);
  const parts: [string, number, string][] = [
    ["running", running, "bg-ok"],
    ["paused", paused, "bg-warn"],
    ["stopped", stopped, "bg-line-strong"],
  ];
  return (
    <div className="mt-2 space-y-2">
      <div aria-hidden="true" className="flex h-1.5 overflow-hidden rounded-full bg-idle-bg">
        {parts.map(([k, n, c]) => (n > 0 ? <span key={k} className={c} style={{ width: `${(n / total) * 100}%` }} /> : null))}
      </div>
      <ul className="flex flex-wrap gap-x-4 gap-y-1 text-[13px]">
        {parts.map(([k, n, c]) => (
          <li key={k} className="flex items-center gap-1.5">
            <span aria-hidden="true" className={`size-2 rounded-full ${c}`} />
            <Link className="hover:text-accent hover:underline" to={`${base}/containers?state=${k}`}>
              {n} {k}
            </Link>
          </li>
        ))}
      </ul>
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

function DiskUse({ hostId }: { hostId: string }) {
  const [refresh, setRefresh] = useState(0);
  const q = useQuery({
    queryKey: ["disk-usage", hostId, refresh],
    queryFn: () => api.get<DiskUsage>(`${hostPath(hostId)}/disk-usage${refresh ? "?refresh=1" : ""}`),
    staleTime: 60_000,
  });
  const row = (r: DiskUsageRow) => (
    <>
      <td className="px-3 py-2 tabular-nums">{r.count}</td>
      <td className="px-3 py-2 tabular-nums">{r.active}</td>
      <td className="px-3 py-2 tabular-nums">{formatBytes(r.size)}</td>
      <td className="px-3 py-2 tabular-nums">{formatBytes(r.reclaimable)}</td>
    </>
  );
  return (
    <section className="rounded-lg border border-line bg-surface shadow-xs">
      <div className="flex items-center justify-between gap-2 px-4 pt-3 pb-2">
        <h2 className="text-sm font-semibold">Disk use</h2>
        <Button onClick={() => setRefresh((n) => n + 1)} disabled={q.isFetching}>
          Refresh
        </Button>
      </div>
      {q.error && (
        <div className="p-4">
          <ErrorBanner>{q.error.message}</ErrorBanner>
        </div>
      )}
      {q.isPending && (
        <p role="status" className="p-4 text-sm text-muted">
          Measuring disk use, this can take a few seconds…
        </p>
      )}
      {q.data && (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[28rem] text-left text-sm">
            <thead className="border-b border-line bg-surface-2 text-xs text-muted">
              <tr>
                <th className="px-4 py-2 font-medium">Type</th>
                <th className="px-3 py-2 font-medium">Total</th>
                <th className="px-3 py-2 font-medium">Active</th>
                <th className="px-3 py-2 font-medium">Size</th>
                <th className="px-3 py-2 font-medium">Reclaimable</th>
              </tr>
            </thead>
            <tbody>
              {diskRows.map(([key, label]) => (
                <tr key={key} className="border-t border-line">
                  <th scope="row" className="px-4 py-2 font-medium">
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

export function HostOverviewPage() {
  const { hostId = "" } = useParams();
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const { data, error, isPending } = useOverview(hostId);

  return (
    <div className="space-y-5">
      <h2 className="sr-only">Overview</h2>
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && <p className="text-muted">Loading…</p>}
      {data && (
        <div className="grid divide-y divide-line rounded-lg border border-line bg-surface shadow-xs sm:grid-cols-2 sm:divide-y-0 xl:grid-cols-[2fr_1fr_1fr_1fr] xl:divide-x">
          <Stat label="Containers" to={`${base}/containers`} value={data.info.containers}>
            <ContainerSplit base={base} running={data.info.running} paused={data.info.paused} stopped={data.info.stopped} />
          </Stat>
          <Stat label="Images" to={`${base}/images`} value={data.info.images} />
          <Stat label="Volumes" to={`${base}/volumes`} value={data.volumes} />
          <Stat label="Networks" to={`${base}/networks`} value={data.networks} />
        </div>
      )}
      <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="grid gap-5 empty:hidden">
          <ResourcesCard hostId={hostId} />
          <HostUpdatesCard hostId={hostId} />
          <DiskUse hostId={hostId} />
        </div>
        <div className="grid gap-5">
          {data && (
            <Card title="Engine">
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
                  ["Root dir", <span className="font-mono text-xs">{data.info.dockerRootDir}</span>],
                ]}
              />
            </Card>
          )}
          <GpuCard hostId={hostId} />
        </div>
      </div>
    </div>
  );
}
