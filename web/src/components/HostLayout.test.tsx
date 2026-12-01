import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { Route, Routes } from "react-router";
import type { Host } from "../api/types";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { HostLayout } from "./HostLayout";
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
    logout: async () => {},
    setUser: () => {},
    refresh: async () => {},
    endSession: () => {},
  };
}

function renderAt(route: string, isAdmin = true) {
  mockFetch(() => jsonResponse(200, [local, offline, refused]));
  renderWithProviders(
    <AuthContext.Provider value={auth(isAdmin)}>
      <Routes>
        <Route path="/hosts/:hostId" element={<HostLayout />}>
          <Route index element={<p>overview body</p>} />
          <Route path="metrics" element={<p>metrics body</p>} />
          <Route path="images" element={<p>images body</p>} />
          <Route path="images/:imageId" element={<p>image detail</p>} />
          <Route path="stacks/:name" element={<p>stack page</p>} />
          <Route path="settings" element={<p>settings body</p>} />
        </Route>
      </Routes>
    </AuthContext.Provider>,
    route,
  );
}

describe("HostLayout", () => {
  it("shows the host with its status and every section tab", async () => {
    renderAt("/hosts/local");
    expect(await screen.findByText("Online")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Host sections" });
    for (const name of ["Overview", "Metrics", "Containers", "Stacks", "Images", "Updates", "Networks", "Volumes", "Templates", "Events", "Settings"]) {
      expect(nav).toContainElement(screen.getByRole("link", { name }));
    }
    expect(screen.getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Images" })).toHaveAttribute("href", "/hosts/local/images");
    expect(screen.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/hosts/local/settings");
    expect(screen.getByText("overview body")).toBeInTheDocument();
  });

  it("lists the tabs in order, with Updates (Milestone 6), Metrics (Milestone 5), Stacks and Templates (Milestone 4)", async () => {
    renderAt("/hosts/local");
    expect(await screen.findByText("Online")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Host sections" });
    const names = Array.from(nav.querySelectorAll("a")).map((a) => a.textContent);
    expect(names).toEqual(["Overview", "Metrics", "Containers", "Stacks", "Images", "Updates", "Networks", "Volumes", "Templates", "Events", "Settings"]);
    expect(screen.getByRole("link", { name: "Metrics" })).toHaveAttribute("href", "/hosts/local/metrics");
    expect(screen.getByRole("link", { name: "Stacks" })).toHaveAttribute("href", "/hosts/local/stacks");
    expect(screen.getByRole("link", { name: "Templates" })).toHaveAttribute("href", "/hosts/local/templates");
  });

  it("marks Metrics active on the metrics page, and not Overview", async () => {
    renderAt("/hosts/local/metrics");
    expect(await screen.findByText("metrics body")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Metrics" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
  });

  it("marks Stacks active on a stack's page", async () => {
    renderAt("/hosts/local/stacks/web");
    expect(await screen.findByText("stack page")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Stacks" })).toHaveAttribute("aria-current", "page");
  });

  it("marks the active section, also on its sub-pages", async () => {
    renderAt("/hosts/local/images/abc");
    expect(await screen.findByText("image detail")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Images" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
  });

  it("hides the Settings tab from non-admins", async () => {
    renderAt("/hosts/local", false);
    expect(await screen.findByText("Online")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Settings" })).not.toBeInTheDocument();
  });

  it("explains an offline agent and shows its version warning", async () => {
    renderAt("/hosts/aaaaaaaaaaaa");
    expect(await screen.findByText("Offline")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Last seen 5 min ago");
    expect(screen.getByRole("note")).toHaveTextContent("newer than the server");
  });

  it("points admins to the settings of a refused host", async () => {
    renderAt("/hosts/bbbbbbbbbbbb");
    expect(await screen.findByText("Refused")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("update the agent");
    expect(screen.getByRole("link", { name: "Host settings" })).toHaveAttribute("href", "/hosts/bbbbbbbbbbbb/settings");
  });
});
