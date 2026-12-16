import { useState } from "react";
import type { UpdateJob } from "../../api/types";
import { useHostUpdateJobs } from "../../api/updates";
import { formatExact } from "../../format";
import { jobLook, jobTitle } from "../updates/shared";
import { UpdateJobDialog } from "../updates/UpdateJobDialog";
import { Badge, Button, ButtonLink } from "../ui";
import { DashCard } from "./KpiCard";

/** Job kinds that change this host's workloads (BoxShip's own updates live under Maintenance). */
const WORKLOAD_KINDS = new Set(["container", "stack", "host-all", "rollback-container", "rollback-stack"]);

/** The host's newest job that updated or rolled back a workload, if any. */
export function latestWorkloadJob(jobs: UpdateJob[] | undefined): UpdateJob | undefined {
  return (Array.isArray(jobs) ? jobs : []).filter((j) => WORKLOAD_KINDS.has(j.kind)).sort((a, b) => b.startedAt.localeCompare(a.startedAt))[0];
}

/** The workloads a job touched, by name: its items for an update-all job, else its target. */
export function jobWorkloads(j: UpdateJob): string[] {
  if (j.kind === "host-all") return (j.items ?? []).map((i) => i.target).filter(Boolean);
  return j.target ? [j.target] : [];
}

/** "14:32" for a time today, else the short date and time. */
function when(iso: string, now = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  if (d.toDateString() === now.toDateString()) return d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  return d.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

/**
 * Host overview: the newest workload update on this host, what it touched,
 * how it ended, and its log one click away (the job dialog).
 */
export function LatestUpdateCard({ hostId }: { hostId: string }) {
  const jobs = useHostUpdateJobs(hostId);
  const [open, setOpen] = useState<string | null>(null);
  const updates = `/hosts/${encodeURIComponent(hostId)}/updates`;
  const job = latestWorkloadJob(jobs.data);

  let body;
  if (jobs.isPending) body = <p className="text-sm text-muted">Reading update jobs…</p>;
  else if (jobs.error) body = <p className="text-sm text-muted">Update jobs are not available: {jobs.error.message}</p>;
  else if (!job)
    body = (
      <div className="space-y-3">
        <p className="text-sm text-muted">No workload on this host has been updated by BoxShip yet.</p>
        <ButtonLink to={updates} variant="soft" className="h-10 px-3 lg:h-9">
          Updates
        </ButtonLink>
      </div>
    );
  else {
    const look = jobLook(job.status);
    const names = jobWorkloads(job);
    const title = names.length > 0 ? names.join(" + ") : jobTitle(job);
    const at = when(job.endedAt || job.startedAt);
    const count = job.kind === "host-all" ? names.length : 1;
    body = (
      <div className="space-y-3">
        <Badge tone={look.tone} chip>
          {look.label}
        </Badge>
        <div className="min-w-0">
          <p className="font-wide text-2xl font-bold [overflow-wrap:anywhere]">{title}</p>
          <p className="figures mt-0.5 text-sm text-muted">
            {at && <time dateTime={job.endedAt || job.startedAt} title={formatExact(job.endedAt || job.startedAt)}>{at}</time>}
            {at && " · "}
            {count} {count === 1 ? "workload" : "workloads"}
            {job.kind.startsWith("rollback") && " · rollback"}
          </p>
          {job.error && <p className="mt-1 text-sm text-bad [overflow-wrap:anywhere]">{job.error}</p>}
        </div>
        <div className="flex flex-wrap items-center gap-2 pt-1">
          <Button onClick={() => setOpen(job.id)}>View job</Button>
          <ButtonLink to={updates} variant="soft" className="h-10 px-3 lg:h-9">
            Updates
          </ButtonLink>
        </div>
      </div>
    );
  }

  return (
    <DashCard id="dash-latest-update" title="Latest workload update">
      {body}
      {open && <UpdateJobDialog jobId={open} onClose={() => setOpen(null)} />}
    </DashCard>
  );
}
