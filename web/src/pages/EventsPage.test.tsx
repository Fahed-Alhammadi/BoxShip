import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { EventsPage, MAX_EVENTS } from "./EventsPage";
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

    await user.click(screen.getByRole("checkbox", { name: "Image" }));
    expect(FakeSocket.last.url).toMatch(/events\?type=container&type=network&type=volume&type=daemon$/);
    expect(FakeSocket.open).toHaveLength(1);

    await user.type(screen.getByRole("textbox", { name: "Containers (names or IDs)" }), "web, db");
    await user.click(screen.getByRole("button", { name: "Apply" }));
    expect(FakeSocket.last.url).toContain("&container=web&container=db");

    await user.click(screen.getByRole("checkbox", { name: "Include the last hour" }));
    expect(FakeSocket.last.url).toMatch(/&since=\d+$/);
    expect(FakeSocket.open).toHaveLength(1);
  });

  it("refuses a bad container filter", async () => {
    renderPage();
    const user = userEvent.setup();
    const count = FakeSocket.all.length;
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
    await user.click(screen.getByRole("button", { name: "Resume" }));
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

  it("shows engine errors and reconnects with backoff", async () => {
    vi.useFakeTimers();
    try {
      renderPage();
      const ws = FakeSocket.last;
      act(() => ws.onopen?.());
      ws.send({ type: "error", message: "engine went away" });
      expect(screen.getByRole("alert")).toHaveTextContent("engine went away");
      act(() => ws.onclose?.());
      expect(screen.getByText("Reconnecting…")).toBeInTheDocument();
      const before = FakeSocket.all.length;
      act(() => vi.advanceTimersByTime(1000));
      expect(FakeSocket.all.length).toBe(before + 1);
    } finally {
      vi.useRealTimers();
    }
  });
});
