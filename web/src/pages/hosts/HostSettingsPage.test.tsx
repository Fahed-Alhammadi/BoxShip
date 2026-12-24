import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, Route, Routes } from "react-router";
import type { Host } from "../../api/types";
import { AuthContext, type AuthContextValue } from "../../auth/context";
import { ToastArea } from "../../components/ToastArea";
import { HostSettingsPage } from "./HostSettingsPage";
import { jsonResponse, mockFetch, refetchAll, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const nas: Host = {
  id: "aaaaaaaaaaaa",
  name: "nas",
  kind: "agent",
  status: "online",
  error: "",
  engine: { version: "29.0", os: "linux", arch: "amd64" },
  agent: {
    version: "0.3.0",
    hostname: "nas-1",
    fingerprint: "SHA256:abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
    firstAddr: "198.51.100.7",
    remoteAddr: "198.51.100.8",
    connectedAt: "2026-11-30T10:00:00Z",
  },
};
const local: Host = { id: "local", name: "server", kind: "local", status: "online", error: "", engine: nas.engine };

const access = {
  users: [{ id: 2, username: "bob" }],
  teams: [{ id: 1, name: "ops", members: [{ id: 3, username: "amy" }] }],
};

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

/** Answers a request the test cares about, or undefined for the defaults. */
type Extra = (url: string, init: RequestInit) => Response | undefined;

function renderAt(hostId: string, extra?: Extra, isAdmin = true) {
  const fetch = mockFetch((url, init) => {
    const r = extra?.(url, init);
    if (r) return r;
    if (url === "/api/hosts") return jsonResponse(200, [local, nas]);
    if (url.endsWith("/access")) return jsonResponse(200, access);
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    <AuthContext.Provider value={auth(isAdmin)}>
      <ToastArea />
      <Link to="/hosts/local/settings">Other host</Link>
      <Routes>
        <Route path="/" element={<p>hosts list</p>} />
        <Route path="/hosts/:hostId/settings" element={<HostSettingsPage />} />
      </Routes>
    </AuthContext.Provider>,
    `/hosts/${hostId}/settings`,
  );
  return fetch;
}

describe("HostSettingsPage", () => {
  it("shows the agent's details and who has access", async () => {
    renderAt("aaaaaaaaaaaa");
    expect(await screen.findByText("SHA256:abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG")).toBeInTheDocument();
    expect(screen.getByText("nas-1")).toBeInTheDocument();
    expect(screen.getByText("198.51.100.7")).toBeInTheDocument();
    expect(screen.getByText("198.51.100.8")).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "bob" })).toHaveAttribute("href", "/settings/users/2");
    expect(screen.getByRole("link", { name: "ops" })).toHaveAttribute("href", "/settings/teams/1");
    expect(screen.getByText(/amy/)).toBeInTheDocument();
  });

  it("saves the address published ports are opened at", async () => {
    let now = nas;
    const fetch = renderAt("aaaaaaaaaaaa", (url, init) => {
      if (url === "/api/hosts") return jsonResponse(200, [local, now]);
      if (init.method !== "PUT" || !url.endsWith("/address")) return undefined;
      now = { ...nas, address: "nas.example.com" };
      return jsonResponse(200, now);
    });
    const input = await screen.findByRole("textbox", { name: "IP address or domain name" });
    expect(screen.getByText(/ports on this host are not links/)).toBeInTheDocument();
    await userEvent.type(input, "NAS.example.com");
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    const call = fetch.mock.calls.find(([, i]) => i?.method === "PUT");
    expect(String(call?.[0])).toBe("/api/hosts/aaaaaaaaaaaa/address");
    expect(JSON.parse(String(call?.[1]?.body))).toEqual({ address: "NAS.example.com" });
    expect(await screen.findByText("Address saved.")).toBeInTheDocument();
    expect(input).toHaveValue("nas.example.com");
  });

  it("shows the server's reason when the address is refused", async () => {
    renderAt("local", (url, init) =>
      init.method === "PUT" && url.endsWith("/address")
        ? jsonResponse(400, { error: "use an IP address or a domain name, without http://, a port or a path", field: "address" })
        : undefined,
    );
    await userEvent.type(await screen.findByRole("textbox", { name: "IP address or domain name" }), "http://x");
    expect(screen.getByText(/the address you opened BoxShip with is used/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/without http:\/\//);
  });

  it("renames the host", async () => {
    const fetch = renderAt("aaaaaaaaaaaa", (_url, init) =>
      init.method === "PATCH" ? jsonResponse(200, { ...nas, name: "storage" }) : undefined,
    );
    const input = await screen.findByRole("textbox", { name: "Name" });
    await userEvent.clear(input);
    await userEvent.type(input, "storage");
    await userEvent.click(screen.getByRole("button", { name: "Rename" }));
    const call = fetch.mock.calls.find(([, i]) => i?.method === "PATCH");
    expect(call?.[0]).toBe("/api/hosts/aaaaaaaaaaaa");
    expect(JSON.parse(String(call?.[1]?.body))).toEqual({ name: "storage" });
    expect(await screen.findByText("Host renamed.")).toBeInTheDocument();
  });

  it("re-pairs after a confirmation and shows the new snippet", async () => {
    const token = "bsj_" + "C".repeat(43);
    const fetch = renderAt("aaaaaaaaaaaa", (url, init) =>
      url.endsWith("/token") && init.method === "POST"
        ? jsonResponse(200, { joinToken: token, expiresAt: "2026-12-01T12:00:00Z", image: "ghcr.io/fahed-alhammadi/boxship:latest" })
        : undefined,
    );
    await userEvent.click(await screen.findByRole("button", { name: "Re-pair" }));
    const confirm = screen.getByRole("dialog", { name: "Re-pair nas?" });
    expect(confirm).toHaveTextContent("disconnected until its .env has the new token");
    await userEvent.click(within(confirm).getByRole("button", { name: "Re-pair" }));
    const dialog = await screen.findByRole("dialog", { name: "Pair nas again" });
    expect(within(dialog).getByLabelText(".env").textContent).toContain(`BOXSHIP_JOIN_TOKEN=${token}`);
    expect(fetch.mock.calls.some(([u, i]) => u === "/api/hosts/aaaaaaaaaaaa/token" && i?.method === "POST")).toBe(true);
  });

  it("removes the host only after its name is typed", async () => {
    const fetch = renderAt("aaaaaaaaaaaa", (_url, init) => (init.method === "DELETE" ? new Response(null, { status: 204 }) : undefined));
    await userEvent.click(await screen.findByRole("button", { name: "Remove host" }));
    const dialog = screen.getByRole("dialog", { name: "Remove nas?" });
    expect(dialog).toHaveTextContent("stop the agent container");
    const submit = within(dialog).getByRole("button", { name: "Remove host" });
    expect(submit).toBeDisabled();
    await userEvent.type(within(dialog).getByRole("textbox"), "nas");
    await userEvent.click(submit);
    expect(await screen.findByText("hosts list")).toBeInTheDocument();
    expect(fetch.mock.calls.some(([u, i]) => u === "/api/hosts/aaaaaaaaaaaa" && i?.method === "DELETE")).toBe(true);
  });

  it("offers only rename and access for the local host, with a warning", async () => {
    renderAt("local");
    expect(await screen.findByRole("textbox", { name: "Name" })).toHaveValue("server");
    expect(screen.queryByRole("button", { name: "Re-pair" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove host" })).not.toBeInTheDocument();
    expect(screen.getByRole("note")).toHaveTextContent("take over BoxShip");
  });

  it("is for admins only", async () => {
    renderAt("aaaaaaaaaaaa", undefined, false);
    expect(await screen.findByText("Only admins can change host settings.")).toBeInTheDocument();
  });

  it("keeps the typed name and shows a rename by someone else", async () => {
    let now = nas;
    renderAt("aaaaaaaaaaaa", (url) => (url === "/api/hosts" ? jsonResponse(200, [local, now]) : undefined));
    const input = await screen.findByRole("textbox", { name: "Name" });
    now = { ...nas, name: "attic" };
    await refetchAll();
    expect(input).toHaveValue("attic"); // untouched: follows the server
    await userEvent.type(input, "-1");
    now = { ...nas, name: "cellar" };
    await refetchAll();
    expect(input).toHaveValue("attic-1");
    expect(screen.getByRole("alert")).toHaveTextContent("The name is now cellar");
    await userEvent.click(screen.getByRole("button", { name: "Use the new values" }));
    expect(input).toHaveValue("cellar");
  });

  it("does not close the new join token by a click outside or Escape", async () => {
    renderAt("aaaaaaaaaaaa", (url) =>
      url.endsWith("/token")
        ? jsonResponse(200, { joinToken: "bsj_new", expiresAt: "2026-12-01T00:00:00Z", image: "ghcr.io/x/boxship:1" })
        : undefined,
    );
    await userEvent.click(await screen.findByRole("button", { name: "Re-pair" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Re-pair" }));
    const dialog = await screen.findByRole("dialog", { name: "Pair nas again" });
    fireEvent.mouseDown(dialog.parentElement!);
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "Pair nas again" })).toBeInTheDocument();
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
    await userEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

it("asks before an unsaved address is left behind, and does not carry it to another host", async () => {
  renderAt("aaaaaaaaaaaa");
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("IP address or domain name"), "10.0.0.9");
  await user.click(screen.getByRole("link", { name: "Other host" }));
  const dialog = screen.getByRole("dialog", { name: "Leave without saving?" });
  expect(dialog).toHaveTextContent("the host settings");
  await user.click(within(dialog).getByRole("button", { name: "Leave" }));
  expect(await screen.findByDisplayValue("server")).toBeInTheDocument();
  expect(screen.getByLabelText("IP address or domain name")).toHaveValue("");
});
