import { Link } from "react-router";
import type { Container } from "../api/types";

export type BoxState = "running" | "update" | "unhealthy" | "stopped" | "paused";

export interface YardBox {
  id: string;
  name: string;
  project: string;
  state: BoxState;
  /** BoxShip's own container: outlined in the brand cyan. */
  self: boolean;
}

const STOPPED = new Set(["exited", "created", "dead"]);

/** What a container's box shows: its worst news first. */
export function boxState(c: Pick<Container, "state" | "status">, outdated: boolean): BoxState {
  if (STOPPED.has(c.state)) return "stopped";
  if (c.status.includes("unhealthy")) return "unhealthy";
  if (c.state === "paused") return "paused";
  return outdated ? "update" : "running";
}

const stateText: Record<BoxState, string> = {
  running: "running",
  update: "update ready",
  unhealthy: "unhealthy",
  stopped: "stopped",
  paused: "paused",
};

const fill: Record<BoxState, string> = {
  running: "yard-box",
  update: "yard-box [--yard-fill:var(--box-warn)]",
  unhealthy: "yard-box [--yard-fill:var(--box-bad)]",
  paused: "yard-box [--yard-fill:var(--box-idle)]",
  stopped: "rounded-[2px] border-[1.5px] border-dashed border-box-idle",
};

/** Piles of boxes, one pile per compose project (a container without one stands alone). */
export function pileUp(boxes: YardBox[]): [string, YardBox[]][] {
  const piles = new Map<string, YardBox[]>();
  for (const b of boxes) {
    const key = b.project || b.name;
    piles.set(key, [...(piles.get(key) ?? []), b]);
  }
  return [...piles.entries()];
}

/** What each colour means, with how many boxes of the yard have it. */
function Legend({ boxes }: { boxes: YardBox[] }) {
  const count = (state: BoxState) => boxes.filter((b) => b.state === state).length;
  const item = (state: BoxState, label: string) => (
    <li className="flex items-center gap-2">
      <span aria-hidden="true" className={`inline-block h-2.5 w-6 ${fill[state]}`} />
      <span>{label}</span>
      <span className={`font-semibold tabular-nums ${count(state) > 0 ? "text-fg" : ""}`}>{count(state)}</span>
    </li>
  );
  return (
    <ul className="flex flex-wrap gap-x-6 gap-y-1 border-t border-line px-5 py-3 text-xs text-muted">
      {item("running", "Running")}
      {item("update", "Update ready")}
      {item("unhealthy", "Unhealthy")}
      {item("stopped", "Stopped")}
    </ul>
  );
}

/**
 * The yard: every container of a host as one shipping box, piled by
 * project. Blue runs, amber has an update ready, red is unhealthy, a
 * dashed outline is stopped; BoxShip's own box has a cyan outline. The
 * full yard links each box to its container; `mini` is the picture alone.
 */
export function Yard({ boxes, hostId, mini = false }: { boxes: YardBox[]; hostId: string; mini?: boolean }) {
  const piles = pileUp(boxes);
  if (piles.length === 0) return null;
  const size = mini ? "h-[11px] w-6" : "h-[22px] w-11 sm:w-16";
  const summary = `${boxes.length} ${boxes.length === 1 ? "container" : "containers"} in ${piles.length} ${
    piles.length === 1 ? "pile" : "piles"
  }`;

  if (mini) {
    return (
      <div role="img" aria-label={summary} className="flex flex-wrap items-end gap-1.5">
        {piles.map(([name, pile]) => (
          <div key={name} className="flex max-h-[37px] flex-col-reverse flex-wrap content-start gap-[2px]">
            {pile.map((b) => (
              <span key={b.id} className={`${size} ${fill[b.state]} ${b.self ? "outline-2 outline-box-self" : ""}`} />
            ))}
          </div>
        ))}
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col justify-between">
      <ul aria-label="Containers by project" className="flex flex-wrap items-end gap-x-4 gap-y-5 px-5 pt-6 pb-4 sm:gap-x-5">
        {piles.map(([name, pile]) => (
          <li key={name} className="flex flex-col items-center gap-2">
            <div className="flex max-h-[97px] flex-col-reverse flex-wrap content-start gap-[3px]">
              {pile.map((b) => (
                <Link
                  key={b.id}
                  to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(b.id)}`}
                  aria-label={`Box ${b.name}: ${stateText[b.state]}`}
                  title={`${b.name}: ${stateText[b.state]}`}
                  className={`block ${size} ${fill[b.state]} transition-transform hover:scale-110 ${
                    b.self ? "outline-2 outline-offset-1 outline-box-self" : ""
                  }`}
                />
              ))}
            </div>
            <span className="max-w-24 truncate border-t-2 border-line pt-1.5 text-xs font-medium text-muted">{name}</span>
          </li>
        ))}
      </ul>
      <Legend boxes={boxes} />
    </div>
  );
}
