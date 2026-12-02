import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  displayRef,
  forgetStackRollback,
  isOutdated,
  rollbackStack,
  shortDigest,
  updateStack,
  updatesKey,
  useUpdateIndex,
} from "../../api/updates";
import type { UpdateJobStarted, UpdateRollback, UpdateTarget } from "../../api/types";
import { formatDate } from "../../format";
import { ConfirmDialog } from "../ConfirmDialog";
import { Button, ErrorBanner } from "../ui";
import { actionError, KeptUntil } from "./shared";
import { UpdateJobDialog } from "./UpdateJobDialog";

interface ServiceUpdate {
  service: string;
  target: UpdateTarget;
}

/** The stack's services with a newer image, by service name (one per service). */
function outdatedServices(stack: string, targets: UpdateTarget[]): ServiceUpdate[] {
  const seen = new Map<string, ServiceUpdate>();
  for (const t of targets) {
    if (!isOutdated(t)) continue;
    for (const c of t.containers) {
      if (c.stack === stack && c.managed && c.service && !c.protected && !seen.has(c.service))
        seen.set(c.service, { service: c.service, target: t });
    }
  }
  return [...seen.values()].sort((a, b) => a.service.localeCompare(b.service));
}

/** The newest kept rollback among the stack's targets. */
function latestRollback(stack: string, targets: UpdateTarget[]): UpdateRollback | undefined {
  let best: UpdateRollback | undefined;
  for (const t of targets) {
    if (!t.rollback || !t.containers.some((c) => c.stack === stack && c.managed)) continue;
    if (!best || t.rollback.at > best.at) best = t.rollback;
  }
  return best;
}

const bannerClass = "flex flex-wrap items-center justify-between gap-3 rounded-md border px-3 py-2 text-sm";

/**
 * Stack page: the services with updates and "Update stack" (disabled with
 * the reason while changed: the stack has undeployed changes), "Roll back"
 * after an update. Managed stacks only.
 */
export function StackUpdateBanner({ hostId, stack, changed }: { hostId: string; stack: string; changed: boolean }) {
  const index = useUpdateIndex(hostId);
  const queryClient = useQueryClient();
  const [confirm, setConfirm] = useState<"update" | "rollback" | "forget" | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const targets = index.byStack.get(stack) ?? [];
  const services = outdatedServices(stack, targets);
  const rb = latestRollback(stack, targets);

  const mutation = useMutation({
    mutationFn: async (kind: "update" | "rollback" | "forget"): Promise<UpdateJobStarted | null> => {
      if (kind === "update")
        return updateStack(hostId, stack, Object.fromEntries(services.map((s) => [s.service, s.target.remoteDigest ?? ""])));
      if (kind === "rollback") return rollbackStack(hostId, stack);
      await forgetStackRollback(hostId, stack);
      return null;
    },
    onSuccess: (res) => {
      if (res?.jobId) setJobId(res.jobId);
      else void queryClient.invalidateQueries({ queryKey: updatesKey });
    },
  });

  const dialog = jobId && <UpdateJobDialog jobId={jobId} onClose={() => setJobId(null)} />;
  if (services.length === 0 && !rb) return dialog || null;
  const busy = mutation.isPending;
  const reasonId = `stack-update-reason-${stack}`;
  const run = (kind: "update" | "rollback" | "forget") => {
    setConfirm(null);
    mutation.mutate(kind);
  };

  return (
    <div className="space-y-2">
      {services.length > 0 && (
        <div role="status" className={`${bannerClass} border-accent/40 bg-accent/10`}>
          <div className="space-y-1">
            <p>
              {services.length === 1 ? "A newer image is available for " : "Newer images are available for "}
              {services.map((s, i) => (
                <span key={s.service}>
                  {i > 0 && ", "}
                  <span className="font-medium">{s.service}</span>{" "}
                  <span className="font-mono text-code text-muted">({displayRef(s.target.imageRef)})</span>
                </span>
              ))}
              .
            </p>
            {changed && (
              <p id={reasonId} className="text-xs text-warn">
                Deploy or discard the undeployed changes first: updating redeploys the stack and would deploy them too.
              </p>
            )}
          </div>
          <Button
            variant="primary"
            disabled={busy || changed}
            aria-describedby={changed ? reasonId : undefined}
            onClick={() => setConfirm("update")}
          >
            Update stack
          </Button>
        </div>
      )}
      {rb && (
        <div role="status" className={`${bannerClass} border-line bg-surface-2`}>
          <span>
            Updated {formatDate(rb.at)}. <KeptUntil expires={rb.expires} />
          </span>
          <div className="flex flex-wrap gap-1">
            <Button disabled={busy || changed} onClick={() => setConfirm("rollback")}>
              Roll back
            </Button>
            <Button disabled={busy} onClick={() => setConfirm("forget")}>
              Keep this version
            </Button>
          </div>
        </div>
      )}
      {mutation.error && <ErrorBanner onDismiss={() => mutation.reset()}>{actionError(mutation.error)}</ErrorBanner>}

      {confirm === "update" && (
        <ConfirmDialog title={`Update stack ${stack}?`} confirmLabel="Update stack" onCancel={() => setConfirm(null)} onConfirm={() => run("update")}>
          <p>These services get their newer image; the others are left as they are:</p>
          <ul className="list-disc pl-5">
            {services.map((s) => (
              <li key={s.service}>
                <span className="font-medium text-fg">{s.service}</span>{" "}
                <span className="font-mono text-code">
                  {displayRef(s.target.imageRef)} → {shortDigest(s.target.remoteDigest)}
                </span>
              </li>
            ))}
          </ul>
          <p>
            If a service does not start or become healthy, the stack is rolled back automatically. Data in volumes is never
            rolled back.
          </p>
        </ConfirmDialog>
      )}
      {confirm === "rollback" && (
        <ConfirmDialog title={`Roll back stack ${stack}?`} confirmLabel="Roll back" danger onCancel={() => setConfirm(null)} onConfirm={() => run("rollback")}>
          <p>The services of the last update go back to their previous images and the stack is deployed again. Data in volumes is not rolled back.</p>
        </ConfirmDialog>
      )}
      {confirm === "forget" && (
        <ConfirmDialog title="Keep this version?" confirmLabel="Remove the previous images" onCancel={() => setConfirm(null)} onConfirm={() => run("forget")}>
          <p>The previous images are untagged and the last update of {stack} can no longer be rolled back.</p>
        </ConfirmDialog>
      )}
      {dialog}
    </div>
  );
}
