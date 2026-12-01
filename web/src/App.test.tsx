import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { App } from "./App";
import { AuthProvider } from "./auth/AuthProvider";
import { jsonResponse, mockFetch, renderWithProviders } from "./test-utils";

afterEach(() => vi.unstubAllGlobals());

const host = {
  id: "local", name: "local", kind: "local", status: "online", error: "",
  engine: { version: "27.0", os: "linux", arch: "amd64" },
};

/** Answers an area's own API calls in its route tests; undefined falls through to the defaults. */
type ExtraMock = (url: string) => Response | undefined;

function renderApp(route: string, user: Record<string, unknown> = {}, extra?: ExtraMock) {
  mockFetch((url) => {
    const answer = extra?.(url);
    if (answer) return answer;
    if (url === "/api/auth/me")
      return jsonResponse(200, { user: { id: 1, username: "admin", isAdmin: true, ...user }, csrfToken: "t" });
    if (url === "/api/health") return jsonResponse(200, { status: "ok", version: "1.2.3" });
    if (url === "/api/hosts") return jsonResponse(200, [host]);
    if (url.startsWith("/api/hosts/local/")) return jsonResponse(200, []);
    return jsonResponse(404, { error: "not found" });
  });
  return renderWithProviders(
    <AuthProvider>
      <App />
    </AuthProvider>,
    route,
  );
}

describe("App routes", () => {
  // Each lazily loaded route renders its own page once its chunk arrives.
  const cases: [string, RegExp][] = [
    ["/settings", /^Settings$/],
    ["/settings/server", /^Server$/],
    ["/settings/users", /^Users and teams$/],
    ["/settings/users/7", /^User$/],
    ["/settings/teams/3", /^Team$/],
    ["/settings/account/password", /^Change password$/],
    ["/settings/account/two-factor", /^Two-factor authentication$/],
    ["/settings/about", /^About BoxShip$/],
    ["/hosts/local/settings", /^Host settings$/],
    ["/hosts/local/containers", /^Containers$/],
    ["/hosts/local/images", /^Images$/],
    ["/hosts/local/images/build", /^Build an image$/],
    ["/hosts/local/networks", /^Networks$/],
    ["/hosts/local/volumes", /^Volumes$/],
  ];
  it.each(cases)("%s renders its page", async (route, heading) => {
    renderApp(route);
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Loading page")).not.toBeInTheDocument());
  });

  // Milestone 4 routes, one block per area so each edits only its own block
  // (cases and API mock) when its pages replace the placeholders.

  // Area B2: stacks.
  const stackMock: ExtraMock = (url) => {
    const stack = {
      name: "web", status: "running", serviceCount: 1, containerCount: 0, runningCount: 0, changed: false,
      sourceKind: "editor", sourceRef: "", updatedAt: "2026-12-01T00:00:00Z", deployedAt: null, lastError: "",
      hostId: "local", compose: "services: {}\n", env: "", createdAt: "2026-12-01T00:00:00Z", createdBy: "admin",
      updatedBy: "admin", services: [],
    };
    const external = {
      project: "legacy", status: "running", containerCount: 0, runningCount: 0, services: [], workingDir: "/srv/legacy",
      protected: false, configFiles: [], envFile: "", containers: [],
    };
    if (url === "/api/hosts/local/stacks")
      return jsonResponse(200, { runner: { enabled: true, dir: "/opt/boxship/stacks" }, stacks: [], external: [] });
    if (url === "/api/hosts/local/stacks/validate") return jsonResponse(200, { errors: [], warnings: [], services: [], images: [] });
    if (url === "/api/hosts/local/stacks/web") return jsonResponse(200, stack);
    if (url === "/api/hosts/local/external-stacks/legacy") return jsonResponse(200, external);
    if (url === "/api/hosts/local/external-stacks/legacy/adopt-preview")
      return jsonResponse(200, { compose: "services: {}\n", env: "", source: "host", warnings: [], unreadable: [] });
    return undefined;
  };
  const stackCases: [string, RegExp][] = [
    ["/hosts/local/stacks", /^Stacks$/],
    ["/hosts/local/stacks/_new", /^New stack$/],
    ["/hosts/local/stacks/web", /^web$/],
    ["/hosts/local/stacks/external/legacy", /^legacy$/],
    ["/hosts/local/stacks/external/legacy/adopt", /^Adopt legacy$/],
  ];
  it.each(stackCases)("%s renders its page (stacks)", async (route, heading) => {
    renderApp(route, {}, stackMock);
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Loading page")).not.toBeInTheDocument());
  });

  // Area B3: registries.
  const registryMock: ExtraMock = (url) =>
    url === "/api/registries"
      ? jsonResponse(200, [
          {
            id: 4, name: "Work", kind: "v2", address: "registry.example.com", username: "ci", shared: true,
            hasPassword: true, createdAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z",
          },
        ])
      : undefined;
  const registryCases: [string, RegExp][] = [
    ["/settings/registries", /^Registries$/],
    ["/settings/registries/new", /^Add registry$/],
    ["/settings/registries/4", /^Registry$/],
  ];
  it.each(registryCases)("%s renders its page (registries)", async (route, heading) => {
    renderApp(route, {}, registryMock);
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Loading page")).not.toBeInTheDocument());
  });

  // Area B4: app templates.
  const templateMock: ExtraMock = (url) =>
    url === "/api/templates"
      ? jsonResponse(200, { source: { url: "", fetchedAt: null, error: "" }, skipped: 0, templates: [] })
      : undefined;
  const templateCases: [string, RegExp][] = [
    ["/hosts/local/templates", /^App templates$/],
    ["/hosts/local/templates/abc123", /^App template$/],
  ];
  it.each(templateCases)("%s renders its page (templates)", async (route, heading) => {
    renderApp(route, {}, templateMock);
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Loading page")).not.toBeInTheDocument());
  });

  // Milestone 5 routes, one block per area (as above).

  // Area B2: metrics.
  const metricsMock: ExtraMock = (url) => {
    if (url === "/api/metrics/summary") return jsonResponse(200, { enabled: true, interval: 60, hosts: [] });
    if (url.startsWith("/api/hosts/local/metrics?"))
      return jsonResponse(200, { host: { range: "6h", step: 60, points: [] }, disk: [], source: "", notes: [] });
    return undefined;
  };
  const metricsCases: [string, RegExp][] = [["/hosts/local/metrics", /^Metrics$/]];
  it.each(metricsCases)("%s renders its page (metrics)", async (route, heading) => {
    // The live socket is never opened for real in tests.
    vi.stubGlobal(
      "WebSocket",
      class {
        close() {}
      },
    );
    renderApp(route, {}, metricsMock);
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Loading page")).not.toBeInTheDocument());
  });

  // Area B4: branding.
  const brandingMock: ExtraMock = (url) =>
    url === "/api/branding"
      ? jsonResponse(200, { appName: "BoxShip", loginBanner: "", accentColor: "", logo: null, favicon: null })
      : undefined;
  const brandingCases: [string, RegExp][] = [["/settings/branding", /^Branding$/]];
  it.each(brandingCases)("%s renders its page (branding)", async (route, heading) => {
    renderApp(route, {}, brandingMock);
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Loading page")).not.toBeInTheDocument());
  });

  // Milestone 6 routes. Area B4: image updates and BoxShip updates (it
  // adds its API answers to updatesMock when the pages replace the
  // placeholders; the headings stay).
  const updatesMock: ExtraMock = (url) => {
    if (url === "/api/hosts/local/updates")
      return jsonResponse(200, {
        summary: { hostId: "local", available: 0, stacks: 0, notCheckable: 0, errors: 0, running: false },
        targets: [],
      });
    if (url.startsWith("/api/hosts/local/updates/jobs")) return jsonResponse(200, []);
    if (url === "/api/system/update") return jsonResponse(200, { supported: true, current: { version: "1.2.3" }, agents: [] });
    if (url === "/api/updates/summary")
      return jsonResponse(200, { enabled: true, intervalHours: 6, total: 0, hosts: [], boxShip: { current: "1.2.3" } });
    return undefined;
  };
  const updatesCases: [string, RegExp][] = [
    ["/hosts/local/updates", /^Updates$/],
    ["/settings/updates", /^BoxShip updates$/],
  ];
  it.each(updatesCases)("%s renders its page (updates)", async (route, heading) => {
    renderApp(route, {}, updatesMock);
    expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByLabelText("Loading page")).not.toBeInTheDocument());
  });

  it("shows the hosts list without a lazy chunk", async () => {
    renderApp("/");
    expect(await screen.findByRole("heading", { name: "Hosts" })).toBeInTheDocument();
  });

  it("redirects an unknown route to the hosts list", async () => {
    renderApp("/no/such/page");
    expect(await screen.findByRole("heading", { name: "Hosts" })).toBeInTheDocument();
  });

  it("sends a user who must change the password to the password page", async () => {
    renderApp("/hosts/local/containers", { mustChangePassword: true, isAdmin: false });
    expect(await screen.findByRole("heading", { name: /^Change password$/ })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /^Containers$/ })).not.toBeInTheDocument();
  });
});
