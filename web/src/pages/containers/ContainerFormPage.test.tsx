import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router";
import { ContainerFormPage } from "./ContainerFormPage";
import { emptySpec, type ContainerSpec } from "../../api/spec";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

function renderAt(route: string, handler: Handler) {
  const fetchFn = mockFetch((url, init) => {
    if (url === "/api/hosts/local/networks") return jsonResponse(404, { error: "not found" });
    return handler(url, init);
  });
  renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/containers/new" element={<ContainerFormPage mode="create" />} />
      <Route path="/hosts/:hostId/containers/:id/edit" element={<ContainerFormPage mode="edit" />} />
      <Route path="/hosts/:hostId/containers/:id/duplicate" element={<ContainerFormPage mode="duplicate" />} />
      <Route path="/hosts/:hostId/containers/:id" element={<p>detail page</p>} />
    </Routes>,
    route,
  );
  return fetchFn;
}

function posted(fetchFn: ReturnType<typeof mockFetch>, url: string) {
  const call = fetchFn.mock.calls.find(([u, init]) => u === url && init?.method === "POST");
  return call ? JSON.parse(String(call[1]!.body)) : undefined;
}

const existing = {
  ...emptySpec(),
  image: "nginx:1.26",
  name: "web",
  cmd: null,
  entrypoint: null,
  env: ["A=1"],
  labels: { "com.docker.compose.project": "shop" },
  ports: [{ hostIp: "", hostPort: 8080, containerPort: 80, protocol: "tcp" }],
  mounts: [{ type: "volume", source: "data", target: "/data", readOnly: false, tmpfsSizeBytes: 0 }],
  aliases: null,
  capAdd: null,
  capDrop: null,
  devices: null,
  restart: { name: "always", maxRetries: 0 },
  resources: { memoryBytes: 268435456, memoryReservationBytes: 0, nanoCpus: 500000000, cpuShares: 0, pidsLimit: 0 },
};

describe("ContainerFormPage create", () => {
  it("submits the expected JSON and opens the new container", async () => {
    const fetchFn = renderAt("/hosts/local/containers/new", (url, init) => {
      if (url === "/api/hosts/local/containers" && init.method === "POST") return jsonResponse(201, { id: "abc123", warnings: [] });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Image"), "nginx:1.27");
    await user.type(screen.getByLabelText("Name"), "web");

    await user.click(screen.getByRole("button", { name: "Add port" }));
    const port = screen.getByRole("group", { name: "Port 1" });
    await user.type(within(port).getByLabelText("Host port"), "8080");
    await user.type(within(port).getByLabelText("Container port"), "80");

    await user.click(screen.getByRole("button", { name: "Add mount" }));
    const mount = screen.getByRole("group", { name: "Mount 1" });
    await user.selectOptions(within(mount).getByLabelText("Type"), "bind");
    await user.type(within(mount).getByLabelText("Host path"), "/srv/html");
    await user.type(within(mount).getByLabelText("Container path"), "/usr/share/nginx/html");
    await user.click(within(mount).getByLabelText("Read-only"));

    await user.click(screen.getByRole("button", { name: "Add variable" }));
    await user.type(screen.getByLabelText("Environment key 1"), "TZ");
    await user.type(screen.getByLabelText("Environment value 1"), "UTC");

    await user.selectOptions(screen.getByLabelText("Restart"), "unless-stopped");

    await user.click(screen.getByRole("button", { name: /^Resources/ }));
    await user.type(screen.getByLabelText("Memory limit (MB)"), "512");
    await user.type(screen.getByLabelText("CPUs"), "1.5");

    await user.click(screen.getByRole("button", { name: "Create container" }));
    expect(await screen.findByText("detail page")).toBeInTheDocument();

    const expected: ContainerSpec = {
      ...emptySpec(),
      image: "nginx:1.27",
      name: "web",
      env: ["TZ=UTC"],
      ports: [{ hostIp: "", hostPort: 8080, containerPort: 80, protocol: "tcp" }],
      mounts: [{ type: "bind", source: "/srv/html", target: "/usr/share/nginx/html", readOnly: true, tmpfsSizeBytes: 0 }],
      restart: { name: "unless-stopped", maxRetries: 0 },
      resources: { memoryBytes: 536870912, memoryReservationBytes: 0, nanoCpus: 1_500_000_000, cpuShares: 0, pidsLimit: 0 },
    };
    expect(posted(fetchFn, "/api/hosts/local/containers")).toEqual({ spec: expected, pull: "missing", start: true });
  });

  it("shows the server's field error under the right input", async () => {
    renderAt("/hosts/local/containers/new", (url, init) => {
      if (url === "/api/hosts/local/containers" && init.method === "POST")
        return jsonResponse(400, { error: "host port is not allowed here", field: "ports[1].hostPort" });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Image"), "nginx");
    for (const [host, ctr] of [["8080", "80"], ["8443", "443"]]) {
      await user.click(screen.getByRole("button", { name: "Add port" }));
      const groups = screen.getAllByRole("group", { name: /^Port / });
      const row = groups[groups.length - 1];
      await user.type(within(row).getByLabelText("Host port"), host);
      await user.type(within(row).getByLabelText("Container port"), ctr);
    }
    await user.click(screen.getByRole("button", { name: "Create container" }));

    const row2 = screen.getByRole("group", { name: "Port 2" });
    expect(await within(row2).findByText("host port is not allowed here")).toBeInTheDocument();
    expect(within(row2).getByLabelText("Host port")).toHaveAttribute("aria-invalid", "true");
    expect(within(screen.getByRole("group", { name: "Port 1" })).getByLabelText("Host port")).not.toHaveAttribute("aria-invalid");
  });

  it("checks the form before sending and opens the section with the error", async () => {
    const fetchFn = renderAt("/hosts/local/containers/new", () => jsonResponse(201, { id: "x", warnings: [] }));
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Create container" }));
    expect(await screen.findAllByText("image is required")).not.toHaveLength(0);
    expect(screen.getByLabelText("Image")).toHaveAttribute("aria-invalid", "true");

    await user.type(screen.getByLabelText("Image"), "nginx");
    // Security is collapsed; a bad device opens it.
    await user.click(screen.getByRole("button", { name: /^Security/ }));
    await user.click(screen.getByRole("button", { name: "Add device" }));
    await user.type(screen.getByLabelText("Host device"), "/etc/passwd");
    await user.click(screen.getByRole("button", { name: /^Security/ })); // collapse again
    expect(screen.queryByLabelText("Host device")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Create container" }));
    expect(screen.getByLabelText("Host device")).toHaveAttribute("aria-invalid", "true");
    expect(fetchFn.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
  });

  it("adds variables from a pasted .env file", async () => {
    renderAt("/hosts/local/containers/new", () => jsonResponse(404, { error: "not found" }));
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Add variable" }));
    await user.type(screen.getByLabelText("Environment key 1"), "A");
    await user.type(screen.getByLabelText("Environment value 1"), "old");
    await user.click(screen.getByRole("button", { name: "Paste .env" }));
    fireEvent.change(screen.getByLabelText(".env contents"), {
      target: { value: '# comment\nexport A=new\nB="two words"\nC=x # note\n' },
    });
    await user.click(screen.getByRole("button", { name: "Add variables" }));
    expect(screen.getByLabelText("Environment key 1")).toHaveValue("A");
    expect(screen.getByLabelText("Environment value 1")).toHaveValue("new");
    expect(screen.getByLabelText("Environment value 2")).toHaveValue("two words");
    expect(screen.getByLabelText("Environment value 3")).toHaveValue("x");

    await user.click(screen.getByRole("button", { name: "Paste .env" }));
    fireEvent.change(screen.getByLabelText(".env contents"), { target: { value: "nope" } });
    await user.click(screen.getByRole("button", { name: "Add variables" }));
    expect(screen.getByText("line 1: expected KEY=value")).toBeInTheDocument();
  });

  it("warns when privileged is on", async () => {
    renderAt("/hosts/local/containers/new", () => jsonResponse(404, { error: "not found" }));
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: /^Security/ }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await user.click(screen.getByLabelText("Privileged"));
    expect(screen.getByRole("alert")).toHaveTextContent("full access to the host");
    await user.selectOptions(screen.getByLabelText("Add to Add capabilities"), "NET_ADMIN");
    expect(screen.getByRole("button", { name: "Remove NET_ADMIN from Add capabilities" })).toBeInTheDocument();
  });
});

describe("ContainerFormPage edit and duplicate", () => {
  it("edit pre-fills from /spec, warns about Compose and recreates", async () => {
    const fetchFn = renderAt("/hosts/local/containers/web/edit", (url, init) => {
      if (url === "/api/hosts/local/containers/web/spec") return jsonResponse(200, existing);
      if (url === "/api/hosts/local/containers/web/recreate" && init.method === "POST")
        return jsonResponse(200, { id: "def456", warnings: [] });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Image")).toHaveValue("nginx:1.26");
    expect(screen.getByLabelText("Name")).toHaveValue("web");
    expect(screen.getByRole("note")).toHaveTextContent("Compose project shop");
    expect(within(screen.getByRole("group", { name: "Port 1" })).getByLabelText("Host port")).toHaveValue("8080");
    expect(screen.queryByLabelText("Start the container after creating it")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /^Resources/ }));
    expect(screen.getByLabelText("Memory limit (MB)")).toHaveValue("256");
    expect(screen.getByLabelText("CPUs")).toHaveValue("0.5");

    await user.clear(screen.getByLabelText("Image"));
    await user.type(screen.getByLabelText("Image"), "nginx:1.27");
    await user.click(screen.getByRole("button", { name: "Save and recreate" }));
    expect(await screen.findByText("detail page")).toBeInTheDocument();

    const body = posted(fetchFn, "/api/hosts/local/containers/web/recreate");
    expect(body.pull).toBe("missing");
    expect(body.spec).toEqual({
      ...emptySpec(),
      ...existing,
      image: "nginx:1.27",
      cmd: [],
      entrypoint: [],
      aliases: [],
      capAdd: [],
      capDrop: [],
      devices: [],
    });
  });

  it("edit shows a failed recreate", async () => {
    renderAt("/hosts/local/containers/web/edit", (url, init) => {
      if (url === "/api/hosts/local/containers/web/spec") return jsonResponse(200, existing);
      if (init.method === "POST")
        return jsonResponse(409, { error: "start failed: port is already allocated; the old container was restored" });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Save and recreate" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("the old container was restored");
  });

  it("duplicate clears the name and fixed host ports", async () => {
    const fetchFn = renderAt("/hosts/local/containers/web/duplicate", (url, init) => {
      if (url === "/api/hosts/local/containers/web/spec") return jsonResponse(200, existing);
      if (url === "/api/hosts/local/containers" && init.method === "POST") return jsonResponse(201, { id: "c0ffee", warnings: [] });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Name")).toHaveValue("web-copy");
    expect(screen.getByText(/Host ports cleared to avoid a conflict/)).toBeInTheDocument();
    expect(within(screen.getByRole("group", { name: "Port 1" })).getByLabelText("Host port")).toHaveValue("");
    expect(screen.queryByText(/Compose will replace it/)).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Create copy" }));
    expect(await screen.findByText("detail page")).toBeInTheDocument();
    const body = posted(fetchFn, "/api/hosts/local/containers");
    expect(body.spec.name).toBe("web-copy");
    expect(body.spec.ports).toEqual([{ hostIp: "", hostPort: 0, containerPort: 80, protocol: "tcp" }]);
    expect(body.spec.labels).toEqual({});
    // The copy shares the named volume "data": not started unless chosen.
    expect(body.start).toBe(false);
  });

  it("duplicate lists shared data and settings that are not copied", async () => {
    renderAt("/hosts/local/containers/web/duplicate", (url) => {
      if (url === "/api/hosts/local/containers/web/spec") return jsonResponse(200, existing);
      return jsonResponse(404, { error: "not found" });
    });
    expect(await screen.findByText(/Shares data with the original: volume data/)).toBeInTheDocument();
    expect(screen.getByText(/are not copied/)).toBeInTheDocument();
    expect(screen.getByLabelText("Start the container after creating it")).not.toBeChecked();
  });

  it("edit offers to go ahead when other containers depend on it", async () => {
    const fetchFn = renderAt("/hosts/local/containers/web/edit", (url, init) => {
      if (url === "/api/hosts/local/containers/web/spec") return jsonResponse(200, existing);
      if (url === "/api/hosts/local/containers/web/recreate" && init.method === "POST") {
        const body = JSON.parse(String(init.body));
        if (!body.force)
          return jsonResponse(409, { error: "other containers depend on this one: sidecar", field: "force" });
        return jsonResponse(200, { id: "def456", warnings: [] });
      }
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Save and recreate" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("sidecar");
    await user.click(screen.getByLabelText(/Recreate anyway/));
    await user.click(screen.getByRole("button", { name: "Save and recreate" }));
    expect(await screen.findByText("detail page")).toBeInTheDocument();
    const posts = fetchFn.mock.calls.filter(([, init]) => init?.method === "POST");
    expect(JSON.parse(String(posts[1][1]!.body)).force).toBe(true);
  });

  it("edit keeps exact values the form shows rounded and warns without mounts", async () => {
    const odd = {
      ...existing,
      mounts: null,
      resources: { ...existing.resources, memoryBytes: 300_000_001, nanoCpus: 333_333_333 },
    };
    const fetchFn = renderAt("/hosts/local/containers/web/edit", (url, init) => {
      if (url === "/api/hosts/local/containers/web/spec") return jsonResponse(200, odd);
      if (init.method === "POST") return jsonResponse(200, { id: "def456", warnings: [] });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    expect(await screen.findByText(/no volumes or bind mounts/)).toBeInTheDocument();
    expect(screen.getByText(/files the container wrote anywhere else are lost/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save and recreate" }));
    expect(await screen.findByText("detail page")).toBeInTheDocument();
    const body = posted(fetchFn, "/api/hosts/local/containers/web/recreate");
    expect(body.spec.resources.memoryBytes).toBe(300_000_001);
    expect(body.spec.resources.nanoCpus).toBe(333_333_333);
  });

  it("edit sends the GPU request back unchanged (Milestone 5 pass-through)", async () => {
    const gpu = { mode: "custom" };
    const fetchFn = renderAt("/hosts/local/containers/web/edit", (url, init) => {
      if (url === "/api/hosts/local/containers/web/spec") return jsonResponse(200, { ...existing, gpu });
      if (url === "/api/hosts/local/containers/web/recreate" && init.method === "POST")
        return jsonResponse(200, { id: "def456", warnings: [] });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    expect(await screen.findByLabelText("Image")).toHaveValue("nginx:1.26");
    // The GPU section is open when the container has a GPU request.
    expect(screen.getByRole("button", { name: /^GPU/ })).toHaveAttribute("aria-expanded", "true");
    await user.click(screen.getByRole("button", { name: "Save and recreate" }));
    expect(await screen.findByText("detail page")).toBeInTheDocument();
    expect(posted(fetchFn, "/api/hosts/local/containers/web/recreate").spec.gpu).toEqual(gpu);
  });

  it("create sends no gpu key without a GPU request, and shows a GPU field error in its section", async () => {
    const fetchFn = renderAt("/hosts/local/containers/new", (url, init) => {
      if (url === "/api/hosts/local/containers" && init.method === "POST")
        return jsonResponse(400, { error: "choose 1-16 GPUs", field: "gpu.deviceIds" });
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    expect(screen.getByRole("button", { name: /^GPU/ })).toHaveAttribute("aria-expanded", "false");
    await user.type(screen.getByLabelText("Image"), "nginx");
    await user.click(screen.getByRole("button", { name: "Create container" }));
    expect(await screen.findByText("choose 1-16 GPUs")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^GPU/ })).toHaveAttribute("aria-expanded", "true");
    expect("gpu" in posted(fetchFn, "/api/hosts/local/containers").spec).toBe(false);
  });

  it("offers the host's networks when the list is available", async () => {
    mockFetch((url) => {
      if (url === "/api/hosts/local/networks")
        return jsonResponse(200, [{ id: "n1", name: "front", driver: "bridge" }, { id: "n2", name: "bridge", driver: "bridge" }]);
      return jsonResponse(404, { error: "not found" });
    });
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/containers/new" element={<ContainerFormPage mode="create" />} />
      </Routes>,
      "/hosts/local/containers/new",
    );
    const user = userEvent.setup();
    await screen.findByRole("option", { name: "front" });
    const select = screen.getByRole("combobox", { name: "Network" });
    expect(select.tagName).toBe("SELECT");
    expect(screen.queryByRole("button", { name: "Add alias" })).not.toBeInTheDocument();
    await user.selectOptions(select, "front");
    await user.click(screen.getByRole("button", { name: "Add alias" }));
    expect(screen.getByLabelText("Aliases item 1")).toBeInTheDocument();
    expect(screen.getByLabelText("Fixed IPv4 address")).toBeInTheDocument();
  });
});

// Area B4: an app template opens the create form with its spec in the
// navigation state; the user reviews it and the normal create call runs.
describe("ContainerFormPage prefilled from an app template", () => {
  function renderWithState(state: unknown) {
    const fetchFn = mockFetch((url, init) => {
      if (url === "/api/hosts/local/containers" && init.method === "POST") return jsonResponse(201, { id: "new1", warnings: [] });
      return jsonResponse(404, { error: "not found" });
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[{ pathname: "/hosts/local/containers/new", state }]}>
          <Routes>
            <Route path="/hosts/:hostId/containers/new" element={<ContainerFormPage mode="create" />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    return fetchFn;
  }

  it("fills the form from the template and creates it after review", async () => {
    const templateSpec = {
      ...emptySpec(),
      image: "nginx:stable-alpine",
      name: "nginx",
      env: ["MODE=safe"],
      ports: [{ hostIp: "", hostPort: 8080, containerPort: 80, protocol: "tcp" }],
      network: "",
      cmd: null,
      capAdd: null,
    };
    const fetchFn = renderWithState({ templateSpec, templateTitle: "Nginx" });
    expect(await screen.findByLabelText("Image")).toHaveValue("nginx:stable-alpine");
    expect(screen.getByLabelText("Name")).toHaveValue("nginx");
    expect(screen.getByRole("note")).toHaveTextContent("Prefilled from the app template Nginx");
    expect(screen.getByLabelText("Environment value 1")).toHaveValue("safe");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Create container" }));
    const body = posted(fetchFn, "/api/hosts/local/containers");
    expect(body.spec.image).toBe("nginx:stable-alpine");
    expect(body.spec.env).toEqual(["MODE=safe"]);
    expect(body.spec.ports[0]).toMatchObject({ hostPort: 8080, containerPort: 80 });
  });

  it("opens the security and labels sections when the template sets them", async () => {
    renderWithState({ templateSpec: { ...emptySpec(), image: "x", privileged: true, labels: { app: "a" } } });
    expect(await screen.findByRole("button", { name: /^Security/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("button", { name: /^Labels/ })).toHaveAttribute("aria-expanded", "true");
  });

  it("keeps those sections closed for a plain template", async () => {
    renderWithState({ templateSpec: { ...emptySpec(), image: "x" } });
    expect(await screen.findByRole("button", { name: /^Security/ })).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("button", { name: /^Labels/ })).toHaveAttribute("aria-expanded", "false");
  });

  it("ignores state that is not a template spec", async () => {
    renderWithState({ templateSpec: { image: 42 } });
    expect(await screen.findByLabelText("Image")).toHaveValue("");
    expect(screen.queryByText(/Prefilled from/)).not.toBeInTheDocument();
  });
});
