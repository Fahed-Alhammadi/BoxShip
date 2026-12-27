import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { CommandPalette } from "./CommandPalette";

afterEach(() => vi.unstubAllGlobals());

const auth: AuthContextValue = {
  state: { status: "authenticated", user: { id: 1, username: "u", isAdmin: false } },
  login: async () => null,
  loginSecondStep: async () => {},
  loginWithPasskey: async () => {},
  logout: async () => {},
  setUser: () => {},
  refresh: async () => {},
  endSession: () => {},
};

const containers = [
  { id: "a1", name: "grafana", image: "grafana/grafana:11", imageId: "", state: "running", status: "Up", created: 0, composeProject: "monitoring", ports: null, labels: null },
];

const onNas = [{ ...containers[0], id: "b1", name: "plex", image: "plexinc/pms:1", composeProject: "media" }];
const hosts = [
  { id: "local", name: "atlas", kind: "local", status: "online" },
  { id: "nas", name: "nas", kind: "agent", status: "online" },
  { id: "old", name: "attic", kind: "agent", status: "offline" },
];

function Where() {
  const { pathname, search } = useLocation();
  return <p>{pathname + search}</p>;
}

function renderPalette() {
  mockFetch((url) => {
    if (url.includes("/hosts/local/containers")) return jsonResponse(200, containers);
    if (url.includes("/hosts/nas/containers")) return jsonResponse(200, onNas);
    if (url.endsWith("/api/hosts")) return jsonResponse(200, hosts);
    return jsonResponse(404, { error: "no" });
  });
  renderWithProviders(
    <AuthContext.Provider value={auth}>
      <Routes>
        <Route path="/" element={<CommandPalette hostId="local" />} />
        <Route path="/hosts/:hostId/containers" element={<Where />} />
      </Routes>
    </AuthContext.Provider>,
    "/",
  );
}

describe("CommandPalette", () => {
  it("finds a container by its project and opens it with Enter", async () => {
    renderPalette();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: /Search containers and pages/ }));
    const input = screen.getByRole("combobox", { name: "Search containers and pages" });
    // Without text it offers the host's pages; admin-only ones stay hidden for users.
    expect(screen.getByRole("option", { name: /^Containers/ })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /Host settings/ })).not.toBeInTheDocument();
    await user.type(input, "monitoring");
    expect(await screen.findByRole("option", { name: /grafana/ })).toBeInTheDocument();
    await user.keyboard("{Enter}");
    expect(await screen.findByText("/hosts/local/containers?inspect=grafana")).toBeInTheDocument();
  });

  it("finds containers on the other online hosts, and the hosts themselves", async () => {
    renderPalette();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: /Search containers and pages/ }));
    const input = screen.getByRole("combobox", { name: "Search containers and pages" });
    await user.type(input, "attic");
    expect(await screen.findByRole("option", { name: /attic.*Offline/ })).toBeInTheDocument();
    await user.clear(input);
    await user.type(input, "plex");
    expect(await screen.findByRole("option", { name: /plex.*on nas/ })).toBeInTheDocument();
    await user.keyboard("{Enter}");
    expect(await screen.findByText("/hosts/nas/containers?inspect=plex")).toBeInTheDocument();
  });

  it("puts a host whose name fits before the containers that only run on it, and shows one kind when asked", async () => {
    renderPalette();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: /Search containers and pages/ }));
    await user.type(screen.getByRole("combobox"), "nas");
    await screen.findByRole("option", { name: /plex.*on nas/ });
    expect(screen.getAllByRole("option")[0]).toHaveTextContent(/^nas/);
    await user.click(screen.getByRole("button", { name: "Containers" }));
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual([expect.stringMatching(/^plex/)]);
  });

  it("opens with Ctrl+K and closes with Escape", async () => {
    renderPalette();
    const user = userEvent.setup();
    await user.keyboard("{Control>}k{/Control}");
    expect(screen.getByRole("dialog", { name: "Search" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Search" })).not.toBeInTheDocument();
  });

  it("leaves other shortcuts with K to the editor, and does not open over a dialog", async () => {
    renderPalette();
    fireEvent.keyDown(document.body, { key: "K", ctrlKey: true, shiftKey: true });
    fireEvent.keyDown(document.body, { key: "k", ctrlKey: true, altKey: true });
    const handled = (e: Event) => e.preventDefault();
    document.body.addEventListener("keydown", handled);
    fireEvent.keyDown(document.body, { key: "k", ctrlKey: true });
    document.body.removeEventListener("keydown", handled);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();

    const other = document.createElement("div");
    other.setAttribute("aria-modal", "true");
    document.body.append(other);
    fireEvent.keyDown(document.body, { key: "k", ctrlKey: true });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    other.remove();
    fireEvent.keyDown(document.body, { key: "k", ctrlKey: true });
    expect(screen.getByRole("dialog", { name: "Search" })).toBeInTheDocument();
  });

  it("tells a screen reader which result the arrow keys are on", async () => {
    renderPalette();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Search containers and pages" }));
    const input = screen.getByRole("combobox");
    expect(input).toHaveFocus();
    expect(input).toHaveAttribute("aria-controls", screen.getByRole("listbox").id);
    const options = screen.getAllByRole("option");
    expect(input).toHaveAttribute("aria-activedescendant", options[0].id);
    await user.keyboard("{ArrowDown}");
    expect(input).toHaveAttribute("aria-activedescendant", options[1].id);
    expect(options[1]).toHaveAttribute("aria-selected", "true");
    expect(options[1].querySelector("button")).toBeNull();
  });
});
