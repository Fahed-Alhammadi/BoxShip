import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { ContainersPage } from "./ContainersPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const base = { image: "img", status: "", created: "2026-01-01T00:00:00Z", composeProject: "" };
const containers = [
  { ...base, id: "a1", name: "web", image: "nginx:1", state: "running", status: "Up 2 hours", ports: [{ ip: "0.0.0.0", private: 80, public: 8080, type: "tcp" }], labels: { x: "y" }, composeProject: "shop" },
  { ...base, id: "b2", name: "db", image: "postgres:17", state: "running", status: "Up 2 hours", ports: null, labels: null },
  { ...base, id: "c3", name: "old-job", image: "busybox", state: "exited", status: "Exited (0) 3 days ago", ports: null, labels: null },
];

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/containers" element={<ContainersPage />} />
    </Routes>,
    "/hosts/local/containers",
  );
}

describe("ContainersPage", () => {
  it("renders containers and filters by search", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    const user = userEvent.setup();

    expect(await screen.findByRole("link", { name: "web" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "db" })).toBeInTheDocument();
    expect(screen.getByText("8080:80/tcp")).toBeInTheDocument();
    // The project chart starts folded: the project names only the group of rows.
    expect(screen.getAllByText("shop")).toHaveLength(1);

    await user.type(screen.getByRole("searchbox", { name: "Search containers" }), "post");

    expect(screen.queryByRole("link", { name: "web" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "db" })).toBeInTheDocument();
  });

  it("hides stopped containers unless toggle on", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    const user = userEvent.setup();

    await screen.findByRole("link", { name: "web" });
    expect(screen.queryByRole("link", { name: "old-job" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("checkbox", { name: "Show stopped" }));

    expect(screen.getByRole("link", { name: "old-job" })).toBeInTheDocument();
  });

  it('refetches list after an action returns 404 and shows "container not found"', async () => {
    let listCalls = 0;
    const fetchFn = mockFetch((url, init) => {
      if (init.method === "POST") return jsonResponse(404, { error: "container not found" });
      if (url.includes("/containers") && !url.includes("/metrics/")) listCalls++;
      return jsonResponse(200, containers);
    });
    renderPage();
    const user = userEvent.setup();

    const row = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Restart" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("container not found");
    await vi.waitFor(() => expect(listCalls).toBe(2));
    expect(fetchFn).toHaveBeenCalledWith(
      "/api/hosts/local/containers/a1/restart",
      expect.objectContaining({ method: "POST" }),
    );
  });

  it("asks for confirmation before removing and can also remove volumes", async () => {
    const fetchFn = mockFetch((_url, init) =>
      init.method === "DELETE" ? jsonResponse(204) : jsonResponse(200, containers),
    );
    renderPage();
    const user = userEvent.setup();

    const row = (await screen.findByRole("link", { name: "db" })).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Remove" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(within(dialog).getByRole("checkbox", { name: /anonymous volumes/ }));
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));

    await vi.waitFor(() =>
      expect(fetchFn).toHaveBeenCalledWith(
        "/api/hosts/local/containers/b2?stop=1&volumes=1",
        expect.objectContaining({ method: "DELETE" }),
      ),
    );
  });

  it("marks BoxShip's own container and hides the refused actions", async () => {
    const selfId = "a1";
    mockFetch((url) =>
      url === "/api/hosts"
        ? jsonResponse(200, [{ id: "local", name: "local", kind: "local", status: "online", error: "", engine: {}, selfContainerId: selfId }])
        : jsonResponse(200, containers),
    );
    renderPage();
    const row = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    expect(await within(row).findByText("BoxShip")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Kill" })).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Remove" })).not.toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Restart" })).toBeInTheDocument();
    // Other rows keep every action.
    const other = screen.getByRole("link", { name: "db" }).closest("tr")!;
    expect(within(other).getByRole("button", { name: "Stop" })).toBeInTheDocument();
    expect(within(other).queryByText("BoxShip")).not.toBeInTheDocument();
  });

  it("links names to the detail page and offers Create container", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    expect(await screen.findByRole("link", { name: "web" })).toHaveAttribute("href", "/hosts/local/containers/a1");
    expect(screen.getByRole("link", { name: "Create container" })).toHaveAttribute("href", "/hosts/local/containers/new");
  });

  it("links the image column to the image detail page", async () => {
    const imageId = "sha256:" + "d".repeat(64);
    mockFetch(() => jsonResponse(200, [{ ...containers[0], imageId }, containers[1]]));
    renderPage();
    expect(await screen.findByRole("link", { name: "nginx:1" })).toHaveAttribute(
      "href",
      `/hosts/local/images/${encodeURIComponent(imageId)}`,
    );
    // No image ID (older engines): plain text, no link.
    expect(screen.getByText("postgres:17").closest("a")).toBeNull();
  });

  it("shows calls to action when the host has no containers", async () => {
    mockFetch(() => jsonResponse(200, []));
    renderPage();
    expect(await screen.findByText("No containers on this host yet.")).toBeInTheDocument();
    const links = screen.getAllByRole("link", { name: "Create container" });
    expect(links.at(-1)).toHaveAttribute("href", "/hosts/local/containers/new");
    expect(screen.getByRole("link", { name: "Pull image" })).toHaveAttribute("href", "/hosts/local/images?pull=1");
  });

  it("says nothing matches when filters hide every container", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "web" });
    await user.type(screen.getByRole("searchbox", { name: "Search containers" }), "zzz");
    expect(screen.getByText(/No containers match/)).toBeInTheDocument();
    expect(screen.queryByText("No containers on this host yet.")).not.toBeInTheDocument();
  });

  it("filters by ?state= from the overview", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/containers" element={<ContainersPage />} />
      </Routes>,
      "/hosts/local/containers?state=stopped",
    );
    expect(await screen.findByRole("link", { name: "old-job" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "web" })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Clear state filter" }));
    expect(screen.getByRole("link", { name: "web" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "old-job" })).not.toBeInTheDocument();
  });

  it("renames from the row menu and refreshes the list", async () => {
    let listCalls = 0;
    const fetchFn = mockFetch((url, init) => {
      if (init.method === "POST") return jsonResponse(204);
      if (url.includes("/containers") && !url.includes("/metrics/")) listCalls++;
      return jsonResponse(200, containers);
    });
    renderPage();
    const user = userEvent.setup();
    const row = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    await user.click(within(row).getByLabelText("More actions for web"));
    await user.click(within(row).getByRole("button", { name: "Rename" }));
    const input = screen.getByRole("textbox", { name: "New name" });
    await user.clear(input);
    await user.type(input, "frontend");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Rename" }));
    await vi.waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(fetchFn).toHaveBeenCalledWith(
      "/api/hosts/local/containers/a1/rename",
      expect.objectContaining({ method: "POST", body: JSON.stringify({ name: "frontend" }) }),
    );
    await vi.waitFor(() => expect(listCalls).toBe(2));
  });

  it("starts with the project chart folded, opens it and remembers it", async () => {
    localStorage.clear();
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    await screen.findByRole("link", { name: "web" });
    expect(screen.getAllByText("shop")).toHaveLength(1);
    await userEvent.click(screen.getByRole("button", { name: "Show project chart" }));
    expect(screen.getAllByText("shop")).toHaveLength(2);
    expect(localStorage.getItem("boxship-containers-yard")).toBe("1");
    await userEvent.click(screen.getByRole("button", { name: "Hide project chart" }));
    expect(screen.getAllByText("shop")).toHaveLength(1);
    expect(localStorage.getItem("boxship-containers-yard")).toBe("0");
    localStorage.clear();
  });

  it("keeps the project chart open for someone who opened it before", async () => {
    localStorage.setItem("boxship-containers-yard", "1");
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    await screen.findByRole("link", { name: "web" });
    expect(screen.getAllByText("shop")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "Hide project chart" })).toHaveAttribute("aria-expanded", "true");
    localStorage.clear();
  });

  it("keeps secondary filters in one menu and shows active ones as chips", async () => {
    const withHealth = [
      ...containers,
      { ...base, id: "d4", name: "api", image: "api:1", state: "running", status: "Up 1 hour (unhealthy)", ports: null, labels: null, composeProject: "shop" },
    ];
    mockFetch(() => jsonResponse(200, withHealth));
    renderPage();
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "web" });
    expect(screen.queryByRole("combobox", { name: "Health" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /^Filters/ }));
    await user.selectOptions(screen.getByRole("combobox", { name: "Health" }), "unhealthy");
    expect(screen.queryByRole("link", { name: "web" })).not.toBeInTheDocument();
    const row = screen.getByRole("link", { name: "api" }).closest("tr")!;
    expect(within(row).getByText("Unhealthy")).toBeInTheDocument();
    const chips = screen.getByRole("group", { name: "Active filters" });
    expect(within(chips).getByText("Health: unhealthy")).toBeInTheDocument();
    await user.click(within(chips).getByRole("button", { name: "Clear health filter" }));
    expect(screen.getByRole("link", { name: "web" })).toBeInTheDocument();
  });

  it("turns off actions while the host is not connected", async () => {
    const offline = { id: "local", name: "atlas", kind: "agent", status: "offline", error: "", engine: { version: "", os: "", arch: "" } };
    mockFetch((url) => (url === "/api/hosts" ? jsonResponse(200, [offline]) : jsonResponse(200, containers)));
    renderPage();
    const row = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    await vi.waitFor(() => expect(within(row).getByRole("button", { name: "Stop" })).toBeDisabled());
    expect(within(row).getByRole("button", { name: "Logs" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Create container" })).toBeDisabled();
  });
});
