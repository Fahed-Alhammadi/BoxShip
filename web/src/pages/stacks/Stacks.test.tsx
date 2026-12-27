import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, Route, Routes, useLocation } from "react-router";
import type { EditorDiagnostic } from "../../components/ComposeEditor";
import { ToastArea } from "../../components/ToastArea";
import { STACK_RUNNING, noteStackRunning, resetLive } from "../../api/live";
import { clearToasts } from "../../toast";
import { jsonResponse, mockFetch, refetchAll, renderWithProviders, type Handler } from "../../test-utils";
import { AdoptPage } from "./AdoptPage";
import { ExternalStackPage } from "./ExternalStackPage";
import { StackEditorPage } from "./StackEditorPage";
import { StacksPage } from "./StacksPage";

// A plain textarea stands in for CodeMirror; the markers are listed as text.
vi.mock("../../components/ComposeEditor", () => ({
  ComposeEditor: (p: { label: string; value: string; onChange: (v: string) => void; diagnostics?: EditorDiagnostic[] }) => (
    <div>
      <textarea aria-label={p.label} value={p.value} onChange={(e) => p.onChange(e.target.value)} />
      <ul aria-label={`${p.label} markers`}>
        {(p.diagnostics ?? []).map((d, i) => (
          <li key={i}>
            {d.severity} at {d.line}: {d.message}
          </li>
        ))}
      </ul>
    </div>
  ),
}));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
  clearToasts();
  resetLive();
});

const runner = { enabled: true, dir: "/opt/boxship/stacks", composeVersion: "2.40.0" };
const summary = {
  name: "web",
  status: "running",
  serviceCount: 2,
  containerCount: 2,
  runningCount: 2,
  changed: true,
  sourceKind: "editor",
  sourceRef: "",
  updatedAt: "2026-12-01T10:00:00Z",
  deployedAt: "2026-12-01T09:00:00Z",
  lastError: "",
};
const stack = {
  ...summary,
  hostId: "local",
  compose: "services:\n  web:\n    image: nginx\n",
  env: "A=1\n",
  createdAt: "2026-11-30T10:00:00Z",
  createdBy: "admin",
  updatedBy: "admin",
  services: [{ name: "web", containers: [{ id: "c1", name: "web-web-1", image: "nginx", state: "running", status: "Up", created: "", ports: null, labels: null, composeProject: "web" }] }],
};
const okValidation = { errors: [], warnings: [], services: ["web"], images: ["nginx"] };

function ndjson(lines: unknown[]): Response {
  return new Response(lines.map((l) => JSON.stringify(l)).join("\n") + "\n", {
    status: 200,
    headers: { "Content-Type": "application/x-ndjson" },
  });
}

function Where() {
  const loc = useLocation();
  return (
    <p data-testid="where">
      {loc.pathname}
      {(loc.state as { notice?: string } | null)?.notice ?? ""}
    </p>
  );
}

const hosts = [{ id: "local", name: "Local", kind: "local", status: "online", error: "", engine: {} }];

function renderRoutes(route: string, handler: Handler) {
  const fetch = mockFetch((url, init) => (url === "/api/hosts" ? jsonResponse(200, hosts) : handler(url, init)));
  renderWithProviders(
    <>
      <Routes>
        <Route path="/hosts/:hostId/stacks" element={<StacksPage />} />
        <Route path="/hosts/:hostId/stacks/_new" element={<StackEditorPage />} />
        <Route path="/hosts/:hostId/stacks/:name" element={<StackEditorPage />} />
        <Route path="/hosts/:hostId/stacks/external/:project" element={<ExternalStackPage />} />
        <Route path="/hosts/:hostId/stacks/external/:project/adopt" element={<AdoptPage />} />
      </Routes>
      <Where />
      <Link to="/elsewhere">Elsewhere</Link>
      <ToastArea />
    </>,
    route,
  );
  return fetch;
}

const calls = (fetch: ReturnType<typeof mockFetch>, method: string, path: string) =>
  fetch.mock.calls.filter(([u, i]) => u === path && (i?.method ?? "GET") === method);

describe("StacksPage", () => {
  it("lists stacks with their status and the external projects, BoxShip's own locked", async () => {
    renderRoutes("/hosts/local/stacks", () =>
      jsonResponse(200, {
        runner,
        stacks: [summary, { ...summary, name: "api", status: "not-deployed", changed: false, deployedAt: null, lastError: "exit 1" }],
        external: [
          { project: "legacy", status: "partial", containerCount: 2, runningCount: 1, services: ["a"], workingDir: "/srv/legacy", protected: false },
          { project: "pilot", status: "running", containerCount: 1, runningCount: 1, services: ["server"], workingDir: "/opt/dp", protected: true },
        ],
      }),
    );
    await screen.findByRole("link", { name: "web" });
    const stacks = screen.getByRole("table", { name: "BoxShip stacks" });
    const webRow = within(stacks).getByRole("link", { name: "web" }).closest("tr")!;
    expect(webRow).toHaveTextContent("Running");
    expect(webRow).toHaveTextContent("Changes not deployed");
    const apiRow = within(stacks).getByRole("link", { name: "api" }).closest("tr")!;
    expect(apiRow).toHaveTextContent("Not deployed");
    expect(apiRow).toHaveTextContent("Last deploy failed");
    const ext = screen.getByRole("table", { name: "External stacks" });
    expect(within(ext).getByRole("link", { name: "legacy" }).closest("tr")).toHaveTextContent("Partly running");
    expect(within(ext).getByRole("link", { name: "pilot" }).closest("tr")).toHaveTextContent("BoxShip");
    expect(within(ext).getByRole("link", { name: "legacy" }).closest("tr")).not.toHaveTextContent("BoxShip");
    expect(screen.queryByText("Stacks are not set up on this host")).not.toBeInTheDocument();
  });

  it("explains a disabled runner with the line to add", async () => {
    renderRoutes("/hosts/local/stacks", () =>
      jsonResponse(200, {
        runner: {
          enabled: false,
          dir: "/opt/boxship/stacks",
          reason: "The stacks folder /opt/boxship/stacks is not mounted at the same path.",
        },
        stacks: [],
        external: [],
      }),
    );
    expect(await screen.findByText("Stacks are not set up on this host")).toBeInTheDocument();
    const line = "- /opt/boxship/stacks:/opt/boxship/stacks   # stacks; must be the same path on both sides";
    expect(screen.getByText((_, el) => el?.tagName === "CODE" && el.textContent === line)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy" })).toBeInTheDocument();
  });

  it("does not offer the mount line when the agent is only offline", async () => {
    renderRoutes("/hosts/local/stacks", () =>
      jsonResponse(200, { runner: { enabled: false, dir: "", reason: "the agent is not connected" }, stacks: null, external: null }),
    );
    expect(await screen.findByText("the agent is not connected")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copy" })).not.toBeInTheDocument();
  });
});

describe("StackEditorPage", () => {
  it("shows the server's errors at their line and blocks saving", async () => {
    renderRoutes("/hosts/local/stacks/_new", (url) => {
      if (url.endsWith("/stacks/validate"))
        return jsonResponse(200, {
          errors: [{ line: 4, column: 5, message: 'services.app: "portz" is not a known key here' }],
          warnings: [{ line: 2, column: 3, code: "privileged", message: "app: privileged gives the container full control of the host" }],
          services: [],
          images: [],
        });
      return jsonResponse(200, { runner, stacks: [], external: [] });
    });
    expect(await screen.findByRole("heading", { name: "New stack" })).toBeInTheDocument();
    const markers = screen.getByRole("list", { name: "compose.yaml markers" });
    await waitFor(() => expect(markers).toHaveTextContent("error at 4"), { timeout: 3000 });
    expect(screen.getByText("1 error")).toBeInTheDocument();
    expect(markers).toHaveTextContent("warning at 2");
    expect(screen.getByText("1 warning")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save and deploy" })).toBeDisabled();
  });

  it("saves a new stack and deploys it with Save and deploy", async () => {
    const created = { ...stack, name: "shop", changed: false, status: "not-deployed", deployedAt: null, services: [] };
    const fetch = renderRoutes("/hosts/local/stacks/_new", (url, init) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url === "/api/hosts/local/stacks" && init.method === "POST") return jsonResponse(201, created);
      if (url === "/api/hosts/local/stacks/shop/deploy")
        return ndjson([{ type: "output", text: "Container shop-web-1 Started" }, { type: "done" }]);
      if (url === "/api/hosts/local/stacks/shop") return jsonResponse(200, created);
      return jsonResponse(200, { runner, stacks: [], external: [] });
    });
    const user = userEvent.setup();
    const name = await screen.findByRole("textbox", { name: "Name" });
    await user.type(name, "Shop");
    await user.tab();
    expect(screen.getByText(/lower-case letters/)).toBeInTheDocument();
    await user.clear(name);
    await user.type(name, "shop");
    await waitFor(() => expect(screen.getByRole("button", { name: "Save and deploy" })).toBeEnabled(), { timeout: 3000 });
    await user.click(screen.getByRole("button", { name: "Save and deploy" }));
    expect(await screen.findByText(/Container shop-web-1 Started/)).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/hosts/local/stacks/shop");
    const post = calls(fetch, "POST", "/api/hosts/local/stacks")[0];
    expect(JSON.parse(String(post[1]!.body))).toMatchObject({ name: "shop", env: "" });
    const deploy = calls(fetch, "POST", "/api/hosts/local/stacks/shop/deploy");
    expect(deploy).toHaveLength(1);
    expect(JSON.parse(String(deploy[0][1]!.body))).toEqual({ pull: false });
  });

  it("saves with the version it loaded and reports a stale save", async () => {
    const fetch = renderRoutes("/hosts/local/stacks/web", (url, init) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url === "/api/hosts/local/stacks/web" && init.method === "PUT")
        return jsonResponse(409, { error: "someone else saved this stack since you opened it: reload it" });
      if (url === "/api/hosts/local/stacks/web") return jsonResponse(200, stack);
      return jsonResponse(200, { runner, stacks: [summary], external: [] });
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: ".env" }));
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument(); // nothing to save yet
    // The values stay hidden until asked for: they often are passwords.
    expect(screen.getByRole("list", { name: "Variables" })).toHaveTextContent("A••••••••");
    await user.click(screen.getByRole("button", { name: "Show and edit values" }));
    const env = screen.getByRole("textbox", { name: ".env" });
    expect(env).toHaveValue("A=1\n");
    await user.type(env, "B=2");
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).toBeEnabled(), { timeout: 3000 });
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/Someone else saved this stack/)).toBeInTheDocument();
    const put = calls(fetch, "PUT", "/api/hosts/local/stacks/web")[0];
    expect(JSON.parse(String(put[1]!.body))).toEqual({ compose: stack.compose, env: "A=1\nB=2", updatedAt: stack.updatedAt });
  });

  it("runs operations and renders their output, errors included", async () => {
    const fetch = renderRoutes("/hosts/local/stacks/web", (url) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url === "/api/hosts/local/stacks/web/deploy")
        return ndjson([{ type: "output", text: "Pulling web" }, { type: "output", text: "Container web-web-1 Recreated" }, { type: "done" }]);
      if (url === "/api/hosts/local/stacks/web/stop")
        return ndjson([{ type: "output", text: "Stopping" }, { type: "error", message: "exit status 1" }]);
      if (url === "/api/hosts/local/stacks/web") return jsonResponse(200, stack);
      return jsonResponse(200, { runner, stacks: [summary], external: [] });
    });
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "web-web-1" })).toHaveAttribute("href", "/hosts/local/containers/c1");
    await user.click(screen.getByRole("button", { name: "Pull and redeploy" }));
    expect(await screen.findByText(/Container web-web-1 Recreated/)).toBeInTheDocument();
    expect(screen.getByRole("status", { name: "" })).toHaveTextContent("Done.");
    expect(JSON.parse(String(calls(fetch, "POST", "/api/hosts/local/stacks/web/deploy")[0][1]!.body))).toEqual({ pull: true });
    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(await screen.findByText("Exit status 1")).toBeInTheDocument();
  });

  it("removes a stack after the dialog and lists the kept folders", async () => {
    const fetch = renderRoutes("/hosts/local/stacks/web", (url, init) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url.startsWith("/api/hosts/local/stacks/web?") && init.method === "DELETE")
        return ndjson([{ type: "output", text: "Container web-web-1 Removed" }, { type: "done", kept: ["data"] }]);
      if (url === "/api/hosts/local/stacks/web") return jsonResponse(200, stack);
      return jsonResponse(200, { runner, stacks: [summary], external: [] });
    });
    const user = userEvent.setup();
    await screen.findByRole("link", { name: "web-web-1" });
    await user.click(screen.getByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove web?" });
    expect(dialog).toHaveTextContent("Data folders inside the stack's folder on the host are kept");
    await user.click(within(dialog).getByRole("checkbox"));
    await user.click(within(dialog).getByRole("button", { name: "Remove stack" }));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/hosts/local/stacksRemoved web. Kept on the host: data."));
    expect(fetch.mock.calls.some(([u, i]) => u === "/api/hosts/local/stacks/web?volumes=1" && i?.method === "DELETE")).toBe(true);
  });

  it("removes only the record when the host cannot run stacks", async () => {
    const fetch = renderRoutes("/hosts/local/stacks/web", (url, init) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (init.method === "DELETE") return ndjson([{ type: "output", text: "Only the record was removed" }, { type: "done" }]);
      if (url === "/api/hosts/local/stacks/web") return jsonResponse(200, stack);
      return jsonResponse(200, { runner: { enabled: false, dir: "", reason: "the agent is not connected" }, stacks: [summary], external: [] });
    });
    const user = userEvent.setup();
    await screen.findByText("the agent is not connected");
    expect(screen.getByRole("button", { name: "Stop" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Remove" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove record" }));
    await waitFor(() => expect(fetch.mock.calls.some(([u, i]) => u === "/api/hosts/local/stacks/web?force=1" && i?.method === "DELETE")).toBe(true));
  });

  it("shows where a template stack came from until its first deploy", async () => {
    renderRoutes("/hosts/local/stacks/web", (url) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url === "/api/hosts/local/stacks/web")
        return jsonResponse(200, { ...stack, sourceKind: "git", sourceRef: "https://github.com/x/y", deployedAt: null });
      return jsonResponse(200, { runner, stacks: [summary], external: [] });
    });
    expect(await screen.findByText("https://github.com/x/y")).toBeInTheDocument();
    expect(screen.getByText(/Review before deploying/)).toBeInTheDocument();
  });
});

const detail = {
  project: "legacy",
  status: "running",
  containerCount: 1,
  runningCount: 1,
  services: ["web"],
  workingDir: "/srv/legacy",
  protected: false,
  configFiles: ["/srv/legacy/compose.yaml"],
  envFile: "",
  containers: [{ id: "c9", name: "legacy-web-1", image: "nginx", state: "running", status: "Up", created: "", ports: null, labels: { "com.docker.compose.service": "web" }, composeProject: "legacy" }],
};

describe("ExternalStackPage", () => {
  it("disables every action on BoxShip's own project", async () => {
    renderRoutes("/hosts/local/stacks/external/pilot", () => jsonResponse(200, { ...detail, project: "pilot", protected: true }));
    expect(await screen.findByText(/This is BoxShip's own stack/)).toBeInTheDocument();
    for (const name of ["Stop", "Remove", "Adopt"]) expect(screen.getByRole("button", { name })).toBeDisabled();
  });

  it("stops, and removes after the name is typed", async () => {
    const fetch = renderRoutes("/hosts/local/stacks/external/legacy", (url, init) => {
      if (url.endsWith("/stop")) return jsonResponse(200, { failed: [{ kind: "container", name: "legacy-web-1", error: "boom" }] });
      if (init.method === "DELETE") return jsonResponse(200, { failed: [] });
      return jsonResponse(200, detail);
    });
    const user = userEvent.setup();
    expect(await screen.findByText("/srv/legacy/compose.yaml")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Adopt" })).toHaveAttribute("href", "/hosts/local/stacks/external/legacy/adopt");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(await screen.findByText("Container legacy-web-1: boom")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove legacy?" });
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(within(dialog).getByText("The name does not match.")).toBeInTheDocument();
    expect(calls(fetch, "DELETE", "/api/hosts/local/external-stacks/legacy")).toHaveLength(0);
    await user.type(within(dialog).getByRole("textbox"), "legacy");
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/hosts/local/stacksRemoved legacy."));
  });
});

describe("AdoptPage", () => {
  it("previews the files, then adopts and deploys", async () => {
    const preview = {
      compose: "services:\n  web:\n    image: nginx\n    volumes:\n      - /srv/legacy/html:/html\n",
      env: "PASSWORD=x\n",
      source: "merged",
      warnings: [{ line: 0, column: 0, code: "merged", message: "2 compose files were merged into one" }],
      unreadable: ["/srv/legacy/.env.local"],
    };
    const fetch = renderRoutes("/hosts/local/stacks/external/legacy/adopt", (url, init) => {
      if (url.endsWith("/adopt-preview")) return jsonResponse(200, preview);
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url === "/api/hosts/local/stacks" && init.method === "POST") return jsonResponse(201, { ...stack, name: "legacy" });
      if (url === "/api/hosts/local/stacks/legacy/deploy") return ndjson([{ type: "output", text: "Container legacy-web-1 Running" }, { type: "done" }]);
      return jsonResponse(200, { ...stack, name: "legacy" });
    });
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { name: "Adopt legacy" })).toBeInTheDocument();
    expect(await screen.findByText("Merged")).toBeInTheDocument();
    expect(screen.getByText("/srv/legacy/.env.local")).toBeInTheDocument();
    expect(screen.getByText("2 compose files were merged into one")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "compose.yaml" })).toHaveValue(preview.compose);
    expect(screen.getByText(/compose matches the running containers by project name/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Adopt and deploy" })).toBeEnabled(), { timeout: 3000 });
    await act(() => user.click(screen.getByRole("button", { name: "Adopt and deploy" })));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/hosts/local/stacks/legacy"));
    const post = calls(fetch, "POST", "/api/hosts/local/stacks")[0];
    expect(JSON.parse(String(post[1]!.body))).toEqual({ name: "legacy", compose: preview.compose, env: preview.env, adopt: true });
    expect(calls(fetch, "POST", "/api/hosts/local/stacks/legacy/deploy")).toHaveLength(1);
  });
});

describe("StackEditorPage with other people and bad connections", () => {
  /** A server with one stack; `state` can be changed by the test. */
  function editor(state: { stack: typeof stack; down?: boolean; put?: () => Response | Promise<Response>; stop?: () => Response }) {
    return renderRoutes("/hosts/local/stacks/web", (url, init) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url.endsWith("/stop") && state.stop) return state.stop();
      if (url === "/api/hosts/local/stacks/web" && init.method === "PUT") return state.put!();
      if (url === "/api/hosts/local/stacks/web")
        return state.down ? jsonResponse(502, { error: "bad gateway" }) : jsonResponse(200, state.stack);
      return jsonResponse(200, { runner, stacks: [summary], external: [] });
    });
  }
  const compose = () => screen.getByRole<HTMLTextAreaElement>("textbox", { name: "compose.yaml" });
  const edit = (value: string) => fireEvent.change(compose(), { target: { value } });
  const saveButton = () => screen.getByRole("button", { name: "Save" });

  it("keeps the editor and the unsaved text when a refresh fails", async () => {
    const state = { stack, down: false };
    editor(state);
    await screen.findByRole("textbox", { name: "compose.yaml" });
    edit("services: {mine: {}}");
    state.down = true;
    await refetchAll();
    expect(screen.getByText(/could not be refreshed: bad gateway/)).toBeInTheDocument();
    expect(compose()).toHaveValue("services: {mine: {}}");
    state.down = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByText(/could not be refreshed/)).not.toBeInTheDocument());
    expect(compose()).toHaveValue("services: {mine: {}}");
  });

  it("shows an error page with a retry only when nothing has loaded", async () => {
    const state = { stack, down: true };
    editor(state);
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load the stackBad gateway.");
    state.down = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("textbox", { name: "compose.yaml" })).toHaveValue(stack.compose);
  });

  it("says that the stack was removed elsewhere, and keeps the text to copy", async () => {
    let gone = false;
    renderRoutes("/hosts/local/stacks/web", (url) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url === "/api/hosts/local/stacks/web") return gone ? jsonResponse(404, { error: "stack not found" }) : jsonResponse(200, stack);
      return jsonResponse(200, { runner, stacks: [], external: [] });
    });
    await screen.findByRole("textbox", { name: "compose.yaml" });
    edit("services: {mine: {}}");
    gone = true;
    await refetchAll();
    expect(await screen.findByText(/This stack was removed. Your text is still here/)).toBeInTheDocument();
    expect(screen.queryByText(/could not be refreshed/)).not.toBeInTheDocument();
    expect(compose()).toHaveValue("services: {mine: {}}");
    for (const name of ["Deploy", "Pull and redeploy", "Save", "Save and deploy", "Remove"]) expect(screen.getByRole("button", { name })).toBeDisabled();
  });

  it("follows someone else's save while nothing is edited", async () => {
    const state = { stack };
    editor(state);
    await screen.findByRole("textbox", { name: "compose.yaml" });
    edit("x");
    edit(stack.compose); // typed and undone
    state.stack = { ...stack, compose: "services: {theirs: {}}", updatedAt: "2026-12-02T10:00:00Z" };
    await refetchAll();
    expect(compose()).toHaveValue("services: {theirs: {}}");
    expect(screen.queryByText("Unsaved changes")).not.toBeInTheDocument();
  });

  it("shows a banner with the differences when someone else saves meanwhile", async () => {
    const puts: string[] = [];
    const state = { stack, put: () => jsonResponse(200, { ...stack, compose: "mine", updatedAt: "2026-12-03T10:00:00Z" }) };
    const fetch = editor(state);
    await screen.findByRole("textbox", { name: "compose.yaml" });
    edit("mine");
    state.stack = { ...stack, compose: "theirs", updatedBy: "sara", updatedAt: "2026-12-02T10:00:00Z" };
    await refetchAll();
    expect(compose()).toHaveValue("mine");
    const banner = screen.getByText("sara saved this stack while you were editing").closest<HTMLElement>("[role=alert]")!;
    expect(saveButton()).toBeDisabled();
    await userEvent.click(within(banner).getByRole("button", { name: "Show the differences" }));
    expect(within(banner).getByLabelText("Differences in compose.yaml")).toHaveTextContent("- theirs+ mine");

    // Theirs, and back again.
    await userEvent.click(within(banner).getByRole("button", { name: "Use their version" }));
    expect(compose()).toHaveValue("theirs");
    await userEvent.click(screen.getByRole("button", { name: "Bring my text back" }));
    expect(compose()).toHaveValue("mine");

    // Mine: saved on top of their version.
    state.stack = { ...stack, compose: "theirs 2", updatedBy: "sara", updatedAt: "2026-12-02T11:00:00Z" };
    await refetchAll();
    await userEvent.click(screen.getByRole("button", { name: "Keep mine" }));
    await userEvent.click(saveButton());
    await screen.findByText(/Saved\. Deploy/);
    puts.push(...calls(fetch, "PUT", "/api/hosts/local/stacks/web").map(([, i]) => String(i!.body)));
    expect(puts.map((b) => JSON.parse(b))).toEqual([{ compose: "mine", env: stack.env, updatedAt: "2026-12-02T11:00:00Z" }]);
  });

  it("fetches their version after a refused save, without a page reload", async () => {
    const state: Parameters<typeof editor>[0] = { stack };
    state.put = () => {
      state.stack = { ...stack, compose: "theirs", updatedBy: "sara", updatedAt: "2026-12-02T10:00:00Z" };
      return jsonResponse(409, { error: "someone else saved this stack since you opened it: reload it" });
    };
    editor(state);
    await screen.findByRole("textbox", { name: "compose.yaml" });
    edit("mine");
    await userEvent.click(saveButton());
    expect(await screen.findByText("sara saved this stack while you were editing")).toBeInTheDocument();
    expect(compose()).toHaveValue("mine");
  });

  it("keeps what is typed while a save runs", async () => {
    let answer: (r: Response) => void = () => {};
    const state = { stack, put: () => new Promise<Response>((resolve) => (answer = resolve)) };
    editor(state);
    await screen.findByRole("textbox", { name: "compose.yaml" });
    edit("first");
    await userEvent.click(saveButton());
    edit("first and more");
    state.stack = { ...stack, compose: "first", updatedAt: "2026-12-02T10:00:00Z" };
    await act(async () => answer(jsonResponse(200, state.stack)));
    await screen.findByText(/Saved\. Deploy/);
    expect(compose()).toHaveValue("first and more");
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(saveButton()).toBeEnabled();
  });

  it("says so when the connection ends in the middle of an operation", async () => {
    editor({ stack, stop: () => ndjson([{ type: "output", text: "Stopping web" }]) });
    await userEvent.click(await screen.findByRole("button", { name: "Stop" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/connection ended.*may still be running/);
    expect(screen.getByText(/Stopping web/)).toBeInTheDocument();
  });

  it("asks before unsaved text is left behind", async () => {
    editor({ stack });
    await screen.findByRole("textbox", { name: "compose.yaml" });
    edit("mine");
    await userEvent.click(screen.getByRole("link", { name: "Elsewhere" }));
    expect(screen.getByTestId("where")).toHaveTextContent("/hosts/local/stacks/web");
    await userEvent.click(within(screen.getByRole("dialog", { name: "Leave without saving?" })).getByRole("button", { name: "Leave" }));
    expect(screen.getByTestId("where")).toHaveTextContent("/elsewhere");
  });
});

describe("AdoptPage on a bad connection", () => {
  it("says so when the deploy loses its connection", async () => {
    renderRoutes("/hosts/local/stacks/external/legacy/adopt", (url, init) => {
      if (url.endsWith("/adopt-preview"))
        return jsonResponse(200, { compose: "services: {}", env: "", source: "host", warnings: [], unreadable: [] });
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url === "/api/hosts/local/stacks" && init.method === "POST") return jsonResponse(201, { ...stack, name: "legacy" });
      return ndjson([{ type: "output", text: "Pulling" }]);
    });
    await userEvent.click(await screen.findByRole("button", { name: "Adopt and deploy" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/connection ended/);
    expect(screen.getByRole("link", { name: "Open the stack" })).toBeInTheDocument();
  });
});

describe("an action that ends after the user went to another page", () => {
  /** Holds the answer to one request back until the user has left. */
  function held(answer: () => Response) {
    let release = () => {};
    const response = new Promise<Response>((resolve) => (release = () => resolve(answer())));
    return { response, release: () => act(async () => release()) };
  }
  async function leave(ask = false) {
    await userEvent.click(screen.getByRole("link", { name: "Elsewhere" }));
    if (ask) await userEvent.click(screen.getByRole("button", { name: "Leave" }));
    expect(screen.getByTestId("where")).toHaveTextContent("/elsewhere");
  }
  const staysAway = () => expect(screen.getByTestId("where").textContent).toBe("/elsewhere");

  it("adopting a stack", async () => {
    const deploy = held(() => ndjson([{ type: "done" }]));
    const fetch = renderRoutes("/hosts/local/stacks/external/legacy/adopt", (url, init) => {
      if (url.endsWith("/adopt-preview"))
        return jsonResponse(200, { compose: "services: {}", env: "", source: "host", warnings: [], unreadable: [] });
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (url.endsWith("/deploy")) return deploy.response;
      if (init.method === "POST") return jsonResponse(201, { ...stack, name: "legacy" });
      return jsonResponse(200, stack);
    });
    await userEvent.click(await screen.findByRole("button", { name: "Adopt and deploy" }));
    await waitFor(() => expect(calls(fetch, "POST", "/api/hosts/local/stacks/legacy/deploy")).toHaveLength(1));
    await leave();
    await deploy.release();
    expect(await screen.findByText("Adopted and deployed legacy.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open" })).toHaveAttribute("href", "/hosts/local/stacks/legacy");
    staysAway();
  });

  it("removing a stack", async () => {
    const remove = held(() => ndjson([{ type: "done", kept: ["data"] }]));
    renderRoutes("/hosts/local/stacks/web", (url, init) => {
      if (init.method === "DELETE") return remove.response;
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      return url === "/api/hosts/local/stacks/web" ? jsonResponse(200, stack) : jsonResponse(200, { runner, stacks: [summary], external: [] });
    });
    await userEvent.click(await screen.findByRole("button", { name: "Remove" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: /^Remove/ }));
    await leave();
    await remove.release();
    expect(await screen.findByText("Removed web. Kept on the host: data.")).toBeInTheDocument();
    staysAway();
  });

  it("removing an external stack", async () => {
    const remove = held(() => jsonResponse(200, { failed: [] }));
    renderRoutes("/hosts/local/stacks/external/legacy", (_url, init) => (init.method === "DELETE" ? remove.response : jsonResponse(200, detail)));
    await userEvent.click(await screen.findByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove legacy?" });
    await userEvent.type(within(dialog).getByRole("textbox"), "legacy");
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    await leave();
    await remove.release();
    expect(await screen.findByText("Removed legacy.")).toBeInTheDocument();
    staysAway();
  });

  it.each(["new", "existing"])("Save and deploy of the %s stack saves, and deploys nothing", async (kind) => {
    const save = held(() => jsonResponse(200, { ...stack, compose: "mine" }));
    const fetch = renderRoutes(`/hosts/local/stacks/${kind === "new" ? "_new" : "web"}`, (url, init) => {
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      if (init.method === "PUT" || init.method === "POST") return url.endsWith("/deploy") ? ndjson([{ type: "done" }]) : save.response;
      return url === "/api/hosts/local/stacks/web" ? jsonResponse(200, stack) : jsonResponse(200, { runner, stacks: [], external: [] });
    });
    const text = await screen.findByRole("textbox", { name: "compose.yaml" });
    if (kind === "new") await userEvent.type(screen.getByLabelText(/Name/), "web");
    fireEvent.change(text, { target: { value: "mine" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Save and deploy" })).toBeEnabled(), { timeout: 3000 });
    await userEvent.click(screen.getByRole("button", { name: "Save and deploy" }));
    await leave(true);
    await save.release();
    expect(await screen.findByText(/Saved web, but did not deploy it/)).toBeInTheDocument();
    staysAway();
    expect(calls(fetch, "POST", "/api/hosts/local/stacks/web/deploy")).toHaveLength(0);
  });
});

describe("an operation that runs on a stack", () => {
  const answer: Handler = (url) => {
    if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
    if (url === "/api/hosts/local/stacks/web") return jsonResponse(200, stack);
    if (url.includes("/external-stacks/")) return jsonResponse(200, detail);
    return jsonResponse(200, { runner, stacks: [summary, { ...summary, name: "api" }], external: [{ ...detail, containers: undefined }] });
  };
  const says = (name: string, running: boolean, host = "local") => act(() => noteStackRunning(host, name, running));

  it("shows on the stack page and blocks its operations until it ended", async () => {
    renderRoutes("/hosts/local/stacks/web", answer);
    await screen.findByRole("button", { name: "Stop" });
    says("web", true, "other-host");
    says("api", true);
    expect(screen.getByRole("button", { name: "Stop" })).toBeEnabled();
    says("web", true);
    expect(screen.getByText("Operation running")).toBeInTheDocument();
    for (const name of ["Deploy", "Pull and redeploy", "Stop", "Restart", "Remove"])
      expect(screen.getByRole("button", { name })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Stop" })).toHaveAttribute("title", STACK_RUNNING);
    says("web", false);
    expect(screen.queryByText("Operation running")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop" })).toBeEnabled();
  });

  it("calls this page's own operation by its name", async () => {
    let finish = () => {};
    const done = new Promise<Response>((resolve) => (finish = () => resolve(ndjson([{ type: "done" }]))));
    renderRoutes("/hosts/local/stacks/web", (url, init) => (url.endsWith("/stop") ? done : answer(url, init)));
    await userEvent.click(await screen.findByRole("button", { name: "Stop" }));
    says("web", true);
    expect(screen.getAllByText("Stopping…").length).toBeGreaterThan(0);
    expect(screen.queryByText("Operation running")).not.toBeInTheDocument();
    await act(async () => finish());
    await screen.findByText("Done.");
    // The stream says a moment later that it ended.
    expect(screen.queryByText("Operation running")).not.toBeInTheDocument();
    says("web", false);
    says("web", true); // now someone else's
    expect(screen.getByText("Operation running")).toBeInTheDocument();
  });

  it("shows in the list and holds the bulk buttons back", async () => {
    renderRoutes("/hosts/local/stacks", answer);
    const row = (await screen.findByRole("link", { name: "web" })).closest("tr")!;
    says("web", true);
    expect(row).toHaveTextContent("Operation running");
    expect(screen.getByRole("link", { name: "api" }).closest("tr")).not.toHaveTextContent("Operation running");
    await userEvent.click(screen.getByRole("checkbox", { name: "Select web" }));
    const bar = screen.getByRole("group", { name: "Selected items" });
    expect(within(bar).getByRole("button", { name: "Stop" })).toBeDisabled();
    expect(within(bar).getByRole("button", { name: "Stop" })).toHaveAttribute("title", STACK_RUNNING);
    says("web", false);
    expect(within(bar).getByRole("button", { name: "Stop" })).toBeEnabled();
  });

  it("blocks the buttons of an external stack", async () => {
    renderRoutes("/hosts/local/stacks/external/legacy", answer);
    await screen.findByRole("button", { name: "Stop" });
    says("legacy", true);
    for (const name of ["Stop", "Remove", "Adopt"]) expect(screen.getByRole("button", { name })).toBeDisabled();
  });
});

describe("stacks while the host is away", () => {
  const away = [{ ...hosts[0], status: "offline" }];

  it("offers no operation, but removes the record", async () => {
    mockFetch((url) => {
      if (url === "/api/hosts") return jsonResponse(200, away);
      if (url.endsWith("/stacks/validate")) return jsonResponse(200, okValidation);
      return url === "/api/hosts/local/stacks/web" ? jsonResponse(200, stack) : jsonResponse(200, { runner, stacks: [summary], external: [] });
    });
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/stacks/:name" element={<StackEditorPage />} />
      </Routes>,
      "/hosts/local/stacks/web",
    );
    const stop = await screen.findByRole("button", { name: "Stop" });
    await waitFor(() => expect(stop).toBeDisabled());
    expect(stop).toHaveAttribute("title", "The host is not connected");
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    expect(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove record" })).toBeInTheDocument();
  });

  it("keeps an external stack on screen when a refresh fails", async () => {
    let down = false;
    renderRoutes("/hosts/local/stacks/external/legacy", () => (down ? jsonResponse(500, { error: "bad gateway" }) : jsonResponse(200, detail)));
    await screen.findByRole("link", { name: "legacy-web-1" });
    down = true;
    await refetchAll();
    expect(screen.getByRole("alert")).toHaveTextContent("Not refreshed: bad gateway");
    expect(screen.getByRole("link", { name: "legacy-web-1" })).toBeInTheDocument();
  });
});
