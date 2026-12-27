// Test fixtures for the users and teams pages.
import { Route, Routes } from "react-router";
import type { Team } from "../../api/teams";
import type { Host } from "../../api/types";
import type { AdminUser } from "../../api/users";
import { AuthProvider } from "../../auth/AuthProvider";
import { ToastArea } from "../../components/ToastArea";
import { jsonResponse, mockFetch, renderWithProviders, type Handler, sentOf } from "../../test-utils";
import { TeamDetailPage } from "./TeamDetailPage";
import { UserDetailPage } from "./UserDetailPage";
import { UsersPage } from "./UsersPage";

export function testUser(over: Partial<AdminUser> & { id: number; username: string }): AdminUser {
  return {
    firstName: "",
    lastName: "",
    email: "",
    isAdmin: false,
    mustChangePassword: false,
    twoFactorEnabled: false,
    passkeys: 0,
    createdAt: "2026-11-01T00:00:00Z",
    teamIds: [],
    hostIds: [],
    ...over,
    hostsVersion: over.hostsVersion ?? "hv-" + (over.hostIds ?? []).join(","),
  };
}

const engine = { version: "27.0", apiVersion: "1.47", os: "linux", arch: "amd64" };

export function testTeam(over: Partial<Team> & { id: number; name: string }): Team {
  return {
    createdAt: "2026-11-01T00:00:00Z",
    memberIds: [],
    hostIds: [],
    ...over,
    // Versions follow the lists unless given.
    membersVersion: over.membersVersion ?? "mv-" + (over.memberIds ?? []).join(","),
    hostsVersion: over.hostsVersion ?? "hv-" + (over.hostIds ?? []).join(","),
  };
}

export const testHosts: Host[] = [
  { id: "local", name: "local", kind: "local", status: "online", error: "", engine, selfContainerId: "s".repeat(64) } as Host,
  { id: "aaaaaaaaaaaa", name: "nas", kind: "agent", status: "online", error: "", engine } as Host,
  {
    id: "bbbbbbbbbbbb",
    name: "same-box",
    kind: "agent",
    status: "online",
    error: "",
    engine,
    protectedContainerIds: ["s".repeat(64)],
  } as Host,
];

export interface UsersWorld {
  me: AdminUser;
  users: AdminUser[];
  teams: Team[];
  /** Extra handler tried first with the path (query removed); return undefined to fall through. */
  extra?: (path: string, init: RequestInit, query: URLSearchParams) => Response | undefined;
}

/** Renders the users routes as `me` with a fake API over `world`. */
export function renderUsers(world: UsersWorld, route: string) {
  const handler: Handler = (url, init) => {
    const [path, qs = ""] = url.split("?");
    const hit = world.extra?.(path, init, new URLSearchParams(qs));
    if (hit) return hit;
    const method = init.method ?? "GET";
    if (url === "/api/auth/me")
      return jsonResponse(200, { user: { id: world.me.id, username: world.me.username, isAdmin: world.me.isAdmin }, csrfToken: "t" });
    if (url === "/api/users" && method === "GET") return jsonResponse(200, world.users);
    if (url === "/api/teams" && method === "GET") return jsonResponse(200, world.teams);
    if (url === "/api/hosts" && method === "GET") return jsonResponse(200, testHosts);
    return jsonResponse(404, { error: "not found" });
  };
  const fetchFn = mockFetch(handler);
  renderWithProviders(
    <AuthProvider>
      <ToastArea />
      <Routes>
        <Route path="/settings/users" element={<UsersPage />} />
        <Route path="/settings/users/:userId" element={<UserDetailPage />} />
        <Route path="/settings/teams/:teamId" element={<TeamDetailPage />} />
        <Route path="/settings" element={<p>Settings home</p>} />
      </Routes>
    </AuthProvider>,
    route,
  );
  return fetchFn;
}

/** The calls made with a method other than GET, as [method, url, body]. */
export function writes(fetchFn: ReturnType<typeof mockFetch>): [string, string, unknown][] {
  return fetchFn.mock.calls
    .filter(([, init]) => init?.method && init.method !== "GET")
    .map(([url, init]) => [init!.method!, String(url), init!.body ? (init!.method === "PATCH" && /^\/api\/users\/\d+\?/.test(String(url)) ? sentOf(init!.body) : JSON.parse(String(init!.body))) : undefined]);
}
