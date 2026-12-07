import { Link } from "react-router";
import { useContainerList } from "../api/containers";
import type { Container } from "../api/types";
import { Badge, type Tone } from "./ui";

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

const MAX_SHOWN = 6;

/** The host overview's list of containers that need a look. */
export function NeedsAttention({ hostId }: { hostId: string }) {
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  if (!Array.isArray(list.data)) return null;
  const all = concerns(list.data);
  const base = `/hosts/${encodeURIComponent(hostId)}/containers`;
  return (
    <section aria-labelledby="needs-attention" className="rounded-lg border border-line bg-surface">
      <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-2.5">
        <h2 id="needs-attention" className="text-base font-semibold">
          Needs attention
        </h2>
        {all.length > 0 && <Badge tone="bad">{all.length}</Badge>}
      </div>
      {all.length === 0 ? (
        <p className="px-4 py-3 text-sm text-muted">Nothing. Every container is running or was stopped on purpose.</p>
      ) : (
        <ul className="divide-y divide-line">
          {all.slice(0, MAX_SHOWN).map((c) => (
            <li key={c.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5">
              <Link to={`${base}/${encodeURIComponent(c.id)}`} className="font-semibold hover:text-accent hover:underline">
                {c.name}
              </Link>
              <Badge tone={c.tone}>{c.what}</Badge>
              <span className="min-w-0 flex-1 truncate text-right text-sm text-muted">{c.status}</span>
            </li>
          ))}
          {all.length > MAX_SHOWN && (
            <li className="px-4 py-2.5 text-sm">
              <Link to={base} className="text-accent hover:underline">
                and {all.length - MAX_SHOWN} more
              </Link>
            </li>
          )}
        </ul>
      )}
    </section>
  );
}
