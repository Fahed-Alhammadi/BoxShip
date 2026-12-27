import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router";
import { HostGpusPage } from "./HostGpusPage";
import type { GpuInfo, GpuReadings } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const T4 = { index: 0, uuid: "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6", model: "Tesla T4", busId: "0000:0a:00.0" };
const info: GpuInfo = { available: true, runtime: true, defaultRuntime: "runc", cdi: [], devices: [T4], source: "host" };

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/hosts/h1/gpus"]}>
        <Routes>
          <Route path="/hosts/:hostId/gpus" element={<HostGpusPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { client };
}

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
  return within(list).getByText(name).closest("div") as HTMLElement;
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
    expect(cell(list, "Memory")).toHaveTextContent(/6 %/);
    expect(list).toHaveTextContent(/1(\.0)? GiB of 16(\.0)? GiB/);
    expect(cell(list, "Power")).toHaveTextContent("42 W");
    expect(cell(list, "Temperature")).toHaveTextContent("Fan 44 %");
    expect(list).toHaveTextContent("Read every 10 seconds");
    expect(screen.getByText(/^1 GPU, ready for containers/)).toBeInTheDocument();
  });

  it("a value the GPU does not report is not shown as zero", async () => {
    show(info, {
      at: 1_800_000_000,
      readings: [{ index: 0, uuid: T4.uuid, load: 0, temperature: 38, memoryUsed: null, memoryTotal: null, power: null, fan: null }],
    });
    const list = await screen.findByLabelText("Readings of GPU 0");
    await vi.waitFor(() => expect(cell(list, "Load")).toHaveTextContent("0 %"));
    expect(cell(list, "Temperature")).toHaveTextContent("Fan not reported");
    expect(cell(list, "Power")).toHaveTextContent("Not reported");
    expect(cell(list, "Memory")).toHaveTextContent("Not reported");
  });

  it("draws charts of the readings taken while the page is open", async () => {
    let at = 1_800_000_000;
    const fetchFn = mockFetch((url) => {
      if (url === "/api/hosts/h1/gpus/readings") {
        at += 10;
        return jsonResponse(200, {
          at,
          readings: [{ index: 0, uuid: T4.uuid, load: 30 + (at % 7), temperature: 60, memoryUsed: 2 ** 30, memoryTotal: 16 * 2 ** 30, power: null, fan: null }],
        });
      }
      if (url.startsWith("/api/hosts/h1/gpus")) return jsonResponse(200, info);
      return jsonResponse(404, {});
    });
    const { client } = renderPage();
    expect(await screen.findByText(/The charts appear with the second reading/)).toBeInTheDocument();
    expect(await screen.findByText("Read every 10 seconds while this page is open")).toBeInTheDocument();
    await client.refetchQueries({ queryKey: ["gpus", "h1", "readings"] });
    const section = (await screen.findByRole("heading", { name: "Since you opened this page" })).closest("section") as HTMLElement;
    expect(await within(section).findByRole("group", { name: "Load chart" })).toBeInTheDocument();
    expect(within(section).getByRole("group", { name: "Temperature chart" })).toBeInTheDocument();
    expect(within(section).getByRole("group", { name: "Memory chart" })).toBeInTheDocument();
    // A value the GPU never reported gets no chart.
    expect(within(section).queryByRole("group", { name: "Power chart" })).not.toBeInTheDocument();
    expect(fetchFn.mock.calls.filter(([u]) => u === "/api/hosts/h1/gpus/readings").length).toBe(2);
  });

  it("says why there are no readings", async () => {
    show(info, { at: 0, readings: [], note: "nvidia-smi could not be started on this host." });
    expect(await screen.findByRole("alert")).toHaveTextContent("GPU readings are not available: nvidia-smi could not be started");
    const list = screen.getByLabelText("Readings of GPU 0");
    expect(cell(list, "Load")).toHaveTextContent("Not reported");
    expect(list).not.toHaveTextContent("Read every 10 seconds");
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
