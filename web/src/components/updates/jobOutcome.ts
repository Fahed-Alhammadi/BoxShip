// The outcome of an update job, derived from every item it ran (never from
// the job's own status alone: a batch whose last item was restored is not
// "rolled back" when an earlier item failed).
import { isFinalJob, shortDigest } from "../../api/updates";
import type { UpdateJob, UpdateJobItem } from "../../api/types";
import type { Tone } from "../ui";

export const isRollbackJob = (j: Pick<UpdateJob, "kind">) => j.kind === "rollback-container" || j.kind === "rollback-stack";

/** A job's items; a single-target job counts as one item with the job's own status. */
export function jobItems(job: UpdateJob): UpdateJobItem[] {
  if (job.items && job.items.length > 0) return job.items;
  return [{ kind: job.kind, target: job.target, hostId: job.hostId, status: job.status, error: job.error }];
}

export interface OutcomeCounts {
  updated: number;
  failed: number;
  restored: number;
  skipped: number;
  interrupted: number;
  /** Not started or still running. */
  open: number;
}

/** How many items ended which way. Items still open when the job was interrupted count as interrupted. */
export function outcomeCounts(job: UpdateJob): OutcomeCounts {
  const c: OutcomeCounts = { updated: 0, failed: 0, restored: 0, skipped: 0, interrupted: 0, open: 0 };
  const ended = isFinalJob(job.status);
  for (const it of jobItems(job)) {
    switch (it.status) {
      case "done":
        c.updated++;
        break;
      case "failed":
        c.failed++;
        break;
      case "rolled-back":
        c.restored++;
        break;
      case "skipped":
        c.skipped++;
        break;
      case "interrupted":
        c.interrupted++;
        break;
      default:
        if (ended && job.status === "interrupted") c.interrupted++;
        else c.open++;
    }
  }
  return c;
}

/** "1 updated · 1 failed · 1 restored · 1 skipped" (a hand rollback that worked: "Rolled back"). */
export function outcomeText(job: UpdateJob): string {
  const c = outcomeCounts(job);
  const parts: string[] = [];
  if (c.updated) parts.push(isRollbackJob(job) ? "Rolled back" : `${c.updated} updated`);
  if (c.failed) parts.push(`${c.failed} failed`);
  if (c.restored) parts.push(`${c.restored} restored`);
  if (c.interrupted) parts.push(`${c.interrupted} interrupted`);
  if (c.skipped) parts.push(`${c.skipped} skipped`);
  if (c.open) parts.push(isFinalJob(job.status) ? `${c.open} not finished` : `${c.open} to go`);
  if (isRollbackJob(job) && parts.length === 1 && c.updated) return parts[0];
  return parts.join(" · ");
}

export type Verdict = "running" | "done" | "failed" | "restored" | "interrupted" | "skipped";

/** The job's result from all its items: a failure wins over a restore, a restore over success. */
export function jobVerdict(job: UpdateJob): Verdict {
  if (!isFinalJob(job.status)) return "running";
  const c = outcomeCounts(job);
  if (c.failed) return "failed";
  if (c.interrupted) return "interrupted";
  if (c.restored) return "restored";
  if (c.updated) return "done";
  if (c.skipped) return "skipped";
  return job.status === "failed" ? "failed" : "done";
}

export const verdictLook: Record<Verdict, { label: string; tone: Tone }> = {
  running: { label: "Running", tone: "idle" },
  done: { label: "Done", tone: "ok" },
  failed: { label: "Failed", tone: "bad" },
  restored: { label: "Rolled back", tone: "warn" },
  interrupted: { label: "Interrupted", tone: "warn" },
  skipped: { label: "Skipped", tone: "idle" },
};

/** One before → after line: "web: 111111111111 → 222222222222". */
export interface ItemChange {
  service?: string;
  from: string;
  to: string;
}

/** What an item changed, when the server recorded it; [] for older jobs. */
export function itemChanges(it: UpdateJobItem): ItemChange[] {
  if (it.services && it.services.length > 0) {
    return it.services
      .filter((s) => s.previousImage || s.newImage)
      .map((s) => ({ service: s.service, from: shortDigest(s.previousImage), to: shortDigest(s.newImage) }));
  }
  if (it.previousImage || it.newImage) return [{ from: shortDigest(it.previousImage), to: shortDigest(it.newImage) }];
  if (it.digest && !it.digest.includes(",")) return [{ from: "", to: shortDigest(it.digest) }];
  return [];
}

/** An item that needs a look: it failed, or BoxShip stopped while it ran. */
export const needsLook = (it: UpdateJobItem) => it.status === "failed" || it.status === "interrupted";
