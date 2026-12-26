// Container state helpers shared by the container list and detail pages.
import type { ContainerAction, Port } from "../../api/types";
import type { Tone } from "../../components/ui";
import { sentenceCase } from "../../format";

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
    case "exited":
      return "stopped";
    default:
      return "idle";
  }
}

/**
 * State and health as one word, the same in the list and on the container's
 * page: a running container with a health check says how it is, every other
 * one its state, with an exit code that is not 0 ("Exited (1)").
 */
export function mergedState(state: string, health: string, exitCode?: number): { label: string; tone: Tone } {
  if (state === "running") {
    if (health === "healthy") return { label: "Healthy", tone: "ok" };
    if (health === "unhealthy") return { label: "Unhealthy", tone: "bad" };
    if (health === "starting") return { label: "Starting", tone: "warn" };
  }
  // 137 and 143 are a stop by a signal, not a crash.
  const crashed = state === "exited" && !!exitCode && exitCode !== 137 && exitCode !== 143;
  const code = (state === "exited" || state === "restarting") && exitCode ? ` (${exitCode})` : "";
  return { label: sentenceCase(state || "unknown") + code, tone: crashed ? "bad" : stateTone(state) };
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

/** How an action reads while it runs and once it is done. */
export const actionWords: Record<ContainerAction | "remove", { doing: string; done: string; verb: string }> = {
  start: { verb: "start", doing: "Starting…", done: "Started" },
  stop: { verb: "stop", doing: "Stopping…", done: "Stopped" },
  restart: { verb: "restart", doing: "Restarting…", done: "Restarted" },
  pause: { verb: "pause", doing: "Pausing…", done: "Paused" },
  unpause: { verb: "unpause", doing: "Unpausing…", done: "Unpaused" },
  kill: { verb: "kill", doing: "Killing…", done: "Killed" },
  remove: { verb: "remove", doing: "Removing…", done: "Removed" },
};
