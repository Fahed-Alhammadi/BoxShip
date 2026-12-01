import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { GpuCard } from "./GpuCard";
import type { GpuInfo } from "../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

const T4 = { index: 0, uuid: "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6", model: "Tesla T4", busId: "0000:0a:00.0" };
const base: GpuInfo = { available: false, runtime: false, defaultRuntime: "runc", cdi: [], devices: [], source: "host" };

function show(info: GpuInfo) {
  const fetchFn = mockFetch((url) => (url.startsWith("/api/hosts/h1/gpus") ? jsonResponse(200, info) : jsonResponse(404, {})));
  renderWithProviders(<GpuCard hostId="h1" />);
  return fetchFn;
}

describe("GpuCard", () => {
  it("no GPU support and no GPUs", async () => {
    show({ ...base, reason: "Docker reports no NVIDIA runtime and no NVIDIA CDI devices on this host" });
    expect(await screen.findByText("Not available")).toBeInTheDocument();
    expect(screen.getByText(/no NVIDIA runtime and no NVIDIA CDI devices/)).toBeInTheDocument();
    expect(screen.getByText("No NVIDIA GPUs found on this host.")).toBeInTheDocument();
    expect(screen.getByText("not installed")).toBeInTheDocument();
  });

  it("runtime only, null lists", async () => {
    show({ ...base, available: true, runtime: true, defaultRuntime: "nvidia", cdi: null, devices: null });
    expect(await screen.findByText("Available")).toBeInTheDocument();
    expect(screen.getByText("installed (default)")).toBeInTheDocument();
    expect(screen.getByText("none")).toBeInTheDocument();
  });

  it("GPUs without a runtime show the reason and the devices table", async () => {
    show({
      ...base,
      devices: [T4],
      reason: "NVIDIA GPUs found, but Docker has no NVIDIA runtime: install the NVIDIA Container Toolkit and restart Docker",
    });
    expect(await screen.findByText(/install the NVIDIA Container Toolkit/)).toBeInTheDocument();
    const table = screen.getByRole("table", { name: "GPUs of this host" });
    const row = within(table).getAllByRole("row")[1];
    expect(row).toHaveTextContent("Tesla T4");
    expect(row).toHaveTextContent("0000:0a:00.0");
    expect(within(row).getByTitle(T4.uuid)).toHaveTextContent("GPU-0d3a6b1e…");
  });

  it("old agent: availability from the engine, no GPU list", async () => {
    show({ ...base, available: true, runtime: false, cdi: ["nvidia.com/gpu=0", "nvidia.com/gpu=all"], source: "" });
    expect(await screen.findByText("Available")).toBeInTheDocument();
    expect(screen.getByText("nvidia.com/gpu=0, nvidia.com/gpu=all")).toBeInTheDocument();
    expect(screen.getByText(/Agents before 0.5/)).toBeInTheDocument();
  });

  it("Refresh asks the host again", async () => {
    const fetchFn = show({ ...base });
    await screen.findByText("Not available");
    await userEvent.click(screen.getByRole("button", { name: "Refresh GPU support" }));
    await vi.waitFor(() => expect(fetchFn.mock.calls.some(([u]) => u === "/api/hosts/h1/gpus?refresh=1")).toBe(true));
  });

  it("shows a failed check", async () => {
    mockFetch(() => jsonResponse(502, { error: "engine unreachable" }));
    renderWithProviders(<GpuCard hostId="h1" />);
    expect(await screen.findByRole("alert")).toHaveTextContent("engine unreachable");
  });
});
