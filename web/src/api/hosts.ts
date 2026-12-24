import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import { useLivePoll } from "./live";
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
  const poll = useLivePoll(15_000, 60_000);
  return useQuery({
    queryKey: ["hosts"],
    queryFn: () => api.get<Host[]>("/hosts"),
    refetchInterval: pollMs ?? poll,
  });
}

/** One host from the hosts list (shared cache with useHosts). */
export function useHost(hostId: string) {
  const q = useHosts();
  return { ...q, host: q.data?.find((h) => h.id === hostId) };
}

export function useOverview(hostId: string) {
  const poll = useLivePoll(10_000, 60_000, hostId);
  return useQuery({
    queryKey: ["overview", hostId],
    queryFn: () => api.get<Overview>(`${hostPath(hostId)}/overview`),
    refetchInterval: poll,
    refetchIntervalInBackground: false,
  });
}

const fetchDiskUsage = (hostId: string, measure: boolean) =>
  api.get<DiskUsage>(`${hostPath(hostId)}/disk-usage${measure ? "?refresh=1" : ""}`);

const diskUsageKey = (hostId: string) => ["disk-usage", hostId];

/** Disk use by Docker as the server last measured it. Measuring is slow, so nothing refreshes it by itself. */
export function useDiskUsage(hostId: string) {
  return useQuery({ queryKey: diskUsageKey(hostId), queryFn: () => fetchDiskUsage(hostId, false), staleTime: 60_000 });
}

/** Measures the disk use again now; the old figures stay until the new ones are there. */
export function useMeasureDiskUsage(hostId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => fetchDiskUsage(hostId, true),
    onSuccess: (d) => qc.setQueryData(diskUsageKey(hostId), d),
  });
}
