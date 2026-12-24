import { useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { ChevronDown, CircleCheck, RefreshCw } from "lucide-react";
import { useContainerList } from "../api/containers";
import { useImages } from "../api/images";
import { useDiskUsage, useHost, useMeasureDiskUsage, useOverview, type DiskUsage, type DiskUsageRow, type HostInfo } from "../api/hosts";
import { refreshAll } from "../api/refresh";
import { useStacks } from "../api/stacks";
import { useLive } from "../api/live";
import type { Host } from "../api/types";
import { useHostUpdateJobs, useUpdatesSummary } from "../api/updates";
import { formatBytes, formatClock, sentenceCase } from "../format";
import { jobWorkloads, latestWorkloadJob } from "../components/dashboard/latestJob";
import { LiveStrip } from "../components/dashboard/LiveStrip";
import { RecentActivity } from "../components/dashboard/RecentActivity";
import { StackPiles } from "../components/dashboard/StackPiles";
import { lastSeenText } from "../components/HostStatusBadge";
import { useHostAway } from "../components/hostAway";
import { LoadFailed, useLoadFailed } from "../components/LoadFailed";
import { concerns } from "../components/concerns";
import { jobLook, jobTitle } from "../components/updates/shared";
import { UpdateJobDialog } from "../components/updates/UpdateJobDialog";
import { Button, Card, ErrorBanner, Facts, LineSkeleton, NotRefreshed, PageHeader, panelClass, Pill, Skeleton, table } from "../components/ui";
import { publishedBindings } from "./ports/bindings";

/** "Docker Engine 29.1 · Ubuntu 24.04 LTS · Local socket": what answers on this host and how BoxShip reaches it. */
export function engineLine(info: Pick<HostInfo, "serverVersion" | "os"> | undefined, host: Pick<Host, "kind" | "agent" | "engine"> | undefined): string {
  const version = info?.serverVersion || host?.engine?.version;
  const os = info?.os || "";
  const via = host?.kind === "local" ? "Local socket" : host?.kind === "agent" ? `Agent${host.agent?.version ? ` ${host.agent.version}` : ""}` : "";
  return [version ? `Docker Engine ${version}` : "", os, via].filter(Boolean).join(" · ");
}

/** What the counts will say, about as wide: holds their place until every number is known. */
const COUNTS_TO_COME = ["running", "stopped", "images", "unused", "published ports", "networks", "volumes", "updates ready"];

/** What the host holds, as one line of links: containers by state, images, ports, networks, volumes, updates. */
function Counts({ hostId, base }: { hostId: string; base: string }) {
  const overview = useOverview(hostId);
  const { data } = overview;
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const images = useImages(hostId);
  const updates = useUpdatesSummary();
  const up = updates.data?.hosts.find((h) => h.hostId === hostId);

  if (overview.isPending || list.isPending || images.isPending || updates.isPending)
    return (
      <ul aria-hidden="true" className="flex flex-wrap gap-x-5 gap-y-1 text-sm">
        {COUNTS_TO_COME.map((w) => (
          <li key={w} className="flex min-h-8 items-center lg:min-h-6">
            <span className="animate-pulse rounded-sm bg-idle-bg leading-4 text-transparent select-none">00 {w}</span>
          </li>
        ))}
      </ul>
    );

  const items: { to: string; n: number; what: string; accent?: boolean }[] = [];
  if (data) {
    const { running, paused, stopped } = data.info;
    items.push({ to: `${base}/containers?state=running`, n: running, what: "running" });
    if (paused > 0) items.push({ to: `${base}/containers?state=paused`, n: paused, what: "paused" });
    items.push({ to: `${base}/containers?state=stopped`, n: stopped, what: "stopped" });
    items.push({ to: `${base}/images`, n: data.info.images, what: data.info.images === 1 ? "image" : "images" });
  }
  if (Array.isArray(images.data)) items.push({ to: `${base}/images`, n: images.data.filter((i) => !i.inUse).length, what: "unused" });
  if (Array.isArray(list.data)) {
    const n = publishedBindings(list.data).length;
    items.push({ to: `${base}/ports`, n, what: n === 1 ? "published port" : "published ports" });
  }
  if (data) {
    items.push({ to: `${base}/networks`, n: data.networks, what: data.networks === 1 ? "network" : "networks" });
    items.push({ to: `${base}/volumes`, n: data.volumes, what: data.volumes === 1 ? "volume" : "volumes" });
  }
  if (up && up.available > 0) items.push({ to: `${base}/updates?show=updates`, n: up.available, what: up.available === 1 ? "update ready" : "updates ready", accent: true });
  if (items.length === 0) return null;
  return (
    <ul aria-label="On this host" className="figures flex flex-wrap gap-x-5 gap-y-1 text-sm">
      {items.map((i) => (
        <li key={i.what}>
          <Link to={i.to} className={`inline-flex min-h-8 items-center gap-1 hover:underline lg:min-h-6 ${i.accent ? "font-medium text-accent" : "text-muted hover:text-fg"}`}>
            <span className={i.accent ? "" : "font-semibold text-fg"}>{i.n}</span> {i.what}
          </Link>
        </li>
      ))}
    </ul>
  );
}

/** One line of "Needs attention": what it is, what is wrong, and where to look. */
interface Trouble {
  key: string;
  tone: "warn" | "bad";
  name: ReactNode;
  what: ReactNode;
  detail?: string;
  action?: ReactNode;
}

/**
 * What needs a look first: containers in trouble, a failed update, a stack
 * that failed to deploy, images that could not be checked. When all is well
 * it is one calm line. A host that is not connected is explained by the
 * banner above the page.
 */
function Attention({ hostId, base, online }: { hostId: string; base: string; online: boolean }) {
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const stacks = useStacks(hostId);
  const jobs = useHostUpdateJobs(hostId);
  const updates = useUpdatesSummary();
  const [jobOpen, setJobOpen] = useState<string | null>(null);

  // One answer after the other would push the page down step by step.
  if (online && (list.isPending || stacks.isPending || jobs.isPending || updates.isPending))
    return (
      <div aria-hidden="true" className={`px-4 py-2.5 ${panelClass}`}>
        <Skeleton className="my-1 h-3 w-48" />
      </div>
    );

  const trouble = Array.isArray(list.data) ? concerns(list.data) : [];
  const failedStacks = Array.isArray(stacks.data?.stacks) ? stacks.data.stacks.filter((s) => s.lastError !== "") : [];
  const job = latestWorkloadJob(jobs.data);
  const jobBad = job && (job.status === "failed" || job.status === "rolled-back" || job.status === "interrupted") ? job : undefined;
  const checkErrors = updates.data?.hosts.find((h) => h.hostId === hostId)?.errors ?? 0;

  const link = "font-medium text-fg hover:text-accent hover:underline";
  const items: Trouble[] = trouble.slice(0, 6).map((c) => ({
    key: `c:${c.id}`,
    tone: c.tone === "warn" ? "warn" : "bad",
    name: (
      <Link to={`${base}/containers/${encodeURIComponent(c.id)}`} className={link}>
        {c.name}
      </Link>
    ),
    what: c.what,
    detail: c.status,
    action: (
      <Link to={`${base}/containers/${encodeURIComponent(c.id)}?tab=logs`} className="text-accent hover:underline">
        Logs
      </Link>
    ),
  }));
  if (jobBad) {
    const names = jobWorkloads(jobBad);
    items.push({
      key: "job",
      tone: jobBad.status === "failed" ? "bad" : "warn",
      name: <span className="font-medium">{names.length > 0 ? names.join(", ") : jobTitle(jobBad)}</span>,
      what: `Update ${jobLook(jobBad.status).label.toLowerCase()}`,
      detail: jobBad.error,
      action: (
        <button type="button" onClick={() => setJobOpen(jobBad.id)} className="cursor-pointer text-accent hover:underline">
          View job
        </button>
      ),
    });
  }
  for (const s of failedStacks.slice(0, 3))
    items.push({
      key: `s:${s.name}`,
      tone: "bad",
      name: (
        <Link to={`${base}/stacks/${encodeURIComponent(s.name)}`} className={link}>
          {s.name}
        </Link>
      ),
      what: "Stack failed to deploy",
      detail: s.lastError,
    });
  if (checkErrors > 0)
    items.push({
      key: "checks",
      tone: "warn",
      name: (
        <Link to={`${base}/updates?show=errors`} className={link}>
          {checkErrors} {checkErrors === 1 ? "image" : "images"}
        </Link>
      ),
      what: "Could not be checked for updates",
    });

  // Outside the list: the job may stop being the latest one while its dialog is read.
  const dialog = jobOpen && <UpdateJobDialog jobId={jobOpen} onClose={() => setJobOpen(null)} />;
  if (items.length === 0) {
    // Only when it is known.
    if (!online || !list.isSuccess) return dialog || null;
    return (
      <>
        <p className="flex items-center gap-2 rounded-lg border border-line bg-surface px-4 py-2.5 text-sm">
          <CircleCheck aria-hidden="true" className="size-4 shrink-0 text-ok" />
          Nothing needs attention.
        </p>
        {dialog}
      </>
    );
  }
  return (
    <>
      <section aria-labelledby="needs-attention" className={`overflow-hidden ${panelClass}`}>
        <h3 id="needs-attention" className="flex min-h-11 items-center gap-2 border-b border-line px-4 text-base font-semibold">
          Needs attention
          <Pill tone="bad">{trouble.length + items.filter((i) => !i.key.startsWith("c:")).length}</Pill>
        </h3>
        <ul className="divide-y divide-line">
          {items.map((it) => (
            <li
              key={it.key}
              className={`grid min-h-10 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 border-l-[3px] py-2 pr-4 pl-[13px] text-sm sm:grid-cols-[minmax(0,11rem)_minmax(0,1fr)_auto] ${
                it.tone === "bad" ? "border-l-box-bad" : "border-l-box-warn"
              }`}
            >
              <span className="min-w-0 [overflow-wrap:anywhere]">{it.name}</span>
              <span className="min-w-0 max-sm:order-last max-sm:col-span-2">
                <span className={`font-medium ${it.tone === "bad" ? "text-bad" : "text-warn"}`}>{it.what}</span>
                {it.detail && (
                  <span className="ml-2 text-muted [overflow-wrap:anywhere]" title={it.detail}>
                    {it.detail.length > 140 ? `${it.detail.slice(0, 140)}…` : it.detail}
                  </span>
                )}
              </span>
              <span className="text-right">{it.action}</span>
            </li>
          ))}
        </ul>
        {trouble.length > 6 && (
          <p className="border-t border-line px-4 py-2 text-sm">
            <Link to={`${base}/containers`} className="text-accent hover:underline">
              {trouble.length - 6} more containers
            </Link>
          </p>
        )}
      </section>
      {dialog}
    </>
  );
}

const diskRows: [keyof DiskUsage, string][] = [
  ["images", "Images"],
  ["containers", "Containers"],
  ["volumes", "Volumes"],
  ["buildCache", "Build cache"],
];

const diskColors = ["bg-chart-1", "bg-chart-2", "bg-ok", "bg-box-idle"];

// Tighter than a list, so that five columns fit on a phone.
const cell = "h-8 px-1.5 sm:px-2 first:pl-4 last:pr-4";
const num = "h-8 px-1.5 sm:px-2 text-right font-medium whitespace-nowrap last:pr-4";

/** Disk use by Docker, measured on demand (it can take a few seconds). */
function DiskUse({ hostId }: { hostId: string }) {
  const q = useDiskUsage(hostId);
  const measure = useMeasureDiskUsage(hostId);
  const error = measure.error ?? q.error;
  const away = useHostAway() !== "";
  const failed = useLoadFailed(q);
  const total = q.data ? diskRows.reduce((n, [k]) => n + q.data[k].size, 0) : 0;
  const row = (r: DiskUsageRow) => (
    <>
      <td className={`${cell} text-right`}>{r.count}</td>
      <td className={`${cell} text-right`}>{r.active}</td>
      <td className={`${cell} text-right whitespace-nowrap`}>{formatBytes(r.size)}</td>
      <td className={`${cell} text-right whitespace-nowrap`}>{formatBytes(r.reclaimable)}</td>
    </>
  );
  return (
    <Card
      as="h3"
      flush
      title="Storage"
      actions={
        <Button onClick={() => measure.mutate()} disabled={q.isFetching || measure.isPending || away}>
          {measure.isPending ? "Measuring…" : "Measure again"}
        </Button>
      }
    >
      {failed && <LoadFailed q={q} what="disk use" />}
      {error && !failed && !away && (
        <div className="p-4">
          <ErrorBanner>{error.message}</ErrorBanner>
        </div>
      )}
      {q.isPending && !failed && (
        <p role="status" className="p-4 text-sm text-muted">
          Measuring disk use, this can take a few seconds…
        </p>
      )}
      {q.data && total > 0 && (
        <div className="space-y-1.5 px-4 pt-3 pb-1">
          <div aria-hidden="true" className="flex h-1.5 gap-px overflow-hidden rounded-full bg-idle-bg">
            {diskRows.map(([key], i) =>
              q.data[key].size > 0 ? <span key={key} className={diskColors[i]} style={{ width: `${(q.data[key].size / total) * 100}%` }} /> : null,
            )}
          </div>
          <p className="figures text-xs text-muted">{formatBytes(total)} used by Docker on this host</p>
        </div>
      )}
      {q.data && (
        <div className="overflow-x-auto">
          <table className={table.table}>
            <thead className={table.head}>
              <tr>
                <th className={table.th}>Type</th>
                <th className={num}>Total</th>
                <th className={num}>Active</th>
                <th className={num}>Size</th>
                <th className={num}>Reclaimable</th>
              </tr>
            </thead>
            <tbody>
              {diskRows.map(([key, label], i) => (
                <tr key={key} className="border-b border-line last:border-0">
                  <th scope="row" className={`${cell} font-normal whitespace-nowrap`}>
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
    </Card>
  );
}

/** The engine's own facts, folded away: the line under the title already names the engine and the OS. */
function EngineDetails({ info, base, networks, volumes }: { info: HostInfo; base: string; networks: number; volumes: number }) {
  return (
    <details className={`group min-w-0 ${panelClass}`}>
      <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-2 px-4 [&::-webkit-details-marker]:hidden">
        <h3 className="text-base font-semibold">Engine details</h3>
        <ChevronDown aria-hidden="true" className="size-4 text-muted transition-transform group-open:rotate-180" />
      </summary>
      <div className="border-t border-line p-4">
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
  const { data, error, dataUpdatedAt, isFetching, refetch } = useOverview(hostId);
  const online = !host || host.status === "online";
  const seen = lastSeenText(host);
  const line = engineLine(data?.info, host);
  // Changes show by themselves: only while they do not, the page says how old it is and offers to read it again.
  const live = useLive();
  const cut = live.state === "reconnecting" && !live.connecting;

  return (
    <div className="space-y-4">
      <PageHeader
        title="Overview"
        description={
          (!data || !host) && !error && online ? (
            // Two lines on a phone, like the text.
            <div className="max-sm:h-10">
              <LineSkeleton className="w-72 max-w-full" />
            </div>
          ) : (
            <>
              {line}
              {!online && (
                <>
                  {line && " · "}
                  {seen ? `Offline, ${seen.charAt(0).toLowerCase()}${seen.slice(1)}` : sentenceCase(host?.status ?? "offline")}
                </>
              )}
            </>
          )
        }
        actions={
          cut && (
            <>
              {dataUpdatedAt > 0 && <span className="figures text-xs text-muted">Updated {formatClock(dataUpdatedAt)}</span>}
              <Button onClick={() => void refreshAll(qc)} disabled={isFetching || !online} title={online ? undefined : "The host is not connected"}>
                <RefreshCw aria-hidden="true" className="size-4" strokeWidth={1.75} />
                Refresh all
              </Button>
            </>
          )
        }
      />
      {/* A host that is away is explained by the banner above the page. */}
      {data ? <NotRefreshed error={error} at={dataUpdatedAt} /> : error && online && (
        <ErrorBanner>
          Could not load the overview: {error.message}.{" "}
          <button type="button" className="cursor-pointer font-medium underline" onClick={() => void refetch()}>
            Try again
          </button>
        </ErrorBanner>
      )}
      <LiveStrip hostId={hostId} online={host?.status === "online"} cpus={data?.info.cpus} />
      <Counts hostId={hostId} base={base} />
      {/* Two columns that end where they end. Below 1280 px they fall apart and the order is: what is wrong, stacks, activity, storage, engine. */}
      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-3">
        <div className="flex min-w-0 flex-col gap-4 max-xl:contents xl:col-span-2">
          <Attention hostId={hostId} base={base} online={online} />
          <StackPiles hostId={hostId} />
          <div className="min-w-0 max-xl:order-2">
            <DiskUse hostId={hostId} />
          </div>
        </div>
        <div className="flex min-w-0 flex-col gap-4 max-xl:contents">
          <div className="min-w-0 max-xl:order-1">
            <RecentActivity hostId={hostId} online={host?.status === "online"} />
          </div>
          {data && (
            <div className="min-w-0 max-xl:order-3">
              <EngineDetails info={data.info} base={base} networks={data.networks} volumes={data.volumes} />
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
