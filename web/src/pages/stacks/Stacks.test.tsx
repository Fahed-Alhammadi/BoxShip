import { afterEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import type { EditorDiagnostic } from "../../components/ComposeEditor";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../../test-utils";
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

function renderRoutes(route: string, handler: Handler) {
  const fetch = mockFetch(handler);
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
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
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
    expect(await screen.findByText("exit status 1")).toBeInTheDocument();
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
    expect(await screen.findByText(/This is BoxShip's own compose project/)).toBeInTheDocument();
    for (const name of ["Start", "Stop", "Remove", "Adopt"]) expect(screen.getByRole("button", { name })).toBeDisabled();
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
    expect(await screen.findByText("container legacy-web-1: boom")).toBeInTheDocument();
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
