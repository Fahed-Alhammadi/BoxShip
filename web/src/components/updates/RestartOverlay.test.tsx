import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen } from "@testing-library/react";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import { B4_JOB } from "./updatesFixtures";
import { RestartOverlay, restartEnv, SELF_UPDATE_JOB_KEY } from "./RestartOverlay";

beforeEach(() => {
  vi.useFakeTimers();
  sessionStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** Scripted /api/health answers (one per poll; the last repeats) and a job status. */
function server(health: ("down" | string)[], jobStatus = "handed-over") {
  let i = 0;
  return mockFetch((url) => {
    if (url === "/api/health") {
      const h = health[Math.min(i++, health.length - 1)];
      if (h === "down") throw new TypeError("network down");
      return jsonResponse(200, { status: "ok", version: h });
    }
    if (url === `/api/updates/jobs/${B4_JOB}`) return jsonResponse(200, { id: B4_JOB, status: jobStatus });
    return jsonResponse(404, {});
  });
}

const poll = () => act(() => vi.advanceTimersByTimeAsync(2_000));

describe("RestartOverlay", () => {
  it("reloads once the server answers after a gap, remembering the job", async () => {
    const reload = vi.spyOn(restartEnv, "reload").mockImplementation(() => {});
    server(["1.0.0", "down", "down", "1.1.0"]);
    renderWithProviders(<RestartOverlay jobId={B4_JOB} timeoutSeconds={240} />);
    expect(screen.getByRole("alertdialog", { name: "Updating BoxShip…" })).toBeInTheDocument();
    await poll();
    expect(reload).not.toHaveBeenCalled();
    await poll();
    expect(screen.getByRole("status")).toHaveTextContent("BoxShip is restarting");
    await poll();
    expect(reload).not.toHaveBeenCalled();
    await poll();
    expect(reload).toHaveBeenCalledTimes(1);
    expect(sessionStorage.getItem(SELF_UPDATE_JOB_KEY)).toBe(B4_JOB);
  });

  it("reloads when the job ends without a restart (it failed before the switch)", async () => {
    const reload = vi.spyOn(restartEnv, "reload").mockImplementation(() => {});
    server(["1.0.0"], "failed");
    renderWithProviders(<RestartOverlay jobId={B4_JOB} timeoutSeconds={240} />);
    await poll();
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("gives the manual commands after the timeout, and can keep waiting", async () => {
    const reload = vi.spyOn(restartEnv, "reload").mockImplementation(() => {});
    server(["down"]);
    renderWithProviders(<RestartOverlay jobId={B4_JOB} timeoutSeconds={60} />);
    for (let i = 0; i < 31; i++) await poll();
    expect(screen.getByRole("alertdialog", { name: "BoxShip has not come back yet" })).toBeInTheDocument();
    expect(screen.getByText("docker compose pull && docker compose up -d")).toBeInTheDocument();
    expect(reload).not.toHaveBeenCalled();

    act(() => screen.getByRole("button", { name: "Keep waiting" }).click());
    expect(screen.getByRole("alertdialog", { name: "Updating BoxShip…" })).toBeInTheDocument();
    await poll();
    expect(screen.queryByText(/has not come back/)).not.toBeInTheDocument();
  });
});
