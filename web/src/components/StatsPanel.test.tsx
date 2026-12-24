import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import type { StatsSample } from "../api/containers";
import { Sparkline, sparklinePath } from "./Sparkline";
import { STATS_WINDOW, StatsPanel, addSample, rates } from "./StatsPanel";

class MockWebSocket {
  static instances: MockWebSocket[] = [];
  closed = false;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  constructor(public url: string) {
    MockWebSocket.instances.push(this);
  }
  close() {
    this.closed = true;
  }
  receive(v: unknown) {
    this.onmessage?.({ data: JSON.stringify(v) });
  }
}

beforeEach(() => {
  MockWebSocket.instances = [];
  vi.stubGlobal("WebSocket", MockWebSocket);
});
afterEach(() => vi.unstubAllGlobals());

function sample(sec: number, over: Partial<StatsSample> = {}): StatsSample {
  return {
    time: new Date(Date.UTC(2026, 10, 30, 12, 0, sec)).toISOString(),
    cpuPercent: 0,
    memUsage: 0,
    memLimit: 0,
    memPercent: 0,
    netRx: 0,
    netTx: 0,
    blockRead: 0,
    blockWrite: 0,
    pids: 1,
    ...over,
  };
}

describe("sparklinePath", () => {
  it("draws one point per value, newest at the right edge", () => {
    const d = sparklinePath([0, 5, 10], 100, 20);
    expect(d).toBe("M0,20 L50,10 L100,0");
  });

  it("keeps a filling buffer aligned to the right and clamps to max", () => {
    expect(sparklinePath([50, 200], 100, 20, 100, 5)).toBe("M75,10 L100,0");
  });

  it("handles empty, single and all-zero series", () => {
    expect(sparklinePath([], 100, 20)).toBe("");
    expect(sparklinePath([3], 100, 20)).toBe("M0,0 L100,0");
    expect(sparklinePath([0, 0], 100, 20)).toBe("M0,20 L100,20");
  });

  it("renders an SVG path for N points", () => {
    const { container } = render(<Sparkline values={[1, 2, 3, 4]} label="CPU" />);
    expect(screen.getByRole("img", { name: "CPU" })).toBeInTheDocument();
    const line = container.querySelectorAll("path")[1];
    expect(line.getAttribute("d")?.match(/[ML]/g)).toHaveLength(4);
  });
});

describe("rates", () => {
  it("computes bytes per second from consecutive samples", () => {
    const r = rates(sample(0, { netRx: 1000, netTx: 0, blockRead: 0, blockWrite: 4096 }), sample(2, { netRx: 3000, netTx: 500, blockRead: 1024, blockWrite: 4096 }));
    expect(r).toEqual({ netRx: 1000, netTx: 250, blockRead: 512, blockWrite: 0 });
  });

  it("treats a counter reset as zero and a missing time gap as no rate", () => {
    expect(rates(sample(0, { netRx: 5000 }), sample(1, { netRx: 10 }))?.netRx).toBe(0);
    expect(rates(sample(1), sample(1))).toBeNull();
  });

  it("keeps a one-minute window", () => {
    let h = { cpu: [], mem: [], net: [], block: [] } as Parameters<typeof addSample>[0];
    for (let i = 0; i < STATS_WINDOW + 5; i++) h = addSample(h, sample(i, { cpuPercent: i }));
    expect(h.cpu).toHaveLength(STATS_WINDOW);
    expect(h.cpu[STATS_WINDOW - 1]).toBe(STATS_WINDOW + 4);
    expect(h.net).toHaveLength(STATS_WINDOW);
  });
});

/** What the strip says beside a label. */
const figure = (label: string) => screen.getByText(label, { selector: "dt span" }).closest("div")!.querySelector("dd")!;

describe("StatsPanel", () => {
  it("streams samples into the tiles and shows the end of the stream", () => {
    render(<StatsPanel hostId="local" containerId="abc" running />);
    const ws = MockWebSocket.instances[0];
    expect(ws.url).toBe(`ws://${location.host}/api/hosts/local/containers/abc/stats`);
    act(() => ws.onopen?.());
    act(() => ws.receive(sample(0, { cpuPercent: 12.345, memUsage: 1024 * 1024, memLimit: 4 * 1024 * 1024, memPercent: 25, netRx: 0 })));
    act(() => ws.receive(sample(1, { cpuPercent: 50, memUsage: 2 * 1024 * 1024, memLimit: 4 * 1024 * 1024, memPercent: 50, netRx: 2048 })));
    expect(figure("CPU")).toHaveTextContent(/^50\.0 %100/);
    expect(figure("Memory")).toHaveTextContent(/^2\.0 MiBof 4\.0 MiB/);
    expect(screen.getByText("of 4.0 MiB (50.0 %)")).toBeInTheDocument();
    expect(figure("Network")).toHaveTextContent("↓ 2.0 KiB/s");
    expect(figure("Block I/O")).toHaveTextContent(/^Read 0 B\/s/);
    act(() => ws.receive({ type: "end" }));
    expect(screen.getByRole("status")).toHaveTextContent("The container stopped.");
    expect(screen.getByRole("button", { name: "Reconnect" })).toBeInTheDocument();
  });

  it("does not connect for a stopped container", () => {
    render(<StatsPanel hostId="local" containerId="abc" running={false} />);
    expect(MockWebSocket.instances).toHaveLength(0);
    expect(screen.getByText(/available while the container is running/)).toBeInTheDocument();
  });

  it("closes the stream while the page is hidden and reconnects when visible", () => {
    let state: DocumentVisibilityState = "visible";
    vi.spyOn(document, "visibilityState", "get").mockImplementation(() => state);
    render(<StatsPanel hostId="local" containerId="abc" running />);
    expect(MockWebSocket.instances).toHaveLength(1);
    act(() => {
      state = "hidden";
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(MockWebSocket.instances[0].closed).toBe(true);
    expect(screen.getByText(/Paused while the page is hidden/)).toBeInTheDocument();
    act(() => {
      state = "visible";
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(MockWebSocket.instances).toHaveLength(2);
    vi.restoreAllMocks();
  });

  it("connects again by itself after a restart", () => {
    vi.useFakeTimers();
    try {
      render(<StatsPanel hostId="local" containerId="abc" running />);
      act(() => MockWebSocket.instances[0].onopen?.());
      act(() => MockWebSocket.instances[0].receive({ type: "end" }));
      act(() => MockWebSocket.instances[0].onclose?.());
      expect(screen.getByRole("status")).toHaveTextContent("The container stopped.");
      act(() => vi.advanceTimersByTime(1000));
      expect(MockWebSocket.instances).toHaveLength(2);
      act(() => MockWebSocket.instances[1].onopen?.());
      act(() => MockWebSocket.instances[1].receive(sample(5, { cpuPercent: 7 })));
      expect(screen.getByRole("status")).toHaveTextContent("Live");
      expect(figure("CPU")).toHaveTextContent(/^7\.0 %/);
    } finally {
      vi.useRealTimers();
    }
  });
});
