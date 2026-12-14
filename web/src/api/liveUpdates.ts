// Live update events (1.18): GET /api/updates/events is a Server-Sent
// Events stream. The server says when a host's update check starts or ends
// and when an update job starts or ends; this file turns each event into a
// refresh of the queries that show it, so the page changes at once instead
// of on its next poll. The polls stay as the fallback when the stream is cut.
import { useEffect } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { hostUpdateJobsKey, hostUpdatesKey, systemUpdateKey, updatesKey, updatesSummaryKey } from "./updates";

export interface LiveEvent {
  type: "check" | "job" | "resync";
  hostId?: string;
  checking?: boolean;
  jobId?: string;
  kind?: string;
  ended?: boolean;
}

export const LIVE_EVENTS_URL = "/api/updates/events";
/** Wait before opening the stream again after the server refused it (EventSource gives up on a non-200). */
const REOPEN_MS = 30_000;

/** Parses one message; null when it is not an event this page knows. */
export function parseLiveEvent(data: string): LiveEvent | null {
  try {
    const v = JSON.parse(data) as Partial<LiveEvent> | null;
    if (!v || (v.type !== "check" && v.type !== "job" && v.type !== "resync")) return null;
    return v as LiveEvent;
  } catch {
    return null;
  }
}

/** The engine lists a finished update changes. */
const HOST_FAMILIES = ["containers", "stacks", "images", "overview"];

/** Refreshes what ev changes (only queries in use are fetched again). */
export function applyLiveEvent(qc: QueryClient, ev: LiveEvent): void {
  const refresh = (queryKey: readonly unknown[]) => void qc.invalidateQueries({ queryKey });
  if (ev.type === "resync" || !ev.hostId) {
    refresh(updatesKey);
    return;
  }
  const host = ev.hostId;
  refresh(hostUpdatesKey(host));
  refresh(updatesSummaryKey);
  if (ev.type === "check") {
    // A check that ended may be followed by an automatic update (scheduled checks only).
    if (ev.checking === false) refresh(hostUpdateJobsKey(host));
    return;
  }
  refresh(hostUpdateJobsKey(host));
  refresh(systemUpdateKey);
  if (ev.jobId) refresh(["updates", "job", ev.jobId]);
  if (ev.ended) {
    refresh(updatesKey);
    for (const family of HOST_FAMILIES) refresh([family, host]);
  }
}

/**
 * Keeps the live stream open while enabled (signed in). After a reconnect
 * everything about updates is fetched again: events sent while the stream
 * was down are not replayed.
 */
export function useLiveUpdates(enabled: boolean): void {
  const qc = useQueryClient();
  useEffect(() => {
    if (!enabled || typeof EventSource === "undefined") return;
    let source: EventSource | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let opened = false;
    let stopped = false;
    const open = () => {
      source = new EventSource(LIVE_EVENTS_URL, { withCredentials: true });
      source.onopen = () => {
        // The first open needs nothing: the page has just fetched.
        if (opened) applyLiveEvent(qc, { type: "resync" });
        opened = true;
      };
      source.onmessage = (m: MessageEvent<string>) => {
        const ev = parseLiveEvent(m.data);
        if (ev) applyLiveEvent(qc, ev);
      };
      source.onerror = () => {
        // EventSource retries by itself unless the answer was not a stream
        // (signed out, too many streams): then try again later.
        if (stopped || source?.readyState !== EventSource.CLOSED) return;
        source.close();
        timer = setTimeout(open, REOPEN_MS);
      };
    };
    open();
    return () => {
      stopped = true;
      clearTimeout(timer);
      source?.close();
    };
  }, [enabled, qc]);
}
