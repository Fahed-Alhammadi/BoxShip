import { isOutdated } from "../../api/updates";
import type { UpdateTarget } from "../../api/types";

/** The ?show= filter of the "All workloads" tab (older links use it too). */
export const FILTERS = [
  { id: "all", label: "All workloads" },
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

export const unitLabel = (u: Unit) => (u.kind === "stack" ? `stack ${u.name}` : u.name.replace(/^\//, ""));

/** The name the server uses for a unit ("web", not "/web"). */
export const unitTarget = (u: Unit) => u.name.replace(/^\//, "");

// ---- Workloads: the rows of the Updates page ----

/** One container of a workload and the image (target) it runs. */
export interface WorkloadService {
  /** Compose service, or the container's name for a standalone container. */
  service: string;
  containerId: string;
  container: string;
  target: UpdateTarget;
}

/** The state of a workload, the most pressing of its images. */
export type WorkloadState = "update" | "error" | "not-checkable" | "ignored" | "current";

/**
 * A row of the Updates page: one standalone container or one BoxShip stack
 * (what an update restarts), with every image it runs.
 */
export interface Workload {
  /** "c:<container id>" or "s:<stack name>". */
  key: string;
  unit: Unit;
  services: WorkloadService[];
  /** The distinct images (targets) of the workload. */
  targets: UpdateTarget[];
  state: WorkloadState;
}

const stateOrder: Record<WorkloadState, number> = { update: 0, error: 1, "not-checkable": 2, ignored: 3, current: 4 };

export const workloadKey = (u: Unit) => (u.kind === "stack" ? `s:${u.name}` : `c:${u.id}`);

function stateOf(targets: UpdateTarget[]): WorkloadState {
  if (targets.some(isOutdated)) return "update";
  if (targets.some((t) => t.status === "error")) return "error";
  if (targets.some((t) => t.status === "not-checkable")) return "not-checkable";
  if (targets.some((t) => t.status === "ignored")) return "ignored";
  return "current";
}

/**
 * The workloads of a host: targets regrouped per container or stack, so a
 * stack with two changed images is one row and two containers sharing one
 * image are two rows. Ordered: updates, then errors, then the rest; by name.
 */
export function workloadsOf(targets: UpdateTarget[]): Workload[] {
  const byKey = new Map<string, Workload>();
  for (const t of targets) {
    for (const u of unitsOf(t)) {
      const key = workloadKey(u);
      let w = byKey.get(key);
      if (!w) {
        w = { key, unit: u.kind === "stack" ? { ...u, services: [] } : { ...u }, services: [], targets: [], state: "current" };
        byKey.set(key, w);
      }
      if (!w.targets.includes(t)) w.targets.push(t);
      if (u.auto) w.unit.auto = true;
      if (u.autoFailedAt && !w.unit.autoFailedAt) w.unit.autoFailedAt = u.autoFailedAt;
      for (const c of t.containers) {
        const mine = u.kind === "stack" ? c.managed && c.stack === u.name && !c.protected : c.id === u.id;
        if (!mine) continue;
        const service = u.kind === "stack" ? c.service || c.name : c.name.replace(/^\//, "");
        w.services.push({ service, containerId: c.id, container: c.name.replace(/^\//, ""), target: t });
        if (w.unit.kind === "stack" && !w.unit.services.includes(service)) w.unit.services.push(service);
      }
    }
  }
  const out = [...byKey.values()];
  for (const w of out) {
    w.state = stateOf(w.targets);
    w.services.sort((a, b) => a.service.localeCompare(b.service));
  }
  return out.sort((a, b) => stateOrder[a.state] - stateOrder[b.state] || workloadName(a).localeCompare(workloadName(b)));
}

/** The workload's own name (no "stack" in front). */
export const workloadName = (w: Workload) => unitTarget(w.unit);

/** BoxShip's own container: never updated from this page. */
export const isOwnWorkload = (w: Workload) => w.unit.kind === "container" && w.unit.isProtected;

/** A workload the Review dialog can update: an update waits and it is not BoxShip itself. */
export const isReviewable = (w: Workload) => w.state === "update" && !isOwnWorkload(w);

/** The services whose image has an update. */
export const changedServices = (w: Workload) => w.services.filter((s) => isOutdated(s.target));

/** Needs attention: an update waits, or the check failed. */
export const needsAttention = (w: Workload) => w.state === "update" || w.state === "error";

/** The workload matches a ?show= filter. */
export function workloadMatches(w: Workload, f: Filter): boolean {
  switch (f) {
    case "updates":
      return w.state === "update";
    case "not-checkable":
      return w.state === "not-checkable";
    case "errors":
      return w.state === "error";
    default:
      return true;
  }
}

/** The "Change" cell: what changed, in words. */
export function changeText(w: Workload): string {
  switch (w.state) {
    case "update": {
      if (w.unit.kind === "stack") {
        const n = changedServices(w).length;
        return n === 1 ? "1 service changed" : `${n} services changed`;
      }
      return w.targets.some((t) => t.status === "pulled") ? "New image downloaded" : "New image available";
    }
    case "error":
      return "Could not be checked";
    case "not-checkable":
      return "Not checked";
    case "ignored":
      return "Update ignored";
    default:
      return "Up to date";
  }
}

/** The workload matches a search: its name, a service, a container or an image. */
export function workloadSearch(w: Workload, needle: string, show: (ref: string) => string): boolean {
  if (!needle) return true;
  if (workloadName(w).toLowerCase().includes(needle)) return true;
  return w.services.some(
    (s) =>
      s.service.toLowerCase().includes(needle) ||
      s.container.toLowerCase().includes(needle) ||
      show(s.target.imageRef).toLowerCase().includes(needle),
  );
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/**
 * The notice shown when a Check now ends: what it found, and that nothing
 * was updated. Counts are workloads (what an update restarts), each counted
 * once; services are a separate measure, shown when a stack has several.
 * nextRun is the formatted time of the next scheduled check.
 */
export function checkResultText(targets: UpdateTarget[], nextRun?: string): string {
  const workloads = workloadsOf(targets);
  const ready = workloads.filter(isReviewable);
  const auto = ready.filter((w) => w.unit.auto && !w.unit.autoFailedAt).length;
  const services = ready.reduce((n, w) => n + Math.max(changedServices(w).length, 1), 0);
  const failed = workloads.filter((w) => w.state === "error").length;
  const parts: string[] = [];
  if (ready.length === 0) parts.push("Check finished. Everything that can be checked is up to date.");
  else {
    let found = `${plural(ready.length, "workload", "workloads")} ready`;
    if (auto > 0) found += ` · ${auto} automatic`;
    if (services > ready.length) found += ` · ${plural(services, "service", "services")} affected`;
    parts.push(`Check finished. ${found}. Nothing was updated: review the updates when you are ready.`);
    if (auto > 0) {
      const when = nextRun ? `the next scheduled check (${nextRun})` : "the next scheduled check";
      parts.push(`${auto === 1 ? "The automatic one updates" : "The automatic ones update"} at ${when}.`);
    }
  }
  if (failed > 0) parts.push(`${plural(failed, "workload", "workloads")} could not be checked.`);
  return parts.join(" ");
}

/** "14:05" today, else the short date and time. */
export function clockTime(iso: string | undefined, now = new Date()): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime()) || d.getTime() <= 0) return "";
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  return d.toDateString() === now.toDateString() ? time : `${d.toLocaleDateString(undefined, { month: "short", day: "numeric" })} ${time}`;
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
