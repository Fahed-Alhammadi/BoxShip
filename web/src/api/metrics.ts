// Metrics API (Milestone 5): the home summary, host and container history,
// the container table and the live host socket. Query keys all start with
// "metrics", so Delete history (Settings → Server) refreshes every view.

import { useEffect, useState, useSyncExternalStore } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { apiWebSocketUrl } from "./containers";
import { hostPath } from "./hosts";
import type {
  ContainerPoint,
  ContainerRow,
  History,
  HostLive,
  HostMetrics,
  HostPoint,
  MetricsRange,
  MetricsSource,
  MetricsSummary,
} from "./types";

export const metricsKeys = {
  all: ["metrics"] as const,
  summary: ["metrics", "summary"] as const,
  host: (hostId: string, range: MetricsRange) => ["metrics", "host", hostId, range] as const,
  containers: (hostId: string) => ["metrics", "containers", hostId] as const,
  container: (hostId: string, name: string, range: MetricsRange) => ["metrics", "container", hostId, name, range] as const,
};

/** The ranges the history API knows, shortest first, with their length in seconds. */
export const RANGES: { value: MetricsRange; label: string; seconds: number }[] = [
  { value: "1h", label: "1 h", seconds: 3600 },
  { value: "6h", label: "6 h", seconds: 6 * 3600 },
  { value: "24h", label: "24 h", seconds: 24 * 3600 },
  { value: "72h", label: "3 d", seconds: 72 * 3600 },
  { value: "168h", label: "7 d", seconds: 168 * 3600 },
];

/** Default retention (Settings → Server) when the real one is not known (non-admins). */
export const DEFAULT_RETENTION_HOURS = 24;

/** Ranges that fit in the retention; 1 h is always offered. */
export function availableRanges(retentionHours: number) {
  return RANGES.filter((r) => r.value === "1h" || r.seconds <= retentionHours * 3600);
}

export function rangeSeconds(r: MetricsRange): number {
  return RANGES.find((x) => x.value === r)?.seconds ?? 3600;
}

/** The compose line that mounts the host's /proc (same as AgentSnippet's HOST_PROC_MOUNT). */
export const PROC_COMPOSE_LINE = "- /proc:/host/proc:ro";

/** True when a note asks for the /proc mount (so the UI can show the line with a copy button). */
export function isProcNote(note: string): boolean {
  return note.includes("/proc:/host/proc");
}

/** GET /api/metrics/summary every 30 s: the home dashboard. */
export function useMetricsSummary(enabled = true) {
  return useQuery({
    queryKey: metricsKeys.summary,
    queryFn: () => api.get<MetricsSummary>("/metrics/summary"),
    enabled,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });
}

/** A host's history for one range (refetched every minute). */
export function useHostHistory(hostId: string, range: MetricsRange) {
  return useQuery({
    queryKey: metricsKeys.host(hostId, range),
    queryFn: () => api.get<HostMetrics>(`${hostPath(hostId)}/metrics?range=${range}`),
    refetchInterval: 60_000,
    refetchIntervalInBackground: false,
    placeholderData: (prev) => prev,
  });
}

/** The host's container table (every 30 s). */
export function useContainerRows(hostId: string) {
  return useQuery({
    queryKey: metricsKeys.containers(hostId),
    queryFn: () => api.get<ContainerRow[] | null>(`${hostPath(hostId)}/metrics/containers`),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });
}

/** A container's history by name (it survives recreate). */
export function useContainerHistory(hostId: string, name: string, range: MetricsRange) {
  return useQuery({
    queryKey: metricsKeys.container(hostId, name, range),
    queryFn: () =>
      api.get<History<ContainerPoint>>(`${hostPath(hostId)}/metrics/containers/${encodeURIComponent(name)}?range=${range}`),
    enabled: name !== "",
    refetchInterval: 60_000,
    refetchIntervalInBackground: false,
    placeholderData: (prev) => prev,
  });
}

function subscribeVisibility(cb: () => void) {
  document.addEventListener("visibilitychange", cb);
  return () => document.removeEventListener("visibilitychange", cb);
}

/** False while the browser tab is hidden. */
export function usePageVisible(): boolean {
  return useSyncExternalStore(subscribeVisibility, () => document.visibilityState !== "hidden");
}

export type LiveStatus = "off" | "paused" | "connecting" | "live" | "error" | "retrying";

/** Live samples kept for the tiles' sparklines. */
export const LIVE_WINDOW = 60;

export interface LiveSample extends HostPoint {
  source: MetricsSource;
  notes?: string[] | null;
}

export interface HostLiveState {
  status: LiveStatus;
  /** The newest sample (kept while reconnecting). */
  latest: LiveSample | null;
  /** Up to LIVE_WINDOW samples, oldest first. */
  samples: LiveSample[];
  /** The server's message for "error" / "retrying". */
  message: string;
  /** Seconds until the next attempt while retrying. */
  retryIn: number;
}

/** Reconnect delay after the n-th failure in a row (1, 2, 4 … 30 s). */
export function backoffSeconds(failures: number): number {
  return Math.min(30, 2 ** Math.max(0, failures - 1));
}

const IDLE: HostLiveState = { status: "off", latest: null, samples: [], message: "", retryIn: 0 };

/**
 * The live host socket (GET /api/hosts/{h}/metrics/live): one frame every
 * metricsLiveSeconds. Reconnects with backoff, and closes while the tab is
 * hidden or `enabled` is false (e.g. the host is offline).
 */
export function useHostLive(hostId: string, enabled = true): HostLiveState & { retryNow: () => void } {
  const visible = usePageVisible();
  const [state, setState] = useState<HostLiveState>(IDLE);
  const [attempt, setAttempt] = useState(0);
  const run = enabled && visible && hostId !== "";

  useEffect(() => {
    if (!run) return;
    let closedByUs = false;
    let gotSample = false;
    let failures = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let ws: WebSocket | null = null;

    const connect = () => {
      setState((s) => ({ ...s, status: "connecting", retryIn: 0 }));
      ws = new WebSocket(apiWebSocketUrl(`${hostPath(hostId)}/metrics/live`));
      ws.onmessage = (ev: MessageEvent) => {
        if (typeof ev.data !== "string") return;
        let msg: HostLive;
        try {
          msg = JSON.parse(ev.data) as HostLive;
        } catch {
          return;
        }
        if (msg.type === "sample") {
          gotSample = true;
          failures = 0;
          const { type, ...sample } = msg;
          void type;
          setState((s) => ({
            status: "live",
            latest: sample,
            samples: [...s.samples.slice(-(LIVE_WINDOW - 1)), sample],
            message: "",
            retryIn: 0,
          }));
        } else if (msg.type === "error") {
          setState((s) => ({ ...s, status: "error", message: msg.message || "live metrics failed" }));
        }
      };
      ws.onclose = (ev: CloseEvent) => {
        if (closedByUs) return;
        if (gotSample) failures = 0;
        gotSample = false;
        failures++;
        const wait = backoffSeconds(failures);
        const busy = ev?.code === 1013;
        setState((s) => ({
          ...s,
          status: "retrying",
          retryIn: wait,
          message: busy ? "Too many live views are open right now." : s.status === "error" ? s.message : "",
        }));
        timer = setTimeout(connect, wait * 1000);
      };
    };
    connect();
    return () => {
      closedByUs = true;
      if (timer) clearTimeout(timer);
      ws?.close();
    };
  }, [hostId, run, attempt]);

  const retryNow = () => setAttempt((n) => n + 1);
  if (!enabled || hostId === "") return { ...IDLE, retryNow };
  if (!visible) return { ...state, status: "paused", retryNow };
  return { ...state, retryNow };
}
