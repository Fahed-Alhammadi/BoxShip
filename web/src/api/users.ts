// Users API (admin only).
import { useQuery } from "@tanstack/react-query";
import { api, send } from "./client";
import { useLivePoll } from "./live";

/** A user as administrators see it. */
export interface AdminUser {
  id: number;
  username: string;
  /** Optional profile details ("" when unset). */
  firstName: string;
  lastName: string;
  email: string;
  isAdmin: boolean;
  mustChangePassword: boolean;
  twoFactorEnabled: boolean;
  /** How many passkeys the user has. */
  passkeys: number;
  createdAt: string;
  /** Teams the user belongs to. */
  teamIds: number[];
  /** Hosts granted to the user directly (team grants are on the teams). */
  hostIds: string[];
  /** Version of hostIds; sent back when replacing them (409 if someone changed them meanwhile). */
  hostsVersion: string;
}

export interface NewUser {
  username: string;
  password: string;
  isAdmin: boolean;
  firstName?: string;
  lastName?: string;
  email?: string;
}

/** The profile details an administrator may set on any user. */
export interface UserProfile {
  firstName: string;
  lastName: string;
  email: string;
}

/** Same rule as the server: 1–64 letters, digits, _ . @ -, starting with a letter or digit. */
export const USERNAME_RE = /^[A-Za-z0-9][A-Za-z0-9_.@-]{0,63}$/;
export const MIN_PASSWORD_LENGTH = 12;
export const MAX_PASSWORD_BYTES = 1024;
const PLACEHOLDER_PASSWORD = "change-me-to-a-long-password";

export const usersKey = ["users"];

/** Client-side check of a username; null when valid. */
export function usernameError(name: string): string | null {
  if (!name) return "Enter a username.";
  if (!USERNAME_RE.test(name))
    return "Use 1–64 letters, digits, '_', '.', '@' or '-', starting with a letter or digit.";
  return null;
}

/** Client-side check of a new password; null when valid. */
export function passwordError(pw: string): string | null {
  if ([...pw].length < MIN_PASSWORD_LENGTH) return `Use at least ${MIN_PASSWORD_LENGTH} characters.`;
  if (new TextEncoder().encode(pw).length > MAX_PASSWORD_BYTES) return `Use at most ${MAX_PASSWORD_BYTES} bytes.`;
  if (pw === PLACEHOLDER_PASSWORD) return "Choose a password, not the example value.";
  return null;
}

const PASSWORD_ALPHABET = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789";

/** A random 20-character password (no look-alike characters), from the browser's CSPRNG. */
export function generatePassword(length = 20): string {
  const out: string[] = [];
  const limit = 256 - (256 % PASSWORD_ALPHABET.length); // rejection sampling: no modulo bias
  while (out.length < length) {
    for (const b of crypto.getRandomValues(new Uint8Array(length * 2))) {
      if (b < limit && out.length < length) out.push(PASSWORD_ALPHABET[b % PASSWORD_ALPHABET.length]);
    }
  }
  return out.join("");
}

export function useUsers(enabled = true) {
  return useQuery({ queryKey: usersKey, enabled, refetchInterval: useLivePoll(60_000, 5 * 60_000), queryFn: () => api.get<AdminUser[]>("/users") });
}

/**
 * The user being changed, as this page knows it. The server refuses (409)
 * when the id now belongs to another name: renamed, or deleted and reused.
 */
export interface UserRef {
  id: number;
  username: string;
}

/** `/users/<id><suffix>?expectUsername=<name>` */
function userPath(u: UserRef, suffix = ""): string {
  return `/users/${encodeURIComponent(String(u.id))}${suffix}?expectUsername=${encodeURIComponent(u.username)}`;
}

export function createUser(u: NewUser) {
  return api.post<AdminUser>("/users", u);
}

/** Rename, change the role and/or the profile details (omitted fields stay as they are). `u` is what the form started from (see saveServerSettings). */
export async function updateUser(u: AdminUser, patch: { username?: string; isAdmin?: boolean } & Partial<UserProfile>) {
  const res = await send("PATCH", userPath(u), {
    body: JSON.stringify({ ...patch, base: { username: u.username, isAdmin: u.isAdmin, firstName: u.firstName, lastName: u.lastName, email: u.email } }),
    headers: { "Content-Type": "application/json" },
  });
  return (await res.json()) as AdminUser;
}

/** Sets a new password; the user must change it at next sign-in and is signed out everywhere. */
export function setUserPassword(u: UserRef, password: string) {
  return api.post<void>(userPath(u, "/password"), { password });
}

/** Turns off the user's two-factor sign-in (lost phone); signs them out everywhere. */
export function resetUserTwoFactor(u: UserRef) {
  return api.del(userPath(u, "/two-factor"));
}

/** Removes all of the user's passkeys (lost device); signs them out everywhere. */
export function removeUserPasskeys(u: UserRef) {
  return api.del(userPath(u, "/passkeys"));
}

export function deleteUser(u: UserRef) {
  return api.del(userPath(u));
}

/** Replaces the hosts granted to the user directly; `version` is the hostsVersion they were read with. */
export function setUserHosts(u: UserRef, hostIds: string[], version: string) {
  return api.put<AdminUser>(userPath(u, "/hosts"), { hostIds, version });
}
