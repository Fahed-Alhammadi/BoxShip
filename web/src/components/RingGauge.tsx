import type { ReactNode } from "react";

const SIZE = 60;
const STROKE = 6;
const R = (SIZE - STROKE) / 2;
const ROUND = 2 * Math.PI * R;

export type RingColor = "cpu" | "mem" | "disk" | "net" | "gpu";
const stroke: Record<RingColor, string> = { cpu: "stroke-cpu", mem: "stroke-mem", disk: "stroke-disk", net: "stroke-net", gpu: "stroke-gpu" };

/** A share of a whole as a ring, with the figure in it. The ring turns amber and red with `tone`; it is a picture of the figure, no more. */
export function RingGauge({ percent, color, tone, stale = false, children }: { percent: number | null; color: RingColor; tone?: "warn" | "bad"; stale?: boolean; children: ReactNode }) {
  const p = percent === null || !Number.isFinite(percent) ? 0 : Math.max(0, Math.min(100, percent));
  const line = stale ? "stroke-idle" : tone === "bad" ? "stroke-dot-bad" : tone === "warn" ? "stroke-dot-warn" : stroke[color];
  return (
    <span className="relative inline-flex size-15 shrink-0 items-center justify-center">
      <svg aria-hidden="true" viewBox={`0 0 ${SIZE} ${SIZE}`} className="absolute inset-0 -rotate-90">
        <circle cx={SIZE / 2} cy={SIZE / 2} r={R} fill="none" strokeWidth={STROKE} className="stroke-idle-bg" />
        {p > 0 && (
          <circle
            cx={SIZE / 2}
            cy={SIZE / 2}
            r={R}
            fill="none"
            strokeWidth={STROKE}
            strokeLinecap="round"
            strokeDasharray={ROUND}
            strokeDashoffset={ROUND * (1 - p / 100)}
            className={`transition-[stroke-dashoffset] duration-500 ${line}`}
          />
        )}
      </svg>
      <span className={`figures relative text-xs font-bold ${stale ? "text-muted" : ""}`}>{children}</span>
    </span>
  );
}
