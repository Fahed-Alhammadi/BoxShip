import { type Container } from "../../api/types";
import { STOPPED_STATES } from "./containerState";

/** `?state=` filters linked from the host overview. */
export const STATE_FILTERS = ["running", "paused", "stopped"] as const;
type StateFilter = (typeof STATE_FILTERS)[number];

export function matchesState(c: Container, f: StateFilter): boolean {
  return f === "stopped" ? STOPPED_STATES.has(c.state) : c.state === f;
}

export const HEALTHS = ["any", "healthy", "unhealthy", "none"] as const;
type HealthFilter = (typeof HEALTHS)[number];

/** A container's health as the engine's status line tells it ("Up 2 days (healthy)"). */
export function healthOf(c: Container): Exclude<HealthFilter, "any"> | "starting" {
  if (c.status.includes("(unhealthy)")) return "unhealthy";
  if (c.status.includes("(healthy)")) return "healthy";
  if (c.status.includes("(health: starting)")) return "starting";
  return "none";
}
