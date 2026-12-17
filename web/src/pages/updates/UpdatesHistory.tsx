import type { UpdateJob } from "../../api/types";
import { Badge, Button, panelClass, When } from "../../components/ui";
import { itemChanges, jobVerdict, needsLook, outcomeText, verdictLook } from "../../components/updates/jobOutcome";
import { ChangeLine } from "../../components/updates/UpdateJobDialog";
import { AUTO_JOB_INTRO, jobLook, jobTitle } from "../../components/updates/shared";

/** Who started a job: "Automatic", "you", a user's name, or "another user". */
export function jobStarter(j: UpdateJob, me: number | undefined, names: Map<number, string>): string {
  if (j.steps[0]?.text.startsWith(AUTO_JOB_INTRO)) return "Automatic";
  if (j.startedBy === 0) return "Unknown user";
  if (me !== undefined && j.startedBy === me) return "By you";
  const name = names.get(j.startedBy);
  return name ? `By ${name}` : "By another user";
}

/**
 * The History tab: the host's update jobs, newest first, with who started
 * each, its outcome counts and what every item changed. A failed or
 * interrupted item links straight to the job's details.
 */
export function UpdatesHistory({
  jobs,
  me,
  names,
  onOpen,
}: {
  jobs: UpdateJob[];
  me?: number;
  names: Map<number, string>;
  onOpen: (jobId: string) => void;
}) {
  if (jobs.length === 0) return <p className={`${panelClass} px-5 py-10 text-center text-sm text-muted`}>No updates on this host yet.</p>;
  return (
    <ol aria-label="Update history" className={`${panelClass} divide-y divide-line`}>
      {jobs.map((j) => {
        const look = verdictLook[jobVerdict(j)];
        const title = jobTitle(j);
        const items = j.items ?? [];
        return (
          <li key={j.id} className="px-5 py-3.5 text-sm">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="min-w-0">
                <p className="font-medium text-fg">{title}</p>
                <p className="mt-0.5 text-xs text-muted">
                  <When iso={j.startedAt} /> · {jobStarter(j, me, names)}
                  {jobVerdict(j) !== "running" && ` · ${outcomeText(j)}`}
                </p>
                {j.error && <p className="mt-0.5 text-xs text-bad">{j.error}</p>}
              </div>
              <div className="flex items-center gap-2">
                <Badge tone={look.tone}>{look.label}</Badge>
                <Button variant="ghost" aria-label={`Details of ${title}`} onClick={() => onOpen(j.id)}>
                  Details
                </Button>
              </div>
            </div>
            {items.length > 0 && (
              <ul aria-label={`Items of ${title}`} className="mt-2 space-y-1 border-l border-line pl-3">
                {items.map((it, i) => {
                  const l = jobLook(it.status);
                  const changes = itemChanges(it);
                  return (
                    <li key={`${it.kind}:${it.target}:${i}`} className="text-xs">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                        <span className="font-medium text-fg">{it.target}</span>
                        <Badge chip tone={l.tone} icon={l.icon}>{it.status === "rolled-back" ? "Restored" : l.label}</Badge>
                        {needsLook(it) && (
                          <button
                            type="button"
                            onClick={() => onOpen(j.id)}
                            aria-label={`See what happened to ${it.target}`}
                            className="cursor-pointer font-medium text-accent hover:underline"
                          >
                            See what happened
                          </button>
                        )}
                      </div>
                      {it.error && <p className="text-bad">{it.error}</p>}
                      {changes.map((c, k) => (
                        <p key={k}>
                          <ChangeLine change={c} />
                        </p>
                      ))}
                    </li>
                  );
                })}
              </ul>
            )}
          </li>
        );
      })}
    </ol>
  );
}
