import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { CommandPalette } from "./CommandPalette";

afterEach(() => vi.unstubAllGlobals());

const auth: AuthContextValue = {
  state: { status: "authenticated", user: { id: 1, username: "u", isAdmin: false } },
  login: async () => null,
  loginSecondStep: async () => {},
  logout: async () => {},
  setUser: () => {},
  refresh: async () => {},
  endSession: () => {},
};

const containers = [
  { id: "a1", name: "grafana", image: "grafana/grafana:11", imageId: "", state: "running", status: "Up", created: 0, composeProject: "monitoring", ports: null, labels: null },
];

function renderPalette() {
  mockFetch((url) => (url.includes("/containers") ? jsonResponse(200, containers) : jsonResponse(404, { error: "no" })));
  renderWithProviders(
    <AuthContext.Provider value={auth}>
      <Routes>
        <Route path="/" element={<CommandPalette hostId="local" />} />
        <Route path="/hosts/local/containers/a1" element={<p>grafana page</p>} />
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
    const input = screen.getByRole("searchbox", { name: "Search containers and pages" });
    // Without text it offers the host's pages; admin-only ones stay hidden for users.
    expect(screen.getByRole("option", { name: /Containers/ })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /Host settings/ })).not.toBeInTheDocument();
    await user.type(input, "monitoring");
    expect(await screen.findByRole("option", { name: /grafana/ })).toBeInTheDocument();
    await user.keyboard("{Enter}");
    expect(await screen.findByText("grafana page")).toBeInTheDocument();
  });

  it("opens with Ctrl+K and closes with Escape", async () => {
    renderPalette();
    const user = userEvent.setup();
    await user.keyboard("{Control>}k{/Control}");
    expect(screen.getByRole("dialog", { name: "Search" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Search" })).not.toBeInTheDocument();
  });
});
