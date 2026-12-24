import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import type { Host } from "../api/types";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { Layout } from "./Layout";
import { jsonResponse, mockFetch, renderWithProviders, setVisibility } from "../test-utils";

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
          <Route path="/settings/*" element={<p>settings body</p>} />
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

describe("Sidebar beside the settings menu", () => {
  it.each([
    [true, "Settings"],
    [false, "Registries"],
  ])("marks one entry for a settings page (menu visible: %s)", async (wide, marked) => {
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: wide && q.includes("1280"), addEventListener() {}, removeEventListener() {} }));
    renderAt("/settings/registries", [host("aaa", "nas")]);
    await hostNav();
    const on = screen.getAllByRole("link").filter((a) => a.closest("aside") && a.className.includes("bg-shell-2") && !a.className.includes("hover:bg-shell-2"));
    expect(on.map((a) => a.textContent)).toEqual([marked]);
  });
});

describe("Sidebar server status", () => {
  it("does not say it is connected when the server cannot be reached", async () => {
    let down = false;
    renderAt("/settings", [host("aaa", "nas")]);
    mockFetch((url) => {
      if (down) throw new TypeError("network");
      return url === "/api/hosts" ? jsonResponse(200, [host("aaa", "nas")]) : jsonResponse(404, { error: "not found" });
    });
    await hostNav();
    down = true;
    act(() => setVisibility("visible"));
    expect((await screen.findAllByText("Offline")).length).toBeGreaterThan(0);
    expect(screen.queryByText("Connected")).not.toBeInTheDocument();
    // Nobody knows how the host is now: not "Online" in green.
    expect(screen.getByRole("button", { name: /switch host/ })).toHaveTextContent("Status not known");
    expect(screen.queryByText("Online")).not.toBeInTheDocument();
  });
});
