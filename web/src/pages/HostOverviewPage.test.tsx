import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { HostOverviewPage } from "./HostOverviewPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { hostPoint, hostSummary, T0, withAuth } from "../components/metrics/fixtures";

afterEach(() => vi.unstubAllGlobals());

const overview = {
  info: {
    name: "box", serverVersion: "29.0.1", apiVersion: "1.52", os: "Debian GNU/Linux 13", osType: "linux",
    kernelVersion: "6.12.0", arch: "aarch64", storageDriver: "overlayfs", dockerRootDir: "/var/lib/docker",
    cpus: 4, memTotal: 8 * 1024 ** 3, containers: 5, running: 3, paused: 1, stopped: 1, images: 12,
  },
  networks: 4,
  volumes: 6,
};
const row = (count: number, size: number) => ({ count, active: 1, size, reclaimable: size / 2 });
const disk = { images: row(12, 2 * 1024 ** 3), containers: row(5, 1024), volumes: row(6, 1024 ** 2), buildCache: row(0, 0) };

const metricsSummary = { enabled: true, interval: 60, hosts: [hostSummary("other"), hostSummary("local", { gpus: 1 })] };

const localHost = { id: "local", name: "atlas", kind: "local", status: "online", error: "", engine: { version: "29.0.1", os: "linux", arch: "arm64" } };
const cbase = { status: "Up 2 hours", created: "2026-01-01T00:00:00Z", composeProject: "", labels: null, state: "running" };
const containers = [
  { ...cbase, id: "h1", name: "homepage", image: "ghcr.io/gethomepage/homepage:v1.8.1", ports: [{ ip: "0.0.0.0", private: 3000, public: 8080, type: "tcp" }] },
  { ...cbase, id: "g1", name: "grafana", image: "grafana/grafana:12.1.1", ports: [{ ip: "127.0.0.1", private: 3000, public: 3001, type: "tcp" }] },
  { ...cbase, id: "p1", name: "postgres", image: "postgres:16-alpine", ports: [{ ip: "", private: 5432, public: 0, type: "tcp" }] },
  { ...cbase, id: "x1", name: "worker", image: "busybox", state: "exited", status: "Exited (1) 2 hours ago", ports: null },
];
const images = [
  { id: "i1", repoTags: ["a"], repoDigests: [], created: "", size: 1, containers: 1, inUse: true, dangling: false },
  { id: "i2", repoTags: ["b"], repoDigests: [], created: "", size: 1, containers: 0, inUse: false, dangling: false },
];
const job = {
  id: "j1",
  kind: "host-all",
  hostId: "local",
  target: "",
  status: "done",
  steps: [],
  items: [
    { kind: "container", target: "homepage", status: "done" },
    { kind: "stack", target: "monitoring", status: "done" },
  ],
  startedBy: 1,
  startedAt: "2026-12-15T14:30:00Z",
  endedAt: "2026-12-15T14:32:00Z",
};

interface Replies {
  disk?: () => Response | Promise<Response>;
  summary?: unknown;
  jobs?: unknown[];
  host?: Record<string, unknown>;
}

function renderPage({ disk: diskReply = () => jsonResponse(200, disk), summary = metricsSummary, jobs = [job], host = localHost }: Replies = {}, admin = false) {
  const fetchFn = mockFetch((url) => {
    if (url.includes("/disk-usage")) return diskReply();
    if (url === "/api/metrics/summary") return jsonResponse(200, summary);
    if (url === "/api/hosts") return jsonResponse(200, [host]);
    if (url.endsWith("/overview")) return jsonResponse(200, overview);
    if (url.startsWith("/api/hosts/local/containers")) return jsonResponse(200, containers);
    if (url === "/api/hosts/local/images") return jsonResponse(200, images);
    if (url.startsWith("/api/hosts/local/updates/jobs")) return jsonResponse(200, jobs);
    if (url.startsWith("/api/hosts/local/metrics?"))
      return jsonResponse(200, { host: { range: "1h", step: 60, points: [hostPoint(T0), hostPoint(T0 + 60, { cpu: 80 })] }, disk: [], source: "", notes: [] });
    if (url === "/api/updates/summary")
      return jsonResponse(200, {
        enabled: true,
        intervalHours: 6,
        total: 0,
        hosts: [{ hostId: "local", available: 0, stacks: 0, notCheckable: 0, errors: 0, running: false, lastRun: "2026-12-15T14:05:00Z" }],
        boxShip: { current: "1.18.0" },
      });
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    withAuth(
      <Routes>
        <Route path="/hosts/:hostId" element={<HostOverviewPage />} />
      </Routes>,
      admin,
    ),
    "/hosts/local",
  );
  return fetchFn;
}

describe("HostOverviewPage", () => {
  it("names the engine, the OS and how BoxShip reaches the host", async () => {
    renderPage();
    expect(await screen.findByRole("heading", { name: "Host overview" })).toBeInTheDocument();
    expect(await screen.findByText(/Docker Engine 29\.0\.1 · Debian GNU\/Linux 13 · Local socket/)).toBeInTheDocument();
  });

  it("shows the four figures from real data, with links to filtered lists", async () => {
    renderPage();
    expect(await screen.findByRole("link", { name: "3 running" })).toHaveAttribute("href", "/hosts/local/containers?state=running");
    expect(screen.getByRole("link", { name: "1 stopped" })).toHaveAttribute("href", "/hosts/local/containers?state=stopped");
    expect(await screen.findByText("1 unused")).toBeInTheDocument();
    const ports = screen.getByRole("link", { name: "Port bindings" }).closest("section")!;
    expect(within(ports).getByText("2")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Port bindings" })).toHaveAttribute("href", "/hosts/local/ports");
    expect(await screen.findByText("Inventory is current")).toBeInTheDocument();
  });

  it("shows the latest workload update and opens its job", async () => {
    renderPage();
    const card = (await screen.findByRole("heading", { name: "Latest workload update" })).closest("section")!;
    expect(await within(card).findByText("homepage + monitoring")).toBeInTheDocument();
    expect(within(card).getByText("Done")).toBeInTheDocument();
    expect(within(card).getByText(/2 workloads/)).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Updates" })).toHaveAttribute("href", "/hosts/local/updates");
    await userEvent.click(within(card).getByRole("button", { name: "View job" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  it("says when no workload was updated yet", async () => {
    renderPage({ jobs: [] });
    expect(await screen.findByText(/No workload on this host has been updated/)).toBeInTheDocument();
  });

  it("lists the inventory with state, image and ports, internal ones marked", async () => {
    renderPage();
    const card = (await screen.findByRole("heading", { name: "Container inventory" })).closest("section")!;
    const homepage = await within(card).findByRole("link", { name: "homepage" });
    expect(homepage).toHaveAttribute("href", "/hosts/local/containers/h1");
    expect(within(homepage.closest("tr")!).getByText(/0\.0\.0\.0:8080/)).toHaveTextContent("0.0.0.0:8080 → to 3000/tcp");
    expect(within(card).getByText("5432/tcp · internal only")).toBeInTheDocument();
    expect(within(card).getByText(/127\.0\.0\.1:3001/)).toBeInTheDocument();
    // The one in trouble comes first.
    expect(within(card).getAllByRole("row")[1]).toHaveTextContent("worker");
  });

  it("leads with what needs attention", async () => {
    renderPage({ jobs: [{ ...job, status: "failed", error: "pull failed" }] });
    const strip = (await screen.findByRole("heading", { name: "Needs attention" })).closest("section")!;
    expect(await within(strip).findByRole("link", { name: "worker" })).toHaveAttribute("href", "/hosts/local/containers/x1");
    expect(await within(strip).findByText(/update failed/)).toBeInTheDocument();
    expect(within(strip).getByRole("button", { name: "View job" })).toBeInTheDocument();
  });

  it("shows CPU now with the last hour as bars, and memory and disk", async () => {
    renderPage();
    const card = (await screen.findByRole("heading", { name: "Host resources" })).closest("section")!;
    expect(within(card).getByRole("link", { name: "Resources" })).toHaveAttribute("href", "/hosts/local/metrics");
    expect(await within(card).findByText("42 % CPU")).toBeInTheDocument();
    expect(await within(card).findByRole("img", { name: /CPU over the last hour/ })).toBeInTheDocument();
    expect(within(card).getByText("6.0 GiB of 8.0 GiB")).toBeInTheDocument();
    expect(within(card).getByText("95 GiB of 100 GiB")).toBeInTheDocument();
    expect(within(card).getByText(/GPU ×1/)).toBeInTheDocument();
  });

  it("loads disk use separately with a waiting message, and refreshes on demand", async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const fetchFn = renderPage({
      disk: async () => {
        await gate;
        return jsonResponse(200, disk);
      },
    });
    expect(await screen.findByText(/can take a few seconds/)).toBeInTheDocument();
    release();
    expect(await screen.findByText("2.0 GiB")).toBeInTheDocument();
    expect(screen.getByRole("rowheader", { name: "Build cache" })).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await vi.waitFor(() =>
      expect(fetchFn.mock.calls.some(([u]) => String(u) === "/api/hosts/local/disk-usage?refresh=1")).toBe(true),
    );
  });

  it("waits for the first sample", async () => {
    renderPage({ summary: { ...metricsSummary, hosts: [hostSummary("local", { latest: null })] } });
    expect(await screen.findByText(/Waiting for the first sample/)).toBeInTheDocument();
  });

  it("says history is off when there is no sample", async () => {
    renderPage({ summary: { enabled: false, interval: 60, hosts: [] } }, true);
    expect(await screen.findByRole("link", { name: /Turn it on/ })).toHaveAttribute("href", "/settings/server");
  });

  it("says when an offline host was last seen and turns off Refresh all", async () => {
    const seen = new Date(Date.now() - 5 * 60_000).toISOString();
    renderPage({ host: { ...localHost, kind: "agent", status: "offline", agent: { lastSeenAt: seen } } });
    expect(await screen.findByText(/Offline, last seen 5 min ago/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Refresh all/ })).toBeDisabled();
  });

  it("says Offline without a time when none is known", async () => {
    renderPage({ host: { ...localHost, kind: "agent", status: "offline" } });
    expect(await screen.findByText(/· Offline$/)).toBeInTheDocument();
  });
});
