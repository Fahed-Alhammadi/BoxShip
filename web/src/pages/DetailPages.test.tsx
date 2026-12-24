import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { VolumeDetailPage } from "./volumes/VolumeDetailPage";
import { NetworkDetailPage } from "./networks/NetworkDetailPage";
import { ToastArea } from "../components/ToastArea";
import { jsonResponse, mockFetch, refetchAll, renderWithProviders, type Handler } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

const host = { id: "local", name: "atlas", kind: "local", status: "online", error: "", engine: {} };
const volume = {
  name: "data",
  driver: "local",
  mountpoint: "/var/lib/docker/volumes/data/_data",
  scope: "local",
  created: "2026-01-01T00:00:00Z",
  labels: { team: "web" },
  options: null,
  anonymous: false,
  usedBy: ["db"],
  raw: {},
};
const network = {
  id: "n".repeat(64),
  name: "front",
  driver: "bridge",
  scope: "local",
  internal: false,
  attachable: false,
  enableIPv6: false,
  predefined: false,
  subnets: [{ subnet: "10.1.0.0/24", gateway: "10.1.0.1", ipRange: "" }],
  containers: 1,
  created: "2026-01-01T00:00:00Z",
  labels: null,
  options: null,
  endpoints: [{ id: "c1", name: "web", ipv4: "10.1.0.2/24", ipv6: "", mac: "" }],
  raw: {},
};

function render(path: string, handler: Handler, status = "online") {
  const fetchFn = mockFetch((url, init) => (url === "/api/hosts" ? jsonResponse(200, [{ ...host, status }]) : handler(url, init)));
  renderWithProviders(
    <>
      <Routes>
        <Route path="/hosts/:hostId/volumes/:name" element={<VolumeDetailPage />} />
        <Route path="/hosts/:hostId/networks/:networkId" element={<NetworkDetailPage />} />
        <Route path="*" element={<p>the list</p>} />
      </Routes>
      <ToastArea />
    </>,
    path,
  );
  return fetchFn;
}

describe("VolumeDetailPage", () => {
  it("shows what is known and leaves empty cards out", async () => {
    render("/hosts/local/volumes/data", () => jsonResponse(200, volume));
    expect(await screen.findByText("/var/lib/docker/volumes/data/_data")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "db" })).toHaveAttribute("href", "/hosts/local/containers/db");
    expect(screen.getByRole("heading", { name: "Labels" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Driver options" })).not.toBeInTheDocument();
    expect(screen.getByText("This volume has no driver options.")).toBeInTheDocument();
  });

  it("keeps the last state on screen and offers nothing when the volume is gone", async () => {
    let gone = false;
    render("/hosts/local/volumes/data", () => (gone ? jsonResponse(404, { error: "no such volume" }) : jsonResponse(200, volume)));
    expect(await screen.findByRole("button", { name: "Remove" })).toBeEnabled();
    gone = true;
    await refetchAll();
    expect(await screen.findByRole("alert")).toHaveTextContent("This volume was removed.");
    expect(screen.getByText("/var/lib/docker/volumes/data/_data")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All volumes" })).toHaveAttribute("href", "/hosts/local/volumes");
  });

  it("goes back to the list after a removal and says it is done", async () => {
    render("/hosts/local/volumes/data", (_url, init) => (init.method === "DELETE" ? new Response(null, { status: 204 }) : jsonResponse(200, volume)));
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("the list")).toBeInTheDocument();
    expect(await screen.findByText("Removed the volume data.")).toBeInTheDocument();
  });
});

describe("NetworkDetailPage", () => {
  it("switches every action off while the host is away", async () => {
    render("/hosts/local/networks/front", (url) => jsonResponse(200, url.includes("/containers") ? [] : network), "offline");
    const remove = await screen.findByRole("button", { name: "Remove" });
    await vi.waitFor(() => expect(remove).toBeDisabled());
    expect(remove).toHaveAttribute("title", "The host is not connected");
    expect(screen.getByRole("button", { name: "Disconnect" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Connect" })).toBeDisabled();
  });

  it("shows a refused address at its field", async () => {
    render("/hosts/local/networks/front", (url, init) => {
      if (init.method === "POST") return jsonResponse(400, { error: "the address is outside the subnet", field: "ipv4" });
      return jsonResponse(200, url.includes("/containers") ? [{ id: "c2", name: "db", state: "running" }] : network);
    });
    const user = userEvent.setup();
    await user.selectOptions(await screen.findByRole("combobox", { name: "Container" }), await screen.findByRole("option", { name: "db (running)" }));
    await user.type(screen.getByRole("textbox", { name: /^IPv4 address/ }), "10.9.0.2");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    const field = screen.getByRole("textbox", { name: /^IPv4 address/ });
    await vi.waitFor(() => expect(field).toHaveAttribute("aria-invalid", "true"));
    expect(field).toHaveAccessibleDescription("the address is outside the subnet");
  });
});
