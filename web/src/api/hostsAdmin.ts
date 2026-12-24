// Host management API (admin): add, rename, re-pair, remove, who has access.
import { useQuery } from "@tanstack/react-query";
import { api, send } from "./client";
import { useLivePoll } from "./live";
import type { Host } from "./types";

/** Same rule as the server: 1–64 of letters, digits, space, "_", "." and "-", starting with a letter or digit. */
export const HOST_NAME_RE = /^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$/;

/** Client-side check of a host name; null when valid. */
export function hostNameError(name: string): string | null {
  const n = name.trim();
  if (!n) return "Enter a name.";
  if (!HOST_NAME_RE.test(n))
    return "Use up to 64 letters, digits, spaces, '_', '.' or '-', starting with a letter or digit.";
  return null;
}

/** A join token: shown once, when a host is added or re-paired. */
export interface JoinToken {
  joinToken: string;
  expiresAt: string;
  /** The image the agent snippet uses. */
  image: string;
}

export interface AddedHost extends JoinToken {
  host: Host;
}

export interface AccessUser {
  id: number;
  username: string;
}

export interface AccessTeam {
  id: number;
  name: string;
  members: AccessUser[];
}

export interface HostAccess {
  users: AccessUser[];
  teams: AccessTeam[];
}

function hostUrl(hostId: string): string {
  return `/hosts/${encodeURIComponent(hostId)}`;
}

export function addHost(name: string): Promise<AddedHost> {
  return api.post<AddedHost>("/hosts", { name: name.trim() });
}

export async function renameHost(hostId: string, name: string): Promise<Host> {
  const res = await send("PATCH", hostUrl(hostId), {
    body: JSON.stringify({ name: name.trim() }),
    headers: { "Content-Type": "application/json" },
  });
  return (await res.json()) as Host;
}

/** Sets the address the host's published ports are opened at; "" clears it. */
export function setHostAddress(hostId: string, address: string): Promise<Host> {
  return api.put<Host>(`${hostUrl(hostId)}/address`, { address: address.trim() });
}

/** New join token; the host's current agent key is revoked and its agent disconnected. */
export function repairHost(hostId: string): Promise<JoinToken> {
  return api.post<JoinToken>(`${hostUrl(hostId)}/token`);
}

export function removeHost(hostId: string): Promise<void> {
  return api.del(hostUrl(hostId));
}

export function useHostAccess(hostId: string, enabled = true) {
  return useQuery({
    queryKey: ["host-access", hostId],
    refetchInterval: useLivePoll(60_000, false),
    queryFn: () => api.get<HostAccess>(`${hostUrl(hostId)}/access`),
    enabled,
  });
}
