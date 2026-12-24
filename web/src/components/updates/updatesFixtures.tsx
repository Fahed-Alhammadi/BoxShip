// Test fixtures of the update UI (types exactly as api/types.ts).
import type { ReactNode } from "react";
import type { HostUpdates, StackRollback, SystemUpdate, UpdateJob, UpdateTarget, UpdatesSummary } from "../../api/types";
import { AuthContext, type AuthContextValue } from "../../auth/context";

export const B4_ID_WEB = "a".repeat(64);
export const B4_ID_DB = "c".repeat(64);
export const B4_ID_SELF = "e".repeat(64);
export const B4_LOCAL = "sha256:" + "1".repeat(64);
export const B4_REMOTE = "sha256:" + "2".repeat(64);
export const B4_JOB = "0123456789abcdef";

export function b4Target(over: Partial<UpdateTarget> = {}): UpdateTarget {
  return {
    hostId: "local",
    imageRef: "docker.io/library/nginx:1.27",
    imageId: "sha256:" + "b".repeat(64),
    status: "available",
    localDigest: B4_LOCAL,
    remoteDigest: B4_REMOTE,
    source: "hub",
    checkedAt: "2026-12-01T10:00:00Z",
    containers: [{ id: B4_ID_WEB, name: "web", managed: false, protected: false, state: "running" }],
    ...over,
  };
}

export function b4HostUpdates(targets: UpdateTarget[], over: Partial<HostUpdates["summary"]> = {}): HostUpdates {
  return {
    summary: {
      hostId: "local",
      available: targets.filter((t) => t.status === "available" || t.status === "pulled").length,
      stacks: 0,
      notCheckable: 0,
      errors: 0,
      lastRun: "2026-12-01T10:00:00Z",
      nextRun: "2026-12-01T16:00:00Z",
      running: false,
      ...over,
    },
    targets,
  };
}

export const b4StackRollback = (services: string[], over: Partial<StackRollback> = {}): StackRollback => ({
  stack: "blog",
  at: "2026-12-03T09:00:00Z",
  expires: "2026-12-10T09:00:00Z",
  services: services.map((service) => ({
    service,
    imageRef: "docker.io/library/postgres:17",
    fromImageId: "sha256:" + "b".repeat(64),
    toImageId: "sha256:" + "0".repeat(64),
  })),
  ...over,
});

export function b4Summary(over: Partial<UpdatesSummary> = {}): UpdatesSummary {
  return {
    enabled: true,
    intervalHours: 6,
    total: 3,
    hosts: [
      { hostId: "local", available: 0, stacks: 0, notCheckable: 1, errors: 0, running: false },
      { hostId: "bbbbbbbbbbbb", available: 3, stacks: 1, notCheckable: 0, errors: 2, running: false, lastRun: "2026-12-01T10:00:00Z" },
    ],
    boxShip: { current: "1.0.0" },
    ...over,
  };
}

export function b4Job(over: Partial<UpdateJob> = {}): UpdateJob {
  return {
    id: B4_JOB,
    kind: "container",
    hostId: "local",
    target: "web",
    status: "running",
    steps: [{ at: "2026-12-01T10:00:00Z", level: "info", text: "Pulling nginx@sha256:2222" }],
    startedBy: 1,
    startedAt: "2026-12-01T10:00:00Z",
    ...over,
  };
}

export function b4System(over: Partial<SystemUpdate> = {}): SystemUpdate {
  return {
    supported: true,
    current: {
      version: "1.0.0",
      imageRef: "ghcr.io/fahed-alhammadi/boxship:latest",
      imageId: "sha256:" + "d".repeat(64),
      digest: B4_LOCAL,
    },
    agents: [],
    ...over,
  };
}

export function b4Auth(isAdmin: boolean): AuthContextValue {
  return {
    state: { status: "authenticated", user: { id: 1, username: "u", isAdmin } },
    login: async () => null,
    loginSecondStep: async () => {},
    loginWithPasskey: async () => {},
    logout: async () => {},
    setUser: () => {},
    refresh: async () => {},
    endSession: () => {},
  };
}

export function B4AuthAs({ admin, children }: { admin: boolean; children: ReactNode }) {
  return <AuthContext.Provider value={b4Auth(admin)}>{children}</AuthContext.Provider>;
}

/** The calls of a fetch mock to a method and path. */
export function b4Calls(fn: { mock: { calls: unknown[][] } }, method: string, path: string): RequestInit[] {
  return fn.mock.calls
    .filter(([url, init]) => String(url) === path && ((init as RequestInit | undefined)?.method ?? "GET") === method)
    .map(([, init]) => (init ?? {}) as RequestInit);
}
