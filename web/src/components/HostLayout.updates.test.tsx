import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import type { Host, UpdatesSummary } from "../api/types";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { HostLayout } from "./HostLayout";
import { Layout } from "./Layout";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

// The Updates tab's count comes from useUpdatesSummary (Milestone 6).
const summary: UpdatesSummary = {
  enabled: true,
  intervalHours: 6,
  total: 4,
  hosts: [
    { hostId: "local", available: 3, stacks: 1, notCheckable: 0, errors: 0, running: false },
    { hostId: "aaaaaaaaaaaa", available: 1, stacks: 0, notCheckable: 0, errors: 0, running: false },
  ],
  boxShip: { current: "1.0.0" },
};
vi.mock("../api/updates", () => ({
  useUpdatesSummary: () => ({ data: summary, error: null, isPending: false }),
}));

afterEach(() => vi.unstubAllGlobals());

const local: Host = { id: "local", name: "local", kind: "local", status: "online", error: "", engine: { version: "29.0", os: "linux", arch: "arm64" } };
const other: Host = { ...local, id: "bbbbbbbbbbbb", name: "other" };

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

/** The host's areas live in the sidebar. */
const hostNav = () => within(screen.getByRole("navigation", { name: "Host sections" }));

function renderAt(route: string) {
  mockFetch(() => jsonResponse(200, [local, other]));
  renderWithProviders(
    <AuthContext.Provider value={auth}>
      <Routes>
        <Route element={<Layout />}>
        <Route path="/hosts/:hostId" element={<HostLayout />}>
          <Route index element={<p>overview body</p>} />
          <Route path="updates" element={<p>updates body</p>} />
        </Route>
        </Route>
      </Routes>
    </AuthContext.Provider>,
    route,
  );
}

describe("HostLayout Updates tab", () => {
  it("shows the host's update count on the tab", async () => {
    renderAt("/hosts/local/updates");
    expect(await screen.findByText("updates body")).toBeInTheDocument();
    const tab = hostNav().getByRole("link", { name: /^Updates\W+3$/ });
    expect(tab).toHaveAttribute("href", "/hosts/local/updates");
    expect(tab).toHaveAttribute("aria-current", "page");
  });

  it("shows no count without updates", async () => {
    renderAt("/hosts/bbbbbbbbbbbb");
    expect(await screen.findByText("overview body")).toBeInTheDocument();
    expect(hostNav().getByRole("link", { name: "Updates" })).toHaveTextContent(/^Updates$/);
  });
});
