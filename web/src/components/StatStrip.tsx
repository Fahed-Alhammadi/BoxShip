import type { ReactNode } from "react";

/** A figure with its unit smaller beside it ("118.4" + "MiB/s"), so that a long one fits a phone. */
export function Figure({ text }: { text: string }) {
  const at = text.lastIndexOf(" ");
  if (at < 0) return <>{text}</>;
  return (
    <>
      {text.slice(0, at)}
      <span className="text-sm font-medium"> {text.slice(at + 1)}</span>
    </>
  );
}

export interface Stat {
  label: string;
  /** The figure, already formatted; null = not measured. */
  value: ReactNode | null;
  /** Said under the label's right: "of 31 GiB", "peak 24 %". */
  detail?: ReactNode;
  tone?: "warn" | "bad";
  /** A picture under the figure (HourTrace, Sparkline). */
  chart?: ReactNode;
}

const figure = {
  shell: { warn: "text-shell-warn", bad: "text-shell-bad" },
  plain: { warn: "text-warn", bad: "text-bad" },
} as const;

/**
 * A few live figures side by side in one panel. `look="shell"` is the
 * navy instrument strip: once per page at most, at the top. `plain` is the
 * same on a normal surface.
 */
export function StatStrip({
  label,
  stats,
  look = "plain",
  stale = false,
  footer,
}: {
  /** Accessible name of the strip. */
  label: string;
  stats: readonly Stat[];
  look?: "shell" | "plain";
  /** Old values (the host is away): drawn quieter. */
  stale?: boolean;
  footer?: ReactNode;
}) {
  const shell = look === "shell";
  const muted = shell ? "text-shell-muted" : "text-muted";
  const line = shell ? "border-shell-line" : "border-line";
  const ground = shell ? "bg-shell" : "bg-surface";
  return (
    <section aria-label={label} className={`overflow-hidden rounded-lg border ${line} ${shell ? "text-shell-fg [--focus:var(--shell-accent)]" : ""}`}>
      {/* The gaps are the lines between the figures, whatever the number of columns. */}
      <dl className={`grid grid-cols-2 gap-px ${shell ? "bg-shell-line" : "bg-line"} ${stats.length > 2 ? "lg:grid-cols-4" : ""}`}>
        {stats.map((s) => (
          <div key={s.label} className={`flex min-w-0 flex-col ${ground}`}>
            <dt className={`flex items-baseline justify-between gap-2 px-4 pt-3 text-xs ${muted}`}>
              <span>{s.label}</span>
            </dt>
            <dd className="flex min-w-0 flex-1 flex-col">
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 px-4 pb-2">
                {s.value === null ? (
                  <span className={`py-1.5 text-sm ${muted}`}>Not measured</span>
                ) : (
                  <span className={`figures text-2xl font-semibold whitespace-nowrap sm:text-4xl ${stale ? muted : s.tone ? figure[look][s.tone] : ""}`}>{s.value}</span>
                )}
                {s.detail && <span className={`figures text-xs ${muted}`}>{s.detail}</span>}
              </div>
              {s.chart && <div className={`mt-auto ${shell ? "text-shell-accent" : "text-chart-1"} ${stale ? "opacity-50" : ""}`}>{s.chart}</div>}
            </dd>
          </div>
        ))}
      </dl>
      {footer && <div className={`flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-t px-4 py-1.5 text-xs ${line} ${ground} ${muted}`}>{footer}</div>}
    </section>
  );
}
