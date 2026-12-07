import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { GpuSection, gpuSummary , gpuComposeText } from "./GpuSection";
import type { FieldError, GpuSpec } from "../api/spec";
import type { GpuInfo } from "../api/types";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

const T4 = { index: 0, uuid: "GPU-0d3a6b1e-7c2f-4a8b-b9d0-e1f2a3b4c5d6", model: "Tesla T4", busId: "0000:0a:00.0" };
const RTX = { index: 1, uuid: "GPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b", model: "NVIDIA GeForce RTX 3090", busId: "0000:41:00.0" };

const withGpus: GpuInfo = { available: true, runtime: true, defaultRuntime: "runc", cdi: [], devices: [T4, RTX], source: "host" };
const noSupport: GpuInfo = {
  available: false,
  runtime: false,
  defaultRuntime: "runc",
  cdi: null,
  devices: null,
  source: "host",
  reason: "Docker reports no NVIDIA runtime and no NVIDIA CDI devices on this host",
};

function setup(info: GpuInfo | null, initial: GpuSpec | null = null, error: FieldError | null = null) {
  mockFetch((url) => (url === "/api/hosts/local/gpus" && info ? jsonResponse(200, info) : jsonResponse(404, { error: "not found" })));
  const changes: (GpuSpec | null)[] = [];
  function Harness() {
    const [v, setV] = useState<GpuSpec | null>(initial);
    return (
      <GpuSection
        hostId="local"
        value={v}
        error={error}
        onChange={(n) => {
          changes.push(n);
          setV(n);
        }}
      />
    );
  }
  renderWithProviders(<Harness />);
  return { changes, last: () => changes[changes.length - 1] };
}

describe("GpuSection", () => {
  it("builds each mode's request", async () => {
    const user = userEvent.setup();
    const { changes, last } = setup(withGpus);
    expect(await screen.findByText("GPU support available")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /None/ })).toBeChecked();
    expect(changes).toHaveLength(0);

    await user.click(screen.getByRole("radio", { name: /All GPUs/ }));
    expect(last()).toEqual({ mode: "all", capabilities: ["gpu", "utility", "compute"] });

    await user.click(screen.getByRole("radio", { name: /Number of GPUs/ }));
    expect(last()).toEqual({ mode: "count", count: 1, capabilities: ["gpu", "utility", "compute"] });
    await user.click(screen.getByRole("button", { name: "One GPU more" }));
    expect(last()).toMatchObject({ mode: "count", count: 2 });
    await user.clear(screen.getByLabelText("Number of GPUs"));
    await user.type(screen.getByLabelText("Number of GPUs"), "4");
    expect(last()).toMatchObject({ count: 4 });

    await user.click(screen.getByRole("radio", { name: /Specific GPUs/ }));
    expect(last()).toEqual({ mode: "devices", deviceIds: [], capabilities: ["gpu", "utility", "compute"] });
    await user.click(screen.getByRole("checkbox", { name: /GPU 1: NVIDIA GeForce RTX 3090/ }));
    expect(last()).toMatchObject({ deviceIds: [RTX.uuid] });
    await user.click(screen.getByRole("checkbox", { name: /GPU 0: Tesla T4/ }));
    expect(last()).toMatchObject({ deviceIds: [RTX.uuid, T4.uuid] });

    // Capabilities: gpu always on, others toggled, canonical order.
    const caps = screen.getByRole("group", { name: "Capabilities" });
    expect(within(caps).getByRole("checkbox", { name: /^gpu/ })).toBeDisabled();
    expect(within(caps).getByRole("checkbox", { name: /^gpu/ })).toBeChecked();
    await user.click(within(caps).getByRole("checkbox", { name: /^video/ }));
    await user.click(within(caps).getByRole("checkbox", { name: /^utility/ }));
    expect(last()).toMatchObject({ capabilities: ["gpu", "compute", "video"] });

    await user.click(screen.getByRole("radio", { name: /None/ }));
    expect(last()).toBeNull();
  });

  it("takes typed IDs when the host lists no GPUs", async () => {
    const user = userEvent.setup();
    const { last } = setup({ ...withGpus, devices: [], source: "" });
    await screen.findByText("GPU support available");
    await user.click(screen.getByRole("radio", { name: /Specific GPUs/ }));
    const box = screen.getByRole("textbox", { name: "GPUs" });
    await user.type(box, "0{Enter}MIG-abc/1/0");
    expect(last()).toMatchObject({ mode: "devices", deviceIds: ["0", "MIG-abc/1/0"] });
    expect(screen.getByText(/This host did not list its GPUs/)).toBeInTheDocument();
  });

  it("shows IDs the list does not have as text, and can switch to the list", async () => {
    const user = userEvent.setup();
    const { last } = setup(withGpus, { mode: "devices", deviceIds: ["0", RTX.uuid], capabilities: ["gpu"] });
    await screen.findByText("GPU support available");
    expect(screen.getByRole("textbox", { name: "GPUs" })).toHaveValue(`0\n${RTX.uuid}`);
    await user.click(screen.getByRole("button", { name: "Choose from the host's GPUs" }));
    expect(last()).toMatchObject({ deviceIds: [RTX.uuid] });
    expect(screen.getByRole("checkbox", { name: /GPU 1/ })).toBeChecked();
  });

  it("keeps a custom request untouched and read-only", async () => {
    const user = userEvent.setup();
    const custom: GpuSpec = { mode: "custom" };
    const { changes, last } = setup(withGpus, custom);
    await screen.findByText("GPU support available");
    expect(screen.getByText(/Set outside BoxShip; kept as is/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Keep as is/ })).toBeChecked();
    expect(screen.queryByRole("group", { name: "Capabilities" })).toBeNull();
    expect(changes).toHaveLength(0);

    await user.click(screen.getByRole("radio", { name: /All GPUs/ }));
    expect(last()).toEqual({ mode: "all", capabilities: ["gpu", "utility", "compute"] });
    await user.click(screen.getByRole("radio", { name: /Keep as is/ }));
    expect(last()).toBe(custom);
  });

  it("shows the server's field errors at their control", async () => {
    setup(withGpus, { mode: "count", count: 99 }, { field: "gpu.count", message: "number of GPUs must be 1-64" });
    const msg = await screen.findByText("number of GPUs must be 1-64");
    expect(screen.getByLabelText("Number of GPUs")).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByLabelText("Number of GPUs")).toHaveAttribute("aria-describedby", msg.id);
  });

  it("shows a device error in the device list", async () => {
    setup(withGpus, { mode: "devices", deviceIds: [T4.uuid] }, { field: "gpu.deviceIds[0]", message: "GPU listed twice" });
    await screen.findByText("GPU support available");
    const list = screen.getByRole("group", { name: "GPUs" });
    expect(within(list).getByText("GPU listed twice")).toBeInTheDocument();
  });

  it("shows an error for a control that is not shown under the modes", async () => {
    setup(withGpus, null, { field: "gpu.deviceIds", message: "choose 1-16 GPUs" });
    const modes = screen.getByRole("group", { name: "GPU access" });
    expect(within(modes).getByText("choose 1-16 GPUs")).toBeInTheDocument();
    await screen.findByText("GPU support available");
  });

  it("warns when the host has no GPU support, but only once a GPU is requested", async () => {
    const user = userEvent.setup();
    setup(noSupport);
    expect(await screen.findByText("This host reports no NVIDIA GPU support.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
    await user.click(screen.getByRole("radio", { name: /All GPUs/ }));
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent(noSupport.reason!);
    expect(alert).toHaveTextContent("You can still save");
  });

  it("says when support could not be checked", async () => {
    setup(null);
    expect(await screen.findByText(/GPU support could not be checked: not found/)).toBeInTheDocument();
  });
});

describe("gpuSummary", () => {
  it("names each mode", () => {
    expect(gpuSummary(null)).toBeUndefined();
    expect(gpuSummary({ mode: "" })).toBeUndefined();
    expect(gpuSummary({ mode: "all" })).toBe("all GPUs");
    expect(gpuSummary({ mode: "count", count: 1 })).toBe("1 GPU");
    expect(gpuSummary({ mode: "count", count: 3 })).toBe("3 GPUs");
    expect(gpuSummary({ mode: "devices", deviceIds: ["0", "1"] })).toBe("2 selected");
    expect(gpuSummary({ mode: "custom" })).toBe("set outside BoxShip");
  });
});

describe("gpuComposeText", () => {
  it("names chosen GPUs by ID and never sets a count with them", () => {
    const text = gpuComposeText({ mode: "devices", deviceIds: ["GPU-aaaa", "1"], capabilities: ["gpu", "utility"] });
    expect(text).toContain('device_ids: ["GPU-aaaa", "1"]');
    expect(text).not.toContain("count:");
    expect(text).toContain("capabilities: [gpu, utility]");
  });

  it("uses count for all GPUs and for a number of them", () => {
    expect(gpuComposeText({ mode: "all", capabilities: ["gpu"] })).toContain("count: all");
    expect(gpuComposeText({ mode: "count", count: 2, capabilities: ["gpu"] })).toContain("count: 2");
  });
});
