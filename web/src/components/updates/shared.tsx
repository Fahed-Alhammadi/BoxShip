// Shared pieces of the update UI: chips, job labels and the "start a job,
// then show its dialog" state. Tokens only (light and dark come from them).
import { formatDate } from "../../format";
import { useState, type ComponentType, type ReactNode } from "react";
import { Check, CircleAlert, CircleSlash, Minus, Undo2, type LucideProps } from "lucide-react";
import { ApiError } from "../../api/client";
import type { UpdateJob, UpdateJobItem, UpdateJobKind, UpdateStatus } from "../../api/types";
import type { Tone } from "../ui";

/** Accent pill for "update available" (Badge has no accent tone). */
export function AccentPill({ children, className = "" }: { children: ReactNode; className?: string }) {
  return (
    <span
      className={`inline-flex items-center gap-1 rounded-md bg-accent/12 px-1.5 py-0.5 text-xs leading-4 font-medium whitespace-nowrap text-accent ${className}`}
    >
      <span aria-hidden="true" className="text-xs leading-none">
        ↑
      </span>
      {children}
    </span>
  );
}

/** How a check status looks: label, Badge tone (undefined = accent) and a glyph. */
export const statusLook: Record<UpdateStatus, { label: string; tone?: Tone; glyph: string }> = {
  available: { label: "Update", glyph: "↑" },
  pulled: { label: "Update", glyph: "↑" },
  error: { label: "Error", tone: "warn", glyph: "!" },
  "not-checkable": { label: "Not checked", tone: "idle", glyph: "–" },
  ignored: { label: "Ignored", tone: "idle", glyph: "⊘" },
  current: { label: "Up to date", tone: "ok", glyph: "✓" },
};

const chipTone: Record<Tone | "accent" | "muted", string> = {
  accent: "border border-transparent bg-accent/12 text-accent",
  ok: "border border-line text-fg [&>span:first-child]:text-ok",
  warn: "border border-transparent bg-warn-bg text-warn",
  bad: "border border-transparent bg-bad-bg text-bad",
  idle: "border border-line text-muted",
  muted: "border border-line text-muted",
};

/** A status chip of a check (the host Updates table and the list badges). */
export function StatusChip({ status, label }: { status: UpdateStatus; label?: string }) {
  const look = statusLook[status];
  const tone = status === "available" || status === "pulled" ? "accent" : status === "ignored" ? "muted" : look.tone!;
  return (
    <span
      className={`inline-flex items-center gap-1 rounded-full px-2 text-xs leading-5 font-medium whitespace-nowrap ${chipTone[tone]}`}
    >
      <span aria-hidden="true" className="text-xs leading-none">
        {look.glyph}
      </span>
      {label ?? look.label}
    </span>
  );
}

/** Title of a job's dialog and of its row in a job list. */
/** The first log line of a job that automatic updates started (the server writes it). */
export const AUTO_JOB_INTRO = "Automatic update";

export function jobTitle(j: Pick<UpdateJob, "kind" | "target"> & Partial<Pick<UpdateJob, "steps">>): string {
  if (j.kind === "host-all" && j.steps?.[0]?.text.startsWith(AUTO_JOB_INTRO)) return "Automatic update";
  const titles: Record<UpdateJobKind, string> = {
    container: `Update ${j.target}`,
    stack: `Update stack ${j.target}`,
    "host-all": "Update all",
    "rollback-container": `Roll back ${j.target}`,
    "rollback-stack": `Roll back stack ${j.target}`,
    server: "Update BoxShip",
    agent: `Update agent ${j.target}`.trim(),
    "agents-all": "Update all agents",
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

/** The job whose dialog is open, plus a starter that opens it on 202. */
export function useJobDialog() {
  const [jobId, setJobId] = useState<string | null>(null);
  return { jobId, open: setJobId, close: () => setJobId(null) };
}

/** "Kept until …" rollback detail. */
export function KeptUntil({ expires }: { expires: string }) {
  const until = formatDate(expires);
  if (until === "—") return null;
  return <>The previous image is kept until {until}.</>;
}
