// Shared pieces of the update UI: chips, job labels and the "start a job,
// then show its dialog" state. Tokens only (light and dark come from them).
import { formatDate } from "../../format";
import { type ComponentType, type ReactNode } from "react";
import { Check, CircleAlert, CircleSlash, Minus, Undo2, type LucideProps } from "lucide-react";
import { ApiError } from "../../api/client";
import { displayRef, shortDigest } from "../../api/updates";
import type { StackRollback, UpdateJob, UpdateJobItem, UpdateJobKind, UpdateStatus } from "../../api/types";
import { Pill, type Tone } from "../ui";

/** The pill of an update that waits: cyan on every page. */
export function AccentPill({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <Pill tone="cyan" className={className}>
      <span aria-hidden="true">↑</span>
      {children}
    </Pill>
  );
}

/** How a check status looks: label, Badge tone (undefined = the update's cyan) and a glyph. */
export const statusLook: Record<UpdateStatus, { label: string; tone?: Tone; glyph: string }> = {
  available: { label: "Update", glyph: "↑" },
  pulled: { label: "Update", glyph: "↑" },
  error: { label: "Error", tone: "warn", glyph: "!" },
  "not-checkable": { label: "Not checked", tone: "idle", glyph: "–" },
  ignored: { label: "Ignored", tone: "idle", glyph: "⊘" },
  current: { label: "Up to date", tone: "ok", glyph: "✓" },
};

/** A status chip of a check (the host Updates table and the list badges). */
export function StatusChip({ status, label }: { status: UpdateStatus; label?: string }) {
  const look = statusLook[status];
  return (
    <Pill tone={look.tone === "stopped" ? "bad" : (look.tone ?? "cyan")}>
      <span aria-hidden="true">{look.glyph}</span>
      {label ?? look.label}
    </Pill>
  );
}

/** Title of a job's dialog and of its row in a job list. */
/** The first log line of a job that automatic updates started (the server writes it). */
export const AUTO_JOB_INTRO = "Automatic update";

export function jobTitle(j: Pick<UpdateJob, "kind" | "target"> & Partial<Pick<UpdateJob, "steps" | "items">>): string {
  if (j.kind === "host-all" && j.steps?.[0]?.text.startsWith(AUTO_JOB_INTRO)) return "Automatic update";
  // "Update all" with one workload ticked is an update of that one.
  if (j.kind === "host-all" && j.items?.length === 1) return `Update ${j.items[0].kind === "stack" ? "stack " : ""}${j.items[0].target}`;
  const titles: Record<UpdateJobKind, string> = {
    container: `Update ${j.target}`,
    stack: `Update stack ${j.target}`,
    "host-all": "Update all",
    "rollback-container": `Roll back ${j.target}`,
    "rollback-stack": `Roll back stack ${j.target}`,
    server: "Update BoxShip",
    agent: `Update agent ${j.target}`.trim(),
    "agents-all": "Update all agents",
    "edit-container": `Edit ${j.target}`,
  };
  return titles[j.kind] ?? j.target;
}

type Look = { label: string; tone: Tone; icon?: ComponentType<LucideProps> };

export const jobStatusLook: Record<UpdateJobItem["status"], Look> = {
  running: { label: "Running", tone: "idle" },
  "handed-over": { label: "Finishing", tone: "idle" },
  done: { label: "Done", tone: "ok", icon: Check },
  failed: { label: "Failed", tone: "bad", icon: CircleAlert },
  "rolled-back": { label: "Rolled back", tone: "warn", icon: Undo2 },
  interrupted: { label: "Interrupted", tone: "warn", icon: CircleSlash },
  pending: { label: "Waiting", tone: "idle" },
  skipped: { label: "Skipped", tone: "idle", icon: Minus },
};

/** Label, tone and symbol of a job or item status (unknown ones show as they are). */
export function jobLook(status: string): Look {
  return (jobStatusLook as Record<string, Look>)[status] ?? { label: status, tone: "idle" };
}

/** The message of a failed request; 409 explains that another update runs. */
export function actionError(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 409 && !err.message) return "Another update is running on this host.";
    if (err.status === 503) return `${err.message || "Updates are not available"}. Try again in a moment.`;
    return err.message;
  }
  return err instanceof Error ? err.message : String(err);
}

/** "Kept until …" rollback detail. */
export function KeptUntil({ expires }: { expires: string }) {
  const until = formatDate(expires);
  if (until === "—") return null;
  return <>The previous image is kept until {until}.</>;
}

/** The body of the Roll back dialog of a stack: exactly which services go back, and to what. */
export function StackRollbackText({ rollback }: { rollback: StackRollback }) {
  const one = rollback.services.length === 1;
  return (
    <>
      <p>
        The last update of this stack ({formatDate(rollback.at)}) is undone.{" "}
        {one ? "This service goes" : "These services go"} back to the previous image, and the stack is deployed again:
      </p>
      <ul className="list-disc pl-5" aria-label="Services that go back">
        {rollback.services.map((s) => (
          <li key={s.service}>
            <span className="font-medium text-fg">{s.service}</span>{" "}
            <span className="font-mono text-code">
              {displayRef(s.imageRef)}: {shortDigest(s.fromImageId)} → {shortDigest(s.toImageId)}
            </span>
          </li>
        ))}
      </ul>
      <p>Every other service stays as it is. Data in volumes is not rolled back.</p>
    </>
  );
}
