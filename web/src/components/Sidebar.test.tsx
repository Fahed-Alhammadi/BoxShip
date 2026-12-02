import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import type { Host } from "../api/types";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { Layout } from "./Layout";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

const host = (id: string, name: string): Host => ({
  id,
  name,
  kind: "agent",
  status: "online",
  error: "",
  engine: { version: "29.0", os: "linux", arch: "amd64" },
});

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

function renderAt(route: string, hosts: Host[]) {
  mockFetch((url) => (url === "/api/hosts" ? jsonResponse(200, hosts) : jsonResponse(404, { error: "not found" })));
  renderWithProviders(
    <AuthContext.Provider value={auth}>
      <Routes>
        <Route element={<Layout />}>
          <Route path="/settings" element={<p>settings body</p>} />
          <Route path="/hosts/:hostId/*" element={<p>host body</p>} />
        </Route>
      </Routes>
    </AuthContext.Provider>,
    route,
  );
}

const hostNav = () => screen.findByRole("navigation", { name: "Host sections" });

describe("Sidebar host sections off a host's pages", () => {
  it("falls back to the first host you may use", async () => {
    renderAt("/settings", [host("aaa", "nas"), host("bbb", "vps")]);
    const nav = await hostNav();
    expect(within(nav).getByRole("link", { name: "Containers" })).toHaveAttribute("href", "/hosts/aaa/containers");
  });

  it("prefers the last host visited", async () => {
    localStorage.setItem("boxship-last-host", "bbb");
    renderAt("/settings", [host("aaa", "nas"), host("bbb", "vps")]);
    const nav = await hostNav();
    expect(within(nav).getByRole("link", { name: "Containers" })).toHaveAttribute("href", "/hosts/bbb/containers");
  });

  it("shows no host sections without any host", async () => {
    renderAt("/settings", []);
    expect(await screen.findByText("settings body")).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Host sections" })).not.toBeInTheDocument();
  });
});
