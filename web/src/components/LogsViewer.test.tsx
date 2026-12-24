import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { LogsViewer, logsWebSocketUrl } from "./LogsViewer";
import { linesAfter, MAX_LOG_LINES } from "./logBuffer";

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

describe("LogsViewer following", () => {
  const send = (ws: FakeSocket, lines: string[]) =>
    act(() => {
      ws.onmessage?.(new MessageEvent("message", { data: lines.join("\n") + "\n" }));
      vi.advanceTimersByTime(150);
    });

  it("reconnects by itself, marks the gap and adds only the lines it does not have", () => {
    vi.useFakeTimers();
    try {
      render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} />);
      act(() => FakeSocket.instances[0].onopen?.());
      send(FakeSocket.instances[0], ["one", "two", "three"]);
      act(() => FakeSocket.instances[0].onclose?.());
      expect(screen.getByText("three")).toBeInTheDocument(); // the lines stay
      act(() => vi.advanceTimersByTime(1000));
      expect(FakeSocket.instances).toHaveLength(2);
      act(() => FakeSocket.instances[1].onopen?.());
      send(FakeSocket.instances[1], ["two", "three", "four"]);
      act(() => vi.advanceTimersByTime(400));
      const shown = [...screen.getByRole("log").querySelectorAll("[data-line]")].map((l) => l.textContent);
      expect(shown).toEqual(["one", "two", "three", "— Reconnected —", "four"]);
      expect(screen.getByRole("status")).toHaveTextContent("Live");
    } finally {
      vi.useRealTimers();
    }
  });

  it("asks a stopped container less and less often, and not at all when the access ended", () => {
    vi.useFakeTimers();
    try {
      render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} />);
      const close = (code: number) => act(() => (FakeSocket.instances.at(-1) as unknown as { onclose: (e: object) => void }).onclose({ code }));
      const answer = () => {
        act(() => FakeSocket.instances.at(-1)!.onopen?.());
        act(() => FakeSocket.instances.at(-1)!.onmessage?.(new MessageEvent("message", { data: "bye\n" })));
        close(1000);
      };
      answer();
      act(() => vi.advanceTimersByTime(1000));
      answer();
      act(() => vi.advanceTimersByTime(1000));
      expect(FakeSocket.instances).toHaveLength(2);
      act(() => vi.advanceTimersByTime(1000));
      expect(FakeSocket.instances).toHaveLength(3);
      expect(screen.getAllByText("bye")).toHaveLength(1);
      close(1008);
      act(() => vi.advanceTimersByTime(60_000));
      expect(FakeSocket.instances).toHaveLength(3);
    } finally {
      vi.useRealTimers();
    }
  });

  const shown = () => [...screen.getByRole("log").querySelectorAll("[data-line]")].map((l) => l.textContent);
  const raw = (data: string) => act(() => FakeSocket.instances.at(-1)!.onmessage?.(new MessageEvent("message", { data })));
  const open = () => act(() => FakeSocket.instances.at(-1)!.onopen?.());
  const end = () => act(() => (FakeSocket.instances.at(-1) as unknown as { onclose: (e: object) => void }).onclose({ code: 1000 }));

  it("shows output that is one unfinished line once, however often it connects again", () => {
    vi.useFakeTimers();
    try {
      render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} />);
      for (const wait of [1000, 2000, 4000]) {
        open();
        raw("hello");
        end();
        expect(shown()).toEqual(["hello"]);
        act(() => vi.advanceTimersByTime(wait));
      }
      expect(FakeSocket.instances).toHaveLength(4);
      // Still open after the catch-up: the rest of the line completes it.
      open();
      raw("hello");
      act(() => vi.advanceTimersByTime(400));
      expect(shown()).toEqual(["hello"]);
      raw(" world\nnext\n");
      act(() => vi.advanceTimersByTime(150));
      expect(shown()).toEqual(["hello world", "next"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps an unfinished line when the log starts anew", () => {
    vi.useFakeTimers();
    try {
      render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} />);
      open();
      raw("hello");
      end();
      act(() => vi.advanceTimersByTime(1000));
      open();
      act(() => vi.advanceTimersByTime(400)); // nothing is sent again
      raw("hello again\n");
      act(() => vi.advanceTimersByTime(150));
      expect(shown()).toEqual(["hello", "hello again"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("adds nothing from the old connection after Tail changed during the catch-up", () => {
    vi.useFakeTimers();
    try {
      render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} />);
      open();
      send(FakeSocket.instances[0], ["one"]);
      act(() => FakeSocket.instances[0].onclose?.());
      act(() => vi.advanceTimersByTime(1000));
      open();
      const old = FakeSocket.instances[1];
      raw("one\ntwo\n");
      fireEvent.change(screen.getByRole("combobox"), { target: { value: "100" } });
      expect(FakeSocket.instances).toHaveLength(3);
      open();
      raw("one\ntwo\n");
      act(() => old.onmessage?.(new MessageEvent("message", { data: "two\n" })));
      act(() => vi.advanceTimersByTime(2000));
      expect(shown()).toEqual(["one", "two"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps the text being read in place when old lines are dropped", () => {
    vi.useFakeTimers();
    try {
      render(<LogsViewer hostId="local" container={{ id: "a1", name: "web" }} />);
      const ws = FakeSocket.instances[0];
      act(() => ws.onopen?.());
      send(ws, Array.from({ length: MAX_LOG_LINES }, (_, i) => `line ${i}`));
      const pane = screen.getByRole("log");
      Object.defineProperty(pane, "scrollHeight", { value: MAX_LOG_LINES * 20 });
      Object.defineProperty(pane, "clientHeight", { value: 600 });
      pane.scrollTop = 5000 * 20;
      fireEvent.scroll(pane);
      send(ws, Array.from({ length: 30 }, (_, i) => `new ${i}`));
      expect(pane.scrollTop).toBe((5000 - 30) * 20);
      expect(screen.getByText("line 5000")).toHaveStyle({ top: `${(5000 - 30) * 20}px` });
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("linesAfter", () => {
  it("finds what follows the known lines", () => {
    expect(linesAfter(["a", "b", "c"], ["b", "c", "d"])).toEqual(["d"]);
    expect(linesAfter(["b", "c"], ["a", "b", "c"])).toEqual([]);
    expect(linesAfter(["x", "x"], ["x", "x"])).toEqual([]);
    expect(linesAfter(["a"], ["m", "n"])).toBeNull();
    expect(linesAfter([], ["m"])).toEqual(["m"]);
  });
});
