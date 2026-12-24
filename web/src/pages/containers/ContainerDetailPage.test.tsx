import { afterEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, Route, Routes, useLocation } from "react-router";
import { ContainerDetailPage } from "./ContainerDetailPage";
import { jsonResponse, mockFetch, renderWithProviders, setVisibility } from "../../test-utils";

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

  it("shows live figures in the header, the last log lines, and leaves out what is empty", async () => {
    api((url) => {
      if (url.includes("/logs?")) return new Response("starting\nready to serve\n", { status: 200 });
      if (url.endsWith("/metrics/containers"))
        return jsonResponse(200, [{ name: "web", latest: { t: 1, cpu: 2.2, memUsed: 48 * 1024 ** 2, memLimit: 1024 ** 3, netRx: 0, netTx: 0 } }]);
      return undefined;
    });
    renderPage();
    expect(await screen.findByRole("region", { name: "Last 20 log lines" })).toHaveTextContent("ready to serve");
    expect((await screen.findAllByText("48 MiB")).length).toBeGreaterThan(0);
    expect(screen.getByText("Started")).toBeInTheDocument();
    for (const empty of ["Ended", "Exit code", "Error", "Restarts", "User", "Entrypoint"]) expect(screen.queryByText(empty)).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "All logs" }));
    expect(screen.getByTestId("where")).toHaveTextContent("?tab=logs");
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

  it("says that the container does not exist, without tabs or actions", async () => {
    api((url) => (url.startsWith("/api/hosts/local/containers/") ? jsonResponse(404, { error: "container not found" }) : undefined));
    renderPage();
    expect(await screen.findByText("This container does not exist any more.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All containers" })).toHaveAttribute("href", "/hosts/local/containers");
    expect(screen.queryByRole("tab")).not.toBeInTheDocument();
  });

  describe("when the container goes away", () => {
    const NEW = "c".repeat(64);
    const listed = (id: string, name: string) => ({ id, name, image: "nginx:1", state: "running", status: "Up", created: "", composeProject: "", ports: null, labels: null });

    /** The page after a refresh that finds the old container gone; `list` is what the host has now. */
    async function goneWith(list: unknown[], readNew: () => Response | undefined = () => undefined) {
      let gone = false;
      api((url) => {
        if (url.startsWith("/api/hosts/local/containers?")) return jsonResponse(200, list);
        if (!gone) return undefined;
        if (url === `/api/hosts/local/containers/${ID}`) return jsonResponse(404, { error: "container not found" });
        if (url === `/api/hosts/local/containers/${NEW}`) return readNew() ?? jsonResponse(200, { ...inspect, Id: NEW, Config: { ...inspect.Config, Image: "nginx:2" } });
        return undefined;
      });
      renderPage(`/hosts/local/containers/${ID}?tab=inspect`);
      expect(await screen.findByRole("button", { name: "Stop" })).toBeInTheDocument();
      gone = true;
      act(() => setVisibility("visible"));
    }

    it("follows a replacement of the same name and keeps the tab", async () => {
      await goneWith([listed("d".repeat(64), "db"), listed(NEW, "web")]);
      await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent(`/hosts/local/containers/${NEW}?tab=inspect`));
      expect(screen.getByText("nginx:2")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Stop" })).toBeEnabled();
    });

    it("tries again when the new container could not be read", async () => {
      let fails = 1;
      await goneWith([listed(NEW, "web")], () => (fails-- > 0 ? jsonResponse(503, { error: "busy" }) : undefined));
      expect(screen.getByTestId("where")).toHaveTextContent(`/hosts/local/containers/${ID}`);
      await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent(`/hosts/local/containers/${NEW}`), { timeout: 4000 });
    });

    it("says that it was removed and offers nothing that cannot work", async () => {
      await goneWith([listed("d".repeat(64), "db")]);
      expect(await screen.findByText(/This container was removed/)).toBeInTheDocument();
      expect(screen.queryByText("Running")).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();
      expect(screen.getByRole("link", { name: "All containers" })).toHaveAttribute("href", "/hosts/local/containers");
    });
  });

  it("keeps the last known state after a failed refresh, and says so", async () => {
    let down = false;
    api((url) => (down && url === `/api/hosts/local/containers/${ID}` ? jsonResponse(503, { error: "host is offline" }) : undefined));
    renderPage();
    expect(await screen.findByRole("button", { name: "Stop" })).toBeInTheDocument();
    down = true;
    act(() => setVisibility("visible"));
    expect(await screen.findByRole("alert")).toHaveTextContent("Not refreshed: host is offline");
    expect(screen.getAllByText("Running").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Stop" })).toBeDisabled();
  });

  it("keeps the process list when a refresh fails", async () => {
    let down = false;
    api((url) => (down && url.endsWith("/top") ? jsonResponse(500, { error: "bad gateway" }) : undefined));
    renderPage(`/hosts/local/containers/${ID}?tab=processes`);
    expect(await screen.findByText("nginx: master")).toBeInTheDocument();
    down = true;
    act(() => setVisibility("visible"));
    expect(await screen.findByText(/Not refreshed: bad gateway/)).toBeInTheDocument();
    expect(screen.getByText("nginx: master")).toBeInTheDocument();
  });

  it("shows what an action is doing until the new state is there", async () => {
    let release = () => {};
    api((_url, init) => (init.method === "POST" ? (new Promise<Response>((r) => (release = () => r(jsonResponse(204)))) as unknown as Response) : undefined));
    renderPage();
    await userEvent.click(await screen.findByRole("button", { name: "Stop" }));
    expect(await screen.findByText("Stopping…")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Restart" })).toBeDisabled();
    release();
    await waitFor(() => expect(screen.queryByText("Stopping…")).not.toBeInTheDocument());
  });

  it("leaves the user where they went while a removal was running", async () => {
    let release = () => {};
    const fetchFn = api((_url, init) => (init.method === "DELETE" ? (new Promise<Response>((r) => (release = () => r(jsonResponse(204)))) as unknown as Response) : undefined));
    renderWithProviders(
      <>
        <Link to="/hosts/local/images">Images</Link>
        <Routes>
          <Route path="/hosts/:hostId/containers/:id" element={<ContainerDetailPage />} />
          <Route path="*" element={null} />
        </Routes>
        <Where />
      </>,
      `/hosts/local/containers/${ID}`,
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(fetchFn.mock.calls.some(([, i]) => i?.method === "DELETE")).toBe(true));
    await user.click(screen.getByRole("link", { name: "Images" }));
    await act(async () => {
      release();
      await new Promise((r) => setTimeout(r, 50));
    });
    expect(screen.getByTestId("where").textContent).toBe("/hosts/local/images");
  });
});
