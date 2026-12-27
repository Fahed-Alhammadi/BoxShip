import { afterEach, describe, expect, it, vi } from "vitest";
import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { resetLive, setStreamPhase } from "../api/live";
import { HostOverviewPage } from "./HostOverviewPage";
import { jsonResponse, mockFetch, renderWithProviders, setVisibility } from "../test-utils";
import { hostPoint, hostSummary, T0, withAuth } from "../components/metrics/fixtures";

afterEach(() => {
  vi.unstubAllGlobals();
  resetLive();
});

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
  containers?: unknown[] | Promise<unknown[]>;
  points?: unknown[];
}

function renderPage({ disk: diskReply = () => jsonResponse(200, disk), summary = metricsSummary, jobs = [job], host = localHost, containers: boxes = containers, points = [hostPoint(T0), hostPoint(T0 + 60, { cpu: 80 })] }: Replies = {}, admin = false) {
  const fetchFn = mockFetch((url) => {
    if (url.includes("/disk-usage")) return diskReply();
    if (url === "/api/metrics/summary") return jsonResponse(200, summary);
    if (url === "/api/hosts") return jsonResponse(200, [host]);
    if (url.endsWith("/overview")) return jsonResponse(200, overview);
    if (url.startsWith("/api/hosts/local/containers")) return Promise.resolve(boxes).then((b) => jsonResponse(200, b));
    if (url === "/api/hosts/local/images") return jsonResponse(200, images);
    if (url.startsWith("/api/hosts/local/updates/jobs")) return jsonResponse(200, jobs);
    if (url.startsWith("/api/hosts/local/metrics?"))
      return jsonResponse(200, { host: { range: "1h", step: 60, points }, disk: [], source: "", notes: [] });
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
    expect(await screen.findByRole("heading", { name: "Dashboard" })).toBeInTheDocument();
    expect(await screen.findByText(/^Debian GNU\/Linux 13.* · Docker 29\.0\.1 · 4 CPUs · 8\.0 GiB memory · Local socket$/)).toBeInTheDocument();
  });

  it("counts what the host holds in tiles, with links to filtered lists", async () => {
    renderPage();
    const line = within(await screen.findByRole("list", { name: "On this host" }));
    expect(line.getByText("3 running")).toBeInTheDocument();
    expect(line.getByRole("link", { name: "12 images" })).toHaveAttribute("href", "/hosts/local/images");
    expect(line.getByText("1 unused")).toBeInTheDocument();
    expect(await line.findByRole("link", { name: "2 published ports" })).toHaveAttribute("href", "/hosts/local/ports");
    expect(line.getByRole("link", { name: "4 networks" })).toHaveAttribute("href", "/hosts/local/networks");
    expect(line.getByRole("link", { name: "6 volumes" })).toHaveAttribute("href", "/hosts/local/volumes");
    expect(line.getByRole("link", { name: "5 containers" })).toHaveAttribute("href", "/hosts/local/containers");
    // Nothing to update: it says so.
    expect(line.getByRole("link", { name: "0 updates" })).toHaveAttribute("href", "/hosts/local/updates");
    expect(line.getByText("up to date")).toBeInTheDocument();
    expect(line.getByRole("link", { name: "1 GPU" })).toHaveAttribute("href", "/hosts/local/gpus");
  });

  it("has no tile for GPUs on a host without one", async () => {
    renderPage({ summary: { ...metricsSummary, hosts: [{ ...hostSummary("local"), gpus: 0 }] } });
    expect(await screen.findByRole("link", { name: "6 volumes" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /GPU/ })).not.toBeInTheDocument();
  });

  it("shows the latest workload update above the events and opens its job", async () => {
    renderPage();
    const card = (await screen.findByRole("heading", { name: "Activity" })).closest("section")!;
    expect(within(card).getByRole("link", { name: "All activity" })).toHaveAttribute("href", "/hosts/local/events");
    expect(await within(card).findByText("homepage, monitoring")).toBeInTheDocument();
    expect(within(card).getByText("Done")).toBeInTheDocument();
    await userEvent.click(within(card).getByRole("button", { name: "View job" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  it("says when no workload was updated yet", async () => {
    renderPage({ jobs: [] });
    expect(await screen.findByText("No updates by BoxShip on this host yet.")).toBeInTheDocument();
  });

  it("shows each stack with its containers, and the ones without a stack last", async () => {
    const boxes = [
      { ...containers[0], composeProject: "web" },
      { ...containers[1], composeProject: "monitoring", status: "Up 2 hours (unhealthy)" },
      { ...containers[3], composeProject: "monitoring" },
      containers[2],
    ];
    renderPage({ containers: boxes });
    const card = (await screen.findByRole("heading", { name: "Stacks and services" })).closest("section")!;
    expect(await within(card).findByRole("link", { name: "monitoring" })).toHaveAttribute("href", "/hosts/local/stacks/external/monitoring");
    const pile = within(within(card).getByRole("list", { name: "Containers of monitoring" }));
    expect(pile.getByRole("link", { name: "grafana, unhealthy" })).toHaveAttribute("href", "/hosts/local/containers/g1");
    expect(pile.getByRole("link", { name: "worker, stopped" })).toBeInTheDocument();
    expect(within(card).getByText("1 unhealthy, 1 of 2 running")).toBeInTheDocument();
    expect(within(card).getAllByRole("list", { name: /^Containers of/ }).at(-1)).toHaveAccessibleName("Containers of Without a stack");
    expect(within(card).getByRole("link", { name: "Without a stack" })).toHaveAttribute("href", "/hosts/local/containers?stack=-");
  });

  it("says calmly that nothing needs attention, only once that is known", async () => {
    let release = () => {};
    const gate = new Promise<void>((r) => (release = r));
    renderPage({ containers: gate.then(() => [containers[0]]) });
    expect(await screen.findByRole("heading", { name: "Dashboard" })).toBeInTheDocument();
    expect(screen.queryByText("Nothing needs attention")).not.toBeInTheDocument();
    release();
    expect(await screen.findByText("Nothing needs attention")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /^Needs attention/ })).not.toBeInTheDocument();
  });

  it("names what is stopped and what waits instead of saying that all is well", async () => {
    renderPage({ containers: [containers[0], { ...containers[3], name: "backup", status: "Exited (0) 2 days ago" }] });
    const line = within(await screen.findByRole("list", { name: "At a glance" }));
    expect(line.getByText("No unhealthy containers")).toBeInTheDocument();
    expect(line.getByRole("link", { name: "1 stopped (backup)" })).toHaveAttribute("href", "/hosts/local/containers?state=stopped");
    expect(screen.queryByText("Nothing needs attention")).not.toBeInTheDocument();
  });

  it("leads with what needs attention", async () => {
    renderPage({ jobs: [{ ...job, status: "failed", error: "pull failed" }] });
    const strip = (await screen.findByRole("heading", { name: /^Needs attention/ })).closest("section")!;
    expect(await within(strip).findByRole("link", { name: "worker" })).toHaveAttribute("href", "/hosts/local/containers/x1");
    expect(within(strip).getByText("Stopped with an error")).toBeInTheDocument();
    expect(await within(strip).findByText("Update failed")).toBeInTheDocument();
    expect(within(strip).getByText("pull failed")).toBeInTheDocument();
    expect(within(strip).getByRole("button", { name: "View job" })).toBeInTheDocument();
  });

  it("shows CPU, memory, disk and network with their last hour", async () => {
    renderPage();
    const strip = within(await screen.findByRole("region", { name: "Host resources" }));
    expect(screen.getByRole("link", { name: "Resources" })).toHaveAttribute("href", "/hosts/local/metrics");
    expect(await strip.findByText("42 %")).toBeInTheDocument();
    expect(await strip.findByRole("img", { name: "CPU over the last hour, at most 80 %" })).toBeInTheDocument();
    expect(strip.getByText("4 CPUs, peak 80 %")).toBeInTheDocument();
    expect(strip.getByText("6.0 GiB of 8.0 GiB")).toBeInTheDocument();
    expect(strip.getByText("95 GiB of 100 GiB")).toBeInTheDocument();
    expect(strip.getByRole("img", { name: /^Network traffic over the last hour/ })).toBeInTheDocument();
  });

  it("says what is not measured and draws no line for it", async () => {
    const latest = hostPoint(T0, { netRx: null, netTx: null });
    renderPage({ summary: { ...metricsSummary, hosts: [hostSummary("local", { latest })] }, points: [hostPoint(T0, { netRx: null, netTx: null }), hostPoint(T0 + 60, { netRx: null, netTx: null })] });
    const strip = within(await screen.findByRole("region", { name: "Host resources" }));
    expect(await strip.findByText("42 %")).toBeInTheDocument();
    expect(strip.getByText("Not measured")).toBeInTheDocument();
    expect(strip.queryByRole("img", { name: /Network/ })).not.toBeInTheDocument();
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

    await userEvent.click(screen.getByRole("button", { name: "Measure again" }));
    await vi.waitFor(() =>
      expect(fetchFn.mock.calls.some(([u]) => String(u) === "/api/hosts/local/disk-usage?refresh=1")).toBe(true),
    );
  });

  it("waits for the first sample", async () => {
    renderPage({ summary: { ...metricsSummary, hosts: [hostSummary("local", { latest: null })] }, points: [] });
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
    act(() => setStreamPhase("closed"));
    expect(screen.getByRole("button", { name: /Refresh all/ })).toBeDisabled();
  });

  it("says Offline without a time when none is known", async () => {
    renderPage({ host: { ...localHost, kind: "agent", status: "offline" } });
    // The state beside the title, and the line under it.
    expect(await screen.findAllByText("Offline")).toHaveLength(2);
  });

  it("measures disk use only when asked, and keeps the figures meanwhile", async () => {
    let n = 0;
    let release = () => {};
    const fetchFn = renderPage({
      disk: () => (n++ === 0 ? jsonResponse(200, disk) : new Promise<Response>((r) => (release = () => r(jsonResponse(200, { ...disk, volumes: row(6, 7 * 1024 ** 3) }))))),
    });
    expect(await screen.findByText("2.0 GiB")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Measure again" }));
    expect(screen.getByText("2.0 GiB")).toBeInTheDocument();
    release();
    expect(await screen.findByText("7.0 GiB")).toBeInTheDocument();
    // Only while changes do not arrive by themselves.
    act(() => setStreamPhase("open"));
    expect(screen.queryByRole("button", { name: /Refresh all/ })).not.toBeInTheDocument();
    act(() => setStreamPhase("closed"));
    await userEvent.click(screen.getByRole("button", { name: /Refresh all/ }));
    act(() => setVisibility("visible"));
    await new Promise((r) => setTimeout(r, 100));
    expect(fetchFn.mock.calls.filter(([u]) => String(u).includes("/disk-usage"))).toHaveLength(2);
  });

  it("keeps an open job dialog when its job stops being the latest", async () => {
    const jobs: unknown[] = [{ ...job, status: "failed", error: "pull failed" }];
    renderPage({ jobs, containers: [] });
    const strip = (await screen.findByRole("heading", { name: /^Needs attention/ })).closest("section")!;
    await userEvent.click(await within(strip).findByRole("button", { name: "View job" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    jobs.unshift({ ...job, id: "j2", status: "done", startedAt: "2026-12-16T14:30:00Z" });
    act(() => setVisibility("visible"));
    await vi.waitFor(() => expect(screen.queryByRole("heading", { name: /^Needs attention/ })).not.toBeInTheDocument());
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });
});
