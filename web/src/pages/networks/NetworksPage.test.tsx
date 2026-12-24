import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { NetworksPage } from "./NetworksPage";
import { NetworkDetailPage } from "./NetworkDetailPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const base = { scope: "local", internal: false, attachable: false, enableIPv6: false, created: "2026-01-01T00:00:00Z", labels: null, options: null };
const networks = [
  { ...base, id: "n1", name: "bridge", driver: "bridge", predefined: true, subnets: [{ subnet: "172.17.0.0/16", gateway: "172.17.0.1", ipRange: "" }], containers: 0 },
  { ...base, id: "n2", name: "host", driver: "host", predefined: true, subnets: [], containers: 0 },
  { ...base, id: "n3", name: "app", driver: "bridge", predefined: false, subnets: [{ subnet: "10.5.0.0/24", gateway: "", ipRange: "" }], containers: 2 },
];

function renderList() {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/networks" element={<NetworksPage />} />
    </Routes>,
    "/hosts/local/networks",
  );
}

describe("NetworksPage", () => {
  it("lists networks with a Built-in badge and no Remove for built-in ones", async () => {
    mockFetch(() => jsonResponse(200, networks));
    renderList();
    const bridgeRow = (await screen.findByText("bridge", { selector: "a" })).closest("tr")!;
    expect(within(bridgeRow).getByText("Built-in")).toBeInTheDocument();
    expect(within(bridgeRow).queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();
    const appRow = screen.getByText("app", { selector: "a" }).closest("tr")!;
    expect(within(appRow).getByText("10.5.0.0/24")).toBeInTheDocument();
    expect(within(appRow).getByText("2")).toBeInTheDocument();
    expect(within(appRow).getByRole("button", { name: "Remove" })).toBeInTheDocument();
  });

  it("validates the create dialog before calling the server, then shows server field errors", async () => {
    const posts: unknown[] = [];
    mockFetch((_url, init) => {
      if (init.method === "POST") {
        posts.push(JSON.parse(String(init.body)));
        return jsonResponse(400, { error: "gateway must be inside the subnet", field: "ipam[0].gateway" });
      }
      return jsonResponse(200, networks);
    });
    renderList();
    const user = userEvent.setup();
    await screen.findByText("app", { selector: "a" });
    await user.click(screen.getByRole("button", { name: "Create network" }));
    const dialog = screen.getByRole("dialog", { name: "Create network" });

    // bad name and a macvlan without parent: no request
    await user.type(within(dialog).getByRole("textbox", { name: "Name" }), "-bad");
    await user.selectOptions(within(dialog).getByRole("combobox", { name: "Driver" }), "macvlan");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));
    expect(within(dialog).getByRole("textbox", { name: "Name" })).toHaveAttribute("aria-invalid", "true");
    expect(within(dialog).getByText(/macvlan needs the host interface/)).toBeInTheDocument();
    expect(posts).toHaveLength(0);

    // fixed: the server's field error lands on the gateway input
    const name = within(dialog).getByRole("textbox", { name: "Name" });
    await user.clear(name);
    await user.type(name, "lan");
    await user.type(within(dialog).getByRole("textbox", { name: "Parent interface" }), "eth0");
    await user.type(within(dialog).getByRole("textbox", { name: "Subnet (optional)" }), "10.9.0.0/24");
    await user.type(within(dialog).getByRole("textbox", { name: "Gateway (optional)" }), "10.8.0.1");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));
    expect(await within(dialog).findByText("gateway must be inside the subnet")).toBeInTheDocument();
    expect(within(dialog).getByRole("textbox", { name: "Gateway (optional)" })).toHaveAttribute("aria-invalid", "true");
    expect(posts).toEqual([
      {
        name: "lan",
        driver: "macvlan",
        internal: false,
        attachable: false,
        enableIPv6: false,
        ipam: [{ subnet: "10.9.0.0/24", gateway: "10.8.0.1", ipRange: "" }],
        options: { parent: "eth0" },
        labels: {},
      },
    ]);
  });

  it("prunes after confirming", async () => {
    const fetchFn = mockFetch((_url, init) =>
      init.method === "POST" ? jsonResponse(200, { deleted: ["old"], spaceReclaimed: 0 }) : jsonResponse(200, networks),
    );
    renderList();
    const user = userEvent.setup();
    await screen.findByText("app", { selector: "a" });
    await user.click(screen.getByRole("button", { name: "Prune" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("Built-in networks (bridge, host, none) are kept");
    await user.click(within(dialog).getByRole("button", { name: "Prune" }));
    expect(await screen.findByText("Removed 1 unused network.")).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([u, i]) => String(u).endsWith("/networks/prune") && i?.method === "POST")).toBe(true);
  });
});

describe("NetworkDetailPage", () => {
  const detail = {
    ...networks[2],
    endpoints: [
      { id: "c1", name: "web", ipv4: "10.5.0.2/24", ipv6: "", mac: "" },
      { id: "c2", name: "db", ipv4: "10.5.0.3/24", ipv6: "", mac: "" },
    ],
    raw: { Name: "app" },
  };
  const hosts = [
    { id: "local", name: "local", kind: "local", status: "online", error: "", engine: { version: "27", os: "linux", arch: "amd64" }, selfContainerId: "c1" },
  ];

  it("disconnects a container after confirming", async () => {
    const posts: { url: string; body: unknown }[] = [];
    mockFetch((url, init) => {
      if (init.method === "POST") {
        posts.push({ url, body: JSON.parse(String(init.body)) });
        return new Response(null, { status: 204 });
      }
      if (url.includes("/containers")) return jsonResponse(200, []);
      if (url === "/api/hosts") return jsonResponse(200, hosts);
      return jsonResponse(200, detail);
    });
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/networks/:networkId" element={<NetworkDetailPage />} />
      </Routes>,
      "/hosts/local/networks/n3",
    );
    const user = userEvent.setup();
    // BoxShip's own container: marked, no Disconnect (the server refuses it too)
    const self = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    expect(await within(self).findByText("BoxShip")).toBeInTheDocument();
    expect(within(self).queryByRole("button", { name: "Disconnect" })).not.toBeInTheDocument();
    const row = screen.getByRole("link", { name: "db" }).closest("tr")!;
    expect(row).toHaveTextContent("10.5.0.3/24");
    await user.click(within(row).getByRole("button", { name: "Disconnect" }));
    await user.click(within(screen.getByRole("dialog", { name: "Disconnect db?" })).getByRole("button", { name: "Disconnect" }));
    await vi.waitFor(() =>
      expect(posts).toEqual([{ url: "/api/hosts/local/networks/n3/disconnect", body: { container: "c2", force: false } }]),
    );
  });
});

describe("NetworksPage create dialog", () => {
  it("sends one request however often Create is clicked", async () => {
    const fetchFn = mockFetch((_url, init) => (init.method === "POST" ? new Promise<Response>(() => {}) : jsonResponse(200, [])));
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/networks" element={<NetworksPage />} />
      </Routes>,
      "/hosts/local/networks",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create network" }));
    const dialog = screen.getByRole("dialog", { name: "Create network" });
    await user.type(within(dialog).getByRole("textbox", { name: "Name" }), "backend");
    await user.dblClick(within(dialog).getByRole("button", { name: "Create" }));
    expect(fetchFn.mock.calls.filter(([, i]) => i?.method === "POST")).toHaveLength(1);
    expect(within(dialog).getByRole("button", { name: "Creating…" })).toBeDisabled();
    // The way out still works, although the focused button is off now.
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
