import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { HostOverviewPage } from "./HostOverviewPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { hostPoint, hostSummary, PROC_NOTE, T0, withAuth } from "../components/metrics/fixtures";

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

function renderPage(diskReply: () => Response | Promise<Response>, summary: unknown = metricsSummary, admin = false) {
  const fetchFn = mockFetch((url) => {
    if (url.includes("/disk-usage")) return diskReply();
    if (url === "/api/metrics/summary") return jsonResponse(200, summary);
    // GpuCard (Area B3) and anything else unknown: not found.
    if (url.endsWith("/overview")) return jsonResponse(200, overview);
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
  it("renders engine facts and counts with links to filtered lists", async () => {
    renderPage(() => jsonResponse(200, disk));
    expect(await screen.findByText("29.0.1")).toBeInTheDocument();
    expect(screen.getByText("8.0 GiB")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "3 running" })).toHaveAttribute("href", "/hosts/local/containers?state=running");
    expect(screen.getByRole("link", { name: "1 stopped" })).toHaveAttribute("href", "/hosts/local/containers?state=stopped");
    expect(screen.getByText("12", { selector: "span" })).toBeInTheDocument();
    expect(screen.getByText("6", { selector: "span" })).toBeInTheDocument();
  });

  it("loads disk use separately with a waiting message, and refreshes on demand", async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const fetchFn = renderPage(async () => {
      await gate;
      return jsonResponse(200, disk);
    });
    expect(await screen.findByText("29.0.1")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("can take a few seconds");
    release();
    expect(await screen.findByText("2.0 GiB")).toBeInTheDocument();
    expect(screen.getByRole("rowheader", { name: "Build cache" })).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await vi.waitFor(() =>
      expect(fetchFn.mock.calls.some(([u]) => String(u) === "/api/hosts/local/disk-usage?refresh=1")).toBe(true),
    );
  });

  it("shows the Resources card with meters and a link to Metrics", async () => {
    renderPage(() => jsonResponse(200, disk));
    const link = await screen.findByRole("link", { name: /Resources/ });
    expect(link).toHaveAttribute("href", "/hosts/local/metrics");
    const card = link.closest("section")!;
    expect(await within(card).findByRole("meter", { name: "CPU" })).toHaveAttribute("aria-valuenow", "42");
    expect(within(card).getByText("6.0 GiB of 8.0 GiB")).toBeInTheDocument();
    expect(within(card).getByText("95 GiB of 100 GiB")).toBeInTheDocument();
    expect(within(card).getByText(/GPU ×1/)).toBeInTheDocument();
  });

  it("waits for the first sample", async () => {
    renderPage(() => jsonResponse(200, disk), { ...metricsSummary, hosts: [hostSummary("local", { latest: null })] });
    expect(await screen.findByText(/Waiting for the first sample/)).toBeInTheDocument();
  });

  it("says history is off when there is no sample", async () => {
    renderPage(() => jsonResponse(200, disk), { enabled: false, interval: 60, hosts: [] }, true);
    expect(await screen.findByRole("link", { name: /Turn it on/ })).toHaveAttribute("href", "/settings/server");
  });

  it("shows the compose line for network traffic to admins", async () => {
    const s = { ...metricsSummary, hosts: [hostSummary("local", { latest: hostPoint(T0, { netRx: null, netTx: null }), notes: [PROC_NOTE] })] };
    renderPage(() => jsonResponse(200, disk), s, true);
    expect(await screen.findByText("- /proc:/host/proc:ro")).toBeInTheDocument();
    expect(screen.getByText(/Network not measured/)).toBeInTheDocument();
  });
});
