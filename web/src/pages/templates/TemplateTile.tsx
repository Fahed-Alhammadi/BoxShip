import { createElement } from "react";
import {
  Activity,
  Box,
  Briefcase,
  Captions,
  Cloud,
  Code,
  Database,
  Film,
  GitBranch,
  Globe,
  HardDrive,
  KeyRound,
  Layers,
  Newspaper,
  ShieldCheck,
  Sparkles,
  Waypoints,
  Wrench,
  type LucideIcon,
} from "lucide-react";
import type { Template } from "../../api/types";

// Shared pieces of the template pages. Logos named by templates are never
// loaded (no request to third parties): each template gets a tile in the
// brand colours with a symbol for what the app is.

// Flat tiles in the brand navy and the accent blue (tokens only).
const tileTones = [
  "bg-nav-bg text-nav-fg",
  "bg-primary text-primary-fg",
  "bg-nav-bg-2 text-nav-rail",
  "bg-accent/12 text-accent",
];

function hash(s: string): number {
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
  return h;
}

// A word in the title that names a well-known kind of app; checked before the categories.
const byTitle: [RegExp, LucideIcon][] = [
  [/subtitle|subgen|caption/i, Captions],
  [/wordpress|ghost|blog/i, Newspaper], // before the databases: "WordPress with MariaDB" is a site
  [/cloud/i, Cloud],
  [/vault|pass|bitwarden|keepass/i, KeyRound],
  [/git|forgejo/i, GitBranch],
  [/postgres|maria|mysql|mongo|redis|sql|adminer/i, Database],
  [/uptime|grafana|prometheus|monitor/i, Activity],
  [/nginx|caddy|traefik|apache|proxy/i, Globe],
];

// Otherwise the first category that has a symbol.
const byCategory: Record<string, LucideIcon> = {
  ai: Sparkles,
  cms: Newspaper,
  database: Database,
  development: Code,
  media: Film,
  monitoring: Activity,
  productivity: Briefcase,
  proxy: Waypoints,
  security: ShieldCheck,
  storage: HardDrive,
  tools: Wrench,
  "web server": Globe,
};

/** The symbol for a template: by a known word in its title, then by category, then by kind. */
export function templateIcon(t: Pick<Template, "title" | "type" | "categories">): LucideIcon {
  const named = byTitle.find(([re]) => re.test(t.title));
  if (named) return named[1];
  for (const c of t.categories ?? []) {
    const icon = byCategory[c.toLowerCase()];
    if (icon) return icon;
  }
  return t.type === "stack" ? Layers : Box;
}

export function TemplateIconTile({
  template,
  size = "md",
}: {
  template: Pick<Template, "title" | "type" | "categories">;
  size?: "md" | "lg";
}) {
  const dims = size === "lg" ? "size-14 rounded-xl [&_svg]:size-7" : "size-10 rounded-lg [&_svg]:size-5";
  return (
    <span
      aria-hidden="true"
      className={`inline-flex shrink-0 items-center justify-center ${dims} ${tileTones[hash(template.title) % tileTones.length]}`}
    >
      {createElement(templateIcon(template))}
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
