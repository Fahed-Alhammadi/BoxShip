import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ContainerHistory, everyText, timeWindow } from "./ContainerHistory";
import { containerPoint, T0, withAuth } from "./fixtures";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const filled = { range: "1h", step: 60, points: [containerPoint(T0), containerPoint(T0 + 60, { cpu: 30 })] };

function setup(opts: { history?: unknown; status?: number; enabled?: boolean; admin?: boolean; retention?: number } = {}) {
  const fetchFn = mockFetch((url) => {
    if (url === "/api/metrics/summary") return jsonResponse(200, { enabled: opts.enabled ?? true, interval: 60, hosts: [] });
    if (url === "/api/settings/server") return jsonResponse(200, { values: { metricsRetentionHours: opts.retention ?? 24 } });
    if (url.startsWith("/api/hosts/h1/metrics/containers/my%20app")) return jsonResponse(opts.status ?? 200, opts.history ?? filled);
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(withAuth(<ContainerHistory hostId="h1" name="my app" />, opts.admin ?? false));
  return fetchFn;
}

describe("ContainerHistory", () => {
  it("draws CPU, memory, network and block I/O charts by container name", async () => {
    const fetchFn = setup();
    expect(await screen.findByRole("group", { name: "CPU chart" })).toBeInTheDocument();
    expect(await screen.findByRole("group", { name: "Memory chart" })).toBeInTheDocument();
    expect(screen.getByText("limit 1.0 GiB")).toBeInTheDocument();
    expect(await screen.findByRole("group", { name: "Network chart" })).toBeInTheDocument();
    expect(await screen.findByRole("group", { name: "Block I/O chart" })).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([u]) => u === "/api/hosts/h1/metrics/containers/my%20app?range=1h")).toBe(true);
  });

  it("says there is no history yet until two samples exist", async () => {
    setup({ history: { range: "1h", step: 60, points: [containerPoint(T0)] } });
    expect(await screen.findByText(/No history yet/)).toHaveTextContent("every minute");
  });

  it("explains that history is off, with the settings link for admins", async () => {
    setup({ history: { range: "1h", step: 60, points: null }, enabled: false, admin: true });
    expect(await screen.findByRole("link", { name: /Turn it on/ })).toHaveAttribute("href", "/settings/server");
  });

  it("tells users who can turn history on", async () => {
    setup({ history: { range: "1h", step: 60, points: [] }, enabled: false });
    expect(await screen.findByText(/an admin can turn history on/)).toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });

  it("shows a failure without breaking the page", async () => {
    setup({ status: 500, history: { error: "database is locked" } });
    expect(await screen.findByText("History is not available: database is locked")).toBeInTheDocument();
  });

  it("switches ranges within the retention", async () => {
    const user = userEvent.setup();
    const fetchFn = setup({ admin: true, retention: 72 });
    const picker = await screen.findByRole("radiogroup", { name: "Time range" });
    await vi.waitFor(() => expect(within(picker).getAllByRole("radio")).toHaveLength(4));
    expect(within(picker).queryByRole("radio", { name: "7 d" })).not.toBeInTheDocument();
    await user.click(within(picker).getByRole("radio", { name: "3 d" }));
    expect(within(picker).getByRole("radio", { name: "3 d" })).toHaveAttribute("aria-checked", "true");
    await vi.waitFor(() => expect(fetchFn.mock.calls.some(([u]) => String(u).endsWith("?range=72h"))).toBe(true));
  });

  it("non-admins get the default ranges (the retention is an admin setting)", async () => {
    const fetchFn = setup();
    const picker = await screen.findByRole("radiogroup", { name: "Time range" });
    expect(within(picker).getAllByRole("radio").map((r) => r.textContent)).toEqual(["1 h", "6 h", "24 h"]);
    expect(fetchFn.mock.calls.some(([u]) => u === "/api/settings/server")).toBe(false);
  });
});

describe("history helpers", () => {
  it("ends the window at now or at the newest point", () => {
    expect(timeWindow([{ t: 1000 }], 60, "1h", 5000)).toEqual({ from: 1400, to: 5000 });
    expect(timeWindow([{ t: 9000 }], 60, "1h", 5000)).toEqual({ from: 9060 - 3600, to: 9060 });
  });

  it("names the sampling interval", () => {
    expect(everyText(60)).toBe("every minute");
    expect(everyText(300)).toBe("every 5 minutes");
    expect(everyText(15)).toBe("every 15 s");
  });
});
