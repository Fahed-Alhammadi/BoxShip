import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";
import type { GpuInfo, GpuReadings } from "./types";

// GPU API (Milestone 5, Area B3): GET /api/hosts/{h}/gpus[?refresh=1].
// Types are in types.ts (GpuInfo, Gpu) and spec.ts (GpuSpec).

export function gpuKey(hostId: string) {
  return ["gpus", hostId];
}

/** GpuInfo with its lists never null. */
export type GpuInfoNormalized = GpuInfo & { cdi: string[]; devices: NonNullable<GpuInfo["devices"]> };

export function normalizeGpuInfo(g: GpuInfo): GpuInfoNormalized {
  return { ...g, cdi: g.cdi ?? [], devices: g.devices ?? [] };
}

export function fetchGpuInfo(hostId: string, refresh = false): Promise<GpuInfoNormalized> {
  return api.get<GpuInfo>(`${hostPath(hostId)}/gpus${refresh ? "?refresh=1" : ""}`).then(normalizeGpuInfo);
}

/** A host's GPU support. The server caches it for 5 minutes, so does the page. */
export function useGpuInfo(hostId: string, enabled = true) {
  return useQuery({
    queryKey: gpuKey(hostId),
    queryFn: () => fetchGpuInfo(hostId),
    enabled: enabled && !!hostId,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  });
}

/** Asks the host again, bypassing the server's cache (at most every 10 s per host). */
export function useRefreshGpuInfo(hostId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => fetchGpuInfo(hostId, true),
    onSuccess: (data) => qc.setQueryData(gpuKey(hostId), data),
  });
}

/** How often the GPUs page asks for new readings (the server keeps one for 8 s). */
export const GPU_READINGS_EVERY_MS = 10_000;

/**
 * Load, temperature, memory, power and fan of a host's GPUs, asked again
 * every 10 s while the page is in front. The server reads them only when
 * asked (a short-lived helper container runs the host's nvidia-smi).
 */
export function useGpuReadings(hostId: string, enabled = true) {
  return useQuery({
    queryKey: [...gpuKey(hostId), "readings"],
    queryFn: () => api.get<GpuReadings>(`${hostPath(hostId)}/gpus/readings`).then((r) => ({ ...r, readings: r.readings ?? [] })),
    enabled: enabled && !!hostId,
    refetchInterval: GPU_READINGS_EVERY_MS,
    staleTime: GPU_READINGS_EVERY_MS,
  });
}

/** "GPU-6c1f8e2a…" for display; the full UUID goes in a title. */
export function shortGpuUuid(uuid: string): string {
  return uuid.length > 12 ? `${uuid.slice(0, 12)}…` : uuid;
}
