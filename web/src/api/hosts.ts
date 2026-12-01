import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import type { Host } from "./types";

export interface HostInfo {
  name: string;
  serverVersion: string;
  apiVersion: string;
  os: string;
  osType: string;
  kernelVersion: string;
  arch: string;
  storageDriver: string;
  dockerRootDir: string;
  cpus: number;
  memTotal: number;
  containers: number;
  running: number;
  paused: number;
  stopped: number;
  images: number;
}

export interface Overview {
  info: HostInfo;
  networks: number;
  volumes: number;
}

export interface DiskUsageRow {
  count: number;
  active: number;
  size: number;
  reclaimable: number;
}

export interface DiskUsage {
  images: DiskUsageRow;
  containers: DiskUsageRow;
  volumes: DiskUsageRow;
  buildCache: DiskUsageRow;
}

/** `/api/hosts/<id>` prefix for a host's routes. */
export function hostPath(hostId: string): string {
  return `/hosts/${encodeURIComponent(hostId)}`;
}

/** The hosts the user may use. `pollMs` refetches while set (e.g. waiting for an agent). */
export function useHosts(pollMs?: number) {
  return useQuery({
    queryKey: ["hosts"],
    queryFn: () => api.get<Host[]>("/hosts"),
    refetchInterval: pollMs ?? false,
  });
}

/** One host from the hosts list (shared cache with useHosts). */
export function useHost(hostId: string) {
  const q = useHosts();
  return { ...q, host: q.data?.find((h) => h.id === hostId) };
}

export function useOverview(hostId: string) {
  return useQuery({
    queryKey: ["overview", hostId],
    queryFn: () => api.get<Overview>(`${hostPath(hostId)}/overview`),
    refetchInterval: 10_000,
    refetchIntervalInBackground: false,
  });
}
