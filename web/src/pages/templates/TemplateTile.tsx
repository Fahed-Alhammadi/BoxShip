import type { Template } from "../../api/types";

// Shared pieces of the template pages. Logos named by templates are never
// loaded (no request to third parties): each template gets a monogram tile
// in the brand colours instead.

// Flat tiles in the brand navy and the accent blue (tokens only).
const tileTones = [
  "bg-nav-bg text-nav-fg",
  "bg-accent text-accent-fg",
  "bg-nav-bg-2 text-nav-rail",
  "bg-accent/12 text-accent",
];

function hash(s: string): number {
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
  return h;
}

/** One or two letters for a title: "Uptime Kuma" → "UK", "nginx" → "NG". */
export function monogram(title: string): string {
  const words = title.match(/[\p{L}\p{N}]+/gu) ?? [];
  const [first, second] = words;
  if (!first) return "?";
  if (!second) return first.slice(0, 2).toUpperCase();
  return (first.charAt(0) + second.charAt(0)).toUpperCase();
}

export function MonogramTile({ title, size = "md" }: { title: string; size?: "md" | "lg" }) {
  const dims = size === "lg" ? "size-14 text-lg rounded-xl" : "size-10 text-sm rounded-lg";
  return (
    <span
      aria-hidden="true"
      className={`inline-flex shrink-0 items-center justify-center font-semibold tracking-wide ${dims} ${tileTones[hash(title) % tileTones.length]}`}
    >
      {monogram(title)}
    </span>
  );
}

/** Container or Stack: a plain label (the status pills' glyphs mean states, not kinds). */
export function TypeBadge({ template }: { template: Template }) {
  return (
    <span className="inline-flex items-center rounded-md border border-line px-1.5 py-0.5 text-xs leading-4 font-medium whitespace-nowrap text-muted">
      {template.type === "stack" ? "Stack" : "Container"}
    </span>
  );
}
