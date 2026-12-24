import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { VolumesPage } from "./VolumesPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const anon = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
const base = { driver: "local", mountpoint: "/x", scope: "local", created: "2026-01-01T00:00:00Z", labels: null, options: null };
const volumes = [
  { ...base, name: "data", anonymous: false, usedBy: ["backup", "web"] },
  { ...base, name: "spare", anonymous: false, usedBy: [] },
  { ...base, name: anon, anonymous: true, usedBy: [] },
];

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/volumes" element={<VolumesPage />} />
    </Routes>,
    "/hosts/local/volumes",
  );
}

describe("VolumesPage", () => {
  it("shows usage, shortens anonymous names and filters in use / unused", async () => {
    mockFetch(() => jsonResponse(200, volumes));
    renderPage();
    const user = userEvent.setup();

    // the containers that use a volume are links to them
    const backup = await screen.findByRole("link", { name: "backup" });
    expect(backup.parentElement).toHaveTextContent("In use by backup, web");
    expect(backup).toHaveAttribute("href", expect.stringContaining("/containers/backup"));
    const anonRow = screen.getByText(anon.slice(0, 12)).closest("tr")!;
    expect(within(anonRow).getByText("Anonymous")).toBeInTheDocument();
    expect(screen.getAllByText("Unused", { selector: "span" })).toHaveLength(2);

    await user.selectOptions(screen.getByRole("combobox", { name: "Filter by use" }), "used");
    expect(screen.getByText("data")).toBeInTheDocument();
    expect(screen.queryByText("spare")).not.toBeInTheDocument();

    await user.selectOptions(screen.getByRole("combobox", { name: "Filter by use" }), "unused");
    expect(screen.queryByText("data")).not.toBeInTheDocument();
    expect(screen.getByText("spare")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Filter by use" })).toHaveValue("unused");
  });

  it("prune dialog explains anonymous vs all and sends the choice", async () => {
    const bodies: unknown[] = [];
    mockFetch((_url, init) => {
      if (init.method === "POST") {
        bodies.push(JSON.parse(String(init.body)));
        return jsonResponse(200, { deleted: ["spare"], spaceReclaimed: 2048 });
      }
      return jsonResponse(200, volumes);
    });
    renderPage();
    const user = userEvent.setup();
    await screen.findByText("spare");
    await user.click(screen.getByRole("button", { name: "Prune" }));
    const dialog = screen.getByRole("dialog", { name: "Remove unused volumes?" });
    expect(dialog).toHaveTextContent("only anonymous volumes that no container uses are removed");
    expect(dialog).toHaveTextContent("Also remove unused named volumes. Their data is deleted for good.");
    await user.click(within(dialog).getByRole("checkbox"));
    await user.click(within(dialog).getByRole("button", { name: "Prune" }));
    expect(await screen.findByText("Removed 1 volume, freed 2.0 KiB.")).toBeInTheDocument();
    expect(bodies).toEqual([{ all: true }]);
  });

  it("removes a volume with force when asked", async () => {
    const fetchFn = mockFetch((_url, init) =>
      init.method === "DELETE" ? new Response(null, { status: 204 }) : jsonResponse(200, volumes),
    );
    renderPage();
    const user = userEvent.setup();
    const row = (await screen.findByText("spare")).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("checkbox", { name: /Force/ }));
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    await vi.waitFor(() =>
      expect(fetchFn.mock.calls.some(([u, i]) => u === "/api/hosts/local/volumes/spare?force=1" && i?.method === "DELETE")).toBe(true),
    );
  });
});

describe("VolumesPage create dialog", () => {
  it("sends one request however often Create is clicked", async () => {
    const fetchFn = mockFetch((_url, init) => (init.method === "POST" ? new Promise<Response>(() => {}) : jsonResponse(200, [])));
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/volumes" element={<VolumesPage />} />
      </Routes>,
      "/hosts/local/volumes",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create volume" }));
    const dialog = screen.getByRole("dialog", { name: "Create volume" });
    await user.dblClick(within(dialog).getByRole("button", { name: "Create" }));
    expect(fetchFn.mock.calls.filter(([, i]) => i?.method === "POST")).toHaveLength(1);
    expect(within(dialog).getByRole("button", { name: "Creating…" })).toBeDisabled();
    // The way out still works, although the focused button is off now.
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
