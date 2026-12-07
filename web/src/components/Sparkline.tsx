/**
 * SVG path of a sparkline: values left to right, newest at the right edge,
 * spaced as if `capacity` points filled the width (so a filling buffer grows
 * from the right). The y scale runs from 0 to `max` (default: the largest
 * value). Returns "" when there is nothing to draw.
 */
export function sparklinePath(values: number[], width: number, height: number, max?: number, capacity = values.length): string {
  const n = values.length;
  if (n === 0) return "";
  const top = max ?? Math.max(...values);
  const scale = top > 0 ? top : 1;
  const y = (v: number) => {
    const c = Math.min(Math.max(v, 0), scale);
    return +(height - (c / scale) * height).toFixed(2);
  };
  if (n === 1) return `M0,${y(values[0])} L${width},${y(values[0])}`;
  const step = width / (Math.max(capacity, n) - 1);
  return values
    .map((v, i) => {
      const x = +(width - (n - 1 - i) * step).toFixed(2);
      return `${i === 0 ? "M" : "L"}${x},${y(v)}`;
    })
    .join(" ");
}

interface Props {
  values: number[];
  /** Upper bound of the y axis (e.g. 100 for a percentage); default: the largest value. */
  max?: number;
  /** Number of points that fill the width. */
  capacity?: number;
  /** Accessible description, e.g. "CPU over the last minute". */
  label: string;
  width?: number;
  height?: number;
}

/** Tiny inline-SVG line chart, coloured with the accent token. No chart library. */
export function Sparkline({ values, max, capacity, label, width = 160, height = 36, tone = "text-accent" }: Props & { tone?: string }) {
  const d = sparklinePath(values, width, height, max, capacity);
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${width} ${height}`}
      preserveAspectRatio="none"
      className={`h-9 w-full ${tone}`}
    >
      {d && (
        <>
          <path d={`${d} L${width},${height} L${d.split(" ")[0].slice(1).split(",")[0]},${height} Z`} fill="currentColor" opacity="0.12" />
          <path d={d} fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
        </>
      )}
    </svg>
  );
}
