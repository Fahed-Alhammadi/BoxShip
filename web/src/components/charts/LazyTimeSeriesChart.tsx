import { lazy, Suspense } from "react";
import type { TimeSeriesChartProps } from "./TimeSeriesChart";

// The chart module is its own chunk: pages import this wrapper, never
// TimeSeriesChart itself, so the chart code loads only when a chart shows.
const Chart = lazy(() => import("./TimeSeriesChart").then((m) => ({ default: m.TimeSeriesChart })));

/** A same-size placeholder while the chart module loads. */
export function ChartSkeleton({ title, height = 140 }: { title: string; height?: number }) {
  return (
    <div className="rounded-lg border border-line bg-surface p-3" aria-busy="true" aria-label={`${title} chart loading`}>
      <span className="text-xs font-medium text-muted uppercase">{title}</span>
      <div className="mt-2 animate-pulse rounded-sm bg-idle-bg" style={{ height: height + 20 }} />
    </div>
  );
}

/** TimeSeriesChart, loaded on first use. */
export function LazyTimeSeriesChart(props: TimeSeriesChartProps) {
  return (
    <Suspense fallback={<ChartSkeleton title={props.title} height={props.height} />}>
      <Chart {...props} />
    </Suspense>
  );
}
