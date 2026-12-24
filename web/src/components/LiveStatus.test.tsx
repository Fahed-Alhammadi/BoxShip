import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { noteReachable, noteVersion, resetLive, setStreamPhase } from "../api/live";
import { renderWithProviders } from "../test-utils";
import { clearToasts, toast, TOAST_MS } from "../toast";
import { pageEnv } from "./ErrorBoundary";
import { LiveIndicator, LiveNotices, OFFLINE_NOTICE_MS, RECONNECT_NOTICE_MS } from "./LiveStatus";
import { ToastArea } from "./ToastArea";

beforeEach(() => {
  resetLive();
  clearToasts();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const all = (
  <>
    <LiveIndicator />
    <LiveNotices />
    <ToastArea />
  </>
);

describe("live status", () => {
  it("follows the connection, with a banner only for a longer break", () => {
    vi.useFakeTimers();
    renderWithProviders(all);
    const chip = screen.getByTestId("live-indicator");
    expect(chip).toHaveTextContent("Connecting…");
    act(() => setStreamPhase("open"));
    expect(chip).toHaveTextContent("Live");
    act(() => setStreamPhase("closed"));
    expect(chip).toHaveTextContent("Reconnecting…");
    act(() => noteReachable(false));
    expect(chip).toHaveTextContent("Offline");
    act(() => void vi.advanceTimersByTime(OFFLINE_NOTICE_MS - 1));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    act(() => void vi.advanceTimersByTime(1));
    expect(screen.getByRole("alert")).toHaveTextContent(/cannot be reached.*last known state, from \d/);
    act(() => setStreamPhase("open"));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByText(/Back online/)).toBeInTheDocument();
  });

  it("takes the banner away when the server answers but the stream stays shut", () => {
    vi.useFakeTimers();
    renderWithProviders(all);
    act(() => setStreamPhase("closed"));
    act(() => noteReachable(false));
    act(() => void vi.advanceTimersByTime(OFFLINE_NOTICE_MS));
    act(() => noteReachable(true));
    expect(screen.getByRole("alert")).toHaveTextContent("answers again");
    act(() => void vi.advanceTimersByTime(RECONNECT_NOTICE_MS));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByTestId("live-indicator")).toHaveTextContent("Reconnecting…");
    // The next longer break shows it again.
    act(() => noteReachable(false));
    act(() => void vi.advanceTimersByTime(OFFLINE_NOTICE_MS));
    expect(screen.getByRole("alert")).toHaveTextContent("cannot be reached");
  });

  it("offers a reload when the server was updated, and never does it by itself", async () => {
    const reload = vi.spyOn(pageEnv, "reload").mockImplementation(() => {});
    renderWithProviders(all);
    act(() => noteVersion("stream", "1.21.1"));
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    act(() => noteVersion("stream", "1.22.0"));
    expect(screen.getByRole("status")).toHaveTextContent("BoxShip was updated to 1.22.0. Reload");
    expect(reload).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Reload" }));
    expect(reload).toHaveBeenCalledTimes(1);
    await userEvent.click(screen.getByRole("button", { name: "Later" }));
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });
});

describe("toasts", () => {
  it("only reads out a quiet one, which never takes the place of one that is seen", () => {
    renderWithProviders(all);
    act(() => {
      toast("Could not stop db.", { tone: "bad" });
      for (let i = 0; i < 6; i++) toast(`Stopped web${i}.`, { quiet: true });
    });
    expect(screen.getByText("Could not stop db.")).toBeInTheDocument();
    expect(screen.getByText("Stopped web5.")).toHaveClass("sr-only");
    expect(screen.getAllByRole("button", { name: "Close message" })).toHaveLength(1);
  });

  it("are announced; a success goes away, a failure stays until it is closed", () => {
    vi.useFakeTimers();
    renderWithProviders(all);
    act(() => {
      toast("Stopped web.");
      toast("Could not stop db.", { tone: "bad" });
    });
    expect(screen.getByText("Stopped web.").closest("[aria-live=polite]")).not.toBeNull();
    act(() => void vi.advanceTimersByTime(TOAST_MS));
    expect(screen.queryByText("Stopped web.")).not.toBeInTheDocument();
    expect(screen.getByText("Could not stop db.")).toBeInTheDocument();
    act(() => screen.getByRole("button", { name: "Close message" }).click());
    expect(screen.queryByText("Could not stop db.")).not.toBeInTheDocument();
  });
});
