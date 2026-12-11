import { isOutdated } from "../../api/updates";
import type { UpdateTarget } from "../../api/types";

export const FILTERS = [
  { id: "all", label: "All images" },
  { id: "updates", label: "Update ready" },
  { id: "not-checkable", label: "Could not be checked" },
  { id: "errors", label: "Errors" },
] as const;
export type Filter = (typeof FILTERS)[number]["id"];

export function matches(t: UpdateTarget, f: Filter): boolean {
  switch (f) {
    case "updates":
      return isOutdated(t);
    case "not-checkable":
      return t.status === "not-checkable";
    case "errors":
      return t.status === "error";
    default:
      return true;
  }
}

// Outdated first, then errors, then the rest; by image within a group.
export const order: Record<UpdateTarget["status"], number> = {
  available: 0,
  pulled: 0,
  error: 1,
  ignored: 2,
  current: 3,
  "not-checkable": 4,
};

/** The parts of the list, in the order shown. */
export const GROUPS = ["Update ready", "Could not be checked", "Up to date or ignored"] as const;

export function groupOf(t: UpdateTarget): number {
  if (isOutdated(t)) return 0;
  return t.status === "error" || t.status === "not-checkable" ? 1 : 2;
}

/** What an update or rollback acts on: one container, or one BoxShip stack. */
export type Unit =
  | { kind: "container"; id: string; name: string; isProtected: boolean; stack?: string; auto: boolean; autoFailedAt?: string }
  | { kind: "stack"; name: string; services: string[]; auto: boolean; autoFailedAt?: string };

/** The units of a target: managed stack containers grouped per stack; the others one by one. */
export function unitsOf(t: UpdateTarget): Unit[] {
  const stacks = new Map<string, Extract<Unit, { kind: "stack" }>>();
  const out: Unit[] = [];
  for (const c of t.containers) {
    if (c.managed && c.stack && !c.protected) {
      const s = stacks.get(c.stack);
      const svc = c.service || c.name;
      if (s) {
        if (!s.services.includes(svc)) s.services.push(svc);
      } else {
        stacks.set(c.stack, { kind: "stack", name: c.stack, services: [svc], auto: c.auto === true, autoFailedAt: c.autoFailedAt });
      }
    } else {
      out.push({
        kind: "container",
        id: c.id,
        name: c.name,
        isProtected: c.protected,
        stack: c.stack,
        auto: c.auto === true,
        autoFailedAt: c.autoFailedAt,
      });
    }
  }
  out.push(...stacks.values());
  return out;
}

/** What Update all does, in its order: standalone containers by name, then stacks by name. */
export function updateAllPlan(targets: UpdateTarget[]): { containers: string[]; stacks: string[] } {
  const containers = new Set<string>();
  const stacks = new Set<string>();
  for (const t of targets) {
    if (!isOutdated(t)) continue;
    for (const u of unitsOf(t)) {
      if (u.kind === "stack") stacks.add(u.name);
      else if (!u.isProtected) containers.add(u.name);
    }
  }
  const byName = (a: string, b: string) => a.localeCompare(b);
  return { containers: [...containers].sort(byName), stacks: [...stacks].sort(byName) };
}

export const unitLabel = (u: Unit) => (u.kind === "stack" ? `stack ${u.name}` : u.name);
