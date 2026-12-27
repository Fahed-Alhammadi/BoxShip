import { useState, type ComponentType, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router";
import { ArrowRight, Box, Cable, ChartNoAxesColumn, ChevronDown, CircleCheck, Cpu, HardDrive, Layers, Network, Package, Pause, RefreshCw, Square, type LucideProps } from "lucide-react";
import { useContainerList } from "../api/containers";
import { useImages } from "../api/images";
import { useDiskUsage, useHost, useMeasureDiskUsage, useOverview, type DiskUsage, type DiskUsageRow, type HostInfo } from "../api/hosts";
import { refreshAll } from "../api/refresh";
import { useStacks } from "../api/stacks";
import { useLive } from "../api/live";
import { useMetricsSummary } from "../api/metrics";
import type { Container, Host } from "../api/types";
import { useHostUpdateJobs, useUpdatesSummary } from "../api/updates";
import { formatBytes, formatClock, sentenceCase } from "../format";
import { jobWorkloads, latestWorkloadJob } from "../components/dashboard/latestJob";
import { LiveStrip } from "../components/dashboard/LiveStrip";
import { RecentActivity } from "../components/dashboard/RecentActivity";
import { HostStatusBadge, lastSeenText } from "../components/HostStatusBadge";
import { useHostAway } from "../components/hostAway";
import { LoadFailed, useLoadFailed } from "../components/LoadFailed";
import { concerns } from "../components/concerns";
import { Squircle } from "../components/Squircle";
import { ContainerLink } from "../components/ContainerLink";
import { StackCards } from "../components/StackCards";
import { STOPPED_STATES } from "./containers/containerState";
import { jobLook, jobTitle } from "../components/updates/shared";
import { UpdateJobDialog } from "../components/updates/UpdateJobDialog";
import { Button, ButtonLink, Card, ErrorBanner, Facts, LineSkeleton, NotRefreshed, PageHeader, panelClass, Pill, Skeleton, table } from "../components/ui";
import { publishedBindings } from "./ports/bindings";

/** How BoxShip reaches the host: "Local socket", "Agent 1.22.0". */
export function connectionText(host: Pick<Host, "kind" | "agent"> | undefined): string {
  return host?.kind === "local" ? "Local socket" : host?.kind === "agent" ? `Agent${host.agent?.version ? ` ${host.agent.version}` : ""}` : "";
}

/** What the host is and how BoxShip reaches it, on one line under its name. */
function HostFacts({ host, info, online }: { host: Host | undefined; info: HostInfo | undefined; online: boolean }) {
  if ((!info || !host) && online) return <LineSkeleton className="w-96 max-w-full" />;
  const version = info?.serverVersion || host?.engine?.version;
  return [info?.os, info?.arch, version && `Docker ${version}`, info && `${info.cpus} ${info.cpus === 1 ? "CPU" : "CPUs"}`, info && `${formatBytes(info.memTotal)} memory`, connectionText(host)]
    .filter(Boolean)
    .join(" · ");
}

/** One kind of thing on the host: how many, and one word on what is worth knowing. The tile leads to the list. */
interface TileData {
  to: string;
  icon: ComponentType<LucideProps>;
  /** null = not known. */
  n: number | null;
  one: string;
  many: string;
  note?: string;
  /** Something waits there. */
  mark?: boolean;
}

function Tile({ to, icon, n, one, many, note, mark = false }: TileData) {
  return (
    <li className={`relative min-w-0 p-3 transition hover:border-control ${panelClass} ${mark ? "!border-dot-cyan/50" : ""}`}>
      <div className="flex items-center justify-between gap-2">
        <Squircle icon={icon} size="xs" />
        {note && <span className="figures truncate text-xs text-muted">{note}</span>}
      </div>
      <Link to={to} className="mt-2 block text-xs text-muted after:absolute after:inset-0 after:rounded-lg focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-accent">
        <span className={`figures block text-2xl leading-7 font-bold ${mark ? "text-cyan" : "text-fg"}`}>{n ?? "—"}</span> {n === 1 ? one : many}
      </Link>
    </li>
  );
}

const TILES_TO_COME = 8;

/** What the host holds, as tiles: stacks, containers by state, updates, images, volumes, networks, ports, GPUs. */
function Tiles({ hostId, base }: { hostId: string; base: string }) {
  const overview = useOverview(hostId);
  const info = overview.data?.info;
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const images = useImages(hostId);
  const stacks = useStacks(hostId);
  const updates = useUpdatesSummary();
  const ready = updates.data?.hosts.find((h) => h.hostId === hostId)?.available;
  const gpus = useMetricsSummary().data?.hosts?.find((h) => h?.hostId === hostId)?.gpus ?? 0;
  const grid = "grid grid-cols-2 gap-3 sm:grid-cols-4 xl:grid-cols-8";

  // All at once: tiles that change their width one by one would jump.
  if (overview.isPending || list.isPending || images.isPending || stacks.isPending || updates.isPending)
    return (
      <div aria-hidden="true" className={grid}>
        {Array.from({ length: TILES_TO_COME }, (_, i) => (
          <div key={i} className={`h-[6.375rem] p-3.5 ${panelClass}`}>
            <Skeleton className="size-6 !rounded-[7px]" />
            <Skeleton className="mt-4 h-4 w-16" />
          </div>
        ))}
      </div>
    );

  const containers = Array.isArray(list.data) ? list.data : null;
  const imageList = Array.isArray(images.data) ? images.data : null;
  const unused = imageList?.filter((i) => !i.inUse).length ?? 0;
  const own = Array.isArray(stacks.data?.stacks) ? stacks.data.stacks : [];
  const external = Array.isArray(stacks.data?.external) ? stacks.data.external : [];
  const stacksUp = [...own, ...external].filter((s) => s.status === "running").length;
  const tiles: TileData[] = [
    { to: `${base}/containers`, icon: Box, n: info ? info.running + info.paused + info.stopped : (containers?.length ?? null), one: "container", many: "containers", note: info && `${info.running} running` },
    { to: `${base}/stacks`, icon: Layers, n: stacks.data ? own.length + external.length : null, one: "stack", many: "stacks", note: stacksUp > 0 ? `${stacksUp} running` : undefined },
    { to: `${base}/updates${ready ? "?show=updates" : ""}`, icon: RefreshCw, n: ready ?? null, one: "update", many: "updates", note: ready === undefined ? undefined : ready > 0 ? "ready" : "up to date", mark: !!ready },
    { to: `${base}/images`, icon: Package, n: info?.images ?? imageList?.length ?? null, one: "image", many: "images", note: imageList ? `${unused} unused` : undefined },
    { to: `${base}/volumes`, icon: HardDrive, n: overview.data?.volumes ?? null, one: "volume", many: "volumes" },
    { to: `${base}/networks`, icon: Network, n: overview.data?.networks ?? null, one: "network", many: "networks" },
    { to: `${base}/ports`, icon: Cable, n: containers ? publishedBindings(containers).length : null, one: "published port", many: "published ports" },
    ...(gpus > 0 ? [{ to: `${base}/gpus`, icon: Cpu, n: gpus, one: "GPU", many: "GPUs" }] : []),
  ];
  return (
    <ul aria-label="On this host" className={grid}>
      {tiles.map((t) => (
        <Tile key={t.many} {...t} />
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

/** The state of the host on one line, each part a way to what it counts. It says that all is well only while nothing is stopped or waiting to be updated. */
function Triage({ base, containers, ready, calm }: { base: string; containers: Container[]; ready: number; calm: boolean }) {
  const stopped = containers.filter((c) => STOPPED_STATES.has(c.state));
  const paused = containers.filter((c) => c.state === "paused").length;
  const quiet = ready === 0 && stopped.length === 0 && paused === 0;
  if (!calm && quiet) return null;
  const names = stopped.slice(0, 3).map((c) => c.name).join(", ");
  const item = "inline-flex min-h-10 items-center gap-1.5 font-medium hover:underline lg:min-h-6";
  return (
    <ul aria-label="At a glance" className="figures flex flex-wrap items-center gap-x-6 gap-y-0.5 rounded-lg px-4 py-2 text-sm glass sm:rounded-full sm:px-5">
      {calm && (
        <li className="inline-flex min-h-10 items-center gap-1.5 font-medium text-ok lg:min-h-6">
          <CircleCheck aria-hidden="true" className="size-4 shrink-0" />
          {quiet ? "Nothing needs attention" : "No unhealthy containers"}
        </li>
      )}
      {ready > 0 && (
        <li>
          <Link to={`${base}/updates?show=updates`} className={`${item} text-cyan`}>
            <RefreshCw aria-hidden="true" className="size-4 shrink-0" />
            {ready === 1 ? "1 update ready to review" : `${ready} updates ready to review`}
            <ArrowRight aria-hidden="true" className="size-3.5 shrink-0" />
          </Link>
        </li>
      )}
      {stopped.length > 0 && (
        <li className="min-w-0">
          <Link to={`${base}/containers?state=stopped`} className={`${item} max-w-full text-muted hover:text-fg`}>
            <Square aria-hidden="true" className="size-3.5 shrink-0" />
            <span className="truncate">
              {stopped.length} stopped ({names}
              {stopped.length > 3 ? ", …" : ""})
            </span>
          </Link>
        </li>
      )}
      {paused > 0 && (
        <li>
          <Link to={`${base}/containers?state=paused`} className={`${item} text-warn`}>
            <Pause aria-hidden="true" className="size-3.5 shrink-0" />
            {paused} paused
          </Link>
        </li>
      )}
    </ul>
  );
}

/**
 * What needs a look first: containers in trouble, a failed update, a stack
 * that failed to deploy, images that could not be checked. Above it, one
 * line with the state of the host. A host that is not connected is explained by the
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
      <ContainerLink hostId={hostId} id={c.id} name={c.name} className={link}>
        {c.name}
      </ContainerLink>
    ),
    what: c.what,
    detail: c.status,
    action: (
      <ContainerLink hostId={hostId} id={c.id} name={c.name} tab="logs" className="text-accent hover:underline">
        Logs
      </ContainerLink>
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
  const triage = online && list.isSuccess && <Triage base={base} containers={list.data} ready={updates.data?.hosts.find((h) => h.hostId === hostId)?.available ?? 0} calm={items.length === 0} />;
  if (items.length === 0) {
    return (
      <>
        {triage}
        {dialog}
      </>
    );
  }
  return (
    <>
      {triage}
      <section aria-labelledby="needs-attention" className={`overflow-hidden ${panelClass}`}>
        <h3 id="needs-attention" className="flex min-h-11 items-center gap-2 border-b border-line px-4 text-base font-semibold">
          Needs attention
          <Pill tone="bad">{trouble.length + items.filter((i) => !i.key.startsWith("c:")).length}</Pill>
        </h3>
        <ul className="divide-y divide-line">
          {items.map((it) => (
            <li
              key={it.key}
              className={`grid min-h-10 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 border-l-4 py-2 pr-4 pl-4 text-sm sm:grid-cols-[minmax(0,11rem)_minmax(0,1fr)_auto] ${
                it.tone === "bad" ? "border-l-dot-bad" : "border-l-dot-warn"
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

const diskColors = ["bg-cpu", "bg-disk", "bg-mem", "bg-dot-idle"];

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
      icon={HardDrive}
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
  // Changes show by themselves: only while they do not, the page says how old it is and offers to read it again.
  const live = useLive();
  const cut = live.state === "reconnecting" && !live.connecting;

  return (
    <div className="space-y-4">
      <PageHeader
        title="Dashboard"
        description={
          online ? (
            <HostFacts host={host} info={data?.info} online={!error} />
          ) : seen ? (
            `Offline, ${seen.charAt(0).toLowerCase()}${seen.slice(1)}`
          ) : (
            sentenceCase(host?.status ?? "offline")
          )
        }
        actions={
          !cut ? (
            <ButtonLink to={`${base}/metrics`}>
              <ChartNoAxesColumn aria-hidden="true" />
              Resources
            </ButtonLink>
          ) : (
            <>
              {dataUpdatedAt > 0 && <span className="figures text-xs text-muted">Updated {formatClock(dataUpdatedAt)}</span>}
              <Button onClick={() => void refreshAll(qc)} disabled={isFetching || !online} title={online ? undefined : "The host is not connected"}>
                <RefreshCw aria-hidden="true" className="size-4" strokeWidth={1.75} />
                Refresh all
              </Button>
            </>
          )
        }
      >
        {host && <HostStatusBadge status={host.status} />}
      </PageHeader>
      {/* A host that is away is explained by the banner above the page. */}
      {data ? <NotRefreshed error={error} at={dataUpdatedAt} /> : error && online && (
        <ErrorBanner>
          Could not load the dashboard: {error.message}.{" "}
          <button type="button" className="cursor-pointer font-medium underline" onClick={() => void refetch()}>
            Try again
          </button>
        </ErrorBanner>
      )}
      <Attention hostId={hostId} base={base} online={online} />
      <LiveStrip hostId={hostId} online={host?.status === "online"} cpus={data?.info?.cpus} />
      <Tiles hostId={hostId} base={base} />
      {/* Two columns. Below 1280 px they fall apart and the order is: stacks, activity, storage, engine. */}
      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-3">
        <div className="flex min-w-0 flex-col gap-4 max-xl:contents xl:col-span-2">
          <StackCards hostId={hostId} />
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
