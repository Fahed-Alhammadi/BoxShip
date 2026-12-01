import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";
import { availableRanges, backoffSeconds, isProcNote, LIVE_WINDOW, useHostLive } from "./metrics";
import { hostPoint, MockWebSocket, T0 } from "../components/metrics/fixtures";

beforeEach(() => {
  MockWebSocket.instances = [];
  vi.stubGlobal("WebSocket", MockWebSocket);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

function setHidden(hidden: boolean) {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => (hidden ? "hidden" : "visible") });
  document.dispatchEvent(new Event("visibilitychange"));
}

describe("metrics helpers", () => {
  it("offers only ranges inside the retention, and always 1 h", () => {
    expect(availableRanges(24).map((r) => r.value)).toEqual(["1h", "6h", "24h"]);
    expect(availableRanges(168).map((r) => r.value)).toEqual(["1h", "6h", "24h", "72h", "168h"]);
    expect(availableRanges(1).map((r) => r.value)).toEqual(["1h"]);
    expect(availableRanges(0).map((r) => r.value)).toEqual(["1h"]);
  });

  it("backs off 1, 2, 4 … up to 30 s", () => {
    expect([1, 2, 3, 4, 5, 6, 9].map(backoffSeconds)).toEqual([1, 2, 4, 8, 16, 30, 30]);
  });

  it("recognises the /proc note", () => {
    expect(isProcNote("add - /proc:/host/proc:ro")).toBe(true);
    expect(isProcNote("update the agent")).toBe(false);
  });
});

describe("useHostLive", () => {
  afterEach(() => setHidden(false));

  it("connects to the host's socket and keeps a window of samples", () => {
    const { result, unmount } = renderHook(() => useHostLive("a b"));
    const ws = MockWebSocket.last();
    expect(ws.url).toBe(`ws://${location.host}/api/hosts/a%20b/metrics/live`);
    expect(result.current.status).toBe("connecting");
    act(() => ws.receive({ type: "sample", source: "host", ...hostPoint(T0, { cpu: 7 }) }));
    expect(result.current.status).toBe("live");
    expect(result.current.latest?.cpu).toBe(7);
    expect(result.current.latest).not.toHaveProperty("type");
    act(() => {
      for (let i = 0; i < LIVE_WINDOW + 5; i++) ws.receive({ type: "sample", source: "host", ...hostPoint(T0 + i, { cpu: i }) });
    });
    expect(result.current.samples).toHaveLength(LIVE_WINDOW);
    expect(result.current.latest?.cpu).toBe(LIVE_WINDOW + 4);
    act(() => ws.receive("not json"));
    unmount();
    expect(ws.closed).toBe(true);
  });

  it("shows the server's error and reconnects with backoff", () => {
    vi.useFakeTimers();
    const { result, unmount } = renderHook(() => useHostLive("h"));
    const ws = MockWebSocket.last();
    act(() => ws.receive({ type: "error", message: "update the agent to see host metrics" }));
    expect(result.current.status).toBe("error");
    expect(result.current.message).toBe("update the agent to see host metrics");
    act(() => ws.drop());
    expect(result.current.status).toBe("retrying");
    expect(result.current.retryIn).toBe(1);
    expect(result.current.message).toBe("update the agent to see host metrics");
    act(() => vi.advanceTimersByTime(1000));
    expect(MockWebSocket.instances).toHaveLength(2);
    act(() => MockWebSocket.last().drop(1013));
    expect(result.current.retryIn).toBe(2);
    expect(result.current.message).toMatch(/Too many live views/);
    unmount();
    act(() => vi.advanceTimersByTime(60_000));
    expect(MockWebSocket.instances).toHaveLength(2);
  });

  it("does not connect when disabled, and pauses while the page is hidden", () => {
    const off = renderHook(() => useHostLive("h", false));
    expect(off.result.current.status).toBe("off");
    expect(MockWebSocket.instances).toHaveLength(0);
    off.unmount();

    const { result } = renderHook(() => useHostLive("h"));
    const ws = MockWebSocket.last();
    act(() => setHidden(true));
    expect(result.current.status).toBe("paused");
    expect(ws.closed).toBe(true);
    act(() => setHidden(false));
    expect(MockWebSocket.instances).toHaveLength(2);
  });
});
