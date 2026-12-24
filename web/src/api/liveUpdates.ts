// The live stream: GET /api/updates/events (Server-Sent Events). The server
// says what changed, never the details; this file turns each message into a
// refresh of the queries that show it, so a change made by anyone, anywhere,
// is on the page within a moment. While the stream is cut the pages poll
// faster instead (useLivePoll).
import { useEffect, useRef } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { forgetRunningStacks, noteStackRunning, noteVersion, noteWatching, onServerReturn, setStreamPhase } from "./live";
import { hostFamilies, refreshAll, refreshSoon, type Refresh } from "./refresh";
import type { Host } from "./types";

export type EngineKind = "container" | "image" | "network" | "volume";

/** One message of the stream. Unknown types are ignored. */
export type LiveEvent =
  | { type: "hello"; version?: string }
  | { type: "ping" }
  | { type: "check"; hostId?: string; checking?: boolean }
  | { type: "job"; hostId?: string; jobId?: string; kind?: string; ended?: boolean }
  | { type: "resync" }
  | { type: "engine"; hostId: string; kinds: EngineKind[]; ids?: string[] }
  | { type: "host"; hostId: string; status?: string; watching?: boolean }
  | { type: "hosts" }
  | { type: "stack"; hostId: string; name?: string; running?: boolean }
  | { type: "app"; area: string }
  | { type: "me" };

const KNOWN = new Set(["hello", "ping", "check", "job", "resync", "engine", "host", "hosts", "stack", "app", "me"]);
/** Types that say nothing without the host they are about. */
const ABOUT_HOST = new Set(["engine", "host", "stack"]);

export const LIVE_EVENTS_URL = "/api/updates/events";
/**
 * A hidden tab gives its connection back after this time. Short, because a browser allows about six
 * per server over plain HTTP: with six open tabs nothing would be left for the page in front.
 */
export const HIDDEN_CLOSE_MS = 5_000;
/** The server sends something at least every 25 s; silence for this long means the connection is dead. */
export const DEAD_MS = 60_000;
const DEAD_CHECK_MS = 10_000;
/** A first connection later than this may have missed changes since the page loaded. */
const LATE_MS = 2_000;
/** Waits before the next attempt, one step longer after each failure. */
const RETRY_MS = [1_000, 2_000, 5_000, 10_000, 20_000, 30_000];

/** Parses one message; null when it is not one this page knows. */
export function parseLiveEvent(data: string): LiveEvent | null {
  try {
    const v = JSON.parse(data) as Record<string, unknown> | null;
    if (!v || typeof v.type !== "string" || !KNOWN.has(v.type)) return null;
    if (ABOUT_HOST.has(v.type) && typeof v.hostId !== "string") return null;
    if (v.type === "engine" && !Array.isArray(v.kinds)) return null;
    return v as unknown as LiveEvent;
  } catch {
    return null;
  }
}

/** Whether an open container page is about one of the containers in `ids` (none given = any). The address may hold a short ID or a name. */
function aboutContainer(ids: string[] | undefined): Refresh["where"] {
  if (!Array.isArray(ids) || ids.length === 0) return undefined;
  return (q) => {
    const asked = String(q.queryKey[2] ?? "");
    const shown = (q.state.data as { Id?: string } | undefined)?.Id;
    return shown === undefined || ids.includes(shown) || ids.some((id) => id.startsWith(asked));
  };
}

function engineRefreshes(host: string, kinds: EngineKind[], ids?: string[]): Refresh[] {
  const out: Refresh[] = [
    { key: ["overview", host] },
    { key: ["updates", "host", host], exact: true },
    // The counts in the menu, on the overview and on the Hosts page: a removed container takes its update along.
    { key: ["updates", "summary"] },
    { key: ["disk-usage", host], staleOnly: true },
  ];
  if (kinds.includes("container"))
    out.push(
      { key: ["containers", host] },
      { key: ["stacks", host] },
      { key: ["networks", host] },
      { key: ["volumes", host] },
      // Who uses an image changed, not the image itself: the list only.
      { key: ["images", host], exact: true },
      { key: ["container", host], where: aboutContainer(ids) },
    );
  if (kinds.includes("image")) out.push({ key: ["images", host] });
  if (kinds.includes("network")) out.push({ key: ["networks", host] });
  if (kinds.includes("volume")) out.push({ key: ["volumes", host] });
  return out;
}

const APP_AREAS: Record<string, Refresh[]> = {
  users: [{ key: ["users"] }, { key: ["teams"] }, { key: ["host-access"] }],
  teams: [{ key: ["users"] }, { key: ["teams"] }, { key: ["host-access"] }],
  registries: [{ key: ["registries"] }],
  settings: [{ key: ["settings"] }, { key: ["templates"] }, { key: ["updates", "summary"] }, { key: ["metrics", "summary"] }],
  backups: [{ key: ["system", "backups"] }],
  templates: [{ key: ["templates"] }],
};

/** The queries `ev` makes old. `hosts` is the hosts list on screen, to notice one that came back. */
export function refreshesForEvent(ev: LiveEvent, hosts?: Host[]): Refresh[] {
  switch (ev.type) {
    case "check": {
      if (!ev.hostId) return [{ key: ["updates"] }];
      const out: Refresh[] = [{ key: ["updates", "host", ev.hostId], exact: true }, { key: ["updates", "summary"] }];
      // A check that ended may be followed by an automatic update (scheduled checks only).
      if (ev.checking === false) out.push({ key: ["updates", "host", ev.hostId, "jobs"] });
      return out;
    }
    case "job": {
      if (!ev.hostId || ev.ended) return [{ key: ["updates"] }, ...(ev.hostId ? hostFamilies(ev.hostId) : [])];
      const out: Refresh[] = [{ key: ["updates", "host", ev.hostId] }, { key: ["updates", "summary"] }, { key: ["updates", "system"] }];
      if (ev.jobId) out.push({ key: ["updates", "job", ev.jobId] });
      return out;
    }
    case "engine":
      return engineRefreshes(ev.hostId, ev.kinds, ev.ids);
    case "host": {
      const before = Array.isArray(hosts) ? hosts.find((h) => h.id === ev.hostId)?.status : undefined;
      // Unknown before (the page is still loading, and the server names every
      // host to a new stream) is not a return.
      const back = ev.status === "online" && before !== undefined && before !== "online";
      return [{ key: ["hosts"] }, ...(back ? hostFamilies(ev.hostId) : [])];
    }
    case "hosts":
      return [{ key: ["hosts"] }, { key: ["updates", "summary"] }, { key: ["metrics", "summary"] }, { key: ["host-access"] }];
    case "stack":
      return [{ key: ["stacks", ev.hostId] }];
    case "app":
      return APP_AREAS[ev.area] ?? [];
    case "me":
      return [{ key: ["account"] }];
    default:
      return [];
  }
}

/** Acts on one message. `onMe` reads the signed-in user again. */
export function applyLiveEvent(qc: QueryClient, ev: LiveEvent, onMe: () => void): void {
  if (ev.type === "hello") noteVersion("stream", ev.version ?? "");
  else if (ev.type === "resync") {
    forgetRunningStacks();
    void refreshAll(qc);
  } else if (ev.type === "stack" && ev.name && typeof ev.running === "boolean") noteStackRunning(ev.hostId, ev.name, ev.running);
  else if (ev.type === "host" && typeof ev.watching === "boolean") noteWatching(ev.hostId, ev.watching);
  else if (ev.type === "me") onMe();
  refreshSoon(qc, refreshesForEvent(ev, qc.getQueryData<Host[]>(["hosts"])));
}

/**
 * Keeps the stream open while the tab is in view. Messages sent while it was
 * down are not repeated, so everything on screen is fetched again after each
 * return. `onMe` reads the signed-in user; it also runs when the stream
 * breaks, which tells "signed out" and "server down" apart. Returns a
 * function that closes it.
 */
export function startLiveStream(qc: QueryClient, onMe: () => void): () => void {
  const startedAt = Date.now();
  let source: EventSource | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let hide: ReturnType<typeof setTimeout> | undefined;
  let lastMessage = 0;
  let failures = 0;
  let openedBefore = false;
  let paused = false;
  // When the tab came back to the front and opened the stream again: React Query reads old queries itself then.
  let shownAt: number | undefined;

  const close = () => {
    clearTimeout(retry);
    source?.close();
    source = null;
  };

  const open = () => {
    close();
    const es = new EventSource(LIVE_EVENTS_URL, { withCredentials: true });
    source = es;
    lastMessage = Date.now();
    let greeted = false;
    es.onmessage = (m: MessageEvent<string>) => {
      if (es !== source) return;
      lastMessage = Date.now();
      if (!greeted) {
        // Live once something really arrived: a proxy may open the stream and hold its messages back.
        greeted = true;
        failures = 0;
        setStreamPhase("open");
        if (openedBefore || Date.now() - startedAt > LATE_MS) {
          const now = Date.now();
          void refreshAll(qc, shownAt !== undefined && now - shownAt <= LATE_MS ? shownAt : undefined);
          onMe();
        }
        openedBefore = true;
        shownAt = undefined;
      }
      const ev = parseLiveEvent(m.data);
      if (ev) applyLiveEvent(qc, ev, onMe);
    };
    es.onerror = () => {
      if (es === source) broken();
    };
  };

  const broken = () => {
    close();
    shownAt = undefined;
    setStreamPhase("closed");
    onMe();
    retry = setTimeout(open, RETRY_MS[Math.min(failures++, RETRY_MS.length - 1)]);
  };

  const pause = () => {
    paused = true;
    close();
    setStreamPhase("paused");
  };

  const onVisibility = () => {
    clearTimeout(hide);
    if (document.visibilityState === "hidden") {
      if (!paused) hide = setTimeout(pause, HIDDEN_CLOSE_MS);
      return;
    }
    const dead = Date.now() - lastMessage > DEAD_MS;
    if (paused || source === null || dead) {
      paused = false;
      shownAt = Date.now();
      open();
    }
  };
  // The network or the server is back: do not sit out the rest of the wait.
  const onReturn = () => {
    if (!paused && source === null) open();
  };

  // A clock instead of one long timer: after sleep it notices within seconds.
  const watchdog = setInterval(() => {
    if (source && Date.now() - lastMessage > DEAD_MS) broken();
  }, DEAD_CHECK_MS);
  document.addEventListener("visibilitychange", onVisibility);
  window.addEventListener("online", onReturn);
  const offReturn = onServerReturn(onReturn);

  if (document.visibilityState === "hidden") pause();
  else open();

  return () => {
    clearTimeout(hide);
    clearInterval(watchdog);
    document.removeEventListener("visibilitychange", onVisibility);
    window.removeEventListener("online", onReturn);
    offReturn();
    close();
    setStreamPhase("paused");
  };
}

/** Runs the live stream while `enabled` (signed in). */
export function useLiveUpdates(enabled: boolean, onMe: () => void): void {
  const qc = useQueryClient();
  const me = useRef(onMe);
  useEffect(() => {
    me.current = onMe;
  }, [onMe]);
  useEffect(() => {
    if (!enabled || typeof EventSource === "undefined") return;
    return startLiveStream(qc, () => me.current());
  }, [enabled, qc]);
}
