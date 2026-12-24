import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";
import { useLivePoll } from "./live";
import type { PruneReport } from "./types";

// Volume types and hooks (M2 plan Tasks 14-15).

export interface VolumeSummary {
  name: string;
  driver: string;
  mountpoint: string;
  scope: string;
  created: string;
  labels: Record<string, string> | null;
  options: Record<string, string> | null;
  anonymous: boolean;
  /** Names of the containers (running or not) that mount the volume. */
  usedBy: string[];
}

export interface VolumeDetail extends VolumeSummary {
  raw: unknown;
}

export interface VolumeCreate {
  name: string;
  driver: string;
  driverOpts: Record<string, string>;
  labels: Record<string, string>;
}

export type BrowseEntryType = "file" | "dir" | "symlink" | "other";

export interface BrowseEntry {
  name: string;
  type: BrowseEntryType;
  size: number;
  mode: string;
  modTime: string;
  target?: string;
  /** The real name is not valid UTF-8: shown with replacement characters, cannot be opened. */
  unreadableName?: boolean;
}

export interface BrowseListing {
  path: string;
  entries: BrowseEntry[];
  truncated: boolean;
}

export function volumesKey(hostId: string) {
  return ["volumes", hostId];
}

function volumesPath(hostId: string) {
  return `${hostPath(hostId)}/volumes`;
}

export function volumePath(hostId: string, name: string) {
  return `${volumesPath(hostId)}/${encodeURIComponent(name)}`;
}

const useListPoll = (hostId: string) => useLivePoll(30_000, 5 * 60_000, hostId);

export function useVolumes(hostId: string) {
  return useQuery({
    queryKey: volumesKey(hostId),
    queryFn: () => api.get<VolumeSummary[]>(volumesPath(hostId)),
    refetchInterval: useListPoll(hostId),
  });
}

export function useVolume(hostId: string, name: string) {
  return useQuery({
    queryKey: [...volumesKey(hostId), name],
    queryFn: () => api.get<VolumeDetail>(volumePath(hostId, name)),
    refetchInterval: useListPoll(hostId),
  });
}

/** API path (without /api) listing a folder of a volume; "" is the root. */
export function volumeFilesPath(hostId: string, name: string, path: string) {
  return `${volumePath(hostId, name)}/files?path=${encodeURIComponent(path)}`;
}

/** API path (without /api) of a file's content (always a download). */
export function volumeFileContentPath(hostId: string, name: string, path: string) {
  return `${volumePath(hostId, name)}/files/content?path=${encodeURIComponent(path)}`;
}

export function useVolumeFiles(hostId: string, name: string, path: string, enabled = true) {
  return useQuery({
    // A family of its own: each read starts a helper container, so no change
    // refreshes the open folder. Moving between folders reads them again.
    queryKey: ["volume-files", hostId, name, path],
    queryFn: () => api.get<BrowseListing>(volumeFilesPath(hostId, name, path)),
    enabled,
    retry: false,
    refetchOnWindowFocus: false,
  });
}

/** A short name for an anonymous volume (64 hex characters). */
export function shortVolumeName(v: Pick<VolumeSummary, "name" | "anonymous">) {
  return v.anonymous && /^[0-9a-f]{64}$/.test(v.name) ? v.name.slice(0, 12) : v.name;
}

export const volumeApi = {
  create: (hostId: string, body: VolumeCreate) => api.post<VolumeSummary>(volumesPath(hostId), body),
  remove: (hostId: string, name: string, force = false) =>
    api.del(`${volumePath(hostId, name)}${force ? "?force=1" : ""}`),
  prune: (hostId: string, all: boolean) => api.post<PruneReport>(`${volumesPath(hostId)}/prune`, { all }),
};
