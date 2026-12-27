// The one live state of this tab: is the live stream open, does the server
// answer, are a host's Docker events being read, and is the server still the
// version this page was loaded from. The stream (liveUpdates.ts) and every
// API request (client.ts) feed it; the indicator and the fallback polls read it.
import { useCallback, useSyncExternalStore } from "react";

/** live: changes arrive by themselves. reconnecting: the page polls instead. offline: the server does not answer. */
export type LiveState = "live" | "reconnecting" | "offline";

/** paused: closed on purpose while the tab was hidden, or not opened yet. */
type StreamPhase = "paused" | "open" | "closed";

export interface LiveSnapshot {
  state: LiveState;
  /** Not live yet, but nothing went wrong either: the page just opened or came back to the front. */
  connecting: boolean;
  /** The version the server runs now, when it is not the one this tab first saw. */
  newVersion: string | null;
}

let stream: StreamPhase = "paused";
let reachable = true;
const unwatched = new Set<string>();
const firstVersion = new Map<string, string>();
/** Stacks with an operation running on them, by host. Replaced, never changed in place. */
let busyStacks: ReadonlyMap<string, ReadonlySet<string>> = new Map();
const NO_STACKS: ReadonlySet<string> = new Set();
let newVersion: string | null = null;
/** When the server last answered or the stream was last open, in ms; 0 = not yet. */
let heardAt = 0;
let snapshot: LiveSnapshot = compute();
const listeners = new Set<() => void>();
const returnListeners = new Set<() => void>();

function compute(): LiveSnapshot {
  const state: LiveState = stream === "open" ? "live" : reachable ? "reconnecting" : "offline";
  return { state, connecting: stream === "paused" && reachable, newVersion };
}

function changed(): void {
  const next = compute();
  if (next.state !== snapshot.state || next.connecting !== snapshot.connecting || next.newVersion !== snapshot.newVersion)
    snapshot = next;
  listeners.forEach((l) => l());
}

export function setStreamPhase(phase: StreamPhase): void {
  if (phase === "open" || stream === "open") heardAt = Date.now();
  if (phase === "open") reachable = true;
  // Events missed while the stream was away may have changed this; the server says it again.
  else {
    unwatched.clear();
    busyStacks = new Map();
  }
  stream = phase;
  changed();
}

/** Called with the outcome of every API request: did the BoxShip server itself answer? */
export function noteReachable(ok: boolean): void {
  if (ok) heardAt = Date.now();
  if (ok === reachable) return;
  reachable = ok;
  changed();
  if (ok) returnListeners.forEach((l) => l());
}

/** How old the page's data can be at most while the server is away: when it last answered, in ms (0 = never). */
export function lastHeard(): number {
  return heardAt;
}

/** Runs `cb` when the server answers again after it did not. */
export function onServerReturn(cb: () => void): () => void {
  returnListeners.add(cb);
  return () => returnListeners.delete(cb);
}

/** Whether the server reads the Docker events of a host (the "watching" of a host message). */
export function noteWatching(hostId: string, watching: boolean): void {
  if (watching ? !unwatched.delete(hostId) : unwatched.has(hostId)) return;
  if (!watching) unwatched.add(hostId);
  changed();
}

/** Whether an operation runs on a stack (the "running" of a stack message). It does not say whose. */
export function noteStackRunning(hostId: string, name: string, running: boolean): void {
  const now = busyStacks.get(hostId) ?? NO_STACKS;
  if (now.has(name) === running) return;
  busyStacks = new Map(busyStacks).set(hostId, new Set(running ? [...now, name] : [...now].filter((n) => n !== name)));
  changed();
}

/** Messages were lost: an operation may have ended without this tab hearing of it. */
export function forgetRunningStacks(): void {
  busyStacks = new Map();
  changed();
}

/**
 * Records the server's version as `source` reports it. Each source is
 * compared with its own first answer, so two ways of writing the same
 * version never look like an update.
 */
export function noteVersion(source: "stream" | "summary", version: string): void {
  if (!version) return;
  const first = firstVersion.get(source);
  if (first === undefined) {
    firstVersion.set(source, version);
    return;
  }
  const next = version === first ? null : version;
  if (next === newVersion) return;
  newVersion = next;
  changed();
}

/** Forgets everything (tests). */
export function resetLive(): void {
  stream = "paused";
  reachable = true;
  heardAt = 0;
  unwatched.clear();
  busyStacks = new Map();
  firstVersion.clear();
  newVersion = null;
  changed();
}

export function currentLive(): LiveSnapshot {
  return snapshot;
}

function subscribe(cb: () => void): () => void {
  listeners.add(cb);
  return () => listeners.delete(cb);
}

export function useLive(): LiveSnapshot {
  return useSyncExternalStore(subscribe, currentLive);
}

/** The names of a host's stacks that have an operation running on them now, as far as the live stream said. */
export function useRunningStacks(hostId: string): ReadonlySet<string> {
  return useSyncExternalStore(
    subscribe,
    useCallback(() => busyStacks.get(hostId) ?? NO_STACKS, [hostId]),
  );
}

/** Why the buttons of such a stack have to wait. */
export const STACK_RUNNING = "An operation is running on this stack";

/**
 * Why a container of a stack cannot be edited, renamed or removed now, or "":
 * the server refuses these while its stack has an operation or an update.
 * Starting and stopping it stays possible.
 */
export function useStackChanges(hostId: string): (project: string | undefined) => string {
  const running = useRunningStacks(hostId);
  return (project) => (project && running.has(project) ? STACK_RUNNING : "");
}

/**
 * Why actions on a host have to wait, as the tooltip of the buttons that are
 * off, or "" when they can run. Pass `useHost().host`.
 */
export function useActionsBlocked(host: { status: string } | undefined): string {
  const { state } = useLive();
  if (state === "offline") return "The server cannot be reached";
  return host && host.status !== "online" ? "The host is not connected" : "";
}

/**
 * The poll behind the live stream: `slow` while changes arrive by themselves,
 * `fast` while the stream is cut, or while the server cannot read this host's
 * Docker events. Polls always rest in a hidden tab.
 */
export function useLivePoll(fast: number | false, slow: number | false, hostId?: string): number | false {
  const live = useCallback(
    () => snapshot.state === "live" && !(hostId !== undefined && unwatched.has(hostId)),
    [hostId],
  );
  return useSyncExternalStore(subscribe, live) ? slow : fast;
}
