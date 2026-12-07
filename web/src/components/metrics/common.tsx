import { useContext, useId, useState } from "react";
import { Link } from "react-router";
import { availableRanges, DEFAULT_RETENTION_HOURS, isProcNote, PROC_COMPOSE_LINE, useMetricsSummary } from "../../api/metrics";
import { useServerSettings } from "../../api/settings";
import type { MetricsRange } from "../../api/types";
import { AuthContext } from "../../auth/context";
import { Button } from "../ui";

// Small pieces shared by the metrics views. No chart code here: the home
// page (main chunk) imports this file.

/** True for a signed-in admin; false outside an AuthProvider. */
export function useIsAdmin(): boolean {
  const ctx = useContext(AuthContext);
  return ctx?.state.status === "authenticated" && ctx.state.user.isAdmin;
}

/**
 * History retention in hours: from the metrics summary (sent to everyone),
 * else the admin-only server settings, else the default.
 */
export function useRetentionHours(): number {
  const isAdmin = useIsAdmin();
  const summary = useMetricsSummary();
  const q = useServerSettings(isAdmin && !summary.data?.retentionHours);
  return summary.data?.retentionHours || (isAdmin && q.data?.values.metricsRetentionHours) || DEFAULT_RETENTION_HOURS;
}

/** Segmented range picker (1 h · 6 h · 24 h …), hiding ranges longer than the retention. */
export function RangePicker({ value, onChange, retentionHours }: { value: MetricsRange; onChange: (r: MetricsRange) => void; retentionHours: number }) {
  const ranges = availableRanges(retentionHours);
  return (
    <div role="radiogroup" aria-label="Time range" className="inline-flex h-10 items-center gap-0.5 rounded-md bg-idle-bg p-0.5 lg:h-8">
      {ranges.map((r) => {
        const on = r.value === value;
        return (
          <button
            key={r.value}
            type="button"
            role="radio"
            aria-checked={on}
            onClick={() => onChange(r.value)}
            className={`h-9 cursor-pointer rounded-[5px] px-3 lg:h-7 lg:px-2.5 text-sm font-medium tabular-nums transition-colors ${on ? "bg-surface text-fg shadow-xs" : "text-muted hover:text-fg"}`}
          >
            {r.label}
          </button>
        );
      })}
    </div>
  );
}

/** A range that is still offered after the retention shrank (falls back to the longest offered). */
export function clampRange(r: MetricsRange, retentionHours: number): MetricsRange {
  const ranges = availableRanges(retentionHours);
  return ranges.some((x) => x.value === r) ? r : ranges[ranges.length - 1].value;
}

/** "History is off" with the way to turn it on (admins) or who can (users). */
export function HistoryOffNote({ compact }: { compact?: boolean }) {
  const isAdmin = useIsAdmin();
  return (
    <p className={`rounded-md border border-line bg-surface-2 px-3 py-2 text-muted ${compact ? "text-xs" : "text-sm"}`}>
      <span className="font-medium">History is off.</span>{" "}
      {isAdmin ? (
        <>
          Live values still work.{" "}
          <Link to="/settings/server" className="font-medium text-accent underline">
            Turn it on in Settings → Server
          </Link>
        </>
      ) : (
        "Live values still work; an admin can turn history on."
      )}
    </p>
  );
}

function CopyLine({ text }: { text: string }) {
  const [state, setState] = useState<"" | "copied" | "failed">("");
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      setState("failed");
    }
  }
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-2">
      <code className="rounded border border-line bg-surface px-2 py-0.5 font-mono text-code text-fg">{text}</code>
      <Button onClick={() => void copy()}>{state === "copied" ? "Copied" : "Copy"}</Button>
      {state === "failed" && <span className="text-xs text-bad">Copy failed: select the line instead.</span>}
    </div>
  );
}

/**
 * The server's notes about missing values. A note that asks for the /proc
 * mount shows the compose line with a copy button to admins; other users
 * get a short explanation instead (they cannot change the compose file).
 */
export function MetricsNotes({ notes }: { notes: string[] }) {
  const isAdmin = useIsAdmin();
  const id = useId();
  const shown = [...new Set(notes.filter(Boolean))];
  if (shown.length === 0) return null;
  return (
    <section aria-labelledby={id} className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
      <h3 id={id} className="sr-only">
        Notes
      </h3>
      <ul className="space-y-2">
        {shown.map((n) =>
          isProcNote(n) ? (
            <li key={n}>
              {isAdmin ? (
                <>
                  {n}
                  <p className="mt-1 text-xs">
                    Add this line under <code className="font-mono">volumes:</code> of the BoxShip service (server or agent) and recreate it:
                  </p>
                  <CopyLine text={PROC_COMPOSE_LINE} />
                </>
              ) : (
                "Some host values (such as network traffic) are not measured on this host. An admin can turn them on."
              )}
            </li>
          ) : (
            <li key={n}>{n}</li>
          ),
        )}
      </ul>
    </section>
  );
}

/** A one-line /proc hint for places inside a link (no buttons): admins only. */
export function ProcHintInline({ notes }: { notes: string[] | null | undefined }) {
  const isAdmin = useIsAdmin();
  if (!isAdmin || !(notes ?? []).some(isProcNote)) return null;
  return (
    <p className="text-xs text-warn">
      Network traffic needs <code className="font-mono">{PROC_COMPOSE_LINE}</code> in the compose file.
    </p>
  );
}
