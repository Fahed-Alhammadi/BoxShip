import { useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { Box, Cable, ChevronDown, CircleAlert, Package, RefreshCw } from "lucide-react";
import { api } from "../api/client";
import { useContainerList } from "../api/containers";
import { useImages } from "../api/images";
import { hostPath, useHost, useOverview, type DiskUsage, type DiskUsageRow, type HostInfo } from "../api/hosts";
import { useStacks } from "../api/stacks";
import type { Host } from "../api/types";
import { useHostUpdateJobs, useUpdatesSummary } from "../api/updates";
import { formatBytes, sentenceCase } from "../format";
import { HostResourcesCard } from "../components/dashboard/HostResourcesCard";
import { InventoryCard } from "../components/dashboard/InventoryCard";
import { KpiCard } from "../components/dashboard/KpiCard";
import { jobWorkloads, LatestUpdateCard, latestWorkloadJob } from "../components/dashboard/LatestUpdateCard";
import { RecentActivity } from "../components/dashboard/RecentActivity";
import { lastSeenText, timeAgo } from "../components/HostStatusBadge";
import { concerns } from "../components/NeedsAttention";
import { jobLook, jobTitle } from "../components/updates/shared";
import { UpdateJobDialog } from "../components/updates/UpdateJobDialog";
import { Button, ErrorBanner, Facts, PageHeader } from "../components/ui";
import { publishedBindings } from "./ports/bindings";

const diskQuery = (hostId: string, refresh: number) => ({
  queryKey: ["disk-usage", hostId, refresh],
  queryFn: () => api.get<DiskUsage>(`${hostPath(hostId)}/disk-usage${refresh ? "?refresh=1" : ""}`),
  staleTime: 60_000,
});

/** "Docker Engine 29.1 · Ubuntu 24.04 LTS · Local socket": what answers on this host and how BoxShip reaches it. */
export function engineLine(info: Pick<HostInfo, "serverVersion" | "os"> | undefined, host: Pick<Host, "kind" | "agent" | "engine"> | undefined): string {
  const version = info?.serverVersion || host?.engine?.version;
  const os = info?.os || "";
  const via = host?.kind === "local" ? "Local socket" : host?.kind === "agent" ? `Agent${host.agent?.version ? ` ${host.agent.version}` : ""}` : "";
  return [version ? `Docker Engine ${version}` : "", os, via].filter(Boolean).join(" · ");
}

/** The four figures: containers, local images, port bindings and pending updates. */
function Figures({ hostId, base }: { hostId: string; base: string }) {
  const info = useOverview(hostId).data;
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const images = useImages(hostId);
  const updates = useUpdatesSummary();

  const containers = Array.isArray(list.data) ? list.data : null;
  const unused = Array.isArray(images.data) ? images.data.filter((i) => !i.inUse).length : null;
  const bindings = containers ? publishedBindings(containers).length : null;
  const up = updates.data?.hosts.find((h) => h.hostId === hostId);
  const states: [string, number][] = info
    ? [
        ["running", info.info.running],
        ["paused", info.info.paused],
        ["stopped", info.info.stopped],
      ]
    : [];

  let updateLine: ReactNode = null;
  if (updates.data) {
    if (!up) updateLine = "This host has not been checked yet.";
    else if (up.running) updateLine = "Checking now…";
    else if (up.available > 0)
      updateLine = `${up.available} ${up.available === 1 ? "container" : "containers"} ready${up.stacks > 0 ? `, in ${up.stacks} ${up.stacks === 1 ? "stack" : "stacks"}` : ""}`;
    else if (up.errors > 0) updateLine = `${up.errors} could not be checked`;
    else if (up.lastRun) updateLine = <span title={`Checked ${timeAgo(up.lastRun)}`}>Inventory is current</span>;
    else updateLine = "Not checked yet.";
  }

  return (
    <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
      <KpiCard title="Containers" to={`${base}/containers`} icon={Box} tint="container" value={info?.info.containers ?? null}>
        {info && (
          <span className="figures">
            {states
              .filter(([k, n]) => n > 0 || k !== "paused")
              .map(([k, n], i) => (
                <span key={k}>
                  {i > 0 && " · "}
                  <Link to={`${base}/containers?state=${k}`}>
                    {n} {k}
                  </Link>
                </span>
              ))}
          </span>
        )}
      </KpiCard>
      <KpiCard title="Local images" to={`${base}/images`} icon={Package} tint="image" value={info?.info.images ?? null}>
        {unused !== null ? `${unused} unused` : images.error ? "Image list not available" : null}
      </KpiCard>
      <KpiCard title="Port bindings" to={`${base}/ports`} icon={Cable} tint="port" value={bindings}>
        {bindings !== null ? "Published on this host" : null}
      </KpiCard>
      <KpiCard
        title="Pending updates"
        to={`${base}/updates`}
        icon={RefreshCw}
        tint="update"
        value={up ? up.available : null}
        tone={up && up.available > 0 ? "text-warn" : ""}
      >
        {updateLine}
      </KpiCard>
    </div>
  );
}

/**
 * What needs a look first, above everything else: containers in trouble,
 * a failed update, a stack that failed to deploy, images that could not be
 * checked. Nothing shows when all is well. A host that is not connected is
 * explained by the banner above the page.
 */
function Attention({ hostId, base }: { hostId: string; base: string }) {
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const stacks = useStacks(hostId);
  const jobs = useHostUpdateJobs(hostId);
  const updates = useUpdatesSummary();
  const [jobOpen, setJobOpen] = useState<string | null>(null);

  const trouble = Array.isArray(list.data) ? concerns(list.data) : [];
  const failedStacks = Array.isArray(stacks.data?.stacks) ? stacks.data.stacks.filter((s) => s.lastError !== "") : [];
  const job = latestWorkloadJob(jobs.data);
  const jobBad = job && (job.status === "failed" || job.status === "rolled-back" || job.status === "interrupted") ? job : undefined;
  const checkErrors = updates.data?.hosts.find((h) => h.hostId === hostId)?.errors ?? 0;

  const items: ReactNode[] = [];
  for (const c of trouble.slice(0, 4))
    items.push(
      <>
        <Link to={`${base}/containers/${encodeURIComponent(c.id)}`} className="font-semibold text-fg hover:underline">
          {c.name}
        </Link>{" "}
        <span className="text-muted">{c.what.toLowerCase()}</span>
      </>,
    );
  if (trouble.length > 4)
    items.push(
      <Link to={`${base}/containers`} className="text-accent hover:underline">
        {trouble.length - 4} more containers
      </Link>,
    );
  if (jobBad) {
    const names = jobWorkloads(jobBad);
    items.push(
      <>
        <span className="font-semibold">{names.length > 0 ? names.join(" + ") : jobTitle(jobBad)}</span>{" "}
        <span className="text-muted">update {jobLook(jobBad.status).label.toLowerCase()}</span>{" "}
        <button type="button" onClick={() => setJobOpen(jobBad.id)} className="cursor-pointer font-medium text-accent hover:underline">
          View job
        </button>
      </>,
    );
  }
  for (const s of failedStacks.slice(0, 3))
    items.push(
      <>
        <Link to={`${base}/stacks/${encodeURIComponent(s.name)}`} className="font-semibold text-fg hover:underline">
          {s.name}
        </Link>{" "}
        <span className="text-muted">stack failed to deploy</span>
      </>,
    );
  if (checkErrors > 0)
    items.push(
      <Link to={`${base}/updates`} className="text-accent hover:underline">
        {checkErrors} {checkErrors === 1 ? "image" : "images"} could not be checked for updates
      </Link>,
    );

  if (items.length === 0) return null;
  return (
    <section aria-labelledby="needs-attention" className="rounded-lg border border-bad/40 bg-bad-bg/60 px-4 py-3 sm:px-5">
      <div className="flex flex-wrap items-baseline gap-x-4 gap-y-2">
        <h2 id="needs-attention" className="flex items-center gap-2 text-sm font-bold text-bad">
          <CircleAlert aria-hidden="true" className="size-4" />
          Needs attention
        </h2>
        <ul className="flex min-w-0 flex-1 flex-wrap gap-x-5 gap-y-1 text-sm">
          {items.map((it, i) => (
            <li key={i} className="min-w-0 [overflow-wrap:anywhere]">
              {it}
            </li>
          ))}
        </ul>
      </div>
      {jobOpen && <UpdateJobDialog jobId={jobOpen} onClose={() => setJobOpen(null)} />}
    </section>
  );
}

const diskRows: [keyof DiskUsage, string][] = [
  ["images", "Images"],
  ["containers", "Containers"],
  ["volumes", "Volumes"],
  ["buildCache", "Build cache"],
];

const diskColors = ["bg-chart-1", "bg-chart-2", "bg-ok", "bg-box-idle"];

/** Disk use by Docker, measured on demand (it can take a few seconds). */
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
              {diskRows.map(([key, label], i) => (
                <tr key={key} className="border-t border-line">
                  <th scope="row" className="px-5 py-2.5 font-medium">
                    <span aria-hidden="true" className={`mr-2 inline-block size-2 rounded-xs ${diskColors[i]}`} />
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

/** The engine's own facts, folded away: the line under the title already names the engine and the OS. */
function EngineDetails({ info, base, networks, volumes }: { info: HostInfo; base: string; networks: number; volumes: number }) {
  return (
    <details className="group min-w-0 rounded-lg border border-line bg-surface">
      <summary className="flex min-h-14 cursor-pointer list-none items-center justify-between gap-2 px-5 py-3 [&::-webkit-details-marker]:hidden">
        <h2 className="text-base font-semibold">Engine details</h2>
        <ChevronDown aria-hidden="true" className="size-4 text-muted transition-transform group-open:rotate-180" />
      </summary>
      <div className="border-t border-line p-5">
        <Facts
          rows={[
            ["Docker", info.serverVersion],
            ["API", info.apiVersion],
            ["OS", info.os],
            ["Kernel", info.kernelVersion],
            ["Architecture", info.arch],
            ["CPUs", info.cpus],
            ["Memory", formatBytes(info.memTotal)],
            ["Storage driver", info.storageDriver],
            ["Root dir", <span className="font-mono text-code">{info.dockerRootDir}</span>],
            [
              "Volumes",
              <Link to={`${base}/volumes`} className="text-accent hover:underline">
                {volumes}
              </Link>,
            ],
            [
              "Networks",
              <Link to={`${base}/networks`} className="text-accent hover:underline">
                {networks}
              </Link>,
            ],
          ]}
        />
      </div>
    </details>
  );
}

export function HostOverviewPage() {
  const { hostId = "" } = useParams();
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const qc = useQueryClient();
  const { host } = useHost(hostId);
  const { data, error, isPending, dataUpdatedAt, isFetching } = useOverview(hostId);
  const online = !host || host.status === "online";
  const seen = lastSeenText(host);
  const line = engineLine(data?.info, host);

  return (
    <div className="space-y-6">
      <PageHeader
        title="Host overview"
        description={
          <>
            {line}
            {!online && (
              <>
                {line && " · "}
                {seen ? `Offline, ${seen.charAt(0).toLowerCase()}${seen.slice(1)}` : sentenceCase(host?.status ?? "offline")}
              </>
            )}
          </>
        }
        actions={
          <>
            {dataUpdatedAt > 0 && (
              <span className="figures text-xs text-muted">
                Updated {new Date(dataUpdatedAt).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" })}
              </span>
            )}
            <Button onClick={() => void qc.invalidateQueries()} disabled={isFetching || !online} title={online ? undefined : "The host is not connected"}>
              <RefreshCw aria-hidden="true" className="size-4" strokeWidth={1.75} />
              Refresh all
            </Button>
          </>
        }
      />
      <Attention hostId={hostId} base={base} />
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && online && <p className="text-sm text-muted">Reading the host…</p>}
      <Figures hostId={hostId} base={base} />
      <div className="grid grid-cols-1 items-stretch gap-4 sm:gap-6 xl:grid-cols-2">
        <LatestUpdateCard hostId={hostId} />
        <HostResourcesCard hostId={hostId} cpus={data?.info.cpus} memTotal={data?.info.memTotal} />
      </div>
      <InventoryCard hostId={hostId} />
      <RecentActivity hostId={hostId} online={host?.status === "online"} />
      <div className="grid grid-cols-1 items-start gap-4 sm:gap-6 xl:grid-cols-2">
        <DiskUse hostId={hostId} />
        {data && <EngineDetails info={data.info} base={base} networks={data.networks} volumes={data.volumes} />}
      </div>
    </div>
  );
}
