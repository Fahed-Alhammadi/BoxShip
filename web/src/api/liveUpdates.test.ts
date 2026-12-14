import { describe, expect, it, vi } from "vitest";
import { QueryClient } from "@tanstack/react-query";
import { applyLiveEvent, parseLiveEvent } from "./liveUpdates";

function refreshed(ev: Parameters<typeof applyLiveEvent>[1]): string[] {
  const qc = new QueryClient();
  const spy = vi.spyOn(qc, "invalidateQueries");
  applyLiveEvent(qc, ev);
  return spy.mock.calls.map((c) => JSON.stringify((c[0] as { queryKey: unknown[] }).queryKey));
}

describe("parseLiveEvent", () => {
  it("keeps known events and drops the rest", () => {
    expect(parseLiveEvent('{"type":"job","hostId":"local","jobId":"a","ended":true}')).toEqual({
      type: "job",
      hostId: "local",
      jobId: "a",
      ended: true,
    });
    expect(parseLiveEvent('{"type":"other"}')).toBeNull();
    expect(parseLiveEvent("not json")).toBeNull();
    expect(parseLiveEvent("null")).toBeNull();
  });
});

describe("applyLiveEvent", () => {
  it("a check refreshes the host's results, and its jobs once it ends", () => {
    const started = refreshed({ type: "check", hostId: "local", checking: true });
    expect(started).toContain('["updates","host","local"]');
    expect(started).not.toContain('["updates","host","local","jobs"]');
    expect(refreshed({ type: "check", hostId: "local", checking: false })).toContain('["updates","host","local","jobs"]');
  });

  it("a job start shows the running job at once", () => {
    const keys = refreshed({ type: "job", hostId: "local", jobId: "j1", ended: false });
    expect(keys).toContain('["updates","host","local","jobs"]');
    expect(keys).toContain('["updates","job","j1"]');
    expect(keys).not.toContain('["containers","local"]');
  });

  it("a job end refreshes every update view and the host's lists", () => {
    const keys = refreshed({ type: "job", hostId: "nas", jobId: "j1", ended: true });
    for (const k of ['["updates"]', '["containers","nas"]', '["stacks","nas"]', '["images","nas"]', '["overview","nas"]']) {
      expect(keys).toContain(k);
    }
  });

  it("a resync refreshes everything about updates", () => {
    expect(refreshed({ type: "resync" })).toEqual(['["updates"]']);
  });
});
