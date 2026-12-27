import type { Tone } from "../ui";
import { formatPercent } from "./scale";

type MeterTone = Exclude<Tone, "idle" | "stopped">;

/** Threshold colour of a percentage: ok below 70 %, warn below 90 %, bad from 90 %. */
export function meterTone(pct: number): MeterTone {
  if (pct >= 90) return "bad";
  if (pct >= 70) return "warn";
  return "ok";
}

const fill: Record<MeterTone, string> = { ok: "bg-cpu meter-fill", warn: "bg-dot-warn", bad: "bg-dot-bad" };

interface Props {
  label: string;
  /** 0-100; null = not measured. */
  value: number | null;
  /** Text right of the label, e.g. "3.1 GiB of 8 GiB"; default the percentage. */
  detail?: string;
  /** Greyed (e.g. the last values of an offline host). */
  stale?: boolean;
  compact?: boolean;
}

/** A labelled usage bar (role="meter"), coloured by threshold. */
export function Meter({ label, value, detail, stale, compact }: Props) {
  const v = value === null || !Number.isFinite(value) ? null : Math.min(100, Math.max(0, value));
  const tone = v === null ? null : meterTone(v);
  const pctText = formatPercent(v);
  return (
    <div className="min-w-0">
      <div className={`flex items-baseline justify-between gap-2 ${compact ? "text-xs" : "text-sm"}`}>
        <span className="text-muted">{label}</span>
        <span className="truncate font-medium tabular-nums">{detail ?? pctText}</span>
      </div>
      <div
        role="meter"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={v ?? undefined}
        aria-valuetext={v === null ? "not measured" : detail ? `${pctText}, ${detail}` : pctText}
        className={`mt-1 overflow-hidden rounded-full bg-idle-bg ${compact ? "h-1.5" : "h-2"}`}
      >
        {tone && v !== null && (
          <div
            data-tone={stale ? "stale" : tone}
            className={`h-full rounded-full ${stale ? "bg-idle" : fill[tone]}`}
            style={{ width: `${Math.max(v, 1.5)}%` }}
          />
        )}
      </div>
    </div>
  );
}
