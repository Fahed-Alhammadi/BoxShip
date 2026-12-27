import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ShieldCheck, TriangleAlert } from "lucide-react";
import { displayRef, fetchUpdatePlan, PlanChangedError, shortDigest, updateAllOnHost, type PlanItem } from "../../api/updates";
import { Button, ErrorBanner, Loading, panelClass } from "../../components/ui";
import { actionError } from "../../components/updates/shared";

/** An item of the plan and its row in the list have the same key. */
export const planKey = (i: Pick<PlanItem, "kind" | "target">) => `${i.kind}:${i.target}`;

const workloads = (n: number) => `${n} ${n === 1 ? "workload" : "workloads"}`;

/**
 * What the ticked updates do, beside their list: the server's own plan
 * (GET …/updates/plan) with exactly the workloads and digests that will run,
 * in its order. The button starts those; when the plan changed meanwhile
 * (409 plan-changed) nothing runs and the new plan shows. `waiting` names what
 * the list knows of, so that a new check brings a new plan.
 */
export function UpdatePlan({
  hostId,
  waiting,
  skipped,
  blocked,
  onStarted,
}: {
  hostId: string;
  waiting: string;
  /** Keys (planKey) of the workloads that are not ticked. */
  skipped: ReadonlySet<string>;
  /** Why nothing can start now, or "". */
  blocked: string;
  onStarted: (jobId: string) => void;
}) {
  const queryClient = useQueryClient();
  const [changed, setChanged] = useState(false);
  const plan = useQuery({ queryKey: ["update-plan", hostId, waiting], queryFn: () => fetchUpdatePlan(hostId), staleTime: 0 });
  const all = plan.data?.items ?? [];
  const items = all.filter((i) => !skipped.has(planKey(i)));

  const start = useMutation({
    mutationFn: () => updateAllOnHost(hostId, items.map(({ kind, target, digest }) => ({ kind, target, digest }))),
    onMutate: () => setChanged(false),
    onSuccess: (r) => onStarted(r.jobId),
    onError: (e) => {
      if (!(e instanceof PlanChangedError)) return;
      setChanged(true);
      void queryClient.invalidateQueries({ queryKey: ["update-plan", hostId] });
    },
  });
  const failed = start.error && !(start.error instanceof PlanChangedError) ? actionError(start.error) : null;

  return (
    <section aria-labelledby="update-plan" className={`space-y-4 p-4 sm:p-5 xl:sticky xl:top-20 ${panelClass}`}>
      <div>
        <h3 id="update-plan" className="text-base font-semibold">
          What will happen
        </h3>
        <p className="text-sm text-muted" aria-live="polite">
          {plan.isPending
            ? "Reading the plan…"
            : items.length === 0
              ? all.length === 0
                ? "There is nothing to install right now."
                : "Tick a workload in the list to update it."
              : items.length === 1
                ? "This workload restarts with the same configuration."
                : `These ${items.length} workloads restart one at a time, in this order, with the same configuration.`}
        </p>
      </div>
      {changed && (
        <p role="alert" className="flex items-start gap-2 rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          The updates changed since you opened this. Look at them again.
        </p>
      )}
      {plan.isPending && <Loading label="Reading what would be updated…" />}
      {plan.error && (
        <div className="space-y-2">
          <ErrorBanner>Could not read the update plan: {actionError(plan.error)}</ErrorBanner>
          <Button onClick={() => void plan.refetch()}>Try again</Button>
        </div>
      )}
      {plan.data?.incomplete && (
        <p role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          Could not read {plan.data.unreadable.length || "some"} {plan.data.unreadable.length === 1 ? "container" : "containers"} on this host; the list may be incomplete.
          {plan.data.unreadable.length > 0 && <span className="block font-mono text-code">{plan.data.unreadable.join(", ")}</span>}
        </p>
      )}
      {items.length > 0 && (
        <ol aria-label="Workloads to update" className="max-h-80 divide-y divide-line overflow-y-auto rounded-inner border border-line bg-surface-2">
          {items.map((it, i) => (
            <li key={planKey(it)} className="flex items-start gap-2.5 px-3 py-2 text-sm">
              <span aria-hidden="true" className="figures mt-px flex size-5 shrink-0 items-center justify-center rounded-full bg-solid text-xs font-semibold text-muted">
                {i + 1}
              </span>
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-baseline justify-between gap-x-3">
                  <span className="font-semibold [overflow-wrap:anywhere]">
                    {it.target}
                    {it.kind === "stack" && <span className="ml-1.5 text-xs font-normal text-muted">stack</span>}
                  </span>
                  {it.services.length === 0 && <span className="figures font-mono text-xs text-cyan">{shortDigest(it.digest)}</span>}
                </span>
                {it.services.map((s) => (
                  <span key={s.service || s.container} className="figures flex flex-wrap justify-between gap-x-3 font-mono text-xs text-muted">
                    <span className="min-w-0 [overflow-wrap:anywhere]">{it.kind === "stack" ? s.service : displayRef(s.image)}</span>
                    <span className="text-cyan">{shortDigest(s.digest)}</span>
                  </span>
                ))}
              </span>
            </li>
          ))}
        </ol>
      )}
      <div className="space-y-2.5 text-sm">
        <p className="flex items-start gap-2.5 rounded-inner border border-accent/25 bg-accent-soft px-3 py-2.5">
          <ShieldCheck aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-accent" />
          <span>
            <span className="font-semibold">Rolls back by itself.</span> A container that does not start or turn healthy gets its previous image back, and the rest is not started.
          </span>
        </p>
        <p className="flex items-start gap-2.5 rounded-inner border border-warn/25 bg-warn-bg px-3 py-2.5 text-warn">
          <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          <span>
            <span className="font-semibold">Data is not rolled back.</span> What a new version writes to volumes stays, also changes it makes to a database.
          </span>
        </p>
      </div>
      {failed && <ErrorBanner onDismiss={() => start.reset()}>{failed}</ErrorBanner>}
      <Button
        variant="primary"
        className="!h-10 w-full"
        disabled={blocked !== "" || items.length === 0 || start.isPending || plan.isFetching}
        title={blocked || undefined}
        onClick={() => start.mutate()}
      >
        {start.isPending ? "Starting…" : items.length < all.length && items.length > 0 ? `Update ${items.length} of ${workloads(all.length)}` : `Update ${workloads(items.length)}`}
      </Button>
    </section>
  );
}
