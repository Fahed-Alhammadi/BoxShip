import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { currentLive, forgetRunningStacks, noteReachable, noteStackRunning, noteVersion, noteWatching, onServerReturn, resetLive, setStreamPhase, useLivePoll, useRunningStacks } from "./live";

beforeEach(() => resetLive());

describe("live state", () => {
  it("is live with an open stream, reconnecting without one, offline when the server does not answer", () => {
    expect(currentLive()).toMatchObject({ state: "reconnecting", connecting: true });
    setStreamPhase("open");
    expect(currentLive()).toMatchObject({ state: "live", connecting: false });
    setStreamPhase("closed");
    expect(currentLive()).toMatchObject({ state: "reconnecting", connecting: false });
    noteReachable(false);
    expect(currentLive().state).toBe("offline");
    noteReachable(true);
    expect(currentLive().state).toBe("reconnecting");
  });

  it("says when the server answers again", () => {
    const back = vi.fn();
    const off = onServerReturn(back);
    noteReachable(true);
    expect(back).not.toHaveBeenCalled();
    noteReachable(false);
    noteReachable(true);
    expect(back).toHaveBeenCalledTimes(1);
    off();
  });

  it("compares the version with the first one of the same source", () => {
    noteVersion("stream", "1.21.1");
    noteVersion("summary", "v1.21.1");
    noteVersion("stream", "1.21.1");
    expect(currentLive().newVersion).toBeNull();
    noteVersion("stream", "1.22.0");
    expect(currentLive().newVersion).toBe("1.22.0");
  });
});

describe("useLivePoll", () => {
  it("polls slowly while live and fast while the stream is cut or the host is not watched", () => {
    const { result } = renderHook(() => useLivePoll(5_000, 60_000, "nas"));
    expect(result.current).toBe(5_000);
    act(() => setStreamPhase("open"));
    expect(result.current).toBe(60_000);
    act(() => noteWatching("other", false));
    expect(result.current).toBe(60_000);
    act(() => noteWatching("nas", false));
    expect(result.current).toBe(5_000);
    act(() => noteWatching("nas", true));
    expect(result.current).toBe(60_000);
    act(() => setStreamPhase("closed"));
    expect(result.current).toBe(5_000);
  });
});

describe("stacks with a running operation", () => {
  it("are known by host, and forgotten when messages may have been missed", () => {
    const { result } = renderHook(() => useRunningStacks("local"));
    const names = () => [...result.current];
    act(() => {
      noteStackRunning("local", "web", true);
      noteStackRunning("nas", "media", true);
    });
    expect(names()).toEqual(["web"]);
    act(() => noteStackRunning("local", "web", false));
    expect(names()).toEqual([]);
    act(() => noteStackRunning("local", "web", true));
    act(() => forgetRunningStacks());
    expect(names()).toEqual([]);
    act(() => noteStackRunning("local", "web", true));
    act(() => setStreamPhase("closed"));
    expect(names()).toEqual([]);
  });
});
