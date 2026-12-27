import type { ReactNode } from "react";
import { RingGauge, type RingColor } from "./RingGauge";
import { panelClass } from "./ui";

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
  /** Said under the label: "of 31 GiB", "peak 24 %". */
  detail?: ReactNode;
  tone?: "warn" | "bad";
  /** With a share of a whole the figure stands in a ring. */
  percent?: number | null;
  color?: RingColor;
  /** A picture under the figure (HourTrace, Sparkline). */
  chart?: ReactNode;
}

const figure = { warn: "text-warn", bad: "text-bad" } as const;
const text: Record<RingColor, string> = { cpu: "text-cpu", mem: "text-mem", disk: "text-disk", net: "text-net", gpu: "text-gpu" };

/** A few live figures side by side, each on a card of its own. A share of a whole is drawn as a ring. */
export function StatStrip({
  label,
  stats,
  stale = false,
  footer,
}: {
  /** Accessible name of the strip. */
  label: string;
  stats: readonly Stat[];
  /** Old values (the host is away): drawn quieter. */
  stale?: boolean;
  footer?: ReactNode;
}) {
  // By the room it has, not by the window: it also stands in the sheet.
  const columns = stats.length > 2 ? "@4xl:grid-cols-4" : "";
  return (
    <section aria-label={label} className="@container space-y-2">
      <div className={`grid grid-cols-1 gap-3 @min-[20rem]:grid-cols-2 sm:gap-4 ${columns}`}>
        {stats.map((s) => {
          const ring = s.percent !== undefined && s.value !== null;
          const color = s.color ?? "cpu";
          return (
            <div key={s.label} className={`flex min-w-0 flex-col overflow-hidden ${panelClass}`}>
              <dl className={`flex min-w-0 flex-1 gap-x-3 p-3.5 sm:p-4 ${ring ? "items-center @max-lg:flex-col @max-lg:items-start @max-lg:gap-y-2" : "flex-col"}`}>
                {ring ? (
                  <>
                    <dt className="order-2 min-w-0">
                      <span className="block text-sm font-semibold">{s.label}</span>
                      {s.detail && <span className="figures block text-xs text-muted [overflow-wrap:anywhere]">{s.detail}</span>}
                    </dt>
                    <dd className="order-1">
                      <RingGauge percent={s.percent ?? null} color={color} tone={s.tone} stale={stale}>
                        {s.value}
                      </RingGauge>
                    </dd>
                  </>
                ) : (
                  <>
                    <dt className="text-sm font-semibold">{s.label}</dt>
                    <dd className="flex min-w-0 flex-col">
                      {s.value === null ? (
                        <span className="py-1 text-sm text-muted">Not measured</span>
                      ) : (
                        <span className={`figures text-2xl font-bold whitespace-nowrap ${stale ? "text-muted" : s.tone ? figure[s.tone] : ""}`}>{s.value}</span>
                      )}
                      {s.detail && <span className="figures text-xs text-muted">{s.detail}</span>}
                    </dd>
                  </>
                )}
              </dl>
              {s.chart && <div className={`px-1 pb-1 ${text[color]} ${stale ? "opacity-50" : ""}`}>{s.chart}</div>}
            </div>
          );
        })}
      </div>
      {footer && <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-1 text-xs text-muted">{footer}</div>}
    </section>
  );
}
