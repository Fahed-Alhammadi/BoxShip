import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import type { Host } from "../../api/types";
import { containerRow, hostPoint, MockWebSocket, PROC_NOTE, T0, withAuth } from "../../components/metrics/fixtures";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import { HostMetricsPage } from "./HostMetricsPage";
import { sortRows } from "./ContainerTable";

beforeEach(() => {
  MockWebSocket.instances = [];
  vi.stubGlobal("WebSocket", MockWebSocket);
});
afterEach(() => vi.unstubAllGlobals());

const engine = { version: "29.0", os: "linux", arch: "amd64" };
const hostOnline: Host = { id: "h1", name: "box", kind: "agent", status: "online", error: "", engine };

interface Opts {
  admin?: boolean;
  host?: Host;
  enabled?: boolean;
  retention?: number;
  points?: unknown[];
  notes?: string[];
  rows?: unknown;
}

function setup(o: Opts = {}) {
  const fetchFn = mockFetch((url) => {
    if (url === "/api/hosts") return jsonResponse(200, [o.host ?? hostOnline]);
    if (url === "/api/metrics/summary") return jsonResponse(200, { enabled: o.enabled ?? true, interval: 60, hosts: [] });
    if (url === "/api/settings/server") return jsonResponse(200, { values: { metricsRetentionHours: o.retention ?? 24 } });
    if (url.startsWith("/api/hosts/h1/metrics?range="))
      return jsonResponse(200, {
        host: { range: url.split("=")[1], step: 60, points: o.points ?? [hostPoint(T0), hostPoint(T0 + 60, { cpu: 50 })] },
        disk: [{ path: "/var/lib/docker", used: 40, total: 100, at: T0 }],
        source: "host",
        notes: o.notes ?? [],
      });
    if (url === "/api/hosts/h1/metrics/containers")
      return jsonResponse(200, o.rows ?? [containerRow("web", 5, 100), containerRow("db", 40, 50), containerRow("old", null, null, { containerId: "" })]);
    return jsonResponse(404, { error: "not found" });
  });
  const view = renderWithProviders(
    withAuth(
      <Routes>
        <Route path="/hosts/:hostId/metrics" element={<HostMetricsPage />} />
      </Routes>,
      o.admin ?? false,
    ),
    "/hosts/h1/metrics",
  );
  return { fetchFn, ...view };
}

describe("HostMetricsPage", () => {
  it("updates the live tiles from the socket and closes it on unmount", async () => {
    const { unmount } = setup();
    expect(await screen.findByRole("heading", { name: "Resources" })).toBeInTheDocument();
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    const ws = MockWebSocket.last();
    expect(ws.url).toMatch(/\/api\/hosts\/h1\/metrics\/live$/);
    expect(screen.getByRole("status")).toHaveTextContent("Connecting to live values…");
    act(() => ws.receive({ type: "sample", source: "host", ...hostPoint(T0, { cpu: 12.5, swapUsed: 512 * 1024 ** 2 }) }));
    expect(screen.getByRole("status")).toHaveTextContent("Live");
    const strip = screen.getByRole("region", { name: "Live values" });
    const figure = (name: string) => within(strip).getByText(name).closest("div")!;
    const cpu = figure("CPU");
    expect(cpu).toHaveTextContent("13 %");
    expect(cpu).toHaveTextContent("Load 0.5 (1 min)");
    expect(figure("Memory")).toHaveTextContent("6.0 GiB");
    expect(screen.getByRole("meter", { name: "Swap" }).getAttribute("aria-valuetext")).toContain("512 MiB");
    expect(strip).toHaveTextContent("3 containers running");
    expect(figure("Disk")).toHaveTextContent("95 %");
    // Disk: the live value for the Docker data root, the helper's result for the other file systems.
    await screen.findByRole("meter", { name: "Docker data (/var/lib/docker)" });
    expect(screen.getByRole("meter", { name: "Docker data (/var/lib/docker)" })).toHaveAttribute("aria-valuenow", "95");
    expect(screen.getAllByRole("meter").filter((m) => m.getAttribute("aria-label")?.includes("Docker data"))).toHaveLength(1);
    act(() => ws.receive({ type: "sample", source: "host", ...hostPoint(T0 + 2, { cpu: 80 }) }));
    expect(cpu).toHaveTextContent("80 %");
    unmount();
    expect(ws.closed).toBe(true);
  });

  it("draws the history charts and changes the range", async () => {
    const user = userEvent.setup();
    const { fetchFn } = setup({ admin: true, retention: 168 });
    expect(await screen.findByRole("group", { name: "CPU chart" })).toBeInTheDocument();
    expect(await screen.findByRole("group", { name: "Disk chart" })).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([u]) => u === "/api/hosts/h1/metrics?range=6h")).toBe(true);
    const picker = screen.getByRole("radiogroup", { name: "Time range" });
    await vi.waitFor(() => expect(within(picker).getAllByRole("radio")).toHaveLength(5));
    await user.click(within(picker).getByRole("radio", { name: "7 d" }));
    await vi.waitFor(() => expect(fetchFn.mock.calls.some(([u]) => u === "/api/hosts/h1/metrics?range=168h")).toBe(true));
  });

  it("falls back to a shorter range when the retention is short", async () => {
    const { fetchFn } = setup({ admin: true, retention: 2 });
    const picker = await screen.findByRole("radiogroup", { name: "Time range" });
    await vi.waitFor(() => expect(within(picker).getAllByRole("radio")).toHaveLength(1));
    expect(within(picker).getByRole("radio", { name: "1 h" })).toHaveAttribute("aria-checked", "true");
    await vi.waitFor(() => expect(fetchFn.mock.calls.some(([u]) => u === "/api/hosts/h1/metrics?range=1h")).toBe(true));
  });

  it("shows the /proc note with a copyable compose line to admins", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    const user = userEvent.setup();
    // After setup(): user-event installs its own clipboard stub.
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    setup({ admin: true, notes: [PROC_NOTE, "update the agent to 0.5 for host metrics"] });
    expect(await screen.findByText(PROC_NOTE)).toBeInTheDocument();
    expect(screen.getByText("update the agent to 0.5 for host metrics")).toBeInTheDocument();
    expect(screen.getByText("- /proc:/host/proc:ro")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith("- /proc:/host/proc:ro");
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  it("gives users a plain explanation instead of the compose line", async () => {
    setup({ notes: [PROC_NOTE] });
    expect(await screen.findByText(/An admin can turn them on/)).toBeInTheDocument();
    expect(screen.queryByText("- /proc:/host/proc:ro")).not.toBeInTheDocument();
  });

  it("merges notes from live frames (e.g. an old agent) and shows live errors", async () => {
    setup();
    await vi.waitFor(() => expect(MockWebSocket.instances).toHaveLength(1));
    act(() => MockWebSocket.last().receive({ type: "error", message: "the agent is too old for host metrics: update it" }));
    expect(screen.getByRole("status")).toHaveTextContent("Live values failed: the agent is too old for host metrics: update it");
    expect(screen.getByRole("button", { name: "Retry now" })).toBeInTheDocument();
    act(() => MockWebSocket.last().receive({ type: "sample", source: "container", notes: ["network needs the mount"], ...hostPoint(T0, { netRx: null, netTx: null }) }));
    expect(screen.getByText("network needs the mount")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("container view");
    const network = within(screen.getByRole("region", { name: "Live values" })).getByText("Network").closest("div");
    expect(network).toHaveTextContent("Not measured");
  });

  it("does not open a live socket for an offline host but still shows history", async () => {
    setup({ host: { ...hostOnline, status: "offline" } });
    expect(await screen.findByText(/The host is offline/)).toBeInTheDocument();
    expect(await screen.findByRole("group", { name: "CPU chart" })).toBeInTheDocument();
    expect(MockWebSocket.instances).toHaveLength(0);
  });

  it("says when there is no history yet", async () => {
    setup({ points: [] });
    expect(await screen.findByText(/No history yet/)).toBeInTheDocument();
  });

  it("explains history off with the settings link for admins", async () => {
    setup({ admin: true, enabled: false, points: [] });
    expect(await screen.findByRole("link", { name: /Turn it on/ })).toHaveAttribute("href", "/settings/server");
    expect(screen.queryByText(/No history yet/)).not.toBeInTheDocument();
  });

  it("lists containers, sorts them and links a row to its history", async () => {
    const user = userEvent.setup();
    setup();
    const table = await screen.findByRole("table");
    const names = () => within(table).getAllByRole("rowheader").map((r) => r.textContent);
    expect(names()).toEqual(["db", "web", "old (not running)"]);
    expect(within(table).getByRole("link", { name: "web" })).toHaveAttribute("href", "/hosts/h1/containers/web-id?tab=stats");
    await user.click(within(table).getByRole("button", { name: /Name/ }));
    expect(names()).toEqual(["db", "old (not running)", "web"]);
    expect(within(table).getByRole("columnheader", { name: /Name/ })).toHaveAttribute("aria-sort", "ascending");
    await user.click(within(table).getByRole("button", { name: /Memory/ }));
    expect(names()).toEqual(["web", "db", "old (not running)"]);
    await user.click(within(table).getByRole("button", { name: /Memory/ }));
    expect(names()).toEqual(["db", "web", "old (not running)"]);
  });

  it("says when no container has samples", async () => {
    setup({ rows: [] });
    expect(await screen.findByText(/No container samples yet/)).toBeInTheDocument();
  });
});

describe("sortRows", () => {
  it("keeps rows without values last in both directions", () => {
    const rows = [containerRow("a", null, null), containerRow("b", 1, 1), containerRow("c", 2, 2)];
    expect(sortRows(rows, { key: "cpu", desc: true }).map((r) => r.name)).toEqual(["c", "b", "a"]);
    expect(sortRows(rows, { key: "cpu", desc: false }).map((r) => r.name)).toEqual(["b", "c", "a"]);
    expect(sortRows(rows, { key: "name", desc: true }).map((r) => r.name)).toEqual(["c", "b", "a"]);
  });
});
