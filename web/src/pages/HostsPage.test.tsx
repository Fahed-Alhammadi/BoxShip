import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { Host, HostStatus } from "../api/types";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { HostsPage, summariesByHost } from "./HostsPage";
import { hostSummary } from "../components/metrics/fixtures";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const engine = { version: "29.0", os: "linux", arch: "arm64" };

function host(id: string, name: string, status: HostStatus, extra: Partial<Host> = {}): Host {
  return { id, name, kind: id === "local" ? "local" : "agent", status, error: "", engine, ...extra };
}

const all: Host[] = [
  host("local", "server", "online", { sameEngineAs: ["eeeeeeeeeeee"] }),
  host("aaaaaaaaaaaa", "nas", "offline", { agent: { lastSeenAt: new Date(Date.now() - 5 * 60_000).toISOString() } }),
  host("bbbbbbbbbbbb", "backup", "pending", { error: "waiting for the agent to connect" }),
  host("cccccccccccc", "old", "refused", { error: "agent 1.0.0 / server 0.3.0: update the agent" }),
  host("dddddddddddd", "lab", "unreachable", { error: "Docker engine unreachable on this host: EOF" }),
  host("eeeeeeeeeeee", "same", "online", { agent: { hostname: "srv1", version: "0.3.1", warning: "agent 0.3.1 is newer than the server 0.3.0" } }),
];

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

const summary = {
  enabled: true,
  interval: 60,
  hosts: [
    hostSummary("local", { running: 4, stopped: 2, gpus: 2 }),
    hostSummary("aaaaaaaaaaaa", { running: 1, stopped: 0 }),
    // Not in the caller's host list: ignored.
    hostSummary("zzzzzzzzzzzz", { running: 50, stopped: 50 }),
  ],
};

function hostsAndSummary(s: unknown = summary): Parameters<typeof mockFetch>[0] {
  return (url) => {
    if (url === "/api/metrics/summary") return jsonResponse(200, s);
    if (url.includes("/containers")) return jsonResponse(502, { error: "not here" });
    return jsonResponse(200, all);
  };
}

function renderPage(isAdmin: boolean, handler: Parameters<typeof mockFetch>[0] = hostsAndSummary()) {
  const fetch = mockFetch(handler);
  renderWithProviders(
    <AuthContext.Provider value={auth(isAdmin)}>
      <HostsPage />
    </AuthContext.Provider>,
  );
  return fetch;
}

function card(name: string): HTMLElement {
  return screen.getByRole("link", { name }).closest("li") as HTMLElement;
}

describe("HostsPage", () => {
  it("shows every status with its explanation", async () => {
    renderPage(false);
    expect(await screen.findByText("nas")).toBeInTheDocument();
    expect(within(card("server")).getByText("Online")).toBeInTheDocument();
    expect(within(card("server")).getByText("Same Docker engine as same")).toBeInTheDocument();
    expect(within(card("nas")).getByText("Offline")).toBeInTheDocument();
    expect(within(card("nas")).getByText(/Last seen 5 min ago/)).toBeInTheDocument();
    expect(within(card("backup")).getByText("Pending")).toBeInTheDocument();
    expect(within(card("backup")).getByText("Waiting for the agent to connect.")).toBeInTheDocument();
    expect(within(card("old")).getByText("Refused")).toBeInTheDocument();
    expect(within(card("old")).getByText(/update the agent/)).toBeInTheDocument();
    expect(within(card("lab")).getByText("Unreachable")).toBeInTheDocument();
    expect(within(card("same")).getByText("Agent on srv1, 0.3.1")).toBeInTheDocument();
    expect(within(card("same")).getByText(/newer than the server/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "nas" })).toHaveAttribute("href", "/hosts/aaaaaaaaaaaa");
    // Only an administrator can set up the agent of a host that never connected.
    expect(screen.queryByRole("link", { name: "Set up the agent" })).not.toBeInTheDocument();
  });

  it("shows meters, counts and badges per listed host, and totals", async () => {
    renderPage(false);
    await vi.waitFor(() => expect(screen.getByTestId("hosts-totals")).toHaveTextContent(/Containers running5 \/ {1,2}of 72 stopped/));
    expect(screen.getByTestId("hosts-totals")).toHaveTextContent(/Hosts online2 \/ {1,2}of 6/);
    expect(within(card("server")).getByRole("meter", { name: "CPU" })).toHaveAttribute("aria-valuenow", "42");
    expect(within(card("server")).getByText("4 running, 2 stopped")).toBeInTheDocument();
    expect(within(card("server")).getByText("GPU ×2")).toBeInTheDocument();
    // Offline host: last values, greyed.
    expect(within(card("nas")).getByText(/Last values from/)).toBeInTheDocument();
    // No summary row: no metrics strip.
    expect(within(card("backup")).queryByRole("meter")).not.toBeInTheDocument();
    expect(screen.getAllByTestId("host-summary")).toHaveLength(2);
  });

  it("counts the containers from the lists it shows, not from the last sample", async () => {
    const row = (id: string, state: string) => ({ id, name: id, image: "x", state, status: "", created: "", composeProject: "", ports: null, labels: null });
    const base = hostsAndSummary();
    renderPage(false, (url, init) =>
      url.startsWith("/api/hosts/local/containers") ? jsonResponse(200, [row("a", "running"), row("b", "exited"), row("c", "exited")]) : base(url, init),
    );
    // The offline host keeps its last sample: 1 of 1.
    await vi.waitFor(() => expect(screen.getByTestId("hosts-totals")).toHaveTextContent(/Containers running2 \/ {1,2}of 4/));
    expect(within(card("server")).getByText("1 running, 2 stopped")).toBeInTheDocument();
  });

  it("shows History is off with the settings link to admins only", async () => {
    renderPage(true, hostsAndSummary({ ...summary, enabled: false }));
    expect(await screen.findByRole("link", { name: /Turn it on/ })).toHaveAttribute("href", "/settings/server");
  });

  it("tells users that an admin can turn history on", async () => {
    renderPage(false, hostsAndSummary({ ...summary, enabled: false }));
    expect(await screen.findByText(/an admin can turn history on/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Turn it on/ })).not.toBeInTheDocument();
  });

  it("still lists hosts when the summary fails or is malformed", async () => {
    renderPage(false, (url) => (url === "/api/metrics/summary" ? jsonResponse(500, { error: "boom" }) : jsonResponse(200, all)));
    expect(await screen.findByText("nas")).toBeInTheDocument();
    expect(screen.queryByTestId("host-summary")).not.toBeInTheDocument();
    expect(summariesByHost({ enabled: true, interval: 60, hosts: null }, all).size).toBe(0);
    expect(summariesByHost(undefined, all).size).toBe(0);
  });

  it("offers Add host to admins only", async () => {
    renderPage(false);
    expect(await screen.findByText("nas")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add host" })).not.toBeInTheDocument();
  });

  it("adds a host, shows the snippet and waits for the agent", async () => {
    const token = "bsj_" + "B".repeat(43);
    let status: HostStatus = "pending";
    const added = host("ffffffffffff", "fresh", "pending");
    const fetch = renderPage(true, (url, init) => {
      if (url === "/api/hosts" && init.method === "POST") {
        expect(JSON.parse(String(init.body))).toEqual({ name: "fresh" });
        return jsonResponse(201, { host: added, joinToken: token, expiresAt: "2026-12-01T12:00:00Z", image: "ghcr.io/fahed-alhammadi/boxship:latest" });
      }
      if (url === "/api/hosts") return jsonResponse(200, [...all, { ...added, status }]);
      if (url === "/api/metrics/summary") return jsonResponse(200, summary);
      return jsonResponse(404, { error: "not found" });
    });
    await userEvent.click(await screen.findByRole("button", { name: "Add host" }));
    const dialog = screen.getByRole("dialog", { name: "Add host" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Add host" }));
    expect(within(dialog).getByRole("alert")).toHaveTextContent("Enter a name.");
    await userEvent.type(within(dialog).getByRole("textbox", { name: "Name" }), "fresh");
    await userEvent.click(within(dialog).getByRole("button", { name: "Add host" }));

    const snippet = await screen.findByRole("dialog", { name: "Add fresh" });
    expect(within(snippet).getByLabelText(".env").textContent).toContain(`BOXSHIP_JOIN_TOKEN=${token}`);
    // The token is shown only once: a click beside the dialog or Escape must not lose it.
    fireEvent.mouseDown(snippet.parentElement!);
    await userEvent.keyboard("{Escape}");
    expect(snippet).toBeInTheDocument();
    expect(within(snippet).getByText("Waiting for the agent…")).toBeInTheDocument();

    status = "online";
    // The dialog polls the host list until the agent is connected.
    expect(await within(snippet).findByText("Connected.", {}, { timeout: 5000 })).toBeInTheDocument();
    expect(within(snippet).getByRole("link", { name: "Open fresh" })).toHaveAttribute("href", "/hosts/ffffffffffff");
    expect(fetch.mock.calls.filter(([u, i]) => u === "/api/hosts" && (i?.method ?? "GET") === "GET").length).toBeGreaterThan(1);
  }, 10_000);

  it("explains a name that is taken", async () => {
    renderPage(true, (url, init) => {
      if (url === "/api/hosts" && init.method === "POST") return jsonResponse(409, { error: "a host with this name already exists" });
      if (url === "/api/metrics/summary") return jsonResponse(200, summary);
      return jsonResponse(200, all);
    });
    await userEvent.click(await screen.findByRole("button", { name: "Add host" }));
    const dialog = screen.getByRole("dialog", { name: "Add host" });
    await userEvent.type(within(dialog).getByRole("textbox", { name: "Name" }), "nas");
    await userEvent.click(within(dialog).getByRole("button", { name: "Add host" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent('A host named "nas" already exists.');
  });
});
