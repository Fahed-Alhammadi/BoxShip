import type { EngineEvent } from "../../api/events";
import { shortName } from "../../format";

/** One line of the overview's activity: what happened to one thing, in plain words. */
export interface ActivityLine {
  /** Stays the same while more events join the line. */
  id: string;
  type: string;
  name: string;
  text: string;
  /** Of the newest event in it. */
  time: string;
}

/** Events of one container closer together than this are one happening: Docker waits 10 s for a container to stop. */
const GAP_MS = 15_000;

const at = (e: EngineEvent) => Date.parse(e.time);
const nameOf = (e: EngineEvent) => e.actorName || shortName(e.actorId);

/** The events a container's life is made of; others (a health check, an unknown one) stand on their own. */
const LIFE = new Set(["create", "start", "kill", "die", "stop", "restart", "destroy", "pause", "unpause", "oom"]);

/** What the events of one happening come to, oldest first. */
export function lifeText(events: readonly EngineEvent[]): string {
  const has = (a: string) => events.some((e) => e.action === a);
  const lastOf = (a: string) => events.findLastIndex((e) => e.action === a);
  const died = events.findLast((e) => e.action === "die");
  const code = died?.attributes?.exitCode;
  const signals = events.filter((e) => e.action === "kill").map((e) => e.attributes?.signal ?? "");
  const memory = has("oom") ? "ran out of memory, " : "";
  if (has("destroy")) return "removed";
  if (lastOf("start") > lastOf("die")) {
    if (has("create")) return "created and started";
    if (!died) return "started";
    // Nobody asked for it to end: the restart policy brought it back.
    const asked = has("stop") || has("restart") || has("kill");
    return asked ? `${memory}restarted` : `${memory}started again after it ended${code ? ` (${code})` : ""}`;
  }
  if (died) {
    if (has("stop")) return `${memory}stopped`;
    if (signals.length > 0) return `${memory}killed`;
    return code && code !== "0" ? `${memory}ended with an error (${code})` : `${memory}ended`;
  }
  if (has("restart")) return "restarted";
  if (has("stop")) return "stopped";
  if (has("create")) return "created";
  const last = events[events.length - 1];
  if (last.action === "pause") return "paused";
  if (last.action === "unpause") return "unpaused";
  if (last.action === "kill") {
    const signal = signals[signals.length - 1];
    return signal === "" || signal === "15" ? "asked to stop" : `got signal ${signal}`;
  }
  return "ran out of memory";
}

const WORDS: Record<string, string> = {
  create: "created",
  destroy: "removed",
  remove: "removed",
  delete: "deleted",
  pull: "pulled",
  push: "pushed",
  tag: "tagged",
  untag: "untagged",
  import: "imported",
  load: "loaded",
  save: "exported",
  rename: "renamed",
  update: "limits changed",
  "health_status: healthy": "healthy",
  "health_status: unhealthy": "unhealthy",
  "health_status: starting": "health check started",
};

/** What a single event says; an action without words of its own stays as the engine wrote it. */
function eventText(e: EngineEvent): string {
  if (e.type === "network" && e.action === "connect") return "container connected";
  if (e.type === "network" && e.action === "disconnect") return "container disconnected";
  if (e.type === "volume" && e.action === "mount") return "mounted";
  if (e.type === "volume" && e.action === "unmount") return "unmounted";
  if (e.type === "daemon" && e.action === "reload") return "settings reloaded";
  return WORDS[e.action] ?? e.action;
}

/** Whether the event is only a side effect of a container starting or stopping. */
const isAttachment = (e: EngineEvent) =>
  (e.type === "network" && (e.action === "connect" || e.action === "disconnect")) || (e.type === "volume" && (e.action === "mount" || e.action === "unmount"));

/**
 * The engine's events (newest first, each with its `seq`) as short lines
 * for people: a restart is one line, not ten. The networks and volumes a
 * container takes and leaves on the way are left out.
 */
export function foldEvents(events: readonly (EngineEvent & { seq: number })[], max: number): ActivityLine[] {
  const old = [...events].sort((a, b) => at(a) - at(b) || a.seq - b.seq);
  interface Life {
    first: number;
    last: number;
    events: (EngineEvent & { seq: number })[];
  }
  const lives = new Map<string, Life[]>();
  const lines: (ActivityLine & { at: number; seq: number })[] = [];
  for (const e of old) {
    if (e.type !== "container" || !LIFE.has(e.action)) continue;
    const own = lives.get(e.actorId) ?? [];
    const open = own.at(-1);
    if (open && at(e) - open.last <= GAP_MS) {
      open.events.push(e);
      open.last = at(e);
    } else own.push({ first: at(e), last: at(e), events: [e] });
    lives.set(e.actorId, own);
  }
  for (const own of lives.values())
    for (const life of own) {
      const newest = life.events[life.events.length - 1];
      lines.push({ id: `c${life.events[0].seq}`, type: "container", name: nameOf(newest), text: lifeText(life.events), time: newest.time, at: life.last, seq: newest.seq });
    }
  for (const e of old) {
    if (e.type === "container" && LIFE.has(e.action)) continue;
    if (isAttachment(e)) {
      const own = lives.get(e.attributes?.container ?? "") ?? [];
      if (own.some((l) => at(e) >= l.first - GAP_MS && at(e) <= l.last + GAP_MS)) continue;
    }
    lines.push({ id: `e${e.seq}`, type: e.type, name: nameOf(e), text: eventText(e), time: e.time, at: at(e), seq: e.seq });
  }
  return lines
    .sort((a, b) => b.at - a.at || b.seq - a.seq)
    .slice(0, max)
    .map(({ id, type, name, text, time }) => ({ id, type, name, text, time }));
}
