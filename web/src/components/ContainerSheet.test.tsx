import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { ContainerLink } from "./ContainerLink";
import { ContainerSheet } from "./ContainerSheet";
import { useSheet } from "./useSheet";

afterEach(() => vi.unstubAllGlobals());

const ID = "a".repeat(64);
const inspect = {
  Id: ID,
  Name: "/web",
  Created: "2026-01-01T00:00:00Z",
  Image: "sha256:" + "b".repeat(64),
  State: { Status: "running", Running: true, Health: { Status: "healthy" } },
  Config: { Image: "nginx:1.27", Env: ["PASSWORD=hunter2"], Labels: { "com.docker.compose.project": "shop" } },
  HostConfig: { RestartPolicy: { Name: "always" } },
  NetworkSettings: { Networks: {}, Ports: {} },
  Mounts: [],
};

function Page() {
  const { search } = useLocation();
  const { container } = useSheet();
  return (
    <>
      <p data-testid="where">{search}</p>
      <ContainerLink hostId="local" id={ID} name="web">
        web
      </ContainerLink>
      {container && <ContainerSheet />}
    </>
  );
}

function show(route: string, { selfId = "", status = 200 }: { selfId?: string; status?: number } = {}) {
  const fetch = mockFetch((url, init) => {
    if (init.method === "POST" || init.method === "DELETE") return jsonResponse(204);
    if (url === "/api/hosts") return jsonResponse(200, [{ id: "local", name: "atlas", kind: "local", status: "online", error: "", engine: {}, selfContainerId: selfId }]);
    if (url.startsWith("/api/hosts/local/containers/web")) return status === 200 ? jsonResponse(200, inspect) : jsonResponse(status, { error: "container not found" });
    return jsonResponse(404, { error: "no" });
  });
  renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/containers" element={<Page />} />
      <Route path="/hosts/:hostId/containers/:id" element={<p>the whole page</p>} />
    </Routes>,
    route,
  );
  return fetch;
}

const where = () => screen.getByTestId("where").textContent;

describe("ContainerSheet", () => {
  it("opens over the page from a link, keeps the page's own address, and closes with Escape", async () => {
    show("/hosts/local/containers?q=x");
    const user = userEvent.setup();
    const link = screen.getByRole("link", { name: "web" });
    // As a link it leads to the container's own page: a new tab, a bookmark.
    expect(link).toHaveAttribute("href", `/hosts/local/containers/${ID}`);
    await user.click(link);
    expect(where()).toBe("?q=x&inspect=web");
    const sheet = await screen.findByRole("dialog", { name: "Container web" });
    expect(await within(sheet).findByText("Healthy")).toBeInTheDocument();
    expect(within(sheet).getByRole("link", { name: "Open the full page" })).toHaveAttribute("href", `/hosts/local/containers/${ID}`);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(where()).toBe("?q=x");
    expect(link).toHaveFocus();
  });

  it("keeps its tab in the address and hides environment values", async () => {
    show("/hosts/local/containers?inspect=web&view=inspect");
    const sheet = await screen.findByRole("dialog", { name: "Container web" });
    expect(await within(sheet).findByRole("tab", { name: "Inspect" })).toHaveAttribute("aria-selected", "true");
    expect(sheet).not.toHaveTextContent("hunter2");
    await userEvent.click(within(sheet).getByRole("tab", { name: "Overview" }));
    expect(where()).toBe("?inspect=web");
    expect(sheet).not.toHaveTextContent("hunter2");
  });

  it("acts on the container's ID and asks before it removes", async () => {
    const fetch = show("/hosts/local/containers?inspect=web");
    const sheet = await screen.findByRole("dialog", { name: "Container web" });
    await userEvent.click(await within(sheet).findByRole("button", { name: "Restart" }));
    // The last one: the menu has it too, for a phone.
    const removeButton = () => within(sheet).getAllByRole("button", { name: "Remove" }).at(-1)!;
    expect(fetch).toHaveBeenCalledWith(`/api/hosts/local/containers/${ID}/restart`, expect.objectContaining({ method: "POST" }));
    await vi.waitFor(() => expect(removeButton()).toBeEnabled());
    await userEvent.click(removeButton());
    const ask = screen.getByRole("dialog", { name: "Remove web?" });
    expect(fetch).not.toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ method: "DELETE" }));
    // Escape closes the question, not the sheet under it.
    await userEvent.keyboard("{Escape}");
    expect(ask).not.toBeInTheDocument();
    expect(sheet).toBeInTheDocument();
    await userEvent.click(removeButton());
    await userEvent.click(within(screen.getByRole("dialog", { name: "Remove web?" })).getByRole("button", { name: "Remove" }));
    await vi.waitFor(() => expect(where()).toBe(""));
    expect(fetch).toHaveBeenCalledWith(`/api/hosts/local/containers/${ID}?stop=1`, expect.objectContaining({ method: "DELETE" }));
  });

  it("offers only a restart for BoxShip's own container", async () => {
    show("/hosts/local/containers?inspect=web", { selfId: ID });
    const sheet = await screen.findByRole("dialog", { name: "Container web" });
    expect(await within(sheet).findByText("BoxShip")).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Restart" })).toBeInTheDocument();
    for (const name of ["Stop", "Pause", "Remove"]) expect(within(sheet).queryByRole("button", { name })).not.toBeInTheDocument();
  });

  it("says when the container is not there", async () => {
    show("/hosts/local/containers?inspect=web", { status: 404 });
    expect(await screen.findByText("This container was removed")).toBeInTheDocument();
  });
});
