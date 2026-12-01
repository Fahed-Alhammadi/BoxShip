import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";
import type { GpuInfo } from "./types";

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

/** "GPU-6c1f8e2a…" for display; the full UUID goes in a title. */
export function shortGpuUuid(uuid: string): string {
  return uuid.length > 12 ? `${uuid.slice(0, 12)}…` : uuid;
}
