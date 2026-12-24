import { hostPath } from "./hosts";

// Event stream types and helpers (M2 plan Task 16).

export const EVENT_TYPES = ["container", "image", "network", "volume", "daemon"] as const;
export type EventType = (typeof EVENT_TYPES)[number];

/** One engine event, as the WebSocket sends it. */
export interface EngineEvent {
  time: string;
  type: string;
  action: string;
  actorId: string;
  actorName: string;
  attributes: Record<string, string> | null;
}

/** The frame sent before the server closes the stream on an engine error. */
export interface EventErrorFrame {
  type: "error";
  message: string;
}

export interface EventQuery {
  /** Selected types; all five (or none) means no type filter. */
  types: readonly EventType[];
  /** Container IDs or names. */
  containers: readonly string[];
  /** Unix seconds; replays history from then (the server keeps at most 24 h). */
  since?: number;
}

/** API path (without /api) of the event stream for a query. */
export function eventsPath(hostId: string, q: EventQuery): string {
  const p = new URLSearchParams();
  if (q.types.length > 0 && q.types.length < EVENT_TYPES.length) for (const t of q.types) p.append("type", t);
  for (const c of q.containers) p.append("container", c);
  if (q.since !== undefined) p.set("since", String(Math.floor(q.since)));
  const qs = p.toString();
  return `${hostPath(hostId)}/events${qs ? `?${qs}` : ""}`;
}

/** ws(s):// URL for an /api path. */
export function wsUrl(path: string): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${location.host}/api${path}`;
}

export function isErrorFrame(v: unknown): v is EventErrorFrame {
  return (
    typeof v === "object" &&
    v !== null &&
    (v as { type?: unknown }).type === "error" &&
    typeof (v as { message?: unknown }).message === "string"
  );
}

/** Someone looked at a container; nothing changed. */
const QUIET = new Set(["health_status: running", "attach", "detach", "top", "resize", "export", "archive-path", "copy"]);

/**
 * What would bury everything else: the execs and results of health checks
 * every few seconds, looking at a container, and BoxShip's own short-lived
 * helper containers (which join the network "none"). The overview leaves them
 * out; the Activity page has a filter that shows them.
 */
export function isNoise(e: Pick<EngineEvent, "type" | "action" | "actorName">): boolean {
  if (e.action?.startsWith("exec_") || QUIET.has(e.action)) return true;
  return e.type === "network" ? e.actorName === "none" : !!e.actorName?.startsWith("boxship-helper");
}

/**
 * isNoise for one stream, with memory: the volumes and networks a helper
 * container takes are its noise too, and only its ID says that they are its.
 */
export class NoiseFilter {
  private readonly helpers = new Set<string>();

  isNoise(e: Pick<EngineEvent, "type" | "action" | "actorId" | "actorName" | "attributes">): boolean {
    const noise = isNoise(e);
    if (e.type === "container" && e.actorName?.startsWith("boxship-helper")) {
      this.helpers.add(e.actorId);
      if (this.helpers.size > 200) this.helpers.delete(this.helpers.values().next().value!);
    }
    return noise || (e.type !== "container" && this.helpers.has(e.attributes?.container ?? ""));
  }
}

/** Keeps the newest `max` events (newest first). */
export function prependCapped<T>(list: T[], items: T[], max: number): T[] {
  const next = [...items.slice().reverse(), ...list];
  return next.length > max ? next.slice(0, max) : next;
}

/**
 * Remembers the newest events of a stream, to drop the ones the engine sends
 * again when the stream goes on from the last event's second.
 */
export class RecentEvents {
  private readonly keys = new Set<string>();
  constructor(private readonly max = 2000) {}

  /** False when this event has been added before. */
  add(e: Pick<EngineEvent, "time" | "type" | "action" | "actorId">): boolean {
    const key = JSON.stringify([e.time, e.type, e.action, e.actorId]);
    if (this.keys.has(key)) return false;
    this.keys.add(key);
    if (this.keys.size > this.max) this.keys.delete(this.keys.values().next().value!);
    return true;
  }
}
