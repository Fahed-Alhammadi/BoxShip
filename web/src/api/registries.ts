// Registries API: queries and calls for /api/registries… (Milestone 4, area
// B3). Types: types.ts. Passwords go to the server only; it never sends
// them back (hasPassword).
import { useQuery } from "@tanstack/react-query";
import { api, send } from "./client";
import { useLivePoll } from "./live";
import type { Registry, RegistryKind, RegistryTestResult } from "./types";

export const registriesKey = ["registries"] as const;

/** Admins: every saved registry; users: the shared ones. */
export function useRegistries(enabled = true) {
  return useQuery({
    queryKey: registriesKey,
    enabled,
    refetchInterval: useLivePoll(60_000, 5 * 60_000),
    queryFn: () => api.get<Registry[]>("/registries"),
  });
}

export const DOCKER_HUB = "docker.io";

/** The kinds, with their fixed address ("" = the user enters one). */
export const REGISTRY_KINDS: {
  kind: RegistryKind;
  label: string;
  address: string;
}[] = [
  { kind: "dockerhub", label: "Docker Hub", address: DOCKER_HUB },
  { kind: "ghcr", label: "GitHub Container Registry", address: "ghcr.io" },
  { kind: "v2", label: "Other registry (v2)", address: "" },
];

export function kindLabel(kind: RegistryKind | string): string {
  return REGISTRY_KINDS.find((k) => k.kind === kind)?.label ?? kind;
}

export interface NewRegistry {
  name: string;
  kind: RegistryKind;
  address?: string;
  username: string;
  password: string;
  shared: boolean;
}

/** Changed fields only. Changing address or username needs password too (the server answers 400 otherwise). */
export interface RegistryPatch {
  name?: string;
  shared?: boolean;
  password?: string;
  address?: string;
  username?: string;
}

/** Test a saved registry (id) or the form's values on one host. */
export type RegistryTestRequest =
  | { hostId: string; id: number }
  | {
      hostId: string;
      kind: RegistryKind;
      address?: string;
      username: string;
      password: string;
    };

const path = (id: number) => `/registries/${encodeURIComponent(String(id))}`;

export function createRegistry(r: NewRegistry) {
  return api.post<Registry>("/registries", r);
}

/** `base` is the registry the form started from (see saveServerSettings). */
export async function updateRegistry(
  base: Registry,
  patch: RegistryPatch,
): Promise<Registry> {
  const res = await send("PATCH", path(base.id), {
    body: JSON.stringify({ ...patch, base }),
    headers: { "Content-Type": "application/json" },
  });
  return (await res.json()) as Registry;
}

export function deleteRegistry(id: number) {
  return api.del(path(id));
}

export function testRegistry(req: RegistryTestRequest) {
  return api.post<RegistryTestResult>("/registries/test", req, { readOnly: true });
}

/** Docker Hub's other names, which docker treats as docker.io. */
const HUB_ALIASES = new Set([
  "docker.io",
  "index.docker.io",
  "registry-1.docker.io",
  "registry.hub.docker.com",
]);

/**
 * The registry address an image reference pulls from, normalised like the
 * server does ("docker.io" for "nginx", host[:port] lowercased), or null
 * for an empty reference.
 */
export function registryOf(ref: string): string | null {
  const r = ref.trim();
  if (!r || /\s/.test(r)) return null;
  const slash = r.indexOf("/");
  if (slash < 0) return DOCKER_HUB;
  const first = r.slice(0, slash);
  // Like docker: the first part is a registry when it has a dot or a port,
  // is "localhost", or has upper-case letters (repositories cannot).
  const isHost =
    first.includes(".") ||
    first.includes(":") ||
    first === "localhost" ||
    first !== first.toLowerCase();
  if (!isHost) return DOCKER_HUB;
  const host = first.toLowerCase();
  return HUB_ALIASES.has(host) ? DOCKER_HUB : host;
}

/** The saved registry (from the caller's list, so usable by them) a pull of ref signs in to. */
export function registryFor(
  ref: string,
  list: readonly Registry[] | undefined,
): Registry | undefined {
  const addr = registryOf(ref);
  if (!addr || !Array.isArray(list)) return undefined;
  return list.find((r) => typeof r?.address === "string" && r.address === addr);
}
