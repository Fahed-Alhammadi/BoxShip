import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Link, Route, Routes, useLocation } from "react-router";
import { noteReachable, resetLive, setStreamPhase } from "../../api/live";
import { ContainersPage } from "./ContainersPage";
import { jsonResponse, mockFetch, renderWithProviders, setVisibility } from "../../test-utils";

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

const base = { image: "img", status: "", created: "2026-01-01T00:00:00Z", composeProject: "" };
const containers = [
  { ...base, id: "a1", name: "web", image: "nginx:1", state: "running", status: "Up 2 hours", ports: [{ ip: "0.0.0.0", private: 80, public: 8080, type: "tcp" }], labels: { x: "y" }, composeProject: "shop" },
  { ...base, id: "b2", name: "db", image: "postgres:17", state: "running", status: "Up 2 hours", ports: null, labels: null },
  { ...base, id: "c3", name: "old-job", image: "busybox", state: "exited", status: "Exited (0) 3 days ago", ports: null, labels: null },
];

/** The All, Running, Stopped, Updates switch above the list. */
const view = (name: string) => within(screen.getByRole("group", { name: "Show" })).getByRole("button", { name: new RegExp(`^${name}`) });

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
    expect(screen.getByText("8080:80")).toBeInTheDocument();
    // Once on its card above the list, once in its row.
    expect(screen.getAllByText("shop")).toHaveLength(2);

    await user.type(screen.getByRole("searchbox", { name: "Search containers" }), "post");

    expect(screen.queryByRole("link", { name: "web" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "db" })).toBeInTheDocument();
  });

  it("shows stopped containers too, and hides them in the Running view", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    const user = userEvent.setup();

    expect(await screen.findByRole("link", { name: "old-job" })).toBeInTheDocument();
    await user.click(view("Running"));
    expect(screen.queryByRole("link", { name: "old-job" })).not.toBeInTheDocument();
    expect(screen.getByText("2 of 3 shown")).toBeInTheDocument();
  });

  it("says when a filter hides a container with a problem", async () => {
    mockFetch(() => jsonResponse(200, [...containers, { ...containers[2], id: "x9", name: "crashed", status: "Exited (1) 5 minutes ago" }]));
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/containers" element={<ContainersPage />} />
      </Routes>,
      "/hosts/local/containers?state=running",
    );
    expect(await screen.findByText(/2 of 4 shown.*, 1 with a problem hidden/)).toBeInTheDocument();
    await userEvent.click(view("All"));
    expect(within(screen.getByRole("link", { name: "crashed" }).closest("tr")!).getByText("Exited (1)")).toBeInTheDocument();
  });

  it("keeps a container that is stopped while only running ones show, with its focus, until the filter changes", async () => {
    let now = containers;
    mockFetch((url, init) => {
      if (init.method === "POST") {
        now = [{ ...containers[0], state: "exited", status: "Exited (0) 1 second ago" }, containers[1], containers[2]];
        return jsonResponse(204);
      }
      return jsonResponse(200, url.includes("/containers") ? now : []);
    });
    renderPage();
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "web" });
    await user.click(view("Running"));
    const row = () => screen.getByRole("link", { name: "web" }).closest("tr")!;
    await user.click(within(row()).getByRole("button", { name: "Stop" }));
    expect(await within(row()).findByRole("button", { name: "Start" })).toBeEnabled();
    expect(screen.getByRole("link", { name: "web" })).toHaveFocus();
    await user.click(view("All"));
    await user.click(view("Running"));
    expect(screen.queryByRole("link", { name: "web" })).not.toBeInTheDocument();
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
    const before = listCalls;
    await user.click(within(row).getByRole("button", { name: "Restart" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("container not found");
    await vi.waitFor(() => expect(listCalls).toBeGreaterThan(before));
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

  it("gives a stack a line of its own from two containers on, and names it in the row otherwise", async () => {
    const more = [...containers, { ...base, id: "d4", name: "api", image: "api:1", state: "running", status: "Up 1 hour (healthy)", ports: null, labels: null, composeProject: "blog" }, { ...base, id: "e5", name: "blog-db", image: "db:1", state: "exited", status: "Exited (1) 2 hours ago", ports: null, labels: null, composeProject: "blog" }];
    mockFetch(() => jsonResponse(200, more));
    renderPage();
    const web = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    // One plain list at first, with the stack in a column of its own.
    expect(within(web).getByRole("button", { name: "shop" })).toBeInTheDocument();
    expect(screen.queryByText("Single containers")).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /^Filters/ }));
    await userEvent.click(screen.getByRole("checkbox", { name: "Group by stack" }));
    expect(within(screen.getByRole("link", { name: "web" }).closest("tr")!).getByText("shop")).toBeInTheDocument();
    const sections = screen.getAllByRole("columnheader").filter((h) => h.getAttribute("scope") === "colgroup");
    expect(sections.map((h) => h.textContent)).toEqual(["blog1 of 2 running containers", "Single containers2 of 3 running containers"]);
    // Health and state are one word, an exit code belongs to it.
    expect(within(screen.getByRole("link", { name: "api" }).closest("tr")!).getByText("Healthy")).toBeInTheDocument();
    expect(within(screen.getByRole("link", { name: "blog-db" }).closest("tr")!).getByText("Exited (1)")).toBeInTheDocument();
    // The line counts the whole stack, also what the filter hides.
    await userEvent.click(view("Running"));
    expect(sections[0]).toHaveTextContent("blog1 of 2 running");
  });

  it("shows ten rows a page, says when a problem is on another one, and remembers another number", async () => {
    const many = Array.from({ length: 23 }, (_, i) => ({ ...containers[1], id: `n${i}`, name: `box-${i}`, ...(i === 22 ? { state: "exited", status: "Exited (1) 5 minutes ago" } : {}) }));
    mockFetch(() => jsonResponse(200, many));
    renderPage();
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "box-9" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "box-10" })).not.toBeInTheDocument();
    expect(screen.getByText("1 to 10 of 23")).toBeInTheDocument();
    expect(screen.getByText("1 with a problem on another page")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Previous page" })).toBeDisabled();
    // Only what is in view is ticked.
    await user.click(screen.getByRole("checkbox", { name: "Select all containers" }));
    expect(screen.getByRole("group", { name: "Selected items" })).toHaveTextContent("10 containers selected");
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(screen.queryByRole("group", { name: "Selected items" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(screen.getByText("21 to 23 of 23")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next page" })).toBeDisabled();
    // A search starts at the first page again.
    await user.type(screen.getByRole("searchbox", { name: "Search containers" }), "box-1");
    expect(await screen.findByText("1 to 10 of 11")).toBeInTheDocument();
    await user.selectOptions(screen.getByRole("combobox", { name: "Rows per page" }), "All");
    expect(screen.getByText("1 to 11 of 11")).toBeInTheDocument();
    expect(localStorage.getItem("boxship-rows-per-page")).toBe("0");
    localStorage.removeItem("boxship-rows-per-page");
  });

  it("has logs, stats and the console of a container one press away", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    const web = within((await screen.findByRole("link", { name: "web" })).closest("tr")!);
    expect(web.getByRole("link", { name: "Logs" })).toHaveAttribute("href", "/hosts/local/containers/a1?tab=logs");
    expect(web.getByRole("link", { name: "Stats" })).toHaveAttribute("href", "/hosts/local/containers/a1?tab=stats");
    expect(web.getByRole("link", { name: "Console" })).toHaveAttribute("href", "/hosts/local/containers/a1?tab=console");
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
    expect(screen.getByTitle("postgres:17").querySelector("a")).toBeNull();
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
    expect(view("Stopped")).toHaveAttribute("aria-pressed", "true");
    await userEvent.click(view("All"));
    expect(screen.getByRole("link", { name: "web" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "old-job" })).toBeInTheDocument();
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
    const before = listCalls;
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Rename" }));
    await vi.waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(fetchFn).toHaveBeenCalledWith(
      "/api/hosts/local/containers/a1/rename",
      expect.objectContaining({ method: "POST", body: JSON.stringify({ name: "frontend" }) }),
    );
    await vi.waitFor(() => expect(listCalls).toBeGreaterThan(before));
  });

  it("folds the stack cards away and remembers it", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    await screen.findByRole("link", { name: "web" });
    const cards = () => screen.queryByRole("heading", { name: "Stacks and services" });
    expect(cards()).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Hide stack cards" }));
    expect(cards()).not.toBeInTheDocument();
    expect(localStorage.getItem("boxship-containers-cards")).toBe("0");
    await userEvent.click(screen.getByRole("button", { name: "Show stack cards" }));
    expect(cards()).toBeInTheDocument();
    expect(localStorage.getItem("boxship-containers-cards")).toBe("1");
  });

  it("filters the list by a stack's card, and back", async () => {
    mockFetch((url) => jsonResponse(200, url.includes("/stacks") ? { stacks: [], external: [], runner: { enabled: true } } : containers));
    renderPage();
    const card = (await screen.findByRole("heading", { name: "Stacks and services" })).closest("section")!;
    await userEvent.click(await within(card).findByRole("button", { name: "shop" }));
    expect(screen.getByRole("link", { name: "web" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "db" })).not.toBeInTheDocument();
    await userEvent.click(within(card).getByRole("button", { name: "shop" }));
    expect(screen.getByRole("link", { name: "db" })).toBeInTheDocument();
  });

  it("opens a container in the sheet from its name, a symbol or anywhere in its row, but not from its buttons", async () => {
    mockFetch(() => jsonResponse(200, containers));
    const Where = () => <p data-testid="where">{useLocation().search}</p>;
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/containers" element={<><ContainersPage /><Where /></>} />
      </Routes>,
      "/hosts/local/containers?state=running",
    );
    const user = userEvent.setup();
    const where = () => screen.getByTestId("where").textContent;
    const row = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    await user.click(screen.getByRole("link", { name: "web" }));
    expect(where()).toBe("?state=running&inspect=web");
    await user.click(within(row).getByRole("link", { name: "Logs" }));
    expect(where()).toBe("?state=running&inspect=web&view=logs");
    await user.click(within(screen.getByRole("link", { name: "db" }).closest("tr")!).getByTitle("Up 2 hours"));
    expect(where()).toBe("?state=running&inspect=db");
    await user.click(screen.getByRole("checkbox", { name: "Select web" }));
    expect(where()).toBe("?state=running&inspect=db");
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
    expect(within(row).queryByRole("link", { name: "Console" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create container" })).toBeDisabled();
  });

  it("turns off actions while the server cannot be reached", async () => {
    mockFetch(() => jsonResponse(200, containers));
    renderPage();
    const row = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    act(() => {
      setStreamPhase("closed");
      noteReachable(false);
    });
    expect(within(row).getByRole("button", { name: "Stop" })).toBeDisabled();
    expect(within(row).getByRole("button", { name: "Stop" })).toHaveAttribute("title", "The server cannot be reached");
    act(() => resetLive());
    expect(within(row).getByRole("button", { name: "Stop" })).toBeEnabled();
  });

  it("waits only on the row that is acted on", async () => {
    let release = () => {};
    let stopped = false;
    mockFetch((url, init) => {
      if (init.method === "POST" && url.includes("/a1/"))
        return new Promise<Response>((r) => {
          release = () => {
            stopped = true;
            r(jsonResponse(204));
          };
        });
      if (init.method === "POST") return jsonResponse(204);
      return jsonResponse(200, stopped ? [{ ...containers[0], state: "paused" }, containers[1]] : containers);
    });
    renderPage();
    const user = userEvent.setup();
    const web = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    const db = screen.getByRole("link", { name: "db" }).closest("tr")!;
    await user.click(within(web).getByRole("button", { name: "Pause" }));
    expect(within(web).getByText("Pausing…")).toBeInTheDocument();
    expect(within(web).getByRole("button", { name: "Stop" })).toBeDisabled();
    expect(within(db).getByRole("button", { name: "Stop" })).toBeEnabled();
    release();
    expect(await within(web).findByText("Paused")).toBeInTheDocument();
    expect(within(web).queryByText("Pausing…")).not.toBeInTheDocument();
  });

  it("marks a row that changed, and keeps rows in place while one is ticked", async () => {
    let now = containers;
    mockFetch((url) => jsonResponse(200, url.includes("/containers") ? now : []));
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/containers" element={<ContainersPage />} />
      </Routes>,
      "/hosts/local/containers?health=none",
    );
    const user = userEvent.setup();
    const row = async (name: string) => (await screen.findByRole("link", { name })).closest("tr")!;
    expect(await row("web")).not.toHaveAttribute("data-live");
    await user.click(screen.getByRole("checkbox", { name: "Select db" }));
    // One with a health check is hidden by the filter, but not while the user works with the rows.
    now = [{ ...containers[0], status: "Up 2 hours (healthy)" }, containers[1], containers[2]];
    act(() => setVisibility("visible"));
    await vi.waitFor(async () => expect(await row("web")).toHaveAttribute("data-live"));
    expect(await row("db")).not.toHaveAttribute("data-live");
    await user.click(screen.getByRole("checkbox", { name: "Select db" }));
    expect(screen.queryByRole("link", { name: "web" })).not.toBeInTheDocument();
  });
});

describe("ContainersPage search field", () => {
  afterEach(() => window.history.replaceState(null, "", "/"));

  it("shows each key at once, keeps the cursor and writes the address afterwards", async () => {
    mockFetch(() => jsonResponse(200, containers));
    window.history.replaceState(null, "", "/hosts/local/containers");
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BrowserRouter>
          <Link to="/hosts/local/containers?q=db">Only db</Link>
          <Routes>
            <Route path="/hosts/:hostId/containers" element={<ContainersPage />} />
          </Routes>
        </BrowserRouter>
      </QueryClientProvider>,
    );
    await screen.findByRole("link", { name: "web" });
    const input = screen.getByRole<HTMLInputElement>("searchbox", { name: "Search containers" });
    fireEvent.change(input, { target: { value: "w" } });
    expect(input).toHaveValue("w");
    fireEvent.change(input, { target: { value: "web" } });
    input.setSelectionRange(1, 1);
    fireEvent.change(input, { target: { value: "wxeb", selectionStart: 2, selectionEnd: 2 } });
    expect(input).toHaveValue("wxeb");
    expect(input.selectionStart).toBe(2);
    await waitFor(() => expect(window.location.search).toBe("?q=wxeb"));
    expect(input).toHaveValue("wxeb");

    // Changed from outside: the field follows.
    await act(async () => fireEvent.click(screen.getByRole("link", { name: "Only db" })));
    await waitFor(() => expect(input).toHaveValue("db"));
    await new Promise((r) => setTimeout(r, 300));
    expect(window.location.search).toBe("?q=db");
  });
});
