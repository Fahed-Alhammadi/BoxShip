import { useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { api } from "../api/client";
import { hostPath, useOverview, type DiskUsage, type DiskUsageRow } from "../api/hosts";
import { formatBytes } from "../format";
import { GpuCard } from "../components/GpuCard";
import { ResourcesCard } from "../components/metrics/ResourcesCard";
import { HostUpdatesCard } from "../components/updates/HostUpdatesCard";
import { HostYard } from "../components/HostYard";
import { NeedsAttention } from "../components/NeedsAttention";
import { Button, ErrorBanner, PageHeader, Loading } from "../components/ui";

function Card({ title, children, to }: { title: string; children: ReactNode; to?: string }) {
  return (
    <section className="rounded-lg border border-line bg-surface p-4">
      <h2 className="mb-3 text-base font-bold">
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
    <div className="min-w-0 px-5 py-3">
      <div className="flex items-baseline justify-between gap-3">
        <Link to={to} className="text-sm font-medium text-muted hover:text-accent">
          {label} <span aria-hidden="true">›</span>
        </Link>
        <p>
          <span className="font-wide text-xl font-bold tracking-tight tabular-nums">{value}</span>
        </p>
      </div>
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
      <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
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
    <section className="rounded-lg border border-line bg-surface">
      <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-2">
        <h2 className="text-base font-bold">Disk use</h2>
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
            <thead className="border-b border-line text-xs text-muted">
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
      <PageHeader
        title="Overview"
        description={
          data
            ? `Docker ${data.info.serverVersion} on ${data.info.os}, ${data.info.cpus} CPUs, ${formatBytes(data.info.memTotal)} memory.`
            : undefined
        }
      />
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && <Loading />}
      {/* The yard with the host's manifest beside it: what is here, and how many of each. */}
      {data && (
        <div className="flex flex-col rounded-lg border border-line bg-surface xl:flex-row">
          <section aria-label="The yard" className="peer min-w-0 flex-1 empty:hidden">
            <HostYard hostId={hostId} />
          </section>
          <div className="flex flex-col justify-center divide-y divide-line border-t border-line peer-empty:border-0 xl:w-[calc((100%-1.25rem)/3)] xl:shrink-0 xl:border-t-0 xl:border-l xl:peer-empty:w-full">
            <Stat label="Containers" to={`${base}/containers`} value={data.info.containers}>
              <ContainerSplit base={base} running={data.info.running} paused={data.info.paused} stopped={data.info.stopped} />
            </Stat>
            <Stat label="Images" to={`${base}/images`} value={data.info.images} />
            <Stat label="Volumes" to={`${base}/volumes`} value={data.volumes} />
            <Stat label="Networks" to={`${base}/networks`} value={data.networks} />
          </div>
        </div>
      )}
      <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="grid grid-cols-1 gap-5 empty:hidden">
          {data && <NeedsAttention hostId={hostId} />}
          <ResourcesCard hostId={hostId} />
          <HostUpdatesCard hostId={hostId} />
          <DiskUse hostId={hostId} />
        </div>
        <div className="grid grid-cols-1 gap-5">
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
                  ["Root dir", <span className="font-mono text-code">{data.info.dockerRootDir}</span>],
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
