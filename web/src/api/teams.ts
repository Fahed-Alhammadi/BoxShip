// Teams API (admin only).
import { useQuery } from "@tanstack/react-query";
import { api, send } from "./client";
import { useLivePoll } from "./live";
import type { UserRef } from "./users";

export interface Team {
  id: number;
  name: string;
  createdAt: string;
  memberIds: number[];
  /** Hosts every member may use. */
  hostIds: string[];
  /** Versions of memberIds and hostIds; sent back when replacing them (409 if someone changed them meanwhile). */
  membersVersion: string;
  hostsVersion: string;
}

/** The team being changed, as this page knows it (409 when the id now has another name). */
export interface TeamRef {
  id: number;
  name: string;
}

/** Same rule as the server: 1–64 letters, digits, spaces, _ . -, starting with a letter or digit. */
export const TEAM_NAME_RE = /^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$/;

export const teamsKey = ["teams"];

/** Client-side check of a team name (already trimmed); null when valid. */
export function teamNameError(name: string): string | null {
  if (!name) return "Enter a name.";
  if (!TEAM_NAME_RE.test(name) || name !== name.trim())
    return "Use 1–64 letters, digits, spaces, '_', '.' or '-', starting with a letter or digit.";
  return null;
}

export function useTeams(enabled = true) {
  return useQuery({ queryKey: teamsKey, enabled, refetchInterval: useLivePoll(60_000, 5 * 60_000), queryFn: () => api.get<Team[]>("/teams") });
}

/** `/teams/<id><suffix>?expectName=<name>[&extra]` */
function teamPath(t: TeamRef, suffix = "", extra = ""): string {
  return `/teams/${encodeURIComponent(String(t.id))}${suffix}?expectName=${encodeURIComponent(t.name)}${extra}`;
}

export function createTeam(name: string) {
  return api.post<Team>("/teams", { name });
}

export async function renameTeam(t: TeamRef, name: string) {
  const res = await send("PATCH", teamPath(t), {
    body: JSON.stringify({ name }),
    headers: { "Content-Type": "application/json" },
  });
  return (await res.json()) as Team;
}

export function deleteTeam(t: TeamRef) {
  return api.del(teamPath(t));
}

/** Replaces all members; `version` is the membersVersion they were read with. */
export function setTeamMembers(t: TeamRef, userIds: number[], version: string) {
  return api.put<Team>(teamPath(t, "/members"), { userIds, version });
}

/** Replaces the team's hosts; `version` is the hostsVersion they were read with. */
export function setTeamHosts(t: TeamRef, hostIds: string[], version: string) {
  return api.put<Team>(teamPath(t, "/hosts"), { hostIds, version });
}

/** Adds or removes one member without touching the others (idempotent). */
export function setTeamMember(t: TeamRef, user: UserRef, member: boolean) {
  const path = teamPath(t, `/members/${encodeURIComponent(String(user.id))}`, `&expectUsername=${encodeURIComponent(user.username)}`);
  return member ? api.put<Team>(path) : api.del<Team>(path);
}
