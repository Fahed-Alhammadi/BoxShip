import { useEffect, useId, useRef, type KeyboardEvent } from "react";
import { isFinalJob, useUpdateJob } from "../../api/updates";
import type { UpdateJob, UpdateStep } from "../../api/types";
import { Badge, Button, ErrorBanner } from "../ui";
import { jobLook, jobTitle } from "./shared";

const FOCUSABLE = 'button:not([disabled]), [href], [tabindex]:not([tabindex="-1"])';

const stepTone: Record<UpdateStep["level"], string> = {
  info: "text-fg",
  warn: "text-warn",
  error: "text-bad",
};

function time(at: string): string {
  const d = new Date(at);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleTimeString();
}

const isRollbackJob = (j: UpdateJob) => j.kind === "rollback-container" || j.kind === "rollback-stack";

/** The closing explanation of a finished job. */
function Outcome({ job }: { job: UpdateJob }) {
  const many = job.kind === "host-all" || job.kind === "agents-all";
  switch (job.status) {
    case "done":
      return (
        <p role="status" className="rounded-md border border-ok/30 bg-ok-bg px-3 py-2 text-sm text-ok">
          {isRollbackJob(job)
            ? "Rolled back: the previous image runs again."
            : many
              ? "Everything was updated."
              : "Updated: the new image runs with the same configuration."}
        </p>
      );
    case "rolled-back":
      return (
        <div role="alert" className="space-y-1 rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
          <p className="font-medium">The update did not work and was rolled back.</p>
          {job.error && <p>{job.error}</p>}
          <p>
            The previous {job.kind === "stack" ? "containers are" : "container is"} running again with the old image. Data in
            volumes and bind mounts is never rolled back.
          </p>
        </div>
      );
    case "failed":
      return (
        <ErrorBanner>
          {many ? "Stopped at the first failure" : "The update failed"}
          {job.error ? `: ${job.error}` : "."}
        </ErrorBanner>
      );
    case "interrupted":
      return (
        <ErrorBanner>
          BoxShip restarted while this job ran. Check the {job.kind.includes("stack") ? "stack" : "container"} on its page.
        </ErrorBanner>
      );
    default:
      return null;
  }
}

/**
 * The shared update job dialog: steps as they come, then the result
 * (rolled back: the previous container runs again; data is not rolled
 * back). Closing it keeps the job running.
 */
export function UpdateJobDialog({ jobId, onClose }: { jobId: string; onClose: () => void }) {
  const { data: job, error } = useUpdateJob(jobId, true);
  const ref = useRef<HTMLDivElement>(null);
  const logRef = useRef<HTMLOListElement>(null);
  const titleId = useId();
  const final = isFinalJob(job?.status);
  const steps = job?.steps ?? [];

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    ref.current?.querySelector<HTMLElement>(FOCUSABLE)?.focus();
    return () => previous?.focus?.();
  }, []);

  // Keep the newest step in view.
  useEffect(() => {
    const el = logRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [steps.length]);

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab") return;
    const items = ref.current?.querySelectorAll<HTMLElement>(FOCUSABLE);
    if (!items || items.length === 0) return;
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  const look = job ? jobLook(job.status) : undefined;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onClose}>
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-busy={!final}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="flex max-h-[90vh] w-full max-w-lg flex-col rounded-xl border border-line bg-surface p-5 shadow-2xl"
      >
        <div className="flex items-center justify-between gap-2">
          <h2 id={titleId} className="text-base font-semibold">
            {job ? jobTitle(job) : "Update"}
          </h2>
          {look && <Badge tone={look.tone}>{look.label}</Badge>}
        </div>

        {error && !job && <div className="mt-3"><ErrorBanner>{error.message}</ErrorBanner></div>}
        {!job && !error && <p className="mt-3 text-sm text-muted">Starting…</p>}

        {job?.items && job.items.length > 0 && (
          <ol aria-label="Targets" className="mt-3 space-y-1 text-sm">
            {job.items.map((it, i) => {
              const l = jobLook(it.status);
              return (
                <li key={`${it.kind}-${it.target}-${i}`} className="flex items-center justify-between gap-2">
                  <span className="min-w-0 truncate">
                    <span className="mr-1.5 text-muted tabular-nums">{i + 1}.</span>
                    {it.target}
                    {it.error && <span className="ml-1 text-xs text-bad">({it.error})</span>}
                  </span>
                  <Badge tone={l.tone}>{l.label}</Badge>
                </li>
              );
            })}
          </ol>
        )}

        {job && (
          <ol
            ref={logRef}
            aria-label="Steps"
            aria-live="polite"
            className="mt-3 min-h-16 flex-1 space-y-0.5 overflow-auto rounded-md border border-line bg-bg p-2 font-mono text-code"
          >
            {steps.map((s, i) => (
              <li key={i} className={`flex gap-2 ${stepTone[s.level] ?? ""}`}>
                <span className="shrink-0 text-muted tabular-nums">{time(s.at)}</span>
                <span className="break-words whitespace-pre-wrap">
                  {s.level !== "info" && <span className="sr-only">{s.level}: </span>}
                  {s.text}
                </span>
              </li>
            ))}
            {!final && (
              <li className="text-muted" aria-hidden="true">
                <span className="inline-block animate-pulse">…</span>
              </li>
            )}
          </ol>
        )}

        {job && final && (
          <div className="mt-3">
            <Outcome job={job} />
          </div>
        )}

        <div className="mt-4 flex items-center justify-between gap-2">
          <p className="text-xs text-muted">{final ? "" : "Closing this keeps the update running."}</p>
          <Button variant={final ? "primary" : "default"} onClick={onClose}>
            Close
          </Button>
        </div>
      </div>
    </div>
  );
}
