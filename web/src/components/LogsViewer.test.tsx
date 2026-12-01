import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { LogsViewer, MAX_LOG_LINES, logsWebSocketUrl } from "./LogsViewer";

class FakeSocket {
  static instances: FakeSocket[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onclose: (() => void) | null = null;
  close = vi.fn();
  constructor(public url: string) {
    FakeSocket.instances.push(this);
  }
}

beforeEach(() => {
  FakeSocket.instances = [];
  vi.stubGlobal("WebSocket", FakeSocket);
});
afterEach(() => vi.unstubAllGlobals());

describe("LogsViewer", () => {
  it("streams over a same-origin WebSocket, caps the buffer and offers reconnect", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} onClose={() => {}} />);
    const ws = FakeSocket.instances[0];
    expect(ws.url).toBe("ws://" + location.host + "/api/hosts/local/containers/a1/logs?tail=500&timestamps=0&follow=1");

    act(() => ws.onopen?.());
    const many = Array.from({ length: MAX_LOG_LINES + 50 }, (_, i) => `line ${i}`).join("\n") + "\n";
    act(() => {
      ws.onmessage?.(new MessageEvent("message", { data: many }));
      vi.advanceTimersByTime(200);
    });
    const rendered = screen.getByRole("log").querySelectorAll("[data-line]").length;
    expect(rendered).toBeGreaterThan(0);
    expect(rendered).toBeLessThan(200); // windowed: far fewer than the 10000 buffered lines
    expect(screen.getByRole("status")).toHaveTextContent("Live");
    expect(screen.queryByText("line 0")).not.toBeInTheDocument();
    expect(screen.getByText(`line ${MAX_LOG_LINES + 49}`)).toBeInTheDocument();

    act(() => ws.onclose?.());
    vi.useRealTimers();
    expect(screen.getByRole("status")).toHaveTextContent("Disconnected");
    await userEvent.click(screen.getByRole("button", { name: "Reconnect" }));
    expect(FakeSocket.instances).toHaveLength(2);
  });

  it("uses wss on https pages", () => {
    vi.stubGlobal("location", { protocol: "https:", host: "boxship.example.com" });
    expect(logsWebSocketUrl("/x")).toBe("wss://boxship.example.com/api/x");
  });
});

describe("LogsViewer buffer", () => {
  it("downloads every buffered line and counts search matches over the whole buffer", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let blob: Blob | undefined;
    URL.createObjectURL = vi.fn((b: Blob) => ((blob = b), "blob:x"));
    URL.revokeObjectURL = vi.fn();
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});

    render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} onClose={() => {}} />);
    const ws = FakeSocket.instances[0];
    const text = Array.from({ length: 3000 }, (_, i) => (i % 1000 === 0 ? `ERROR ${i}` : `ok ${i}`)).join("\n") + "\n";
    act(() => {
      ws.onopen?.();
      ws.onmessage?.(new MessageEvent("message", { data: text }));
      vi.advanceTimersByTime(200);
    });
    vi.useRealTimers();

    await userEvent.type(screen.getByRole("searchbox", { name: "Search logs" }), "error");
    expect(screen.getByText("3 matching")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Download .log" }));
    const out = await blob!.text();
    expect(out.trimEnd().split("\n")).toHaveLength(3000);
    expect(out).toContain("ok 1500");
  });
});
