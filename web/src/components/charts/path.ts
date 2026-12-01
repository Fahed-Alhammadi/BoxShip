// Pure geometry of the time series chart (unit tested). Coordinates are in
// the SVG's viewBox: x from 0 to width (time), y from 0 (top) to height.

export interface Frame {
  /** Time domain, unix seconds. */
  from: number;
  to: number;
  /** Value domain top (bottom is 0). */
  top: number;
  width: number;
  height: number;
}

const r2 = (n: number) => +n.toFixed(2);

export function xOf(t: number, f: Frame): number {
  const span = f.to - f.from;
  if (!(span > 0)) return 0;
  return r2(((t - f.from) / span) * f.width);
}

export function yOf(v: number, f: Frame): number {
  const top = f.top > 0 ? f.top : 1;
  const c = Math.min(Math.max(v, 0), top);
  return r2(f.height - (c / top) * f.height);
}

/**
 * Splits a series into runs of drawable points: a run ends at a null value
 * or where the next point is more than 1.5 steps later (a missing bucket),
 * so no line is drawn across a gap.
 */
export function runs(times: number[], values: (number | null)[], step: number): [number, number][][] {
  const out: [number, number][][] = [];
  let cur: [number, number][] = [];
  let lastT: number | null = null;
  const maxGap = step > 0 ? step * 1.5 : Infinity;
  for (let i = 0; i < times.length; i++) {
    const v = values[i];
    const t = times[i];
    if (v === null || v === undefined || !Number.isFinite(v)) {
      if (cur.length) out.push(cur);
      cur = [];
      lastT = null;
      continue;
    }
    if (lastT !== null && t - lastT > maxGap && cur.length) {
      out.push(cur);
      cur = [];
    }
    cur.push([t, v]);
    lastT = t;
  }
  if (cur.length) out.push(cur);
  return out;
}

/**
 * The line path of a series ("" when nothing is drawable). A run of one
 * point is drawn as a zero-length segment, which a round line cap shows as
 * a dot.
 */
export function linePath(times: number[], values: (number | null)[], step: number, f: Frame): string {
  return runs(times, values, step)
    .map((run) => {
      const pts = run.map(([t, v]) => `${xOf(t, f)},${yOf(v, f)}`);
      if (pts.length === 1) return `M${pts[0]} L${pts[0]}`;
      return "M" + pts.join(" L");
    })
    .join(" ");
}

/** The filled area under a series, closed to the baseline per run. */
export function areaPath(times: number[], values: (number | null)[], step: number, f: Frame): string {
  return runs(times, values, step)
    .filter((run) => run.length > 1)
    .map((run) => {
      const x0 = xOf(run[0][0], f);
      const x1 = xOf(run[run.length - 1][0], f);
      const pts = run.map(([t, v]) => `${xOf(t, f)},${yOf(v, f)}`);
      return `M${x0},${f.height} L${pts.join(" L")} L${x1},${f.height} Z`;
    })
    .join(" ");
}

/** Index of the point nearest to time t (-1 for no points). Times are ascending. */
export function nearestIndex(times: number[], t: number): number {
  if (times.length === 0) return -1;
  let lo = 0;
  let hi = times.length - 1;
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1;
    if (times[mid] <= t) lo = mid;
    else hi = mid;
  }
  return Math.abs(times[hi] - t) < Math.abs(t - times[lo]) ? hi : lo;
}

/** The largest finite value of the series (0 when none). */
export function maxOf(series: (number | null)[][]): number {
  let m = 0;
  for (const s of series) for (const v of s) if (v !== null && Number.isFinite(v) && v > m) m = v;
  return m;
}
