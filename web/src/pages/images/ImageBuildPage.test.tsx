import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { ImageBuildPage } from "./ImageBuildPage";
import type { Registry } from "../../api/types";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const regs: Registry[] = [
  {
    id: 2,
    name: "GitHub",
    kind: "ghcr",
    address: "ghcr.io",
    username: "octo",
    shared: true,
    hasPassword: true,
    createdAt: "2026-11-01T00:00:00Z",
    updatedAt: "2026-11-01T00:00:00Z",
  },
  {
    id: 3,
    name: "Work",
    kind: "v2",
    address: "registry.example.com:5000",
    username: "ci",
    shared: false,
    hasPassword: true,
    createdAt: "2026-11-01T00:00:00Z",
    updatedAt: "2026-11-01T00:00:00Z",
  },
];

/** mockFetch that also answers the registries list. */
function mockBuild(handler: Handler, list: Registry[] = regs) {
  return mockFetch((url, init) => (url === "/api/registries" ? jsonResponse(200, list) : url === "/api/hosts" ? jsonResponse(200, []) : handler(url, init)));
}

/** The build request among the calls. */
function buildCall(fetchFn: ReturnType<typeof mockFetch>): [string, RequestInit] {
  const call = fetchFn.mock.calls.find(([u]) => String(u).endsWith("/build"));
  if (!call) throw new Error("no build request");
  return call as unknown as [string, RequestInit];
}

function ndjson(lines: unknown[]): Response {
  return new Response(lines.map((l) => JSON.stringify(l)).join("\n") + "\n", {
    status: 200,
    headers: { "Content-Type": "application/x-ndjson" },
  });
}

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/images/build" element={<ImageBuildPage />} />
    </Routes>,
    "/hosts/local/images/build",
  );
}

const okBuild = () =>
  ndjson([
    { stream: "Step 1/2 : FROM alpine:3\n" },
    { stream: "Successfully built abc\n" },
    { done: true, imageId: "sha256:abc", tags: ["app:1"] },
  ]);

describe("ImageBuildPage", () => {
  it("posts the options part first, then the Dockerfile, and shows the log", async () => {
    const fetchFn = mockBuild(() => okBuild());
    renderPage();
    const user = userEvent.setup();

    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");
    await user.click(screen.getByRole("button", { name: "Add argument" }));
    await user.type(screen.getByRole("textbox", { name: "Build arguments key 1" }), "VERSION");
    await user.type(screen.getByRole("textbox", { name: "Build arguments value 1" }), "2");
    await user.click(screen.getByRole("checkbox", { name: "Do not use the cache" }));
    await user.click(screen.getByRole("button", { name: "Build" }));

    expect(await screen.findByText("Build finished.", { exact: false })).toBeInTheDocument();
    expect(screen.getByLabelText("Output")).toHaveTextContent("Step 1/2 : FROM alpine:3");
    expect(screen.getByRole("link", { name: "Open the image" })).toHaveAttribute(
      "href",
      "/hosts/local/images/sha256%3Aabc",
    );

    const [url, init] = buildCall(fetchFn);
    expect(url).toBe("/api/hosts/local/images/build");
    expect(init.method).toBe("POST");
    const form = init.body as FormData;
    expect([...form.keys()]).toEqual(["options", "dockerfile"]);
    expect(JSON.parse(form.get("options") as string)).toEqual({
      mode: "dockerfile",
      tags: ["app:1"],
      pull: false,
      noCache: true,
      buildArgs: { VERSION: "2" },
    });
    expect(form.get("dockerfile")).toContain("FROM alpine:3");
  });

  it("uploads a context file in tar mode with the Dockerfile path", async () => {
    const fetchFn = mockBuild(() => okBuild());
    renderPage();
    const user = userEvent.setup();

    await user.click(screen.getByRole("tab", { name: "Upload a context" }));
    const file = new File(["tar-bytes"], "ctx.tar.gz", {
      type: "application/gzip",
    });
    await user.upload(screen.getByLabelText(/^Build context/), file);
    await user.type(screen.getByRole("textbox", { name: "Dockerfile path" }), "docker/Dockerfile");
    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");
    await user.click(screen.getByRole("button", { name: "Build" }));
    await screen.findByText("Build finished.", { exact: false });

    const form = buildCall(fetchFn)[1].body as FormData;
    expect([...form.keys()]).toEqual(["options", "context"]);
    expect(JSON.parse(form.get("options") as string)).toMatchObject({
      mode: "tar",
      dockerfile: "docker/Dockerfile",
    });
    expect((form.get("context") as File).name).toBe("ctx.tar.gz");
  });

  it("sends only options for a Git build and shows the engine error", async () => {
    const fetchFn = mockBuild(() =>
      ndjson([{ stream: "Step 1/1 : RUN false\n" }, { error: "returned a non-zero code: 1" }]),
    );
    renderPage();
    const user = userEvent.setup();

    await user.click(screen.getByRole("tab", { name: "Git repository" }));
    expect(screen.getByRole("button", { name: "Build" })).toBeDisabled();
    await user.type(screen.getByRole("textbox", { name: /^Repository URL/ }), "https://github.com/o/r.git");
    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");
    await user.click(screen.getByRole("button", { name: "Build" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Returned a non-zero code: 1");
    const form = buildCall(fetchFn)[1].body as FormData;
    expect([...form.keys()]).toEqual(["options"]);
    expect(JSON.parse(form.get("options") as string)).toMatchObject({
      mode: "git",
      remote: "https://github.com/o/r.git",
    });
  });

  it("sends the registries picked for a tar or Git build, none by default", async () => {
    const fetchFn = mockBuild(() => okBuild());
    renderPage();
    const user = userEvent.setup();
    // Dockerfile mode: no picker (the server reads the FROM lines).
    expect(
      screen.queryByRole("group", {
        name: "Registries this build may pull from",
      }),
    ).not.toBeInTheDocument();

    await user.click(screen.getByRole("tab", { name: "Git repository" }));
    const picker = await screen.findByRole("group", {
      name: "Registries this build may pull from",
    });
    expect(picker).toHaveTextContent("registry.example.com:5000 as ci");
    await user.type(screen.getByRole("textbox", { name: /^Repository URL/ }), "https://github.com/o/r.git");
    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");
    await user.click(screen.getByRole("checkbox", { name: /Work/ }));
    await user.click(screen.getByRole("button", { name: "Build" }));
    await screen.findByText("Build finished.", { exact: false });
    const form = buildCall(fetchFn)[1].body as FormData;
    expect(JSON.parse(form.get("options") as string)).toMatchObject({
      mode: "git",
      registries: [3],
    });
  });

  it("sends no registries when none are picked or in Dockerfile mode", async () => {
    const fetchFn = mockBuild(() => okBuild());
    renderPage();
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "Git repository" }));
    await user.click(await screen.findByRole("checkbox", { name: /GitHub/ }));
    await user.click(screen.getByRole("tab", { name: "Write a Dockerfile" }));
    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");
    await user.click(screen.getByRole("button", { name: "Build" }));
    await screen.findByText("Build finished.", { exact: false });
    const form = buildCall(fetchFn)[1].body as FormData;
    expect(JSON.parse(form.get("options") as string)).not.toHaveProperty("registries");
  });

  it("forgets the chosen context file when the mode changes", async () => {
    mockBuild(() => okBuild());
    renderPage();
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");

    await user.click(screen.getByRole("tab", { name: "Upload a context" }));
    await user.upload(screen.getByLabelText(/^Build context/), new File(["t"], "ctx.tar"));
    expect(screen.getByText("Selected: ctx.tar")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Build" })).toBeEnabled();

    await user.click(screen.getByRole("tab", { name: "Git repository" }));
    await user.click(screen.getByRole("tab", { name: "Upload a context" }));
    expect(screen.queryByText("Selected: ctx.tar")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Build" })).toBeDisabled();
  });

  it("shows a stream that ends without a result", async () => {
    mockBuild(() => ndjson([{ stream: "Step 1/1 : FROM alpine:3\n" }]));
    renderPage();
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");
    await user.click(screen.getByRole("button", { name: "Build" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("ended without a result");
  });

  it("shows a 413 from the server", async () => {
    mockBuild(
      () =>
        new Response(JSON.stringify({ error: "upload larger than 1 MB" }), {
          status: 413,
        }),
    );
    renderPage();
    const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "Tags item 1" }), "app:1");
    await user.click(screen.getByRole("button", { name: "Build" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Upload larger than 1 MB");
  });
});
