import type { Template } from "../../api/types";

// Shared pieces of the template pages. Logos named by templates are never
// loaded (no request to third parties): each template gets a monogram tile
// in the brand colours instead.

const gradients = [
  "from-[#09224a] to-[#015ad0]",
  "from-[#09224a] to-[#0040b4]",
  "from-[#0e2d59] to-[#0366df]",
  "from-[#0040b4] to-[#0b8afc]",
  "from-[#09224a] to-[#0e7490]",
  "from-[#0e2d59] to-[#4f46e5]",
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
  const dims = size === "lg" ? "h-16 w-16 text-xl rounded-2xl" : "h-11 w-11 text-sm rounded-xl";
  return (
    <span
      aria-hidden="true"
      className={`inline-flex shrink-0 items-center justify-center bg-linear-to-br font-semibold tracking-wide text-white shadow-sm ${dims} ${gradients[hash(title) % gradients.length]}`}
    >
      {monogram(title)}
    </span>
  );
}

/** Container or Stack: a plain label (the status pills' glyphs mean states, not kinds). */
export function TypeBadge({ template }: { template: Template }) {
  return (
    <span className="inline-flex items-center rounded-full border border-line px-2 py-0.5 text-xs font-medium text-muted">
      {template.type === "stack" ? "Stack" : "Container"}
    </span>
  );
}
