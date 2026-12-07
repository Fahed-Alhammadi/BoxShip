// Container detail types and hooks (M2 plan Tasks 5-7): inspect, top, stats,
// console. The list types (RawContainer, Container) stay in types.ts.
import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";
import { normalizeContainer, type RawContainer } from "./types";

/** The parts of the engine's inspect JSON the detail page shows. Everything is optional: it is the engine's own document. */
export interface ContainerInspect {
  Id: string;
  Name?: string;
  Created?: string;
  Image?: string;
  RestartCount?: number;
  State?: {
    Status?: string;
    Running?: boolean;
    Paused?: boolean;
    ExitCode?: number;
    StartedAt?: string;
    FinishedAt?: string;
    Error?: string;
    Health?: { Status?: string } | null;
  };
  Config?: {
    Image?: string;
    Cmd?: string[] | null;
    Entrypoint?: string[] | null;
    WorkingDir?: string;
    User?: string;
    Tty?: boolean;
    Env?: string[] | null;
    Labels?: Record<string, string> | null;
  };
  HostConfig?: {
    RestartPolicy?: { Name?: string; MaximumRetryCount?: number } | null;
    NetworkMode?: string;
  } | null;
  NetworkSettings?: {
    Ports?: Record<string, { HostIp?: string; HostPort?: string }[] | null> | null;
    Networks?: Record<
      string,
      {
        IPAddress?: string;
        Gateway?: string;
        MacAddress?: string;
        Aliases?: string[] | null;
      } | null
    > | null;
  } | null;
  Mounts?:
    | {
        Type?: string;
        Name?: string;
        Source?: string;
        Destination?: string;
        RW?: boolean;
      }[]
    | null;
}

/** `docker top`: column titles and one row per process. */
export interface Top {
  titles: string[];
  processes: string[][];
}

/** One live stats sample (counters are totals since the container started). */
export interface StatsSample {
  time: string;
  cpuPercent: number;
  memUsage: number;
  memLimit: number;
  memPercent: number;
  netRx: number;
  netTx: number;
  blockRead: number;
  blockWrite: number;
  pids: number;
}

export function containerPath(hostId: string, id: string): string {
  return `${hostPath(hostId)}/containers/${encodeURIComponent(id)}`;
}

export function inspectKey(hostId: string, id: string) {
  return ["container", hostId, id] as const;
}

export function useContainerInspect(hostId: string, id: string) {
  return useQuery({
    queryKey: inspectKey(hostId, id),
    queryFn: () => api.get<ContainerInspect>(containerPath(hostId, id)),
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  });
}

/** Processes, refreshed every 5 s while the tab is visible and mounted. */
export function useContainerTop(hostId: string, id: string, enabled = true) {
  return useQuery({
    queryKey: ["container-top", hostId, id],
    queryFn: () => api.get<Top>(`${containerPath(hostId, id)}/top`),
    enabled,
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  });
}

export function renameContainer(hostId: string, id: string, name: string): Promise<void> {
  return api.post<void>(`${containerPath(hostId, id)}/rename`, { name });
}

/** Docker's container name rule (a leading "/" is allowed and dropped). */
export const CONTAINER_NAME_RE = /^\/?[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;

/** ws(s)://<this host>/api<path>, for the app's WebSocket endpoints. */
export function apiWebSocketUrl(path: string): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${location.host}/api${path}`;
}

export interface ExecRequest {
  /** argv; never joined or split by a shell. */
  cmd: string[];
  user?: string;
  cols?: number;
  rows?: number;
}

/** The console WebSocket path: cmd as repeated query values. */
export function execPath(hostId: string, id: string, r: ExecRequest): string {
  const q = new URLSearchParams();
  for (const a of r.cmd) q.append("cmd", a);
  if (r.user) q.set("user", r.user);
  if (r.cols && r.rows) {
    q.set("cols", String(r.cols));
    q.set("rows", String(r.rows));
  }
  return `${containerPath(hostId, id)}/exec?${q}`;
}

export function statsPath(hostId: string, id: string): string {
  return `${containerPath(hostId, id)}/stats`;
}

/** The query behind useContainerList, for callers that load several hosts at once. */
export function containerListQuery(hostId: string) {
  return {
    queryKey: ["containers", hostId],
    queryFn: () => api.get<RawContainer[]>(`${hostPath(hostId)}/containers?all=1`),
    select: (rows: RawContainer[]) => rows.map(normalizeContainer),
  };
}

/**
 * Every container of a host (stopped ones too). Shares its cache with the
 * containers page; the yard and the search use it.
 */
export function useContainerList(hostId: string, opts: { enabled?: boolean; refetchInterval?: number } = {}) {
  return useQuery({
    ...containerListQuery(hostId),
    enabled: (opts.enabled ?? true) && hostId !== "",
    refetchInterval: opts.refetchInterval,
    refetchIntervalInBackground: false,
  });
}
