import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { useLivePoll } from "./live";

export interface ServerSettings {
  sessionTtlHours: number;
  sessionMaxDays: number;
  loginMaxFailures: number;
  loginWindowMinutes: number;
  logLevel: string;
  uploadLimitMb: number;
  volumeDownloadLimitMb: number;
  consoleIdleMinutes: number;
  agentJoinTokenHours: number;
  // Milestone 4: stacks and app templates.
  stackDeployTimeoutMinutes: number;
  stackFileLimitKb: number;
  /** "" = built-in template list only; otherwise an https:// URL of a v2/v3 app-template JSON list. */
  templatesUrl: string;
  templateCacheMinutes: number;
  /** Allow template and Git addresses on private networks. */
  fetchPrivateNetworks: boolean;
  // Milestone 5: metrics history and live dashboards.
  /** Keep metrics history (live views work either way). */
  metricsEnabled: boolean;
  metricsIntervalSeconds: number;
  metricsRetentionHours: number;
  /** 0 = host metrics only. */
  metricsMaxContainersPerHost: number;
  metricsLiveSeconds: number;
  /** 0 = no disk helper. */
  metricsDiskMinutes: number;
  // Milestone 6: image updates and BoxShip updates.
  /** Check for newer images in the background. */
  updatesCheckEnabled: boolean;
  updatesCheckHours: number;
  /** Ask Docker Hub through each host's engine; each check then counts as a Docker Hub pull. */
  updatesHubThroughEngine: boolean;
  updatesHealthSeconds: number;
  updatesStableSeconds: number;
  /** 0 = remove the previous image right after a successful update. */
  updatesKeepRollbackDays: number;
  /** Download new BoxShip versions in the background (nothing changes until Update). */
  selfUpdateDownload: boolean;
  selfUpdateHealthSeconds: number;
}

export type NumericSetting = Exclude<
  keyof ServerSettings,
  | "logLevel"
  | "templatesUrl"
  | "fetchPrivateNetworks"
  | "metricsEnabled"
  | "updatesCheckEnabled"
  | "updatesHubThroughEngine"
  | "selfUpdateDownload"
>;

export interface ServerSettingsResponse {
  values: ServerSettings;
  defaults: ServerSettings;
  bounds: Record<NumericSetting, [number, number]>;
  logLevels: string[];
}

export const serverSettingsKey = ["settings", "server"];

export function useServerSettings(enabled = true) {
  return useQuery({
    queryKey: serverSettingsKey,
    enabled,
    refetchInterval: useLivePoll(60_000, false),
    queryFn: () => api.get<ServerSettingsResponse>("/settings/server"),
  });
}

/**
 * Saves the given settings; the server keeps the ones left out as they are.
 * `base` are the values the form started from: when one that would be replaced
 * is not stored any more, the server refuses (changedMeanwhile).
 */
export function saveServerSettings(v: Partial<ServerSettings>, base: ServerSettings) {
  return api.put<ServerSettingsResponse>("/settings/server", { ...v, base });
}

/** Deletes all stored metrics history (admin). */
export function deleteMetricsHistory() {
  return api.del<void>("/metrics");
}

/** Bytes on disk per stored sample (plan estimate), for the size hint. */
export const HOST_SAMPLE_BYTES = 120;
export const CONTAINER_SAMPLE_BYTES = 100;

/** Estimated history size per host in bytes, for the given number of containers. */
export function estimateHistoryBytes(intervalSeconds: number, retentionHours: number, containers: number): number {
  if (intervalSeconds <= 0 || retentionHours <= 0) return 0;
  const samples = Math.floor((retentionHours * 3600) / intervalSeconds);
  return samples * (HOST_SAMPLE_BYTES + Math.max(0, containers) * CONTAINER_SAMPLE_BYTES);
}
