import { useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { areaPath, linePath, maxOf, nearestIndex, xOf, yOf, type Frame } from "./path";
import { formatDateTime, formatTime, formatValue, niceTicks, placeLabels, timeTicks, type Unit } from "./scale";

// Inline-SVG time series chart (no chart library). Loaded lazily with the
// dashboard pages (LazyTimeSeriesChart); the home page never imports it.

export interface Series {
  key: string;
  label: string;
  /** One value per entry of `times`; null = not measured (a gap). */
  values: (number | null)[];
}

export interface TimeSeriesChartProps {
  /** Visible title and accessible name, e.g. "CPU". */
  title: string;
  /** Ascending unix seconds. */
  times: number[];
  /** One to three series sharing one y axis. */
  series: Series[];
  /** Seconds per point: a longer distance between two points is a gap. */
  step: number;
  /** Time domain, unix seconds. */
  from: number;
  to: number;
  unit: Unit;
  /** Fixed top of the y axis (e.g. 100 for a percentage of a whole). */
  top?: number;
  /** Small text next to the title, e.g. "of 8 GiB". */
  detail?: string;
  /** Plot height in px. */
  height?: number;
  /** Drawn inside another card: no frame of its own. */
  bare?: boolean;
  /** Colour of the first series: what it measures, as in the rings. */
  color?: ChartColor;
}

export type ChartColor = "cpu" | "mem" | "disk" | "net" | "gpu" | "warm";
const first: Record<ChartColor, string> = { cpu: "text-cpu", mem: "text-mem", disk: "text-disk", net: "text-net", gpu: "text-gpu", warm: "text-dot-warn" };

/**
 * Series colours: the accent, then two hues checked for colour-blind
 * separation against it in both themes. The second and third series are
 * also dashed/dotted, so colour is never the only difference.
 */
export const SERIES_STYLES = [
  { className: "text-chart-1", dash: undefined },
  { className: "text-chart-2", dash: "6 4" },
  { className: "text-muted", dash: "2 3" },
] as const;

const VIEW_W = 1000;
const TABLE_ROWS = 12;

function stats(values: (number | null)[]) {
  const nums = values.filter((v): v is number => v !== null && Number.isFinite(v));
  if (nums.length === 0) return null;
  let last: number | null = null;
  for (let i = values.length - 1; i >= 0; i--) {
    const v = values[i];
    if (v !== null && Number.isFinite(v)) {
      last = v;
      break;
    }
  }
  return { last, avg: nums.reduce((a, b) => a + b, 0) / nums.length, peak: Math.max(...nums) };
}

/** One sentence per series for screen readers: latest, average and peak. */
export function chartSummary(title: string, unit: Unit, series: Series[], spanSeconds: number): string {
  const span = spanSeconds >= 3600 ? `${Math.round(spanSeconds / 3600)} h` : `${Math.round(spanSeconds / 60)} min`;
  const parts = series.map((s) => {
    const st = stats(s.values);
    const name = series.length > 1 ? `${s.label}: ` : "";
    if (!st) return `${name}no data`;
    return `${name}latest ${formatValue(unit, st.last)}, average ${formatValue(unit, st.avg)}, peak ${formatValue(unit, st.peak)}`;
  });
  return `${title} over the last ${span}. ${parts.join("; ")}.`;
}

export function TimeSeriesChart({ title, times, series, step, from, to, unit, top, detail, height = 140, bare = false, color }: TimeSeriesChartProps) {
  const styles = SERIES_STYLES.map((s, i) => (i === 0 && color ? { ...s, className: first[color] } : s));
  const id = useId();
  const [active, setActive] = useState<number | null>(null);
  const span = to - from;

  const { ticks, frame, lines, areas, hasData } = useMemo(() => {
    const max = maxOf(series.map((s) => s.values));
    const ticks = niceTicks(max, unit, 4, top);
    const frame: Frame = { from, to, top: ticks[ticks.length - 1], width: VIEW_W, height };
    return {
      ticks,
      frame,
      lines: series.map((s) => linePath(times, s.values, step, frame)),
      areas: areaPath(times, series[0]?.values ?? [], step, frame),
      hasData: series.some((s) => s.values.some((v) => v !== null && Number.isFinite(v))),
    };
  }, [series, times, step, from, to, unit, top, height]);

  const axis = useRef<HTMLDivElement>(null);
  const [axisWidth, setAxisWidth] = useState(480);
  useLayoutEffect(() => {
    const el = axis.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    setAxisWidth(el.clientWidth);
    const watch = new ResizeObserver(() => setAxisWidth(el.clientWidth));
    watch.observe(el);
    return () => watch.disconnect();
  }, []);

  const xTicks = useMemo(() => timeTicks(from, to, 5), [from, to]);
  const summary = chartSummary(title, unit, series, span);
  const idx = active !== null && active < times.length ? active : null;
  const pct = (t: number) => (span > 0 ? ((t - from) / span) * 100 : 0);

  const onPointer = (e: PointerEvent<HTMLDivElement>) => {
    if (!times.length) return;
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    const t = from + ((e.clientX - rect.left) / rect.width) * span;
    setActive(nearestIndex(times, t));
  };

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!times.length) return;
    const last = times.length - 1;
    let next: number;
    if (e.key === "ArrowLeft") next = idx === null ? last : Math.max(0, idx - 1);
    else if (e.key === "ArrowRight") next = idx === null ? last : Math.min(last, idx + 1);
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = last;
    else if (e.key === "Escape") {
      setActive(null);
      return;
    } else return;
    e.preventDefault();
    setActive(next);
  };

  const readout =
    idx === null
      ? ""
      : `${formatDateTime(times[idx])}: ` +
        series.map((s) => `${series.length > 1 ? s.label + " " : ""}${formatValue(unit, s.values[idx])}`).join(", ");

  const right = idx !== null && pct(times[idx]) > 60;
  const tableStart = Math.max(0, times.length - TABLE_ROWS);

  return (
    <figure className={bare ? "min-w-0" : "min-w-0 rounded-lg glass px-4 pt-3 pb-3"}>
      <figcaption className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <span>
          <span className="text-sm font-semibold">{title}</span>
          {detail && <span className="ml-2 text-xs text-muted">{detail}</span>}
        </span>
        {series.length > 1 && (
          <span className="flex flex-wrap gap-3 text-xs text-muted" aria-hidden="true">
            {series.map((s, i) => (
              <span key={s.key} className="inline-flex items-center gap-1.5">
                <svg width="18" height="6" className={styles[i].className}>
                  <line x1="1" y1="3" x2="17" y2="3" stroke="currentColor" strokeWidth="2" strokeDasharray={styles[i].dash} strokeLinecap="round" />
                </svg>
                {s.label}
              </span>
            ))}
          </span>
        )}
      </figcaption>

      <div className="mt-2 flex gap-2">
        <div className="relative w-16 shrink-0 text-right text-xs text-muted tabular-nums" style={{ height }} aria-hidden="true">
          {ticks.map((v) => (
            <span key={v} className="absolute right-0 -translate-y-1/2 leading-none whitespace-nowrap" style={{ top: `${(yOf(v, frame) / height) * 100}%` }}>
              {formatValue(unit, v)}
            </span>
          ))}
        </div>
        <div
          className="relative min-w-0 flex-1 cursor-crosshair touch-pan-y rounded-sm"
          style={{ height }}
          tabIndex={0}
          role="group"
          aria-label={`${title} chart`}
          aria-describedby={`${id}-sum`}
          onPointerMove={onPointer}
          onPointerDown={onPointer}
          onPointerLeave={() => setActive(null)}
          onKeyDown={onKey}
          onBlur={() => setActive(null)}
          data-testid="chart-plot"
        >
          <svg
            viewBox={`0 0 ${VIEW_W} ${height}`}
            preserveAspectRatio="none"
            className="absolute inset-0 h-full w-full overflow-visible"
            role="img"
            aria-label={summary}
          >
            {ticks.map((v, i) => (
              <line
                key={v}
                x1="0"
                x2={VIEW_W}
                y1={yOf(v, frame)}
                y2={yOf(v, frame)}
                className="text-line"
                stroke="currentColor"
                strokeWidth={i === 0 ? 1.5 : 1}
                vectorEffect="non-scaling-stroke"
              />
            ))}
            <defs>
              <linearGradient id={`${id}-shade`} className={styles[0].className} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0" stopColor="currentColor" stopOpacity="0.3" />
                <stop offset="1" stopColor="currentColor" stopOpacity="0.02" />
              </linearGradient>
            </defs>
            {areas && <path d={areas} className={styles[0].className} fill={`url(#${id}-shade)`} />}
            {lines.map((d, i) =>
              d ? (
                <path
                  key={series[i].key}
                  d={d}
                  className={styles[i].className}
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeDasharray={styles[i].dash}
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  vectorEffect="non-scaling-stroke"
                />
              ) : null,
            )}
            {idx !== null && (
              <line
                x1={xOf(times[idx], frame)}
                x2={xOf(times[idx], frame)}
                y1="0"
                y2={height}
                className="text-muted"
                stroke="currentColor"
                strokeWidth="1"
                vectorEffect="non-scaling-stroke"
              />
            )}
          </svg>

          {!hasData && (
            <p className="absolute inset-0 flex items-center justify-center text-xs text-muted">No data in this range</p>
          )}

          {idx !== null &&
            series.map((s, i) => {
              const v = s.values[idx];
              if (v === null || !Number.isFinite(v)) return null;
              return (
                <span
                  key={s.key}
                  aria-hidden="true"
                  className={`pointer-events-none absolute size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-current ring-2 ring-solid ${styles[i].className}`}
                  style={{ left: `${pct(times[idx])}%`, top: `${(yOf(v, frame) / height) * 100}%` }}
                />
              );
            })}

          {idx !== null && (
            <div
              aria-hidden="true"
              data-testid="chart-tooltip"
              className="pointer-events-none absolute top-1 z-10 min-w-32 rounded-md float px-2.5 py-2 text-xs"
              style={right ? { right: `calc(${100 - pct(times[idx])}% + 8px)` } : { left: `calc(${pct(times[idx])}% + 8px)` }}
            >
              <p className="mb-1 text-muted">{formatDateTime(times[idx])}</p>
              {series.map((s, i) => (
                <p key={s.key} className="flex items-center justify-between gap-3">
                  <span className="inline-flex items-center gap-1.5">
                    <span className={`inline-block size-2 rounded-full bg-current ${styles[i].className}`} />
                    {s.label}
                  </span>
                  <span className="font-medium tabular-nums">{formatValue(unit, s.values[idx])}</span>
                </p>
              ))}
            </div>
          )}
        </div>
      </div>

      <div ref={axis} className="relative mt-1 ml-[4.5rem] h-4 text-xs text-muted tabular-nums" aria-hidden="true">
        {placeLabels(xTicks.map((t) => ({ at: pct(t) / 100, text: formatTime(t, span) })), axisWidth).map((l) => (
          <span key={l.text + l.left} className="absolute whitespace-nowrap" style={{ left: l.left }}>
            {l.text}
          </span>
        ))}
      </div>

      <p id={`${id}-sum`} className="sr-only">
        {summary} Use the left and right arrow keys to read single values.
      </p>
      <p className="sr-only" aria-live="polite">
        {readout}
      </p>
      <table className="sr-only">
        <caption>{title}: the last {Math.min(TABLE_ROWS, times.length)} values</caption>
        <thead>
          <tr>
            <th scope="col">Time</th>
            {series.map((s) => (
              <th key={s.key} scope="col">
                {s.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {times.slice(tableStart).map((t, j) => (
            <tr key={t}>
              <th scope="row">{formatDateTime(t)}</th>
              {series.map((s) => (
                <td key={s.key}>{formatValue(unit, s.values[tableStart + j])}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </figure>
  );
}
