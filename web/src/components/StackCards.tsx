import { useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { ArrowUpRight, Box, Layers } from "lucide-react";
import { useContainerList } from "../api/containers";
import { useContainerRows } from "../api/metrics";
import { useStacks } from "../api/stacks";
import type { Container, ContainerPoint, ExternalStack, StackSummary } from "../api/types";
import { isOutdated, useUpdateIndex, type UpdateIndex } from "../api/updates";
import { formatBytes } from "../format";
import { formatPercent } from "./charts/scale";
import { ContainerLink } from "./ContainerLink";
import { LoadFailed, useLoadFailed } from "./LoadFailed";
import { Squircle, type SquircleColor } from "./Squircle";
import { AccentPill } from "./updates/shared";
import { EmptyState, panelClass, SkeletonLines } from "./ui";

export type ServiceState = "running" | "unhealthy" | "waiting" | "paused" | "stopped";

/** How a container does, its worst news first. */
export function serviceState(c: Pick<Container, "state" | "status">): ServiceState {
  if (c.state === "exited" || c.state === "created" || c.state === "dead") return "stopped";
  if (c.status.includes("unhealthy")) return "unhealthy";
  if (c.state === "paused") return "paused";
  if (c.state === "restarting" || c.status.includes("health: starting")) return "waiting";
  return "running";
}

const stateText: Record<ServiceState, string> = { running: "running", unhealthy: "unhealthy", waiting: "starting", paused: "paused", stopped: "stopped" };

/** The shape says it too, not only the colour. */
const dot: Record<ServiceState, string> = {
  running: "rounded-full bg-dot-ok",
  unhealthy: "rotate-45 rounded-[1px] bg-dot-bad",
  waiting: "rounded-[1px] bg-dot-warn",
  paused: "rounded-[1px] bg-dot-warn",
  stopped: "rounded-full border-[1.5px] border-dot-idle",
};

/** "3 running", "2 of 3 running", "1 unhealthy, 2 of 3 running". */
export function stackText(list: Pick<Container, "state" | "status">[]): { text: string; bad: boolean } {
  if (list.length === 0) return { text: "No containers", bad: false };
  const running = list.filter((c) => c.state === "running").length;
  const sick = list.filter((c) => serviceState(c) === "unhealthy").length;
  const runs = running === list.length ? `${running} running` : `${running} of ${list.length} running`;
  return { text: sick > 0 ? `${sick} unhealthy, ${runs}` : runs, bad: sick > 0 };
}

export interface StackGroup {
  /** "" = containers outside any stack. */
  name: string;
  /** Its page; none for the containers without a stack. */
  to?: string;
  containers: Container[];
}

/** The stacks of a host by name, also those without a container, then the containers without a stack. */
export function stackGroups(base: string, containers: readonly Container[], own: readonly StackSummary[] = [], external: readonly ExternalStack[] = []): StackGroup[] {
  const byStack = new Map<string, Container[]>();
  for (const c of containers) byStack.set(c.composeProject, [...(byStack.get(c.composeProject) ?? []), c]);
  const mine = new Set(own.map((s) => s.name));
  const names = new Set([...mine, ...external.map((x) => x.project), ...byStack.keys()]);
  names.delete("");
  const out: StackGroup[] = [...names]
    .sort((a, b) => a.localeCompare(b))
    .map((name) => ({ name, to: `${base}/stacks/${mine.has(name) ? "" : "external/"}${encodeURIComponent(name)}`, containers: byStack.get(name) ?? [] }));
  const loose = byStack.get("");
  if (loose) out.push({ name: "", containers: loose });
  return out;
}

/** What the running containers of a stack take together, where it is measured. */
function usageText(list: readonly Container[], usage: ReadonlyMap<string, ContainerPoint>): string {
  const points = list.filter((c) => c.state === "running").flatMap((c) => usage.get(c.name) ?? []);
  const sum = (pick: (p: ContainerPoint) => number | null) => {
    const v = points.map(pick).filter((n): n is number => n !== null);
    return v.length > 0 ? v.reduce((a, b) => a + b, 0) : null;
  };
  const cpu = sum((p) => p.cpu);
  const mem = sum((p) => p.memUsed);
  return [cpu !== null && formatPercent(cpu), mem !== null && formatBytes(mem)].filter(Boolean).join(" · ");
}

const outdatedIn = (list: readonly Container[], updates: UpdateIndex) => list.filter((c) => isOutdated(updates.byContainer.get(c.id))).length;

/** The cards differ by the colour of their tile, so that one is found again at a glance. */
const TILES: SquircleColor[] = ["blue", "violet", "cyan", "indigo", "green", "orange", "pink", "sky"];
const WITHOUT = "Without a stack";
const MAX_SHOWN = 12;
/** Containers named on one card; the rest is a link to the list. */
const MAX_SERVICES = 10;

/** On a card that cannot name all of them, the ones in trouble must be among the named. */
function worstFirst(list: Container[]): Container[] {
  if (list.length <= MAX_SERVICES + 1) return list;
  const well = (c: Container) => (["unhealthy", "waiting"].includes(serviceState(c)) ? 0 : c.state === "running" ? 1 : 2);
  return [...list].sort((a, b) => well(a) - well(b));
}

/** The host's stacks as cards, each with its containers: a press on one opens it in the sheet. With `onPick` the card's name filters the list below. */
export function StackCards({ hostId, active, onPick, action }: { hostId: string; active?: string | null; onPick?: (stack: string) => void; action?: ReactNode }) {
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const stacks = useStacks(hostId);
  const updates = useUpdateIndex(hostId);
  const rows = useContainerRows(hostId).data;
  const failed = useLoadFailed(list);
  const [all, setAll] = useState(false);
  const usage = useMemo(() => new Map((Array.isArray(rows) ? rows : []).flatMap((r) => (r?.latest ? [[r.name, r.latest] as const] : []))), [rows]);
  const containers = useMemo(() => (Array.isArray(list.data) ? list.data : []), [list.data]);
  const groups = useMemo(() => stackGroups(base, containers, stacks.data?.stacks ?? [], stacks.data?.external ?? []), [base, containers, stacks.data]);
  const shown = all || groups.length <= MAX_SHOWN ? groups : groups.slice(0, MAX_SHOWN - 1);
  const waiting = outdatedIn(containers, updates);

  return (
    <section aria-labelledby="stack-cards" className={panelClass}>
      <div className="flex min-h-12 flex-wrap items-center gap-x-4 gap-y-1 border-b border-line px-4 py-2 sm:px-5">
        <h3 id="stack-cards" className="text-base font-semibold">
          Stacks and services
        </h3>
        {!failed && !list.isPending && (
          <p className="figures ml-auto flex flex-wrap items-center gap-x-4 text-xs text-muted">
            <span>{stackText(containers).text}</span>
            {waiting > 0 && (
              <Link to={`${base}/updates?show=updates`} className="font-semibold text-cyan hover:underline">
                ↑ {waiting === 1 ? "1 update" : `${waiting} updates`}
              </Link>
            )}
          </p>
        )}
        {action}
      </div>
      {failed ? (
        <LoadFailed q={list} what="containers" />
      ) : list.isPending || stacks.isPending ? (
        <SkeletonLines rows={8} />
      ) : groups.length === 0 ? (
        <EmptyState>
          No containers on this host yet.{" "}
          <Link to={`${base}/templates`} className="text-accent hover:underline">
            Start one from a template
          </Link>
        </EmptyState>
      ) : (
        <ul className="grid grid-cols-1 gap-3 p-3 sm:grid-cols-[repeat(auto-fill,minmax(16.5rem,1fr))] sm:p-4">
          {shown.map((g, i) => {
            const state = stackText(g.containers);
            const use = usageText(g.containers, usage);
            const n = outdatedIn(g.containers, updates);
            const on = active === g.name && active !== undefined;
            const title = g.name || WITHOUT;
            const list = `${base}/containers?stack=${encodeURIComponent(g.name || "-")}`;
            const nameClass = "min-w-0 truncate text-left text-sm font-semibold hover:text-accent hover:underline";
            return (
              <li
                key={g.name || "-"}
                className={`flex min-w-0 flex-col gap-3 rounded-inner border p-3 transition-colors ${on ? "border-accent bg-accent-soft" : "border-line bg-surface-2 hover:border-line-strong"}`}
              >
                <div className="flex items-start gap-2.5">
                  <Squircle icon={g.name ? Layers : Box} color={g.name ? TILES[i % TILES.length] : "slate"} size="sm" className="mt-0.5" />
                  <div className="min-w-0 flex-1">
                    <div className="flex min-w-0 items-center gap-2">
                      {onPick ? (
                        <button type="button" aria-pressed={on} title={on ? "Show all containers" : `Only the containers of ${title}`} onClick={() => onPick(g.name)} className={`cursor-pointer ${nameClass}`}>
                          {title}
                        </button>
                      ) : (
                        <Link to={g.to ?? list} title={title} className={nameClass}>
                          {title}
                        </Link>
                      )}
                      {n > 0 && (
                        <span title={n === 1 ? "1 update ready" : `${n} updates ready`}>
                          <AccentPill>
                            {n}
                            <span className="sr-only"> {n === 1 ? "update" : "updates"}</span>
                          </AccentPill>
                        </span>
                      )}
                    </div>
                    <p className="figures text-xs text-muted">
                      <span className={state.bad ? "font-medium text-bad" : ""}>{state.text}</span>
                      {use && ` · ${use}`}
                    </p>
                  </div>
                  {(onPick ? g.to : true) && (
                    <Link
                      to={onPick ? (g.to ?? list) : list}
                      aria-label={onPick ? `Open the stack ${title}` : `Containers of ${title}`}
                      title={onPick ? "Open the stack" : "Show in the container list"}
                      className="-mt-1 -mr-1 inline-flex size-9 shrink-0 items-center justify-center rounded-full text-muted hover:bg-solid hover:text-accent lg:size-7"
                    >
                      <ArrowUpRight aria-hidden="true" className="size-4" />
                    </Link>
                  )}
                </div>
                {g.containers.length > 0 && (
                  <ul aria-label={`Containers of ${title}`} className="flex min-w-0 flex-wrap gap-1.5">
                    {worstFirst(g.containers).slice(0, g.containers.length > MAX_SERVICES + 1 ? MAX_SERVICES : undefined).map((c) => (
                      <li key={c.id} className="min-w-0">
                        <ServicePill hostId={hostId} container={c} outdated={isOutdated(updates.byContainer.get(c.id))} />
                      </li>
                    ))}
                    {g.containers.length > MAX_SERVICES + 1 && (
                      <li>
                        <Link to={list} className="inline-flex h-9 items-center px-1.5 text-xs font-medium text-accent hover:underline lg:h-7">
                          {g.containers.length - MAX_SERVICES} more
                        </Link>
                      </li>
                    )}
                  </ul>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {shown.length < groups.length && (
        <p className="border-t border-line px-4 py-2 text-sm sm:px-5">
          <button type="button" onClick={() => setAll(true)} className="min-h-10 cursor-pointer text-accent hover:underline lg:min-h-0">
            Show all {groups.length}
          </button>
        </p>
      )}
    </section>
  );
}

function ServicePill({ hostId, container: c, outdated }: { hostId: string; container: Container; outdated: boolean }) {
  const state = serviceState(c);
  const says = `${stateText[state]}${outdated ? ", update ready" : ""}`;
  return (
    <ContainerLink
      hostId={hostId}
      id={c.id}
      name={c.name}
      title={`${c.name}: ${says}`}
      className="inline-flex h-9 max-w-full items-center gap-1.5 rounded-full border border-line bg-surface px-2.5 text-xs font-medium transition-colors hover:border-accent hover:bg-solid lg:h-7"
    >
      <span aria-hidden="true" className={`size-1.5 shrink-0 ${dot[state]}`} />
      <span className="truncate">{c.name}</span>
      <span className="sr-only">, {says}</span>
      {outdated && <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-dot-cyan" />}
    </ContainerLink>
  );
}

/** How many stacks a host's row names; the rest is a count. */
const MAX_PILLS = 5;

/** A host's stacks as small pills with how much of each runs. A picture of the row's own link, not a link itself. */
export function StackPills({ hostId }: { hostId: string }) {
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const updates = useUpdateIndex(hostId);
  const groups = useMemo(() => stackGroups("", Array.isArray(list.data) ? list.data : []), [list.data]);
  if (groups.length === 0) return null;
  // What is in trouble comes first, then the larger ones.
  const calm = (g: StackGroup) => (g.containers.some((c) => ["unhealthy", "waiting"].includes(serviceState(c))) ? 0 : 1);
  const order = [...groups].sort((a, b) => calm(a) - calm(b) || b.containers.length - a.containers.length);
  const shown = order.length <= MAX_PILLS + 1 ? order : order.slice(0, MAX_PILLS);
  return (
    <ul aria-label="Stacks" className="figures flex min-w-0 flex-wrap items-center gap-1.5 text-xs">
      {shown.map((g) => {
        const up = g.containers.filter((c) => c.state === "running").length;
        const n = outdatedIn(g.containers, updates);
        const sick = g.containers.some((c) => serviceState(c) === "unhealthy");
        const look: ServiceState = sick ? "unhealthy" : up === g.containers.length ? "running" : up > 0 ? "waiting" : "stopped";
        return (
          <li key={g.name || "-"} className="inline-flex h-6 max-w-full items-center gap-1.5 rounded-full border border-line bg-surface-2 px-2.5">
            <span aria-hidden="true" className={`size-1.5 shrink-0 ${dot[look]}`} />
            <span className="max-w-32 truncate font-semibold">{g.name || WITHOUT}</span>
            <span className="text-muted">
              {up}/{g.containers.length}
              <span className="sr-only"> running{sick ? ", unhealthy" : ""}</span>
            </span>
            {n > 0 && (
              <span className="font-semibold text-cyan">
                <span aria-hidden="true">↑</span>
                {n}
                <span className="sr-only"> {n === 1 ? "update" : "updates"}</span>
              </span>
            )}
          </li>
        );
      })}
      {shown.length < order.length && <li className="px-1 text-muted">+{order.length - shown.length} more</li>}
    </ul>
  );
}
