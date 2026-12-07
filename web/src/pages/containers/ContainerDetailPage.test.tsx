import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import { ContainerDetailPage } from "./ContainerDetailPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const ID = "a".repeat(64);
const inspect = {
  Id: ID,
  Name: "/web",
  Created: "2026-01-01T00:00:00Z",
  Image: "sha256:" + "b".repeat(64),
  State: { Status: "running", Running: true, StartedAt: "2026-01-02T00:00:00Z" },
  Config: { Image: "nginx:1", Cmd: ["nginx", "-g", "daemon off;"], Labels: { "com.example": "x" } },
  HostConfig: { RestartPolicy: { Name: "unless-stopped" } },
  NetworkSettings: {
    Ports: { "80/tcp": [{ HostIp: "0.0.0.0", HostPort: "8080" }] },
    Networks: { bridge: { IPAddress: "172.17.0.2" } },
  },
  Mounts: [{ Type: "volume", Name: "data", Source: "/var/lib/docker/volumes/data/_data", Destination: "/data", RW: true }],
};
const hosts = [{ id: "local", name: "Local", kind: "local", status: "online", error: "", engine: {} }];

function Where() {
  const loc = useLocation();
  return <p data-testid="where">{loc.pathname + loc.search}</p>;
}

function renderPage(route = `/hosts/local/containers/${ID}`) {
  return renderWithProviders(
    <>
      <Routes>
        <Route path="/hosts/:hostId/containers/:id" element={<ContainerDetailPage />} />
        <Route path="*" element={null} />
      </Routes>
      <Where />
    </>,
    route,
  );
}

function api(over: (url: string, init: RequestInit) => Response | undefined = () => undefined, hostList: unknown = hosts) {
  return mockFetch((url, init) => {
    const r = over(url, init);
    if (r) return r;
    if (url === "/api/hosts") return jsonResponse(200, hostList);
    if (url.endsWith("/top")) return jsonResponse(200, { titles: ["PID", "CMD"], processes: [["1", "nginx: master"]] });
    if (url.startsWith(`/api/hosts/local/containers/`)) return jsonResponse(200, inspect);
    return jsonResponse(404, { error: "not found" });
  });
}

describe("ContainerDetailPage", () => {
  it("shows the Overview tab with state, ports, networks and mounts", async () => {
    api();
    renderPage();
    expect(await screen.findByRole("heading", { name: /web/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("0.0.0.0:8080 → 80/tcp")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "bridge" })).toHaveAttribute("href", "/hosts/local/networks/bridge");
    expect(screen.getByRole("link", { name: "data" })).toHaveAttribute("href", "/hosts/local/volumes/data");
    expect(screen.getByRole("link", { name: "b".repeat(12) })).toHaveAttribute(
      "href",
      `/hosts/local/images/${encodeURIComponent("sha256:" + "b".repeat(64))}`,
    );
    expect(screen.getByText("unless-stopped")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Edit" })).toHaveAttribute("href", `/hosts/local/containers/${ID}/edit`);
    expect(screen.getByRole("link", { name: "Duplicate" })).toHaveAttribute("href", `/hosts/local/containers/${ID}/duplicate`);
  });

  it("switches tabs through ?tab=", async () => {
    api();
    renderPage(`/hosts/local/containers/${ID}?tab=processes`);
    expect(await screen.findByText("nginx: master")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Processes" })).toHaveAttribute("aria-selected", "true");

    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "Inspect" }));
    expect(screen.getByTestId("where")).toHaveTextContent("?tab=inspect");
    expect(screen.getByText(/"com.example"/)).toBeInTheDocument();

    await user.click(screen.getByRole("tab", { name: "Overview" }));
    expect(screen.getByTestId("where")).toHaveTextContent(new RegExp(`/containers/${ID}$`));
  });

  it("validates the new name client-side and shows a 409 message", async () => {
    const fetchFn = api((url, init) =>
      url.endsWith("/rename") && init.method === "POST" ? jsonResponse(409, { error: "Conflict. The container name is already in use" }) : undefined,
    );
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Rename" }));
    const dialog = screen.getByRole("dialog");
    const input = within(dialog).getByRole("textbox", { name: "New name" });

    await user.clear(input);
    await user.type(input, "bad name");
    await user.click(within(dialog).getByRole("button", { name: "Rename" }));
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Use letters, digits");
    expect(fetchFn.mock.calls.some(([u]) => String(u).endsWith("/rename"))).toBe(false);

    await user.clear(input);
    await user.type(input, "db");
    await user.click(within(dialog).getByRole("button", { name: "Rename" }));
    expect(await within(dialog).findByText('The name "db" is already in use.')).toBeInTheDocument();
    const call = fetchFn.mock.calls.find(([u]) => String(u).endsWith("/rename"));
    expect(call?.[1]?.body).toBe(JSON.stringify({ name: "db" }));
  });

  it("hides refused actions and Edit for BoxShip's own container", async () => {
    api(undefined, [{ ...hosts[0], selfContainerId: ID }]);
    renderPage();
    expect(await screen.findByRole("button", { name: "Restart" })).toBeInTheDocument();
    // The hosts list may arrive after the container: wait for the self badge.
    expect(await screen.findByText("BoxShip")).toBeInTheDocument();
    for (const name of ["Stop", "Pause", "Kill", "Remove"]) {
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
    }
    expect(screen.queryByRole("link", { name: "Edit" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Duplicate" })).toBeInTheDocument();
  });

  it("shows the error when the container does not exist", async () => {
    api((url) => (url.startsWith("/api/hosts/local/containers/") ? jsonResponse(404, { error: "container not found" }) : undefined));
    renderPage();
    expect(await screen.findByRole("alert")).toHaveTextContent("container not found");
  });
});
