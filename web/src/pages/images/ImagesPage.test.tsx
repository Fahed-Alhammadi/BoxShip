import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { HostAwayContext } from "../../components/hostAway";
import { ImagesPage } from "./ImagesPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import type { ImageSummary } from "../../api/images";

afterEach(() => vi.unstubAllGlobals());

const base = { repoDigests: [], created: "2026-01-01T00:00:00Z", size: 1024, containers: 0, inUse: false, dangling: false };
const images: ImageSummary[] = [
  { ...base, id: "sha256:" + "a".repeat(64), repoTags: ["nginx:1.27", "nginx:latest"], containers: 2, inUse: true },
  { ...base, id: "sha256:" + "b".repeat(64), repoTags: ["busybox:latest"] },
  { ...base, id: "sha256:" + "c".repeat(64), repoTags: [], dangling: true },
];

function renderPage() {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/images" element={<ImagesPage />} />
    </Routes>,
    "/hosts/local/images",
  );
}

function rowOf(text: string): HTMLElement {
  return screen.getByText(text).closest("tr")!;
}

describe("ImagesPage", () => {
  it("lists images with usage badges and filters them", async () => {
    mockFetch(() => jsonResponse(200, images));
    renderPage();
    const user = userEvent.setup();

    expect(await screen.findByText("nginx:1.27")).toBeInTheDocument();
    expect(screen.getByText("+1")).toBeInTheDocument();
    expect(within(rowOf("nginx:1.27")).getByText("In use (2)")).toBeInTheDocument();
    expect(within(rowOf("busybox:latest")).getByText("Unused")).toBeInTheDocument();
    expect(within(rowOf("<none>")).getByText("Dangling")).toBeInTheDocument();

    await user.selectOptions(screen.getByRole("combobox", { name: "Filter images" }), "inUse");
    expect(screen.getByText("nginx:1.27")).toBeInTheDocument();
    expect(screen.queryByText("busybox:latest")).not.toBeInTheDocument();

    await user.selectOptions(screen.getByRole("combobox", { name: "Filter images" }), "unused");
    expect(screen.queryByText("nginx:1.27")).not.toBeInTheDocument();
    expect(screen.getByText("busybox:latest")).toBeInTheDocument();
    expect(screen.getByText("<none>")).toBeInTheDocument();

    await user.selectOptions(screen.getByRole("combobox", { name: "Filter images" }), "dangling");
    expect(screen.queryByText("busybox:latest")).not.toBeInTheDocument();
    expect(screen.getByText("<none>")).toBeInTheDocument();

    await user.selectOptions(screen.getByRole("combobox", { name: "Filter images" }), "all");
    await user.type(screen.getByRole("searchbox", { name: "Search images" }), "busy");
    expect(screen.queryByText("nginx:1.27")).not.toBeInTheDocument();
    expect(screen.getByText("busybox:latest")).toBeInTheDocument();
  });

  it("links Export to the download URL", async () => {
    mockFetch(() => jsonResponse(200, images));
    renderPage();
    const link = await screen.findByRole("link", { name: "Export busybox:latest" });
    expect(link).toHaveAttribute("href", `/api/hosts/local/images/sha256%3A${"b".repeat(64)}/export`);
    expect(link).toHaveAttribute("download");
  });

  it("prunes dangling or all unused images and shows the reclaimed size", async () => {
    const fetchFn = mockFetch((url, init) => {
      if (url.endsWith("/prune")) return jsonResponse(200, { deleted: ["sha256:x", "sha256:y"], spaceReclaimed: 3 * 1024 * 1024 });
      void init;
      return jsonResponse(200, images);
    });
    renderPage();
    const user = userEvent.setup();
    await screen.findByText("nginx:1.27");

    await user.click(screen.getByRole("button", { name: "Prune" }));
    const dialog = screen.getByRole("dialog", { name: "Prune images?" });
    expect(within(dialog).getByText("Untagged images that no container uses are deleted.")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("radio", { name: /All unused images/ }));
    expect(within(dialog).getByText(/Every image that no container uses is deleted/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Prune" }));

    expect(await screen.findByText("Removed 2 images, reclaimed 3.0 MiB.")).toBeInTheDocument();
    const call = fetchFn.mock.calls.find(([u]) => String(u).endsWith("/prune"))!;
    expect(call[1]?.body).toBe(JSON.stringify({ all: true }));
  });

  it("asks for force when removing an image in use", async () => {
    const fetchFn = mockFetch((url, init) => {
      if (init.method === "DELETE") {
        return url.includes("force=1")
          ? jsonResponse(200, { untagged: ["nginx:1.27", "nginx:latest"], deleted: ["sha256:" + "a".repeat(64)] })
          : jsonResponse(409, { error: "conflict: unable to delete (must be forced)" });
      }
      return jsonResponse(200, images);
    });
    renderPage();
    const user = userEvent.setup();
    await screen.findByText("nginx:1.27");

    // Not forced: the engine's conflict is shown.
    await user.click(screen.getByRole("button", { name: "Remove nginx:1.27" }));
    let dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText(/2 containers use this image/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("must be forced");

    // Forced.
    await user.click(screen.getByRole("button", { name: "Remove nginx:1.27" }));
    dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("checkbox", { name: "Force" }));
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("Removed nginx:1.27.")).toBeInTheDocument();

    const deletes = fetchFn.mock.calls.filter(([, i]) => i?.method === "DELETE").map(([u]) => String(u));
    expect(deletes).toEqual([
      `/api/hosts/local/images/sha256%3A${"a".repeat(64)}`,
      `/api/hosts/local/images/sha256%3A${"a".repeat(64)}?force=1`,
    ]);
  });

  it("shows no force option for an unused single-tag image", async () => {
    mockFetch(() => jsonResponse(200, images));
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove busybox:latest" }));
    expect(within(screen.getByRole("dialog")).queryByRole("checkbox")).not.toBeInTheDocument();
  });

  it("tags an image", async () => {
    const fetchFn = mockFetch((url, init) => {
      if (url.endsWith("/tag")) return jsonResponse(204);
      void init;
      return jsonResponse(200, images);
    });
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tag busybox:latest" }));
    await user.type(screen.getByRole("textbox", { name: "New tag" }), "mine/busybox:1");
    await user.click(screen.getByRole("button", { name: "Add tag" }));

    expect(await screen.findByText(`Tagged ${"b".repeat(12)} as mine/busybox:1.`)).toBeInTheDocument();
    const call = fetchFn.mock.calls.find(([u]) => String(u).endsWith("/tag"))!;
    expect(call[1]?.body).toBe(JSON.stringify({ ref: "mine/busybox:1" }));
  });

  it("opens the Pull dialog from ?pull=1", async () => {
    mockFetch(() => jsonResponse(200, images));
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/images" element={<ImagesPage />} />
      </Routes>,
      "/hosts/local/images?pull=1",
    );
    expect(await screen.findByRole("dialog", { name: "Pull an image" })).toBeInTheDocument();
  });

  it("adds a tag with Enter, and not while the field is empty", async () => {
    const fetchFn = mockFetch((_url, init) => (init.method === "POST" ? jsonResponse(204) : jsonResponse(200, images)));
    renderPage();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tag busybox:latest" }));
    const field = screen.getByRole("textbox", { name: "New tag" });
    expect(screen.getByRole("button", { name: "Add tag" })).toBeDisabled();
    await user.type(field, "{Enter}");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await user.type(field, "t95/bb:two{Enter}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(fetchFn.mock.calls.filter(([, i]) => i?.method === "POST")).toHaveLength(1);
  });

  it("says what failed in place of the list, and reads it again", async () => {
    let down = true;
    mockFetch((url) => (url.endsWith("/images") && down ? jsonResponse(500, { error: "the engine did not answer" }) : jsonResponse(200, images)));
    renderPage();
    const user = userEvent.setup();
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not load the imagesThe engine did not answer.");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.queryByText(/All images/)).not.toBeInTheDocument();
    down = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("nginx:1.27")).toBeInTheDocument();
  });

  it("is quiet while the agent has not connected yet", async () => {
    mockFetch(() => jsonResponse(503, { error: "waiting for the agent to connect" }));
    renderWithProviders(
      <HostAwayContext value="new">
        <Routes>
          <Route path="/hosts/:hostId/images" element={<ImagesPage />} />
        </Routes>
      </HostAwayContext>,
      "/hosts/local/images",
    );
    expect(await screen.findByText("Shows up once the agent connects.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText(/waiting for the agent/i)).not.toBeInTheDocument();
  });
});
