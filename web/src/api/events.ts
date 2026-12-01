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

/** Keeps the newest `max` events (newest first). */
export function prependCapped<T>(list: T[], items: T[], max: number): T[] {
  const next = [...items.slice().reverse(), ...list];
  return next.length > max ? next.slice(0, max) : next;
}
