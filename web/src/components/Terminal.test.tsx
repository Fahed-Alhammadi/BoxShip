import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { setCsrfToken } from "../api/client";

// jsdom has no canvas: replace xterm with a recorder.
const xterm = vi.hoisted(() => ({
  instances: [] as {
    written: (string | Uint8Array)[];
    cols: number;
    rows: number;
    dataCb?: (s: string) => void;
    resizeCb?: () => void;
    disposed: boolean;
  }[],
}));

vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    written: (string | Uint8Array)[] = [];
    cols = 80;
    rows = 24;
    disposed = false;
    options: Record<string, unknown> = {};
    dataCb?: (s: string) => void;
    resizeCb?: () => void;
    constructor() {
      xterm.instances.push(this);
    }
    loadAddon() {}
    open() {}
    focus() {}
    write(d: string | Uint8Array) {
      this.written.push(d);
    }
    onData(cb: (s: string) => void) {
      this.dataCb = cb;
      return { dispose() {} };
    }
    onBinary() {
      return { dispose() {} };
    }
    onResize(cb: () => void) {
      this.resizeCb = cb;
      return { dispose() {} };
    }
    dispose() {
      this.disposed = true;
    }
  },
}));
vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    fit() {
      const t = xterm.instances[xterm.instances.length - 1];
      t.cols = 100;
      t.rows = 30;
    }
  },
}));

class MockWebSocket {
  static OPEN = 1;
  static instances: MockWebSocket[] = [];
  readyState = 0;
  binaryType = "blob";
  sent: (string | Uint8Array)[] = [];
  closed = false;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  constructor(public url: string) {
    MockWebSocket.instances.push(this);
  }
  send(d: string | Uint8Array) {
    this.sent.push(d);
  }
  close() {
    this.closed = true;
    this.readyState = 3;
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  receive(data: unknown) {
    this.onmessage?.({ data });
  }
}

import Terminal from "./Terminal";
import { ConsolePanel, argvError } from "./ConsolePanel";
import { renderWithProviders } from "../test-utils";

beforeEach(() => {
  MockWebSocket.instances = [];
  xterm.instances.length = 0;
  vi.stubGlobal("WebSocket", MockWebSocket);
  setCsrfToken("tok-123");
});
afterEach(() => vi.unstubAllGlobals());

const text = (d: string | Uint8Array) => (typeof d === "string" ? d : new TextDecoder().decode(d));

describe("Terminal", () => {
  it("connects with the fitted size and sends the auth frame first, then a resize", () => {
    const path = vi.fn((c: number, r: number) => `/hosts/local/containers/abc/exec?cmd=%2Fbin%2Fsh&cols=${c}&rows=${r}`);
    render(<Terminal path={path} />);
    expect(path).toHaveBeenCalledWith(100, 30);
    const ws = MockWebSocket.instances[0];
    expect(ws.url).toBe(`ws://${location.host}/api/hosts/local/containers/abc/exec?cmd=%2Fbin%2Fsh&cols=100&rows=30`);
    expect(ws.sent).toHaveLength(0);
    act(() => ws.open());
    expect(JSON.parse(ws.sent[0] as string)).toEqual({ type: "auth", csrf: "tok-123" });
    expect(JSON.parse(ws.sent[1] as string)).toEqual({ type: "resize", cols: 100, rows: 30 });
  });

  it("sends keystrokes as binary frames and writes output", () => {
    render(<Terminal path={() => "/x"} />);
    const ws = MockWebSocket.instances[0];
    act(() => ws.open());
    const term = xterm.instances[0];
    act(() => term.dataCb?.("ls\r"));
    const last = ws.sent[ws.sent.length - 1];
    expect(typeof last).not.toBe("string"); // binary frame
    expect(text(last)).toBe("ls\r");
    act(() => ws.receive(new TextEncoder().encode("hello").buffer));
    expect(text(term.written[0])).toBe("hello");
    // A later size change is forwarded.
    term.cols = 120;
    act(() => term.resizeCb?.());
    expect(JSON.parse(ws.sent[ws.sent.length - 1] as string)).toEqual({ type: "resize", cols: 120, rows: 30 });
  });

  it("renders the exit message and reports the exit code", () => {
    const onState = vi.fn();
    render(<Terminal path={() => "/x"} onState={onState} />);
    const ws = MockWebSocket.instances[0];
    act(() => ws.open());
    act(() => ws.receive(JSON.stringify({ type: "exit", code: 2 })));
    const term = xterm.instances[0];
    expect(term.written.map(text).join("")).toContain("process exited with code 2");
    expect(onState).toHaveBeenLastCalledWith({ phase: "exited", code: 2 });
  });

  it("closes the socket and disposes xterm on unmount", () => {
    const { unmount } = render(<Terminal path={() => "/x"} />);
    unmount();
    expect(MockWebSocket.instances[0].closed).toBe(true);
    expect(xterm.instances[0].disposed).toBe(true);
  });
});

describe("ConsolePanel", () => {
  it("validates argv like the server", () => {
    expect(argvError([])).not.toBeNull();
    expect(argvError([""])).not.toBeNull();
    expect(argvError(Array(17).fill("a"))).not.toBeNull();
    expect(argvError(["a".repeat(257)])).not.toBeNull();
    expect(argvError(["/bin/sh", "-c", "echo a b"])).toBeNull();
  });

  it("lazy-loads the terminal on Connect with the chosen command and user, and suggests other shells", async () => {
    renderWithProviders(<ConsolePanel hostId="local" containerId="abc" running />);
    const user = userEvent.setup();
    expect(MockWebSocket.instances).toHaveLength(0);
    await user.selectOptions(screen.getByRole("combobox", { name: "Command" }), "/bin/bash");
    await user.type(screen.getByRole("textbox", { name: "User (optional)" }), "app");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws = MockWebSocket.instances[0];
    const url = new URL(ws.url);
    expect(url.searchParams.getAll("cmd")).toEqual(["/bin/bash"]);
    expect(url.searchParams.get("user")).toBe("app");
    act(() => ws.open());
    expect(await screen.findByRole("button", { name: "Disconnect" })).toBeInTheDocument();
    act(() => ws.receive(JSON.stringify({ type: "error", message: 'exec: "/bin/bash": executable file not found in $PATH' })));
    expect(await screen.findByRole("alert")).toHaveTextContent("Try another shell");
  });

  it.each([126, 127])("suggests another shell when the command exits with %i", async (code) => {
    renderWithProviders(<ConsolePanel hostId="local" containerId="abc" running />);
    const user = userEvent.setup();
    await user.selectOptions(screen.getByRole("combobox", { name: "Command" }), "/bin/bash");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws = MockWebSocket.instances[0];
    act(() => ws.open());
    act(() => ws.receive(JSON.stringify({ type: "exit", code })));
    expect(await screen.findByRole("alert")).toHaveTextContent(`could not be run (exit code ${code})`);
  });

  it("keeps what it showed when the container stops, and opens nothing by itself when it starts again", async () => {
    const panel = (running: boolean) => <ConsolePanel hostId="local" containerId="abc" running={running} />;
    const { rerender } = render(panel(true));
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    act(() => MockWebSocket.instances[0].open());
    rerender(panel(false));
    act(() => MockWebSocket.instances[0].receive(JSON.stringify({ type: "exit", code: 137 })));
    expect(screen.getByRole("status")).toHaveTextContent("The container stopped. Exited with code 137");
    expect(screen.getByRole("button", { name: "Reconnect" })).toBeDisabled();
    expect(xterm.instances[0].disposed).toBe(false);
    rerender(panel(true));
    expect(MockWebSocket.instances).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "Reconnect" }));
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(2));
  });

  it("shows no hint for an ordinary exit", async () => {
    renderWithProviders(<ConsolePanel hostId="local" containerId="abc" running />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws = MockWebSocket.instances[0];
    act(() => ws.open());
    act(() => ws.receive(JSON.stringify({ type: "exit", code: 0 })));
    expect(await screen.findByText("Exited with code 0")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("sends a custom argv item by item", async () => {
    renderWithProviders(<ConsolePanel hostId="local" containerId="abc" running />);
    const user = userEvent.setup();
    await user.selectOptions(screen.getByRole("combobox", { name: "Command" }), "custom");
    await user.type(screen.getByRole("textbox", { name: "Command argument item 1" }), "echo");
    await user.click(screen.getByRole("button", { name: "Add argument" }));
    await user.type(screen.getByRole("textbox", { name: "Command argument item 2" }), "a b; rm");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    expect(new URL(MockWebSocket.instances[0].url).searchParams.getAll("cmd")).toEqual(["echo", "a b; rm"]);
  });

  it("explains that a stopped container has no console", () => {
    renderWithProviders(<ConsolePanel hostId="local" containerId="abc" running={false} />);
    expect(screen.getByText(/available while the container is running/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect" })).not.toBeInTheDocument();
  });
});
