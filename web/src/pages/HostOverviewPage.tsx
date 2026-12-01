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
    <section className="rounded-lg border border-line bg-surface p-4">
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

function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v || "—"}</dd>
        </div>
      ))}
    </dl>
  );
}

function BigNumber({ value, label }: { value: number; label: string }) {
  return (
    <p>
      <span className="text-2xl font-semibold tabular-nums">{value}</span>{" "}
      <span className="text-sm text-muted">{label}</span>
    </p>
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
    <section className="rounded-lg border border-line bg-surface">
      <div className="flex items-center justify-between gap-2 px-4 pt-4">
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
        <div className="overflow-x-auto p-1">
          <table className="w-full min-w-[28rem] text-left text-sm">
            <thead className="text-xs text-muted uppercase">
              <tr>
                <th className="px-3 py-2 font-medium">Type</th>
                <th className="px-3 py-2 font-medium">Total</th>
                <th className="px-3 py-2 font-medium">Active</th>
                <th className="px-3 py-2 font-medium">Size</th>
                <th className="px-3 py-2 font-medium">Reclaimable</th>
              </tr>
            </thead>
            <tbody>
              {diskRows.map(([key, label]) => (
                <tr key={key} className="border-t border-line">
                  <th scope="row" className="px-3 py-2 font-medium">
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
    <div className="space-y-4">
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && <p className="text-muted">Loading…</p>}
      {data && (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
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
          <Card title="Containers" to={`${base}/containers`}>
            <BigNumber value={data.info.containers} label="total" />
            <ul className="mt-2 space-y-1 text-sm">
              <li>
                <Link className="text-accent hover:underline" to={`${base}/containers?state=running`}>
                  {data.info.running} running
                </Link>
              </li>
              <li>
                <Link className="text-accent hover:underline" to={`${base}/containers?state=paused`}>
                  {data.info.paused} paused
                </Link>
              </li>
              <li>
                <Link className="text-accent hover:underline" to={`${base}/containers?state=stopped`}>
                  {data.info.stopped} stopped
                </Link>
              </li>
            </ul>
          </Card>
          <div className="grid gap-4 sm:grid-cols-3 md:col-span-2 xl:col-span-1 xl:grid-cols-1">
            <Card title="Images" to={`${base}/images`}>
              <BigNumber value={data.info.images} label="images" />
            </Card>
            <Card title="Volumes" to={`${base}/volumes`}>
              <BigNumber value={data.volumes} label="volumes" />
            </Card>
            <Card title="Networks" to={`${base}/networks`}>
              <BigNumber value={data.networks} label="networks" />
            </Card>
          </div>
        </div>
      )}
      <div className="grid gap-4 md:grid-cols-2 empty:hidden">
        <ResourcesCard hostId={hostId} />
        <GpuCard hostId={hostId} />
        <HostUpdatesCard hostId={hostId} />
      </div>
      <DiskUse hostId={hostId} />
    </div>
  );
}
