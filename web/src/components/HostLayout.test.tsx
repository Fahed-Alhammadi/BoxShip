import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import type { Host } from "../api/types";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { HostLayout } from "./HostLayout";
import { Layout } from "./Layout";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

const local: Host = { id: "local", name: "local", kind: "local", status: "online", error: "", engine: { version: "29.0", os: "linux", arch: "arm64" } };
const offline: Host = {
  id: "aaaaaaaaaaaa",
  name: "nas",
  kind: "agent",
  status: "offline",
  error: "the agent is not connected",
  engine: { version: "", os: "", arch: "" },
  agent: { lastSeenAt: new Date(Date.now() - 5 * 60_000).toISOString(), warning: "agent 0.3.1 is newer than the server 0.3.0" },
};
const refused: Host = { ...offline, id: "bbbbbbbbbbbb", name: "old", status: "refused", error: "agent 1.0.0 / server 0.3.0: update the agent", agent: {} };

function auth(isAdmin: boolean): AuthContextValue {
  return {
    state: { status: "authenticated", user: { id: 1, username: "u", isAdmin } },
    login: async () => null,
    loginSecondStep: async () => {},
    loginWithPasskey: async () => {},
    logout: async () => {},
    setUser: () => {},
    refresh: async () => {},
    endSession: () => {},
  };
}

/** The host's areas live in the sidebar. */
const hostNav = () => within(screen.getByRole("navigation", { name: "Host sections" }));

function renderAt(route: string, isAdmin = true) {
  mockFetch(() => jsonResponse(200, [local, offline, refused]));
  renderWithProviders(
    <AuthContext.Provider value={auth(isAdmin)}>
      <Routes>
        <Route element={<Layout />}>
        <Route path="/hosts/:hostId" element={<HostLayout />}>
          <Route index element={<p>overview body</p>} />
          <Route path="metrics" element={<p>metrics body</p>} />
          <Route path="images" element={<p>images body</p>} />
          <Route path="images/:imageId" element={<p>image detail</p>} />
          <Route path="stacks/:name" element={<p>stack page</p>} />
          <Route path="settings" element={<p>settings body</p>} />
        </Route>
        </Route>
      </Routes>
    </AuthContext.Provider>,
    route,
  );
}

describe("HostLayout", () => {
  it("shows the host with its status and every section in the sidebar", async () => {
    renderAt("/hosts/local");
    expect(await screen.findByText("Online")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Host sections" });
    for (const name of ["Overview", "Containers", "Stacks", "Updates", "Activity", "Images", "Ports", "Networks", "Volumes", "Resources", "Templates", "Registries"]) {
      expect(nav).toContainElement(hostNav().getByRole("link", { name }));
    }
    expect(hostNav().getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    expect(hostNav().getByRole("link", { name: "Images" })).toHaveAttribute("href", "/hosts/local/images");
    expect(hostNav().getByRole("link", { name: "Ports" })).toHaveAttribute("href", "/hosts/local/ports");
    expect(hostNav().getByRole("link", { name: "Registries" })).toHaveAttribute("href", "/settings/registries");
    expect(screen.getByText("overview body")).toBeInTheDocument();
  });

  it("lists the sections in their sidebar groups: host, infrastructure, deployment", async () => {
    renderAt("/hosts/local");
    expect(await screen.findByText("Online")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Host sections" });
    const names = Array.from(nav.querySelectorAll("a")).map((a) => a.textContent);
    expect(names).toEqual(["Overview", "Containers", "Stacks", "Updates", "Activity", "Images", "Ports", "Networks", "Volumes", "Resources", "Templates", "Registries"]);
    expect(hostNav().getByRole("link", { name: "Resources" })).toHaveAttribute("href", "/hosts/local/metrics");
    expect(hostNav().getByRole("link", { name: "Activity" })).toHaveAttribute("href", "/hosts/local/events");
    const main = within(screen.getByRole("navigation", { name: "Main" }));
    expect(Array.from(screen.getByRole("navigation", { name: "Main" }).querySelectorAll("a")).map((a) => a.textContent)).toEqual([
      "Hosts",
      "Maintenance",
      "Users & teams",
      "Settings",
    ]);
    expect(main.getByRole("link", { name: "Maintenance" })).toHaveAttribute("href", "/settings/updates");
  });

  it("shows where you are above the page", async () => {
    renderAt("/hosts/local/images/abc");
    expect(await screen.findByText("image detail")).toBeInTheDocument();
    const trail = within(screen.getByRole("navigation", { name: "Breadcrumb" }));
    expect(trail.getByRole("link", { name: "Hosts" })).toHaveAttribute("href", "/");
    expect(trail.getByRole("link", { name: "local" })).toHaveAttribute("href", "/hosts/local");
    expect(trail.getByText("Images")).toHaveAttribute("aria-current", "page");
  });

  it("marks Resources active on the metrics page, and not Overview", async () => {
    renderAt("/hosts/local/metrics");
    expect(await screen.findByText("metrics body")).toBeInTheDocument();
    expect(hostNav().getByRole("link", { name: "Resources" })).toHaveAttribute("aria-current", "page");
    expect(hostNav().getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
  });

  it("marks Stacks active on a stack's page", async () => {
    renderAt("/hosts/local/stacks/web");
    expect(await screen.findByText("stack page")).toBeInTheDocument();
    expect(hostNav().getByRole("link", { name: "Stacks" })).toHaveAttribute("aria-current", "page");
  });

  it("marks the active section, also on its sub-pages", async () => {
    renderAt("/hosts/local/images/abc");
    expect(await screen.findByText("image detail")).toBeInTheDocument();
    expect(hostNav().getByRole("link", { name: "Images" })).toHaveAttribute("aria-current", "page");
    expect(hostNav().getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
  });

  it("keeps Host settings in the host menu, for admins only", async () => {
    renderAt("/hosts/local");
    expect(await screen.findByText("Online")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /switch host/ }));
    expect(screen.getByRole("link", { name: "Host settings" })).toHaveAttribute("href", "/hosts/local/settings");
  });

  it("hides Host settings and the admin pages from non-admins", async () => {
    renderAt("/hosts/local", false);
    expect(await screen.findByText("Online")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: /switch host/ }));
    expect(screen.queryByRole("link", { name: "Host settings" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Maintenance" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Users & teams" })).not.toBeInTheDocument();
  });

  it("explains an offline agent with its last-seen time and shows its version warning", async () => {
    renderAt("/hosts/aaaaaaaaaaaa");
    expect(await screen.findByText("Offline")).toBeInTheDocument();
    expect(screen.getByRole("banner")).toHaveTextContent("Last seen 5 min ago");
    expect(screen.getByRole("alert")).toHaveTextContent("Last seen 5 min ago");
    expect(screen.getByRole("note")).toHaveTextContent("newer than the server");
  });

  it("points admins to the settings of a refused host", async () => {
    renderAt("/hosts/bbbbbbbbbbbb");
    expect(await screen.findByText("Refused")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("update the agent");
    expect(within(screen.getByRole("alert")).getByRole("link", { name: "Host settings" })).toHaveAttribute("href", "/hosts/bbbbbbbbbbbb/settings");
  });
});
