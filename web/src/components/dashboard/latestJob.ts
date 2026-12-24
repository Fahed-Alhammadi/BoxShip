import type { UpdateJob } from "../../api/types";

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
