// Scales and number formats shared by the charts and the meters. Small and
// dependency free: the home page (main chunk) uses the formatters, the lazy
// chart module uses the rest.

import { formatBytes } from "../../format";

/** What a value measures: decides the tick steps and the labels. */
export type Unit = "percent" | "bytes" | "rate" | "number";

/** A percentage with one decimal below 10 ("4.2 %", "57 %"). */
export function formatPercent(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return "—";
  return `${v < 10 && v > 0 ? v.toFixed(1) : Math.round(v)} %`;
}

/** Bytes per second ("1.5 MiB/s"). */
export function formatRate(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return "—";
  return `${formatBytes(v)}/s`;
}

/** A plain number with up to two decimals ("0.42", "12"). */
export function formatNumber(v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return "—";
  return v >= 100 ? String(Math.round(v)) : String(+v.toFixed(2));
}

/** Formats a value of the given unit. */
export function formatValue(unit: Unit, v: number | null | undefined): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return "—";
  switch (unit) {
    case "percent":
      return formatPercent(v);
    case "bytes":
      return formatBytes(v);
    case "rate":
      return formatRate(v);
    default:
      return formatNumber(v);
  }
}

/** used / total as a percentage (null when unknown or total is 0). */
export function percentOf(used: number | null | undefined, total: number | null | undefined): number | null {
  if (used === null || used === undefined || !total || total <= 0 || !Number.isFinite(used)) return null;
  return Math.min(100, Math.max(0, (used / total) * 100));
}

/** A "nice" step (1, 2, 2.5, 5 × 10^n) at least `raw`. */
export function niceStep(raw: number): number {
  if (!(raw > 0) || !Number.isFinite(raw)) return 1;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const n = raw / mag;
  const f = n <= 1 ? 1 : n <= 2 ? 2 : n <= 2.5 ? 2.5 : n <= 5 ? 5 : 10;
  return +(f * mag).toPrecision(12);
}

/**
 * Y-axis ticks from 0 to a nice top at or above `max`, about `count`
 * intervals. Byte units step in whole KiB/MiB/GiB (1, 2, 5 × 1024^n), the
 * rest in 1, 2, 2.5, 5 × 10^n. A fixed top (e.g. 100 %) gives even quarters.
 * The result always has at least two ticks (0 and the top).
 */
export function niceTicks(max: number, unit: Unit, count = 4, fixedTop?: number): number[] {
  if (fixedTop !== undefined && fixedTop > 0) {
    return Array.from({ length: count + 1 }, (_, i) => +((fixedTop * i) / count).toPrecision(12));
  }
  const top = Number.isFinite(max) && max > 0 ? max : 0;
  let step: number;
  if (top === 0) {
    step = unit === "percent" ? 25 : 1;
  } else if (unit === "bytes" || unit === "rate") {
    const base = top < 1024 ? 1 : 1024 ** Math.floor(Math.log(top) / Math.log(1024));
    step = niceStep(top / base / count) * base;
  } else {
    step = niceStep(top / count);
  }
  const n = Math.max(1, Math.ceil(top / step - 1e-9));
  return Array.from({ length: n + 1 }, (_, i) => +(step * i).toPrecision(12));
}

/** Candidate spacings of time ticks, in seconds. */
const TIME_STEPS = [60, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400, 172800];

/**
 * Time ticks (unix seconds) inside [from, to], at most `max` of them, on
 * round local times (whole 5 minutes, hours, days).
 */
export function timeTicks(from: number, to: number, max = 6, tzOffsetSec = new Date(to * 1000).getTimezoneOffset() * -60): number[] {
  const span = to - from;
  if (!(span > 0)) return [];
  const step = TIME_STEPS.find((s) => span / s <= max) ?? TIME_STEPS[TIME_STEPS.length - 1];
  const local = from + tzOffsetSec;
  let t = Math.ceil(local / step) * step - tzOffsetSec;
  const out: number[] = [];
  for (; t <= to && out.length < 100; t += step) out.push(t);
  return out;
}

/** A tick or tooltip time in the user's locale: time of day within two days, else weekday and time. */
export function formatTime(t: number, spanSeconds: number): string {
  const d = new Date(t * 1000);
  if (spanSeconds <= 48 * 3600) return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  return d.toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" });
}

/** Date and time for tooltips and tables. */
export function formatDateTime(t: number): string {
  return new Date(t * 1000).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

/** A digit or letter of a 12 px label, on the wide side, and the least room between two labels. */
const CHAR_PX = 7.2;
const LABEL_GAP = 8;

/**
 * Time labels under a chart that is `width` px wide: each centred on its time
 * (`at`, 0 to 1) but kept inside, and one that would touch the one before it
 * is left out.
 */
export function placeLabels(labels: readonly { at: number; text: string }[], width: number): { text: string; left: number }[] {
  const out: { text: string; left: number }[] = [];
  let end = -Infinity;
  for (const { at, text } of labels) {
    const w = text.length * CHAR_PX;
    const left = Math.max(0, Math.min(width - w, at * width - w / 2));
    if (left < end + LABEL_GAP) continue;
    out.push({ text, left });
    end = left + w;
  }
  return out;
}
