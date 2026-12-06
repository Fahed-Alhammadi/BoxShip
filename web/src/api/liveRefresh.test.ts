import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "./client";
import { startLiveRefresh } from "./liveRefresh";

describe("startLiveRefresh", () => {
  let stop: () => void = () => {};
  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 204 })));
  });
  afterEach(() => {
    stop();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("refreshes lists and counts once after a burst of changes, and nothing else", async () => {
    const qc = new QueryClient();
    const spy = vi.spyOn(qc, "invalidateQueries");
    stop = startLiveRefresh(qc, 100);
    await api.post("/hosts/local/images/prune");
    await api.del("/hosts/local/images/abc");
    expect(spy).not.toHaveBeenCalled();
    vi.advanceTimersByTime(100);
    expect(spy).toHaveBeenCalledTimes(1);
    const predicate = spy.mock.calls[0][0]?.predicate as unknown as (q: { queryKey: unknown[] }) => boolean;
    expect(predicate({ queryKey: ["overview", "local"] })).toBe(true);
    expect(predicate({ queryKey: ["images", "local"] })).toBe(true);
    expect(predicate({ queryKey: ["updates", "host", "local"] })).toBe(true);
    expect(predicate({ queryKey: ["branding"] })).toBe(false);
  });

  it("ignores reads and account changes", async () => {
    const qc = new QueryClient();
    const spy = vi.spyOn(qc, "invalidateQueries");
    stop = startLiveRefresh(qc, 100);
    await api.get("/hosts/local/images");
    await api.post("/auth/logout");
    await api.put("/account/profile", {});
    vi.advanceTimersByTime(500);
    expect(spy).not.toHaveBeenCalled();
  });
});
