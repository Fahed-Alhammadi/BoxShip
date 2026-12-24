import { useQuery } from "@tanstack/react-query";
import { api } from "./client";
import { hostPath } from "./hosts";
import { useLivePoll } from "./live";
import type { PruneReport } from "./types";

// Network types and hooks (M2 plan Task 13). NetworkSummary and useNetworks
// are also used by the container form's network select.

export interface IPAMConfig {
  subnet: string;
  gateway: string;
  ipRange: string;
}

export interface NetworkSummary {
  id: string;
  name: string;
  driver: string;
  scope: string;
  internal: boolean;
  attachable: boolean;
  enableIPv6: boolean;
  predefined: boolean;
  subnets: IPAMConfig[] | null;
  containers: number;
  created: string;
  labels: Record<string, string> | null;
  options?: Record<string, string> | null;
}

/** A container attached to a network. */
export interface NetworkEndpoint {
  id: string;
  name: string;
  ipv4: string;
  ipv6: string;
  mac: string;
}

/** GET /networks/{id}: the summary, attached containers and engine JSON. */
export interface NetworkDetail extends NetworkSummary {
  endpoints: NetworkEndpoint[];
  raw: unknown;
}

export interface NetworkCreate {
  name: string;
  driver: string;
  internal: boolean;
  attachable: boolean;
  enableIPv6: boolean;
  ipam: IPAMConfig[];
  options: Record<string, string>;
  labels: Record<string, string>;
}

export interface NetworkConnect {
  container: string;
  aliases: string[];
  ipv4: string;
  ipv6: string;
}

export const NETWORK_DRIVERS = ["bridge", "macvlan", "ipvlan"] as const;

export function networksKey(hostId: string) {
  return ["networks", hostId];
}

function networksPath(hostId: string) {
  return `${hostPath(hostId)}/networks`;
}

function networkPath(hostId: string, id: string) {
  return `${networksPath(hostId)}/${encodeURIComponent(id)}`;
}

const useListPoll = (hostId: string) => useLivePoll(30_000, 5 * 60_000, hostId);

/** GET /api/hosts/{h}/networks. */
export function useNetworks(hostId: string) {
  return useQuery({
    queryKey: networksKey(hostId),
    queryFn: () => api.get<NetworkSummary[]>(networksPath(hostId)),
    refetchInterval: useListPoll(hostId),
  });
}

export function useNetwork(hostId: string, id: string) {
  return useQuery({
    queryKey: [...networksKey(hostId), id],
    queryFn: () => api.get<NetworkDetail>(networkPath(hostId, id)),
    refetchInterval: useListPoll(hostId),
  });
}

export const networkApi = {
  create: (hostId: string, body: NetworkCreate) =>
    api.post<{ id: string; warnings: string[] }>(networksPath(hostId), body),
  remove: (hostId: string, id: string) => api.del(networkPath(hostId, id)),
  connect: (hostId: string, id: string, body: NetworkConnect) =>
    api.post<void>(`${networkPath(hostId, id)}/connect`, body),
  disconnect: (hostId: string, id: string, container: string, force = false) =>
    api.post<void>(`${networkPath(hostId, id)}/disconnect`, { container, force }),
  prune: (hostId: string) => api.post<PruneReport>(`${networksPath(hostId)}/prune`),
};
