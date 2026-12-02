// Test fixtures for the metrics views (imported by tests only).
import type { ReactElement } from "react";
import { createElement } from "react";
import type { ContainerPoint, ContainerRow, HostPoint, HostSummary, User } from "../../api/types";
import { AuthContext, type AuthContextValue } from "../../auth/context";

export const GiB = 1024 ** 3;
export const T0 = Date.UTC(2026, 11, 1, 10, 0) / 1000;

export function hostPoint(t: number, over: Partial<HostPoint> = {}): HostPoint {
  return {
    t,
    cpu: 42,
    load1: 0.5,
    memUsed: 6 * GiB,
    memTotal: 8 * GiB,
    swapUsed: 0,
    swapTotal: 2 * GiB,
    netRx: 2048,
    netTx: 1024,
    diskUsed: 95 * GiB,
    diskTotal: 100 * GiB,
    running: 3,
    ...over,
  };
}

export function containerPoint(t: number, over: Partial<ContainerPoint> = {}): ContainerPoint {
  return { t, cpu: 12.5, memUsed: 256 * 1024 ** 2, memLimit: GiB, netRx: 100, netTx: 50, blkRead: 0, blkWrite: 4096, ...over };
}

export function hostSummary(hostId: string, over: Partial<HostSummary> = {}): HostSummary {
  return {
    hostId,
    latest: hostPoint(T0),
    cpu: [10, 20, 42],
    mem: [70, 72, 75],
    disk: [{ path: "/var/lib/docker", used: 95 * GiB, total: 100 * GiB, at: T0 }],
    running: 3,
    stopped: 1,
    gpus: 0,
    notes: [],
    ...over,
  };
}

export function containerRow(name: string, cpu: number | null, mem: number | null, over: Partial<ContainerRow> = {}): ContainerRow {
  return {
    name,
    containerId: name + "-id",
    latest: cpu === null && mem === null ? null : containerPoint(T0, { cpu, memUsed: mem }),
    cpu: [1, 2, 3],
    ...over,
  };
}

export const PROC_NOTE = "network traffic needs the host's /proc: add - /proc:/host/proc:ro to the compose file";

export function authValue(isAdmin: boolean): AuthContextValue {
  const user: User = { id: 1, username: "u", isAdmin };
  return {
    state: { status: "authenticated", user },
    login: async () => null,
    loginSecondStep: async () => {},
    loginWithPasskey: async () => {},
    logout: async () => {},
    setUser: () => {},
    refresh: async () => {},
    endSession: () => {},
  };
}

/** Wraps a UI in an AuthContext for a user or an admin. */
export function withAuth(ui: ReactElement, isAdmin: boolean): ReactElement {
  return createElement(AuthContext.Provider, { value: authValue(isAdmin) }, ui);
}

/** A WebSocket stand-in that records instances and lets tests push frames. */
export class MockWebSocket {
  static instances: MockWebSocket[] = [];
  closed = false;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  constructor(public url: string) {
    MockWebSocket.instances.push(this);
  }
  close() {
    this.closed = true;
  }
  receive(v: unknown) {
    this.onmessage?.({ data: JSON.stringify(v) });
  }
  drop(code = 1006) {
    this.onclose?.({ code });
  }
  static last(): MockWebSocket {
    return MockWebSocket.instances[MockWebSocket.instances.length - 1];
  }
}
