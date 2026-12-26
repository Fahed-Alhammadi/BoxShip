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

const figure = { warn: "text-warn", bad: "text-bad" } as const;

/** A few live figures side by side in one panel. With `inside` it is a part of a panel: a line above it, no frame of its own. */
export function StatStrip({
  label,
  stats,
  inside = false,
  stale = false,
  footer,
}: {
  /** Accessible name of the strip. */
  label: string;
  stats: readonly Stat[];
  inside?: boolean;
  /** Old values (the host is away): drawn quieter. */
  stale?: boolean;
  footer?: ReactNode;
}) {
  return (
    <section aria-label={label} className={`overflow-hidden border-line ${inside ? "rounded-b-lg border-t" : "rounded-lg border"}`}>
      {/* The gaps are the lines between the figures, whatever the number of columns. */}
      <dl className={`grid grid-cols-2 gap-px bg-line ${stats.length > 2 ? "lg:grid-cols-4" : ""}`}>
        {stats.map((s) => (
          <div key={s.label} className="flex min-w-0 flex-col bg-surface">
            <dt className="flex items-baseline justify-between gap-2 px-4 pt-3 text-xs text-muted">
              <span>{s.label}</span>
            </dt>
            <dd className="flex min-w-0 flex-1 flex-col">
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 px-4 pb-2">
                {s.value === null ? (
                  <span className="py-1.5 text-sm text-muted">Not measured</span>
                ) : (
                  <span className={`figures text-2xl font-semibold whitespace-nowrap sm:text-4xl ${stale ? "text-muted" : s.tone ? figure[s.tone] : ""}`}>{s.value}</span>
                )}
                {s.detail && <span className="figures text-xs text-muted">{s.detail}</span>}
              </div>
              {s.chart && <div className={`mt-auto text-chart-1 ${stale ? "opacity-50" : ""}`}>{s.chart}</div>}
            </dd>
          </div>
        ))}
      </dl>
      {footer && <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-t border-line bg-surface px-4 py-1.5 text-xs text-muted">{footer}</div>}
    </section>
  );
}
