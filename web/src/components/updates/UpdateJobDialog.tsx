import { useEffect, useId, useRef, type KeyboardEvent } from "react";
import { isFinalJob, useUpdateJob } from "../../api/updates";
import type { UpdateJob, UpdateStep } from "../../api/types";
import { formatBytes } from "../../format";
import { Badge, Button, ErrorBanner, Notice } from "../ui";
import { isRollbackJob, itemChanges, jobVerdict, outcomeText, verdictLook, type ItemChange } from "./jobOutcome";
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

const FINAL_ITEM = new Set(["done", "failed", "rolled-back", "skipped", "interrupted"]);

/**
 * How far a running job is, 0-100: finished stages plus the measured part
 * of the current one; for a job with several targets, finished targets
 * plus the current target's share.
 */
export function overallPercent(job: UpdateJob): number {
  const p = job.progress;
  const inner = p && p.steps > 0 ? (Math.max(p.step - 1, 0) + (p.percent ?? 0) / 100) / p.steps : 0;
  const items = job.items ?? [];
  if (items.length === 0) return Math.round(Math.min(inner, 1) * 100);
  const finished = items.filter((it) => FINAL_ITEM.has(it.status)).length;
  return Math.round(Math.min((finished + (finished < items.length ? inner : 0)) / items.length, 1) * 100);
}

/** The bar and the line that say what is done and what is left. */
function Progress({ job }: { job: UpdateJob }) {
  const p = job.progress;
  const items = job.items ?? [];
  if (!p && items.length === 0) return null;
  const percent = overallPercent(job);
  const finished = items.filter((it) => FINAL_ITEM.has(it.status)).length;
  const parts: string[] = [];
  if (items.length > 0) parts.push(`Item ${Math.min(finished + 1, items.length)} of ${items.length}`);
  if (p) {
    parts.push(`Step ${p.step} of ${p.steps}`);
    parts.push(p.label);
  }
  // One percentage only (the whole job, on the right). The engine tells a
  // layer's size only when that layer starts, so there is no honest total:
  // the download says how much has arrived.
  const download = p?.doneBytes ? `${formatBytes(p.doneBytes)} downloaded` : "";
  return (
    <div className="mt-3 space-y-1.5">
      <div className="flex items-baseline justify-between gap-3 text-sm">
        <p className="min-w-0">
          {parts.join(" · ")}
          {download && <span className="text-muted tabular-nums"> · {download}</span>}
        </p>
        <span className="shrink-0 font-medium tabular-nums">{percent}%</span>
      </div>
      <div
        role="progressbar"
        aria-label="Update progress"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={`${percent}% done${p ? `, ${p.label}` : ""}`}
        className="h-2 overflow-hidden rounded-full bg-line"
      >
        <div
          className="h-full rounded-full bg-primary transition-[width] duration-500 motion-reduce:transition-none"
          style={{ width: `${percent}%` }}
        />
      </div>
    </div>
  );
}

/** "111111111111 → 222222222222", with the service in front for a stack. */
export function ChangeLine({ change }: { change: ItemChange }) {
  return (
    <span className="font-mono text-code text-muted tabular-nums">
      {change.service && <span className="font-sans text-xs">{change.service}: </span>}
      {change.from && !change.to ? (
        <>
          was {change.from}
        </>
      ) : change.from ? (
        <>
          {change.from} <span aria-label="to">→</span> <span className="text-fg">{change.to}</span>
        </>
      ) : (
        <>
          to <span className="text-fg">{change.to}</span>
        </>
      )}
    </span>
  );
}

/** The closing explanation of a finished job, from all its items. */
function Outcome({ job }: { job: UpdateJob }) {
  const many = (job.items?.length ?? 0) > 0;
  const verdict = jobVerdict(job);
  if (many) {
    const counts = outcomeText(job);
    if (verdict === "done") return <Notice>Everything was updated. {counts}.</Notice>;
    if (verdict === "skipped") return <Notice>Nothing needed an update. {counts}.</Notice>;
    const bad = verdict === "failed" || verdict === "interrupted";
    return (
      <div
        role="alert"
        className={`space-y-1 rounded-md border px-3 py-2 text-sm ${bad ? "border-bad/40 bg-bad-bg text-bad" : "border-warn/40 bg-warn-bg text-warn"}`}
      >
        <p className="font-medium">
          {job.status === "interrupted" ? "BoxShip restarted while this job ran" : "Stopped at the first failure"}
          {job.error ? `: ${job.error}` : "."}
        </p>
        <p>{counts}.</p>
        {verdict === "restored" || job.items?.some((it) => it.status === "rolled-back") ? (
          <p>Restored workloads run their previous image again. Data in volumes and bind mounts is never rolled back.</p>
        ) : null}
        {bad && <p>Check each failed workload on its page: a failure before the change leaves it as it was.</p>}
      </div>
    );
  }
  switch (job.status) {
    case "done":
      return (
        <Notice>
          {isRollbackJob(job) ? "Rolled back: the previous image runs again." : "Updated: the new image runs with the same configuration."}
        </Notice>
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
      return <ErrorBanner>The update failed{job.error ? `: ${job.error}` : "."}</ErrorBanner>;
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

  const look = job ? (final ? verdictLook[jobVerdict(job)] : jobLook(job.status)) : undefined;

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

        {job && !final && <Progress job={job} />}

        {job?.items && job.items.length > 0 && (
          <ol aria-label="Targets" className="mt-3 space-y-1 text-sm">
            {job.items.map((it, i) => {
              const l = jobLook(it.status);
              const changes = itemChanges(it);
              return (
                <li key={`${it.kind}-${it.target}-${i}`}>
                  <div className="flex items-center justify-between gap-2">
                    <span className="min-w-0 truncate">
                      <span className="mr-1.5 text-muted tabular-nums">{i + 1}.</span>
                      {it.target}
                      {it.error && <span className="ml-1 text-xs text-bad">({it.error})</span>}
                    </span>
                    <Badge chip tone={l.tone} icon={l.icon}>{l.label}</Badge>
                  </div>
                  {changes.length > 0 && (
                    <ul aria-label={`Changes of ${it.target}`} className="mt-0.5 ml-5 space-y-0.5">
                      {changes.map((c, k) => (
                        <li key={k}>
                          <ChangeLine change={c} />
                          {it.status === "rolled-back" && <span className="ml-1 text-xs text-warn">(restored to the previous image)</span>}
                        </li>
                      ))}
                    </ul>
                  )}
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
