import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { registryFor, registryOf } from "../../api/registries";
import type { Host, Registry } from "../../api/types";
import { AuthProvider } from "../../auth/AuthProvider";
import { ToastArea } from "../../components/ToastArea";
import { jsonResponse, mockFetch, refetchAll, renderWithProviders, sentOf } from "../../test-utils";
import { RegistriesPage } from "./RegistriesPage";
import { RegistryDetailPage } from "./RegistryDetailPage";

afterEach(() => vi.unstubAllGlobals());

const engine = {
  version: "27.0",
  apiVersion: "1.47",
  os: "linux",
  arch: "amd64",
};
const hosts = [
  {
    id: "local",
    name: "local",
    kind: "local",
    status: "online",
    error: "",
    engine,
  },
  {
    id: "aaaaaaaaaaaa",
    name: "nas",
    kind: "agent",
    status: "online",
    error: "",
    engine,
  },
  {
    id: "bbbbbbbbbbbb",
    name: "old",
    kind: "agent",
    status: "offline",
    error: "agent offline",
    engine,
  },
] as Host[];

function testRegistry(
  over: Partial<Registry> & { id: number; name: string },
): Registry {
  return {
    kind: "v2",
    address: "registry.example.com:5000",
    username: "ci",
    shared: false,
    hasPassword: true,
    createdAt: "2026-11-01T00:00:00Z",
    updatedAt: "2026-11-01T00:00:00Z",
    ...over,
  };
}

const hub = testRegistry({
  id: 1,
  name: "Docker Hub",
  kind: "dockerhub",
  address: "docker.io",
  username: "me",
});
const gh = testRegistry({
  id: 2,
  name: "GitHub",
  kind: "ghcr",
  address: "ghcr.io",
  username: "octo",
  shared: true,
});
const work = testRegistry({
  id: 3,
  name: "Work",
  address: "registry.example.com:5000",
  username: "ci",
});

type Extra = (url: string, init: RequestInit) => Response | undefined;

function renderRegistries(
  route: string,
  opts: { admin?: boolean; list?: Registry[]; extra?: Extra; hosts?: Host[] } = {},
) {
  const admin = opts.admin ?? true;
  const fetchFn = mockFetch((url, init) => {
    const answer = opts.extra?.(url, init);
    if (answer) return answer;
    if (url === "/api/auth/me")
      return jsonResponse(200, {
        user: { id: 1, username: admin ? "admin" : "bob", isAdmin: admin },
        csrfToken: "t",
      });
    if (url === "/api/registries" && (init.method ?? "GET") === "GET")
      return jsonResponse(200, opts.list ?? (admin ? [hub, gh, work] : [gh]));
    if (url === "/api/hosts") return jsonResponse(200, opts.hosts ?? hosts);
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    <AuthProvider>
      <ToastArea />
      <Routes>
        <Route path="/settings/registries" element={<RegistriesPage />} />
        <Route
          path="/settings/registries/new"
          element={<RegistryDetailPage />}
        />
        <Route
          path="/settings/registries/:registryId"
          element={<RegistryDetailPage />}
        />
      </Routes>
    </AuthProvider>,
    route,
  );
  return fetchFn;
}

/** The non-GET calls made, with parsed bodies. */
function writes(fetchFn: ReturnType<typeof mockFetch>) {
  return fetchFn.mock.calls
    .map(([u, i]) => [String(u), i as RequestInit] as const)
    .filter(([, i]) => i?.method && i.method !== "GET")
    .map(([u, i]) => ({
      url: u,
      method: i.method,
      body: i.body ? (i.method === "PATCH" ? sentOf(i.body) : JSON.parse(String(i.body))) : undefined,
    }));
}

describe("registry matching", () => {
  it("normalises image references like the server", () => {
    expect(registryOf("nginx")).toBe("docker.io");
    expect(registryOf("library/nginx:1")).toBe("docker.io");
    expect(registryOf("index.docker.io/me/app")).toBe("docker.io");
    expect(registryOf("ghcr.io/octo/app:1")).toBe("ghcr.io");
    expect(registryOf("Registry.Example.com:5000/x")).toBe(
      "registry.example.com:5000",
    );
    expect(registryOf("localhost/app")).toBe("localhost");
    expect(registryOf("  ")).toBeNull();
    expect(registryFor("ghcr.io/octo/app", [hub, gh])).toBe(gh);
    expect(registryFor("quay.io/a/b", [hub, gh])).toBeUndefined();
    expect(registryFor("nginx", undefined)).toBeUndefined();
  });
});

describe("RegistriesPage", () => {
  it("admins see every registry with kind, address, user and Shared, and can add one", async () => {
    renderRegistries("/settings/registries");
    // A table now: one row per registry (after the header row), its name links to the registry.
    const list = await screen.findByRole("table", { name: "Registries" });
    const rows = within(list).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);
    expect(rows[0]).toHaveTextContent("Docker Hub");
    expect(within(rows[0]).getByRole("cell", { name: "docker.io" })).toBeInTheDocument();
    expect(within(rows[0]).getByRole("cell", { name: "me" })).toBeInTheDocument();
    expect(within(rows[2]).getByRole("cell", { name: "Other registry (v2)" })).toBeInTheDocument();
    expect(within(rows[1]).getByRole("cell", { name: "Shared" })).toBeInTheDocument();
    expect(within(rows[0]).getByRole("cell", { name: "Not shared" })).toBeInTheDocument();
    for (const row of rows) expect(within(row).getAllByRole("link").length).toBeGreaterThan(0);
    expect(within(rows[2]).getByRole("link", { name: "Edit Work" })).toHaveAttribute("href", "/settings/registries/3");
    expect(screen.getByRole("link", { name: "Add registry" })).toHaveAttribute(
      "href",
      "/settings/registries/new",
    );
  });

  it("users see the shared registries read-only", async () => {
    renderRegistries("/settings/registries", { admin: false });
    const list = await screen.findByRole("table", { name: "Registries" });
    expect(within(list).getByText("GitHub")).toBeInTheDocument();
    expect(within(list).queryAllByRole("link")).toHaveLength(0);
    expect(
      screen.queryByRole("link", { name: "Add registry" }),
    ).not.toBeInTheDocument();
    expect(screen.getByText(/Ask an administrator/)).toBeInTheDocument();
  });

  it("says when there is nothing yet", async () => {
    renderRegistries("/settings/registries", { list: [] });
    expect(await screen.findByText(/No registries yet/)).toBeInTheDocument();
  });
});

describe("RegistryDetailPage", () => {
  it("adds a registry: the kind fills the address, the form is sent once", async () => {
    const fetchFn = renderRegistries("/settings/registries/new", {
      extra: (url, init) =>
        url === "/api/registries" && init.method === "POST"
          ? jsonResponse(201, { ...work, id: 9 })
          : undefined,
    });
    const user = userEvent.setup();
    expect(
      await screen.findByRole("heading", { name: "Add registry" }),
    ).toBeInTheDocument();
    expect(screen.getByText("docker.io")).toBeInTheDocument();
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Kind" }),
      "ghcr",
    );
    expect(screen.getByText("ghcr.io")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(
      "GitHub Container Registry",
    );
    await user.selectOptions(
      screen.getByRole("combobox", { name: "Kind" }),
      "v2",
    );
    const add = screen.getByRole("button", { name: "Add registry" });
    expect(add).toBeDisabled();
    await user.type(
      screen.getByRole("textbox", { name: "Address" }),
      "https://registry.example.com:5000/",
    );
    await user.type(screen.getByRole("textbox", { name: "Name" }), "Work");
    await user.type(screen.getByRole("textbox", { name: "Username" }), "ci");
    await user.type(screen.getByLabelText("Password"), "pw-123");
    await user.click(screen.getByRole("switch", { name: "Shared" }));
    expect(
      screen.getByText(/All users can pull with this login/),
    ).toBeInTheDocument();
    await user.click(add);

    await waitFor(() => expect(writes(fetchFn)).toHaveLength(1));
    expect(writes(fetchFn)[0]).toEqual({
      url: "/api/registries",
      method: "POST",
      body: {
        name: "Work",
        kind: "v2",
        address: "https://registry.example.com:5000/",
        username: "ci",
        password: "pw-123",
        shared: true,
      },
    });
  });

  it("shows the server's field error", async () => {
    renderRegistries("/settings/registries/new", {
      extra: (url, init) =>
        url === "/api/registries" && init.method === "POST"
          ? jsonResponse(409, {
              error:
                "a login for docker.io is already saved (one per registry)",
              field: "address",
            })
          : undefined,
    });
    const user = userEvent.setup();
    await user.type(
      await screen.findByRole("textbox", { name: "Username" }),
      "me",
    );
    await user.type(screen.getByLabelText("Password"), "pw");
    await user.click(screen.getByRole("button", { name: "Add registry" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("already saved");
  });

  it("edits: an empty password keeps it; only changed fields are sent", async () => {
    const fetchFn = renderRegistries("/settings/registries/3", {
      extra: (url, init) =>
        url === "/api/registries/3" && init.method === "PATCH"
          ? jsonResponse(200, work)
          : undefined,
    });
    const user = userEvent.setup();
    const name = await screen.findByRole("textbox", { name: "Name" });
    expect(
      screen.getByRole("heading", { name: "Work" }),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Password")).toHaveValue("");
    expect(
      screen.getByText("Leave empty to keep the saved password."),
    ).toBeInTheDocument();
    await user.clear(name);
    await user.type(name, "Work 2");
    await user.click(screen.getByRole("switch", { name: "Shared" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Registry saved.");
    expect(writes(fetchFn)).toEqual([
      {
        url: "/api/registries/3",
        method: "PATCH",
        body: { name: "Work 2", shared: true },
      },
    ]);
  });

  it("asks for the password again when the user name or address changes", async () => {
    const fetchFn = renderRegistries("/settings/registries/3", {
      extra: (url, init) =>
        url === "/api/registries/3" && init.method === "PATCH"
          ? jsonResponse(200, work)
          : undefined,
    });
    const user = userEvent.setup();
    const username = await screen.findByRole("textbox", { name: "Username" });
    // The same address written differently is not a change.
    const address = screen.getByRole("textbox", { name: "Address" });
    await user.clear(address);
    await user.type(address, "https://REGISTRY.example.com:5000/");
    expect(
      screen.queryByText(/Enter the password again/),
    ).not.toBeInTheDocument();
    await user.clear(username);
    await user.type(username, "bot");
    expect(screen.getByText(/Enter the password again/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.type(screen.getByLabelText("Password"), "new-pass");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Registry saved.");
    expect(writes(fetchFn)[0].body).toEqual({
      username: "bot",
      password: "new-pass",
    });
  });

  it("tests on the local host by default, else only on a host picked", async () => {
    const fetchFn = renderRegistries("/settings/registries/3", {
      hosts: [{ ...hosts[0], status: "offline" }, hosts[1]] as Host[],
      extra: (url, init) =>
        url === "/api/registries/test" && init.method === "POST"
          ? jsonResponse(200, { ok: true, message: "Login Succeeded" })
          : undefined,
    });
    const user = userEvent.setup();
    const host = await screen.findByRole("combobox", { name: "Host" });
    expect(host).toHaveValue("");
    expect(screen.getByRole("option", { name: "Choose a host" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Test" })).toBeDisabled();
    await user.selectOptions(host, "aaaaaaaaaaaa");
    await user.click(screen.getByRole("button", { name: "Test" }));
    await screen.findByText(/Signed in/);
    expect(writes(fetchFn)[0].body).toEqual({ hostId: "aaaaaaaaaaaa", id: 3 });
  });

  it("tests the saved login on an online host, or the typed one", async () => {
    let answer = { ok: true, message: "Login Succeeded" };
    const fetchFn = renderRegistries("/settings/registries/3", {
      extra: (url, init) =>
        url === "/api/registries/test" && init.method === "POST"
          ? jsonResponse(200, answer)
          : undefined,
    });
    const user = userEvent.setup();
    const host = await screen.findByRole("combobox", { name: "Host" });
    expect(host).toHaveValue("local");
    expect(
      within(host)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["local", "nas"]);
    await user.selectOptions(host, "aaaaaaaaaaaa");
    await user.click(screen.getByRole("button", { name: "Test" }));
    expect(
      await screen.findByText(/Signed in: Login Succeeded/),
    ).toBeInTheDocument();
    expect(writes(fetchFn)[0]).toEqual({
      url: "/api/registries/test",
      method: "POST",
      body: { hostId: "aaaaaaaaaaaa", id: 3 },
    });

    answer = {
      ok: false,
      message: "unauthorized: incorrect username or password",
    };
    await user.type(screen.getByLabelText("Password"), "typed");
    await user.click(screen.getByRole("button", { name: "Test" }));
    expect(
      await screen.findByText(/Sign-in failed: unauthorized/),
    ).toBeInTheDocument();
    expect(writes(fetchFn)[1].body).toEqual({
      hostId: "aaaaaaaaaaaa",
      kind: "v2",
      address: "registry.example.com:5000",
      username: "ci",
      password: "typed",
    });
  });

  it("deletes after confirming", async () => {
    const fetchFn = renderRegistries("/settings/registries/3", {
      extra: (url, init) =>
        url === "/api/registries/3" && init.method === "DELETE"
          ? new Response(null, { status: 204 })
          : undefined,
    });
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "Delete registry" }),
    );
    const dialog = screen.getByRole("dialog");
    await user.click(
      within(dialog).getByRole("button", { name: "Delete registry" }),
    );
    await waitFor(() =>
      expect(writes(fetchFn)).toEqual([
        { url: "/api/registries/3", method: "DELETE", body: undefined },
      ]),
    );
  });

  it("is for administrators only", async () => {
    renderRegistries("/settings/registries/2", { admin: false });
    expect(
      await screen.findByText("Only administrators can manage registries."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  });

  it("says when the registry does not exist", async () => {
    renderRegistries("/settings/registries/42");
    expect(await screen.findByText(/does not exist/)).toBeInTheDocument();
  });
});

describe("RegistryDetailPage while its data refreshes", () => {
  it("keeps the typed password through a failed refresh", async () => {
    let down = false;
    renderRegistries("/settings/registries/3", {
      extra: (url) =>
        down && url === "/api/registries"
          ? jsonResponse(500, { error: "database is locked" })
          : undefined,
    });
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Password"), "tok3n");
    down = true;
    await refetchAll();
    expect(screen.getByRole("alert")).toHaveTextContent("Not refreshed: database is locked");
    expect(screen.getByLabelText("Password")).toHaveValue("tok3n");
    down = false;
    await refetchAll();
    await waitFor(() =>
      expect(screen.queryByRole("alert")).not.toBeInTheDocument(),
    );
    expect(screen.getByLabelText("Password")).toHaveValue("tok3n");
  });

  it("says it is saved, although the saved registry has a new time stamp", async () => {
    let now = work;
    renderRegistries("/settings/registries/3", {
      extra: (url, init) => {
        if (url === "/api/registries") return jsonResponse(200, [now]);
        if (init.method !== "PATCH") return undefined;
        now = { ...work, ...JSON.parse(String(init.body)), updatedAt: "2026-12-02T00:00:00Z" };
        return jsonResponse(200, now);
      },
    });
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Name" }), " 2");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Registry saved.")).toBeInTheDocument();
    await refetchAll();
    expect(screen.getByText("Registry saved.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Work 2");
  });

  it("does not send back what another administrator changed, and asks about the typed password", async () => {
    let now = work;
    const fetchFn = renderRegistries("/settings/registries/3", {
      extra: (url, init) => {
        if (url === "/api/registries") return jsonResponse(200, [now]);
        return init.method === "PATCH" ? jsonResponse(200, now) : undefined;
      },
    });
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Password"), "tok3n");
    now = { ...work, name: "Office", username: "robot", updatedAt: "2026-12-02T00:00:00Z" };
    await refetchAll();
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Office");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Keep mine" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Registry saved.");
    expect(writes(fetchFn)[0].body).toEqual({ password: "tok3n" });
  });
});
