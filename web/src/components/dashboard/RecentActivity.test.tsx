import { act, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MockWebSocket } from "../metrics/fixtures";
import { RecentActivity } from "./RecentActivity";

afterEach(() => vi.unstubAllGlobals());

it("lists an event once after the host went away and came back", () => {
  MockWebSocket.instances = [];
  vi.stubGlobal("WebSocket", MockWebSocket);
  const ui = (online: boolean) => (
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <RecentActivity hostId="local" online={online} />
      </MemoryRouter>
    </QueryClientProvider>
  );
  const event = { time: "2026-12-24T10:00:00Z", type: "container", action: "start", actorId: "a", actorName: "web", attributes: null };
  const replay = () =>
    act(() => {
      MockWebSocket.last().onopen?.();
      MockWebSocket.last().receive(event);
    });
  const { rerender } = render(ui(true));
  replay();
  expect(screen.getAllByText("web")).toHaveLength(1);
  rerender(ui(false));
  rerender(ui(true));
  replay();
  expect(screen.getAllByText("web")).toHaveLength(1);
});

describe("after a break", () => {
  const at = Date.parse("2026-12-24T12:00:00Z");
  const start = at / 1000 - 6 * 3600;
  const since = () => Number(new URL(MockWebSocket.last().url).searchParams.get("since"));
  const event = (time: string, actorName: string) => ({ time, type: "container", action: "start", actorId: actorName, actorName, attributes: null });

  beforeEach(() => {
    vi.useFakeTimers({ now: at });
    MockWebSocket.instances = [];
    vi.stubGlobal("WebSocket", MockWebSocket);
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <RecentActivity hostId="local" online />
        </MemoryRouter>
      </QueryClientProvider>,
    );
  });
  afterEach(() => vi.useRealTimers());

  it("asks for the last hours again when the first connection never opened", () => {
    act(() => MockWebSocket.last().drop());
    act(() => void vi.advanceTimersByTime(1000));
    expect(MockWebSocket.instances).toHaveLength(2);
    expect(since()).toBe(start + 1);
  });

  it("goes on from the last event and keeps the list", () => {
    act(() => {
      MockWebSocket.last().onopen?.();
      MockWebSocket.last().receive(event("2026-12-24T11:59:00.5Z", "web"));
      MockWebSocket.last().drop();
    });
    act(() => void vi.advanceTimersByTime(1000));
    expect(since()).toBe(Date.parse("2026-12-24T11:59:00Z") / 1000);
    act(() => MockWebSocket.last().onopen?.());
    expect(screen.getByText("web")).toBeInTheDocument();
    act(() => {
      MockWebSocket.last().receive(event("2026-12-24T11:59:00.5Z", "web"));
      MockWebSocket.last().receive(event("2026-12-24T12:00:00.5Z", "db"));
    });
    expect(screen.getAllByText("web")).toHaveLength(1);
    expect(screen.getByText("db")).toBeInTheDocument();
  });
});
