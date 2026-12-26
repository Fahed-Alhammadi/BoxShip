import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import type { Host } from "../api/types";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { HostLayout } from "./HostLayout";
import { Layout } from "./Layout";
import { jsonResponse, mockFetch, refetchAll, renderWithProviders } from "../test-utils";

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

const pending: Host = { ...offline, id: "cccccccccccc", name: "edge", status: "pending", error: "waiting for the agent to connect", agent: {} };

function renderAt(route: string, isAdmin = true, hosts: Host[] = [local, offline, refused, pending]) {
  mockFetch(() => jsonResponse(200, hosts));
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
    for (const name of ["Dashboard", "Templates", "Stacks", "Containers", "Updates", "Images", "Networks", "Volumes", "Ports", "Activity", "Resources"]) {
      expect(nav).toContainElement(hostNav().getByRole("link", { name }));
    }
    expect(hostNav().getByRole("link", { name: "Dashboard" })).toHaveAttribute("aria-current", "page");
    expect(hostNav().getByRole("link", { name: "Images" })).toHaveAttribute("href", "/hosts/local/images");
    expect(hostNav().getByRole("link", { name: "Ports" })).toHaveAttribute("href", "/hosts/local/ports");
    expect(screen.getByText("overview body")).toBeInTheDocument();
  });

  it("lists the host's pages in its box, and what is not about one host around it", async () => {
    renderAt("/hosts/local");
    expect(await screen.findByText("Online")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Host sections" });
    const names = Array.from(nav.querySelectorAll("a")).map((a) => a.textContent);
    expect(names).toEqual(["Dashboard", "Templates", "Stacks", "Containers", "Updates", "Images", "Networks", "Volumes", "Ports", "Activity", "Resources"]);
    expect(hostNav().getByRole("link", { name: "Resources" })).toHaveAttribute("href", "/hosts/local/metrics");
    expect(hostNav().getByRole("link", { name: "Activity" })).toHaveAttribute("href", "/hosts/local/events");
    const main = within(screen.getByRole("navigation", { name: "Main" }));
    expect(Array.from(screen.getByRole("navigation", { name: "Main" }).querySelectorAll("a")).map((a) => a.textContent)).toEqual([
      "Users & teams",
      "Registries",
      "Maintenance",
      "Settings",
    ]);
    expect(within(screen.getByRole("navigation", { name: "All hosts" })).getByRole("link", { name: "Hosts" })).toHaveAttribute("href", "/");
    expect(main.getByRole("link", { name: "Registries" })).toHaveAttribute("href", "/settings/registries");
    expect(main.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/settings");
    expect(main.getByRole("link", { name: "Maintenance" })).toHaveAttribute("href", "/settings/updates");
  });

  it("shows where you are in the top bar, with a way back to the list", async () => {
    renderAt("/hosts/local/images/abc");
    expect(await screen.findByText("image detail")).toBeInTheDocument();
    const trail = within(screen.getByRole("navigation", { name: "Breadcrumb" }));
    expect(trail.getByRole("link", { name: "Hosts" })).toHaveAttribute("href", "/");
    expect(trail.getByRole("link", { name: "local" })).toHaveAttribute("href", "/hosts/local");
    expect(trail.getByRole("link", { name: "Images" })).toHaveAttribute("href", "/hosts/local/images");
    expect(screen.getByRole("banner")).toContainElement(trail.getByRole("link", { name: "Images" }));
  });

  it("marks Resources active on the metrics page, and not Dashboard", async () => {
    renderAt("/hosts/local/metrics");
    expect(await screen.findByText("metrics body")).toBeInTheDocument();
    expect(hostNav().getByRole("link", { name: "Resources" })).toHaveAttribute("aria-current", "page");
    expect(hostNav().getByRole("link", { name: "Dashboard" })).not.toHaveAttribute("aria-current");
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
    expect(hostNav().getByRole("link", { name: "Dashboard" })).not.toHaveAttribute("aria-current");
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
    expect(screen.getByRole("button", { name: /switch host/ })).toHaveTextContent("Last seen 5 min ago");
    expect(screen.getByRole("alert")).toHaveTextContent("Last seen 5 min ago");
    expect(screen.getByRole("note")).toHaveTextContent("newer than the server");
  });

  it("points admins to the settings of a refused host", async () => {
    renderAt("/hosts/bbbbbbbbbbbb");
    expect(await screen.findByText("Refused")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("update the agent");
    expect(within(screen.getByRole("alert")).getByRole("link", { name: "Host settings" })).toHaveAttribute("href", "/hosts/bbbbbbbbbbbb/settings");
  });

  it("waits for a host that never connected, without an alarm and without a link to the page itself", async () => {
    renderAt("/hosts/cccccccccccc");
    expect(await screen.findByText("Pending")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("note")).toHaveTextContent("Waiting for the agent to connect. Host settings");
  });

  it("leaves the link to the host's settings out on that page", async () => {
    renderAt("/hosts/cccccccccccc/settings");
    expect(await screen.findByText("settings body")).toBeInTheDocument();
    expect(within(await screen.findByRole("note")).queryByRole("link")).not.toBeInTheDocument();
  });

  it("puts one message in place of the page when the host leaves the list", async () => {
    const hosts = [local, offline];
    renderAt("/hosts/aaaaaaaaaaaa", false, hosts);
    expect(await screen.findByText("Offline")).toBeInTheDocument();
    expect(screen.getByText("overview body")).toBeInTheDocument();
    hosts.pop();
    await refetchAll();
    expect(await screen.findByText("It was removed, or you do not have access to it.")).toBeInTheDocument();
    expect(screen.queryByText("overview body")).not.toBeInTheDocument();
    expect(within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByText("Unknown host")).toBeInTheDocument();
    // The menu shows a host that is there.
    expect(hostNav().getByRole("link", { name: "Images" })).toHaveAttribute("href", "/hosts/local/images");
  });

  it("keeps the page while the list cannot be read", async () => {
    renderAt("/hosts/local");
    expect(await screen.findByText("Online")).toBeInTheDocument();
    mockFetch(() => jsonResponse(500, { error: "database is locked" }));
    await refetchAll();
    expect(screen.getByText("overview body")).toBeInTheDocument();
  });
});
