import type { Container } from "../api/types";
import type { Tone } from "./ui";

export interface Concern {
  id: string;
  name: string;
  /** Short word for the badge. */
  what: string;
  /** The engine's own status line ("Exited (1) 2 hours ago"). */
  status: string;
  tone: Tone;
}

/** How bad each concern is; worst first in the list. */
const rank: Record<string, number> = { Unhealthy: 0, Restarting: 1, Dead: 2, "Stopped with an error": 3 };

/**
 * The containers that are not doing what they should: unhealthy, stuck
 * restarting, dead, or stopped with an error exit code. A container stopped
 * on purpose (exit 0) or by a signal from stop (137, 143) is not listed.
 */
export function concerns(list: Pick<Container, "id" | "name" | "state" | "status">[]): Concern[] {
  const out: Concern[] = [];
  for (const c of list) {
    const add = (what: string, tone: Tone) => out.push({ id: c.id, name: c.name, what, status: c.status, tone });
    if (c.state === "restarting") add("Restarting", "warn");
    else if (c.state === "dead") add("Dead", "bad");
    else if (c.state === "exited") {
      const code = Number(c.status.match(/^Exited \((\d+)\)/)?.[1] ?? 0);
      if (code !== 0 && code !== 137 && code !== 143) add("Stopped with an error", "bad");
    } else if (c.status.includes("unhealthy")) add("Unhealthy", "bad");
  }
  return out.sort((a, b) => rank[a.what] - rank[b.what] || a.name.localeCompare(b.name));
}
