import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { EventsPage, keepNewest, MAX_EVENTS } from "./EventsPage";
import { eventsPath, prependCapped } from "../api/events";
import { renderWithProviders } from "../test-utils";

class FakeSocket {
  static all: FakeSocket[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((m: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  closed = false;
  constructor(public url: string) {
    FakeSocket.all.push(this);
  }
  close() {
    this.closed = true;
  }
  send(ev: object) {
    act(() => this.onmessage?.({ data: JSON.stringify(ev) }));
  }
  static get last() {
    return FakeSocket.all[FakeSocket.all.length - 1];
  }
  static get open() {
    return FakeSocket.all.filter((s) => !s.closed);
  }
}

beforeEach(() => {
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
});
afterEach(() => vi.unstubAllGlobals());

const event = (n: number, action = "start") => ({
  time: "2026-06-01T12:00:00Z",
  type: "container",
  action,
  actorId: `id${n}`,
  actorName: `c${n}`,
  attributes: { name: `c${n}`, image: "nginx" },
});

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/events" element={<EventsPage />} />
    </Routes>,
    "/hosts/local/events",
  );
}

describe("eventsPath", () => {
  it("builds the query", () => {
    expect(eventsPath("local", { types: ["container", "image", "network", "volume", "daemon"], containers: [] })).toBe(
      "/hosts/local/events",
    );
    expect(eventsPath("local", { types: ["container", "volume"], containers: ["web", "db"], since: 1700000000.7 })).toBe(
      "/hosts/local/events?type=container&type=volume&container=web&container=db&since=1700000000",
    );
  });

  it("caps the list keeping the newest first", () => {
    expect(prependCapped([2, 1], [3, 4], 3)).toEqual([4, 3, 2]);
  });
});

describe("EventsPage", () => {
  it("filter toggles rebuild the stream URL", async () => {
    renderPage();
    const user = userEvent.setup();
    expect(FakeSocket.last.url).toMatch(/\/api\/hosts\/local\/events$/);

    await user.click(screen.getByRole("button", { name: "Filters" }));
    await user.click(screen.getByRole("checkbox", { name: "Image" }));
    expect(FakeSocket.last.url).toMatch(/events\?type=container&type=network&type=volume&type=daemon$/);
    expect(FakeSocket.open).toHaveLength(1);

    await user.type(screen.getByRole("textbox", { name: "Containers (names or IDs)" }), "web, db");
    await user.click(screen.getByRole("button", { name: "Apply" }));
    expect(FakeSocket.last.url).toContain("&container=web&container=db");
    expect(screen.getByRole("button", { name: /^Filters/ })).toHaveTextContent("2 on");

    await user.click(screen.getByRole("checkbox", { name: "Include the last hour" }));
    expect(FakeSocket.last.url).toMatch(/&since=\d+$/);
    expect(FakeSocket.open).toHaveLength(1);
  });

  it("refuses a bad container filter", async () => {
    renderPage();
    const user = userEvent.setup();
    const count = FakeSocket.all.length;
    await user.click(screen.getByRole("button", { name: "Filters" }));
    await user.type(screen.getByRole("textbox", { name: "Containers (names or IDs)" }), "../etc");
    await user.click(screen.getByRole("button", { name: "Apply" }));
    expect(screen.getByText('"../etc" is not a container name or ID.')).toBeInTheDocument();
    expect(FakeSocket.all.length).toBe(count);
  });

  it("shows events newest first and keeps at most 1000", async () => {
    renderPage();
    const ws = FakeSocket.last;
    act(() => ws.onopen?.());
    act(() => {
      for (let i = 1; i <= MAX_EVENTS + 5; i++) ws.onmessage?.({ data: JSON.stringify(event(i)) });
    });
    expect(screen.getByText(`${MAX_EVENTS} events shown (newest first, at most ${MAX_EVENTS}).`)).toBeInTheDocument();
    const items = screen.getAllByRole("listitem");
    expect(items).toHaveLength(MAX_EVENTS);
    expect(items[0]).toHaveTextContent(`c${MAX_EVENTS + 5}`);
    expect(screen.queryByText("c5")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: `c${MAX_EVENTS + 5}` })).toHaveAttribute(
      "href",
      `/hosts/local/containers/id${MAX_EVENTS + 5}`,
    );
  });

  it("pause stops appending, resume continues, clear empties", async () => {
    renderPage();
    const user = userEvent.setup();
    const ws = FakeSocket.last;
    act(() => ws.onopen?.());
    ws.send(event(1));
    await user.click(screen.getByRole("button", { name: "Pause" }));
    ws.send(event(2));
    expect(screen.queryByText("c2")).not.toBeInTheDocument();
    expect(screen.getByText("Paused, 1 new")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Resume" }));
    expect(screen.getByText("c2")).toBeInTheDocument(); // held back, not lost
    ws.send(event(3));
    expect(screen.getByText("c3")).toBeInTheDocument();
    expect(screen.getByText("c1")).toBeInTheDocument();

    // a destroyed object is not linked; details expand
    ws.send(event(4, "destroy"));
    expect(screen.queryByRole("link", { name: "c4" })).not.toBeInTheDocument();
    const details = screen.getAllByRole("button", { name: "Details" })[0];
    await user.click(details);
    expect(screen.getAllByText("nginx").length).toBeGreaterThan(0);

    await user.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.queryByText("c3")).not.toBeInTheDocument();
  });

  it("hides health checks and BoxShip's helpers until the filter is on", async () => {
    renderPage();
    const user = userEvent.setup();
    const ws = FakeSocket.last;
    act(() => ws.onopen?.());
    ws.send(event(1, "exec_start: curl localhost"));
    ws.send(event(2, "health_status: running"));
    ws.send({ ...event(3, "create"), actorName: "boxship-helper-1a2b" });
    ws.send({ ...event(4, "connect"), type: "network", actorName: "none" });
    // The volume the helper reads, known by the helper's ID only.
    ws.send({ ...event(6, "mount"), type: "volume", actorName: "", actorId: "data", attributes: { container: "id3" } });
    expect(screen.queryByRole("list", { name: "Events" })).not.toBeInTheDocument();
    expect(screen.getByText("5 from health checks and BoxShip's helpers are hidden.")).toBeInTheDocument();
    ws.send(event(5, "health_status: unhealthy"));
    expect(screen.getAllByRole("listitem")).toHaveLength(1);

    await user.click(screen.getByRole("checkbox", { name: "Health checks and helpers" }));
    expect(screen.getAllByRole("listitem")).toHaveLength(6);
    expect(screen.queryByText(/are hidden/)).not.toBeInTheDocument();
  });

  it("does not count hidden events as new while paused", async () => {
    renderPage();
    const user = userEvent.setup();
    const ws = FakeSocket.last;
    act(() => ws.onopen?.());
    await user.click(screen.getByRole("button", { name: "Pause" }));
    ws.send(event(1, "exec_die"));
    expect(screen.getByText("Paused")).toBeInTheDocument();
    ws.send(event(2));
    expect(screen.getByText("Paused, 1 new")).toBeInTheDocument();
  });

  it("never lets health checks push out other events", () => {
    const ev = (n: number, noise: boolean) => ({ n, noise });
    const list = [ev(5, true), ev(4, true), ev(3, false), ev(2, true), ev(1, false)];
    expect(keepNewest([ev(6, true)], list, 2).map((e) => e.n)).toEqual([6, 5, 3, 1]);
  });

  it("shows a volume's name whole, and only an anonymous one short", () => {
    renderPage();
    const ws = FakeSocket.last;
    act(() => ws.onopen?.());
    ws.send({ ...event(1, "create"), type: "volume", actorName: "", actorId: "monitoring_prometheus" });
    ws.send({ ...event(2, "create"), type: "volume", actorName: "", actorId: "ab".repeat(32) });
    expect(screen.getByRole("link", { name: "monitoring_prometheus" })).toHaveAttribute("href", "/hosts/local/volumes/monitoring_prometheus");
    expect(screen.getByRole("link", { name: "abababababab" })).toBeInTheDocument();
  });

  it("offers the last hour while the list is empty", async () => {
    renderPage();
    const user = userEvent.setup();
    act(() => FakeSocket.last.onopen?.());
    await user.click(screen.getByRole("button", { name: "Show the last hour" }));
    expect(FakeSocket.last.url).toMatch(/since=\d+$/);
    expect(screen.getByRole("checkbox", { name: "Include the last hour" })).toBeChecked();
  });

  it("shows engine errors and reconnects with backoff", async () => {
    vi.useFakeTimers();
    try {
      renderPage();
      const ws = FakeSocket.last;
      act(() => ws.onopen?.());
      ws.send({ type: "error", message: "engine went away" });
      expect(screen.getByRole("alert")).toHaveTextContent("Engine went away");
      act(() => ws.onclose?.());
      expect(screen.getByText("Reconnecting…")).toBeInTheDocument();
      const before = FakeSocket.all.length;
      act(() => vi.advanceTimersByTime(1000));
      expect(FakeSocket.all.length).toBe(before + 1);
    } finally {
      vi.useRealTimers();
    }
  });

  const row = (n: number, second = 0, type = "container") => ({ ...event(n), type, time: `2026-06-01T12:00:0${second}.5Z` });

  it("starts a new list when a filter changes, so a replay adds nothing twice", async () => {
    renderPage();
    const user = userEvent.setup();
    await user.click(screen.getByRole("checkbox", { name: "Include the last hour" }));
    act(() => FakeSocket.last.onopen?.());
    FakeSocket.last.send(row(1));
    FakeSocket.last.send(row(2, 0, "volume"));
    await user.click(screen.getByRole("button", { name: "Filters" }));
    await user.click(screen.getByRole("checkbox", { name: "Volume" }));
    expect(screen.queryByText("c2")).not.toBeInTheDocument();
    FakeSocket.last.send(row(1));
    expect(screen.getAllByRole("listitem")).toHaveLength(1);
  });

  it("goes on from the last event after a reconnect, without doubles", () => {
    vi.useFakeTimers();
    try {
      renderPage();
      const first = FakeSocket.last;
      act(() => first.onopen?.());
      first.send(row(1, 1));
      first.send(row(2, 2));
      act(() => first.onclose?.());
      act(() => vi.advanceTimersByTime(1000));
      expect(FakeSocket.last.url).toContain(`since=${Date.parse("2026-06-01T12:00:02Z") / 1000}`);
      act(() => FakeSocket.last.onopen?.());
      FakeSocket.last.send(row(2, 2));
      FakeSocket.last.send(row(3, 3));
      expect(screen.getAllByRole("listitem").map((l) => l.textContent?.match(/c\d/)?.[0])).toEqual(["c3", "c2", "c1"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("asks for the history again when the first connection failed", () => {
    vi.useFakeTimers();
    try {
      renderPage();
      fireEvent.click(screen.getByRole("checkbox", { name: "Include the last hour" }));
      const url = FakeSocket.last.url;
      expect(url).toContain("since=");
      act(() => FakeSocket.last.onclose?.());
      act(() => vi.advanceTimersByTime(1000));
      expect(FakeSocket.last.url).toBe(url);
    } finally {
      vi.useRealTimers();
    }
  });
});
