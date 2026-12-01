// Container state helpers shared by the container list and detail pages.
import type { ContainerAction, Port } from "../../api/types";
import type { Tone } from "../../components/ui";

export const STOPPED_STATES = new Set(["exited", "created", "dead"]);
/** Actions refused on BoxShip's own container (restart is fine). */
export const SELF_REFUSED = new Set<ContainerAction>(["stop", "kill", "pause"]);

export function stateTone(state: string): Tone {
  switch (state) {
    case "running":
      return "ok";
    case "paused":
    case "restarting":
      return "warn";
    case "dead":
      return "bad";
    default:
      return "idle";
  }
}

export function formatPort(p: Port): string {
  return p.public ? `${p.public}:${p.private}/${p.type}` : `${p.private}/${p.type}`;
}

/** Actions offered for a container in a given state, in display order. */
export function actionsFor(state: string): { action: ContainerAction; label: string; danger?: boolean }[] {
  switch (state) {
    case "running":
      return [
        { action: "stop", label: "Stop" },
        { action: "restart", label: "Restart" },
        { action: "pause", label: "Pause" },
        { action: "kill", label: "Kill", danger: true },
      ];
    case "paused":
      return [{ action: "unpause", label: "Unpause" }, { action: "kill", label: "Kill", danger: true }];
    case "restarting":
      return [{ action: "stop", label: "Stop" }, { action: "kill", label: "Kill", danger: true }];
    default:
      return [{ action: "start", label: "Start" }];
  }
}
