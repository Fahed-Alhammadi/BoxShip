import { useMemo } from "react";
import { Link } from "react-router";
import { Layers } from "lucide-react";
import { useContainerList } from "../../api/containers";
import { useStacks } from "../../api/stacks";
import type { Container } from "../../api/types";
import { isOutdated, useUpdateIndex } from "../../api/updates";
import { AccentPill } from "../updates/shared";
import { LoadFailed, useLoadFailed } from "../LoadFailed";
import { boxState, ShippingBox } from "../Yard";
import { Card, EmptyState, SkeletonLines } from "../ui";

const MAX_SHOWN = 12;

interface Pile {
  key: string;
  name: string;
  to: string;
  containers: Container[];
}

/** "3 running", "2 of 3 running", "1 unhealthy, 2 of 3 running". */
export function pileText(list: Pick<Container, "state" | "status">[]): { text: string; bad: boolean } {
  if (list.length === 0) return { text: "No containers", bad: false };
  const running = list.filter((c) => c.state === "running").length;
  const sick = list.filter((c) => c.state === "running" && c.status.includes("(unhealthy)")).length;
  const runs = running === list.length ? `${running} running` : `${running} of ${list.length} running`;
  return { text: sick > 0 ? `${sick} unhealthy, ${runs}` : runs, bad: sick > 0 };
}

/** The host's stacks, each with its containers as small shipping boxes; containers without a stack share the last line. */
export function StackPiles({ hostId }: { hostId: string }) {
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const stacks = useStacks(hostId);
  const failed = useLoadFailed(list);
  const updates = useUpdateIndex(hostId);

  const piles = useMemo(() => {
    const byProject = new Map<string, Container[]>();
    for (const c of Array.isArray(list.data) ? list.data : []) byProject.set(c.composeProject, [...(byProject.get(c.composeProject) ?? []), c]);
    const own = new Set((stacks.data?.stacks ?? []).map((s) => s.name));
    const names = new Set([...own, ...(stacks.data?.external ?? []).map((x) => x.project), ...byProject.keys()]);
    names.delete("");
    const out: Pile[] = [...names]
      .sort((a, b) => a.localeCompare(b))
      .map((name) => ({
        key: name,
        name,
        to: own.has(name) ? `${base}/stacks/${encodeURIComponent(name)}` : `${base}/stacks/external/${encodeURIComponent(name)}`,
        containers: byProject.get(name) ?? [],
      }));
    const loose = byProject.get("");
    if (loose) out.push({ key: "-", name: "Without a stack", to: `${base}/containers?stack=-`, containers: loose });
    return out;
  }, [list.data, stacks.data, base]);
  const shown = piles.length > MAX_SHOWN ? piles.slice(0, MAX_SHOWN - 1) : piles;

  return (
    <Card
      as="h3"
      flush
      icon={Layers}
      title="Stacks"
      actions={
        <Link to={`${base}/stacks`} className="text-sm text-accent hover:underline">
          All stacks
        </Link>
      }
    >
      {failed ? (
        <LoadFailed q={list} what="containers" />
      ) : list.isPending || stacks.isPending ? (
        <SkeletonLines rows={8} />
      ) : piles.length === 0 ? (
        <EmptyState>
          No containers on this host yet.{" "}
          <Link to={`${base}/templates`} className="text-accent hover:underline">
            Start one from a template
          </Link>
        </EmptyState>
      ) : (
        <ul className="divide-y divide-line">
          {shown.map((p) => {
            const outdated = p.containers.filter((c) => isOutdated(updates.byContainer.get(c.id))).length;
            const state = pileText(p.containers);
            return (
              <li
                key={p.key}
                className="grid min-h-10 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1.5 px-4 py-2 sm:grid-cols-[minmax(0,11rem)_minmax(0,1fr)_auto]"
              >
                <Link to={p.to} className={`truncate text-sm hover:text-accent hover:underline ${p.key === "-" ? "text-muted" : "font-medium"}`}>
                  {p.name}
                </Link>
                <ul aria-label={`Containers of ${p.name}`} className="flex min-w-0 flex-wrap gap-1.5 max-sm:order-last max-sm:col-span-2">
                  {p.containers.map((c) => (
                    <li key={c.id}>
                      <ShippingBox
                        hostId={hostId}
                        className="h-5 w-9"
                        box={{ id: c.id, name: c.name, project: c.composeProject, state: boxState(c, isOutdated(updates.byContainer.get(c.id))) }}
                      />
                    </li>
                  ))}
                </ul>
                <span className="figures flex items-center justify-end gap-3 text-xs text-muted">
                  {outdated > 0 && (
                    <Link to={`${base}/updates?show=updates`} className="hover:opacity-80">
                      <AccentPill>{outdated === 1 ? "1 update" : `${outdated} updates`}</AccentPill>
                    </Link>
                  )}
                  <span className={state.bad ? "font-medium text-bad" : ""}>{state.text}</span>
                </span>
              </li>
            );
          })}
        </ul>
      )}
      {shown.length < piles.length && (
        <p className="border-t border-line px-4 py-2 text-xs text-muted">
          Showing {shown.length} of {piles.length}.
        </p>
      )}
    </Card>
  );
}
