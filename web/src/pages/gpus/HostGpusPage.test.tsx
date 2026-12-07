import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { HostGpusPage } from "./HostGpusPage";
import type { GpuInfo, GpuReadings } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const T4 = { index: 0, uuid: "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6", model: "Tesla T4", busId: "0000:0a:00.0" };
const info: GpuInfo = { available: true, runtime: true, defaultRuntime: "runc", cdi: [], devices: [T4], source: "host" };

function show(g: GpuInfo, readings: GpuReadings | null) {
  const fetchFn = mockFetch((url) => {
    if (url === "/api/hosts/h1/gpus/readings") return readings ? jsonResponse(200, readings) : jsonResponse(404, {});
    if (url.startsWith("/api/hosts/h1/gpus")) return jsonResponse(200, g);
    return jsonResponse(404, {});
  });
  renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/gpus" element={<HostGpusPage />} />
    </Routes>,
    "/hosts/h1/gpus",
  );
  return fetchFn;
}

function cell(list: HTMLElement, name: string) {
  return within(list).getByText(name).parentElement as HTMLElement;
}

describe("HostGpusPage", () => {
  it("shows load, temperature, memory, power and fan of a GPU", async () => {
    show(info, {
      at: 1_800_000_000,
      readings: [
        { index: 0, uuid: T4.uuid, load: 37, temperature: 61, memoryUsed: 1024 * 2 ** 20, memoryTotal: 16384 * 2 ** 20, power: 41.6, fan: 44 },
      ],
    });
    const list = await screen.findByLabelText("Readings of GPU 0");
    await vi.waitFor(() => expect(cell(list, "Load")).toHaveTextContent("37 %"));
    expect(cell(list, "Temperature")).toHaveTextContent("61 °C");
    expect(cell(list, "Memory")).toHaveTextContent(/1(\.0)? GiB of 16(\.0)? GiB/);
    expect(cell(list, "Power")).toHaveTextContent("42 W");
    expect(cell(list, "Fan")).toHaveTextContent("44 %");
    expect(screen.getByText("On")).toBeInTheDocument();
  });

  it("a value the GPU does not report is not shown as zero", async () => {
    show(info, {
      at: 1_800_000_000,
      readings: [{ index: 0, uuid: T4.uuid, load: 0, temperature: 38, memoryUsed: null, memoryTotal: null, power: null, fan: null }],
    });
    const list = await screen.findByLabelText("Readings of GPU 0");
    await vi.waitFor(() => expect(cell(list, "Load")).toHaveTextContent("0 %"));
    expect(cell(list, "Fan")).toHaveTextContent("Not reported");
    expect(cell(list, "Power")).toHaveTextContent("Not reported");
    expect(cell(list, "Memory")).toHaveTextContent("Not reported");
  });

  it("says why there are no readings", async () => {
    show(info, { at: 0, readings: [], note: "nvidia-smi could not be started on this host." });
    expect(await screen.findByRole("alert")).toHaveTextContent("GPU readings are not available: nvidia-smi could not be started");
    const list = screen.getByLabelText("Readings of GPU 0");
    expect(cell(list, "Load")).toHaveTextContent("Not reported");
    expect(screen.getAllByText("Not available").length).toBeGreaterThan(0);
  });

  it("does not ask for readings where Docker cannot give a container a GPU", async () => {
    const fetchFn = show({ ...info, available: false, runtime: false, reason: "no runtime" }, null);
    await screen.findByLabelText("Readings of GPU 0");
    expect(fetchFn.mock.calls.some(([u]) => u === "/api/hosts/h1/gpus/readings")).toBe(false);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("lists the GPUs nvidia-smi named when the host listed none", async () => {
    show(
      { ...info, devices: [], source: "" },
      { at: 1, readings: [{ index: 0, uuid: T4.uuid, load: 5, temperature: 40, memoryUsed: null, memoryTotal: null, power: null, fan: null }] },
    );
    const list = await screen.findByLabelText("Readings of GPU 0");
    expect(cell(list, "Temperature")).toHaveTextContent("40 °C");
  });
});
