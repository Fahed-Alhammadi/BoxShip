import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { FakeEventSource, setVisibility } from "../test-utils";
import { currentLive, noteReachable, resetLive, useRunningStacks } from "./live";
import { matches } from "./refresh";
import { DEAD_MS, HIDDEN_CLOSE_MS, parseLiveEvent, refreshesForEvent, startLiveStream, type LiveEvent } from "./liveUpdates";
import type { Host } from "./types";

/** Which of the given queries an event fetches again. */
function touched(ev: LiveEvent, hosts?: Host[]) {
  const list = refreshesForEvent(ev, hosts).filter((r) => !r.staleOnly);
  return (key: unknown[], data?: unknown) =>
    list.some((r) => matches(r, { queryKey: key, state: { data } } as unknown as Parameters<typeof matches>[1]));
}

describe("parseLiveEvent", () => {
  it("keeps known messages and drops the rest", () => {
    expect(parseLiveEvent('{"type":"job","hostId":"local","jobId":"a","ended":true}')).toEqual({ type: "job", hostId: "local", jobId: "a", ended: true });
    expect(parseLiveEvent('{"type":"hello","version":"1.22.0"}')).toEqual({ type: "hello", version: "1.22.0" });
    for (const bad of ['{"type":"other"}', "not json", "null", '{"type":"engine","kinds":["image"]}', '{"type":"engine","hostId":"a"}', '{"type":"stack"}'])
      expect(parseLiveEvent(bad)).toBeNull();
  });
});

describe("what an event refreshes", () => {
  it("a check: the host's results, and its jobs once it ends", () => {
    const started = touched({ type: "check", hostId: "local", checking: true });
    expect(started(["updates", "host", "local"])).toBe(true);
    expect(started(["updates", "host", "local", "jobs"])).toBe(false);
    expect(touched({ type: "check", hostId: "local", checking: false })(["updates", "host", "local", "jobs"])).toBe(true);
  });

  it("a job: its own views at the start, the host's lists at the end", () => {
    const start = touched({ type: "job", hostId: "nas", jobId: "j1", ended: false });
    expect(start(["updates", "job", "j1"])).toBe(true);
    expect(start(["containers", "nas"])).toBe(false);
    const end = touched({ type: "job", hostId: "nas", jobId: "j1", ended: true });
    for (const f of ["containers", "stacks", "images", "overview"]) expect(end([f, "nas"])).toBe(true);
    expect(end(["containers", "local"])).toBe(false);
  });

  it("containers: every list that counts them, and only the open page of a named one", () => {
    const id = "a".repeat(64);
    const t = touched({ type: "engine", hostId: "nas", kinds: ["container"], ids: [id] });
    for (const f of ["containers", "stacks", "overview", "networks", "volumes", "images"]) expect(t([f, "nas"])).toBe(true);
    expect(t(["containers", "local"])).toBe(false);
    expect(t(["container", "nas", id], { Id: id })).toBe(true);
    // The address may hold a name or a short ID.
    expect(t(["container", "nas", "web"], { Id: id })).toBe(true);
    expect(t(["container", "nas", "b".repeat(64)], { Id: "b".repeat(64) })).toBe(false);
    expect(touched({ type: "engine", hostId: "nas", kinds: ["container"] })(["container", "nas", "x"], { Id: "x" })).toBe(true);
  });

  it("never the container form, a volume's folder, disk use or GPU facts", () => {
    const t = touched({ type: "engine", hostId: "nas", kinds: ["container", "image", "network", "volume"] });
    for (const k of [["container-spec", "nas", "a"], ["volume-files", "nas", "v", ""], ["disk-usage", "nas"], ["gpus", "nas"]]) expect(t(k)).toBe(false);
  });

  it("a host: the hosts list, and everything about it when it comes back", () => {
    const list = (status: string) => [{ id: "nas", status }] as Host[];
    const back = touched({ type: "host", hostId: "nas", status: "online" }, list("offline"));
    expect(back(["hosts"])).toBe(true);
    expect(back(["containers", "nas"])).toBe(true);
    expect(touched({ type: "host", hostId: "nas", status: "online" }, list("online"))(["containers", "nas"])).toBe(false);
    expect(touched({ type: "host", hostId: "nas", status: "offline" }, list("online"))(["containers", "nas"])).toBe(false);
    // The first messages of a stream may come before the hosts list has loaded.
    expect(touched({ type: "host", hostId: "nas", status: "online" })(["containers", "nas"])).toBe(false);
  });

  it("the app's own lists", () => {
    const users = touched({ type: "app", area: "users" });
    for (const k of ["users", "teams", "host-access"]) expect(users([k])).toBe(true);
    expect(touched({ type: "app", area: "registries" })(["registries"])).toBe(true);
    expect(touched({ type: "app", area: "settings" })(["settings", "server"])).toBe(true);
    expect(touched({ type: "app", area: "backups" })(["system", "backups"])).toBe(true);
    expect(touched({ type: "app", area: "templates" })(["templates"])).toBe(true);
    expect(refreshesForEvent({ type: "app", area: "later" })).toEqual([]);
    expect(touched({ type: "stack", hostId: "nas", name: "web", running: true })(["stacks", "nas", "stack", "web"])).toBe(true);
    expect(touched({ type: "hosts" })(["hosts"])).toBe(true);
    expect(touched({ type: "me" })(["account", "passkeys"])).toBe(true);
  });
});

describe("startLiveStream", () => {
  let qc: QueryClient;
  let stops: (() => void)[];
  let list: ReturnType<typeof vi.fn>;
  const onMe = vi.fn();

  beforeEach(async () => {
    vi.useFakeTimers();
    resetLive();
    onMe.mockReset();
    setVisibility("visible");
    FakeEventSource.instances = [];
    vi.stubGlobal("EventSource", FakeEventSource);
    qc = new QueryClient();
    list = vi.fn(async () => 1);
    stops = [new QueryObserver(qc, { queryKey: ["images", "local"], queryFn: list as () => Promise<number>, staleTime: Infinity }).subscribe(() => {})];
    await vi.advanceTimersByTimeAsync(0);
    stops.push(startLiveStream(qc, onMe));
  });
  afterEach(() => {
    stops.forEach((s) => s());
    setVisibility("visible");
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  const last = () => FakeEventSource.last();
  const hello = { type: "hello", version: "1.22.0" };

  it("is live once the server has said something, and then refreshes by event", async () => {
    last().onopen?.();
    expect(currentLive().state).toBe("reconnecting");
    last().receive(hello);
    expect(currentLive().state).toBe("live");
    await vi.advanceTimersByTimeAsync(1_000);
    expect(list).toHaveBeenCalledTimes(1);
    last().receive({ type: "engine", hostId: "local", kinds: ["image"] });
    await vi.advanceTimersByTimeAsync(200);
    expect(list).toHaveBeenCalledTimes(2);
  });

  it("remembers on which stacks an operation runs, until messages were lost", async () => {
    const { result, unmount } = renderHook(() => useRunningStacks("local"));
    last().receive(hello);
    act(() => last().receive({ type: "stack", hostId: "local", name: "web", running: true }));
    expect([...result.current]).toEqual(["web"]);
    act(() => last().receive({ type: "stack", hostId: "local", name: "web", running: false }));
    expect([...result.current]).toEqual([]);
    act(() => last().receive({ type: "stack", hostId: "local", name: "web", running: true }));
    act(() => last().receive({ type: "resync" }));
    expect([...result.current]).toEqual([]);
    unmount();
  });

  it("opens again after a break, waiting longer each time, and catches up", async () => {
    last().receive(hello);
    last().fail();
    expect(currentLive().state).toBe("reconnecting");
    expect(onMe).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(FakeEventSource.instances).toHaveLength(2);
    last().fail();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(FakeEventSource.instances).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(FakeEventSource.instances).toHaveLength(3);
    expect(list).toHaveBeenCalledTimes(1);
    last().receive(hello);
    await vi.advanceTimersByTimeAsync(0);
    expect(currentLive().state).toBe("live");
    expect(list).toHaveBeenCalledTimes(2);
  });

  it("does not sit out the wait when the server answers again", async () => {
    for (let i = 0; i < 4; i++) {
      last().fail();
      await vi.advanceTimersByTimeAsync([1_000, 2_000, 5_000, 0][i]);
    }
    const n = FakeEventSource.instances.length;
    noteReachable(false);
    expect(currentLive().state).toBe("offline");
    noteReachable(true);
    expect(FakeEventSource.instances).toHaveLength(n + 1);
  });

  it("treats a silent connection as dead", async () => {
    last().receive(hello);
    await vi.advanceTimersByTimeAsync(25_000);
    last().receive({ type: "ping" });
    await vi.advanceTimersByTimeAsync(DEAD_MS - 5_000);
    expect(FakeEventSource.instances).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(20_000);
    expect(FakeEventSource.instances[0].closed).toBe(true);
    expect(FakeEventSource.instances.length).toBeGreaterThan(1);
  });

  it("gives the connection back while the tab is hidden, and catches up when it is shown", async () => {
    last().receive(hello);
    setVisibility("hidden");
    await vi.advanceTimersByTimeAsync(HIDDEN_CLOSE_MS - 1);
    expect(last().closed).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(last().closed).toBe(true);
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    expect(FakeEventSource.instances).toHaveLength(1);
    const before = list.mock.calls.length;
    setVisibility("visible");
    expect(FakeEventSource.instances).toHaveLength(2);
    last().receive(hello);
    await vi.advanceTimersByTimeAsync(0);
    expect(list.mock.calls.length).toBeGreaterThan(before);
  });

  /** A query that React Query reads again when the tab comes back (it is old at once), as most lists are. */
  function staleList(read: () => Promise<number>) {
    const fn = vi.fn(read);
    qc.mount();
    stops.push(() => qc.unmount(), new QueryObserver(qc, { queryKey: ["volumes", "local"], queryFn: fn, staleTime: 0 }).subscribe(() => {}));
    return fn;
  }
  async function hideAndShow() {
    last().receive(hello);
    setVisibility("hidden");
    await vi.advanceTimersByTimeAsync(HIDDEN_CLOSE_MS + 60_000);
    setVisibility("visible");
  }

  it.each([10, 200])("reads a list once when the tab comes back, also while it is being read (%i ms)", async (took) => {
    const fn = staleList(() => new Promise((r) => setTimeout(() => r(1), took)));
    await vi.advanceTimersByTimeAsync(1_000);
    await hideAndShow();
    const before = fn.mock.calls.length;
    await vi.advanceTimersByTimeAsync(50);
    last().receive(hello);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(fn.mock.calls.length - before).toBe(0);
    expect(list).toHaveBeenCalledTimes(2); // not old by itself: only the stream reads it again
  });

  it("reads everything again when the stream came back late", async () => {
    const fn = staleList(async () => 1);
    await vi.advanceTimersByTimeAsync(1_000);
    await hideAndShow();
    await vi.advanceTimersByTimeAsync(5_000); // changes in this time were not announced
    const before = fn.mock.calls.length;
    last().receive(hello);
    await vi.advanceTimersByTimeAsync(0);
    expect(fn.mock.calls.length).toBe(before + 1);
  });

  it("keeps the connection for a short look at another tab", async () => {
    last().receive(hello);
    setVisibility("hidden");
    await vi.advanceTimersByTimeAsync(HIDDEN_CLOSE_MS - 1_000);
    setVisibility("visible");
    await vi.advanceTimersByTimeAsync(HIDDEN_CLOSE_MS);
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(last().closed).toBe(false);
  });

  it("reads the user again on me, everything on resync, and notes a new version", async () => {
    last().receive(hello);
    last().receive({ type: "me" });
    expect(onMe).toHaveBeenCalledTimes(1);
    last().receive({ type: "resync" });
    await vi.advanceTimersByTimeAsync(0);
    expect(list).toHaveBeenCalledTimes(2);
    last().receive({ type: "hello", version: "1.23.0" });
    expect(currentLive().newVersion).toBe("1.23.0");
  });
});
