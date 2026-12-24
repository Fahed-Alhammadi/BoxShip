import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { refreshAll, refreshSoon } from "./refresh";

let qc: QueryClient;
const stops: (() => void)[] = [];

/** A query in use; returns its fetch function. */
function use(key: unknown[], fn = vi.fn(async (): Promise<unknown> => 1)) {
  stops.push(new QueryObserver(qc, { queryKey: key, queryFn: fn, staleTime: Infinity }).subscribe(() => {}));
  return fn;
}

beforeEach(() => {
  vi.useFakeTimers();
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});
afterEach(() => {
  stops.splice(0).forEach((s) => s());
  qc.clear();
  vi.useRealTimers();
});

describe("refreshSoon", () => {
  it("merges a burst into one round and leaves other hosts alone", async () => {
    const here = use(["containers", "local"]);
    const there = use(["containers", "nas"]);
    await vi.advanceTimersByTimeAsync(0);
    refreshSoon(qc, [{ key: ["containers", "local"] }]);
    await vi.advanceTimersByTimeAsync(50);
    refreshSoon(qc, [{ key: ["containers", "local"] }]);
    await vi.advanceTimersByTimeAsync(49);
    expect(here).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(here).toHaveBeenCalledTimes(2);
    expect(there).toHaveBeenCalledTimes(1);
  });

  it("lets a request under way finish, then asks once more", async () => {
    let n = 0;
    const slow = use(["containers", "local"], vi.fn(() => new Promise<unknown>((r) => setTimeout(() => r(++n), 3_000))));
    // Events every second must not keep a slow host from ever answering.
    for (let i = 0; i < 4; i++) {
      refreshSoon(qc, [{ key: ["containers", "local"] }]);
      await vi.advanceTimersByTimeAsync(1_000);
    }
    expect(qc.getQueryData(["containers", "local"])).toBe(1);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(slow.mock.calls.length).toBeGreaterThanOrEqual(2);
    expect(slow.mock.calls.length).toBeLessThanOrEqual(3);
    expect(qc.isFetching()).toBe(0);
  });

  it("only marks expensive reads as old", async () => {
    const disk = use(["disk-usage", "local"]);
    await vi.advanceTimersByTimeAsync(0);
    refreshSoon(qc, [{ key: ["disk-usage", "local"], staleOnly: true }]);
    await vi.advanceTimersByTimeAsync(500);
    expect(disk).toHaveBeenCalledTimes(1);
    expect(qc.getQueryState(["disk-usage", "local"])?.isInvalidated).toBe(true);
  });
});

describe("refreshAll", () => {
  it("leaves the container form, volume folders, disk use and GPU facts alone", async () => {
    const never = [["container-spec", "local", "a"], ["volume-files", "local", "v", ""], ["disk-usage", "local"], ["gpus", "local"], ["adopt-preview", "local", "p"]].map((k) => use(k));
    const lists = [["containers", "local"], ["users"], ["updates", "summary"]].map((k) => use(k));
    await vi.advanceTimersByTimeAsync(0);
    await refreshAll(qc);
    for (const f of never) expect(f).toHaveBeenCalledTimes(1);
    for (const f of lists) expect(f).toHaveBeenCalledTimes(2);
  });
});
