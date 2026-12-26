import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { ContainersPage } from "./ContainersPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const base = { image: "img", created: "2026-01-01T00:00:00Z", composeProject: "", ports: null, labels: null };
const containers = [
  { ...base, id: "a1", name: "web", state: "running", status: "Up" },
  { ...base, id: "b2", name: "db", state: "running", status: "Up" },
  { ...base, id: "c3", name: "old-job", state: "exited", status: "Exited (0)" },
];

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/containers" element={<ContainersPage />} />
    </Routes>,
    "/hosts/local/containers",
  );
}

describe("ContainersPage multi-select", () => {
  it("stops every ticked container and reports the ones that failed", async () => {
    const fetchFn = mockFetch((url, init) => {
      if (init.method !== "POST") return jsonResponse(200, containers);
      return url.includes("/b2/") ? jsonResponse(409, { error: "already stopping" }) : jsonResponse(204);
    });
    renderPage();
    const user = userEvent.setup();

    await screen.findByRole("link", { name: "web" });
    // The buttons are there from the start, and off while nothing is ticked.
    const bar = screen.getByRole("group", { name: "Selected items" });
    for (const name of ["Start", "Stop", "Restart", "Remove"]) expect(within(bar).getByRole("button", { name })).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: "Select web" }));
    await user.click(screen.getByRole("checkbox", { name: "Select db" }));

    expect(bar).toHaveTextContent("2 containers selected");
    // They stand in the toolbar: ticking a row must not move the list.
    const toolbar = screen.getByTestId("toolbar");
    expect(toolbar).toContainElement(bar);
    expect(toolbar).toContainElement(screen.getByRole("searchbox", { name: "Search containers" }));
    // Both run, so there is nothing to start.
    expect(within(bar).getByRole("button", { name: "Start" })).toBeDisabled();
    await user.click(within(bar).getByRole("button", { name: "Stop" }));

    expect(await screen.findByText("Stopped 1 container.")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("1 container failed. db: already stopping");
    for (const id of ["a1", "b2"]) {
      expect(fetchFn).toHaveBeenCalledWith(`/api/hosts/local/containers/${id}/stop`, expect.objectContaining({ method: "POST" }));
    }
    // The selection is cleared once the action has run.
    expect(bar).not.toHaveTextContent("selected");
    expect(within(bar).getByRole("button", { name: "Stop" })).toBeDisabled();
  });

  it("selects all rows shown and removes them after a confirmation", async () => {
    const fetchFn = mockFetch((_url, init) => (init.method === "DELETE" ? jsonResponse(204) : jsonResponse(200, containers)));
    renderPage();
    const user = userEvent.setup();

    await screen.findByRole("link", { name: "web" });
    // "All" means the rows shown: the two running ones.
    await user.click(screen.getByRole("checkbox", { name: "Only running" }));
    await user.click(screen.getByRole("checkbox", { name: "Select all containers" }));
    const bar = screen.getByRole("group", { name: "Selected items" });
    expect(bar).toHaveTextContent("2 containers selected");

    await user.click(within(bar).getByRole("button", { name: "Remove" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("Remove 2 containers?");
    expect(fetchFn).not.toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ method: "DELETE" }));
    expect(within(dialog).queryByRole("checkbox", { name: /Force/ })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));

    expect(await screen.findByText("Removed 2 containers.")).toBeInTheDocument();
    expect(fetchFn).toHaveBeenCalledWith("/api/hosts/local/containers/a1?stop=1", expect.objectContaining({ method: "DELETE" }));
    expect(fetchFn).toHaveBeenCalledWith("/api/hosts/local/containers/b2?stop=1", expect.objectContaining({ method: "DELETE" }));
    expect(fetchFn).not.toHaveBeenCalledWith("/api/hosts/local/containers/c3?stop=1", expect.anything());
  });
});
