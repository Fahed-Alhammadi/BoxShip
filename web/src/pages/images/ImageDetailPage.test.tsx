import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { ImageDetailPage } from "./ImageDetailPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const id = "sha256:" + "a".repeat(64);
const inspect = {
  Id: id,
  RepoTags: ["app:1", "app:latest"],
  RepoDigests: [],
  Created: "2026-01-01T00:00:00Z",
  Size: 2048,
  Architecture: "arm64",
  Os: "linux",
  Config: { Env: ["PATH=/usr/bin"], Cmd: ["sh"], ExposedPorts: { "80/tcp": {} }, Labels: { team: "web" } },
};
const history = [
  { id, created: "2026-01-01T00:00:00Z", createdBy: 'CMD ["sh"]', size: 0, tags: ["app:1"], comment: "" },
  { id: "<missing>", created: "2026-01-01T00:00:00Z", createdBy: "ADD rootfs.tar /", size: 2048, tags: null, comment: "" },
];

function renderPage(query = "") {
  return renderWithProviders(
    <Routes>
      <Route path="/hosts/:hostId/images/:imageId" element={<ImageDetailPage />} />
    </Routes>,
    `/hosts/local/images/${encodeURIComponent(id)}${query}`,
  );
}

describe("ImageDetailPage", () => {
  it("shows info, history and untags one tag", async () => {
    const fetchFn = mockFetch((url, init) => {
      if (url === "/api/hosts") return jsonResponse(200, []);
      if (init.method === "DELETE") return jsonResponse(200, { untagged: ["app:latest"], deleted: [] });
      if (url.endsWith("/history")) return jsonResponse(200, history);
      return jsonResponse(200, inspect);
    });
    renderPage();
    const user = userEvent.setup();

    expect(await screen.findByRole("heading", { name: "app:1" })).toBeInTheDocument();
    expect(screen.getByText("linux/arm64")).toBeInTheDocument();
    expect(screen.getByText("80/tcp")).toBeInTheDocument();
    expect(screen.getByText("team=web")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Untag app:latest" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Untag" }));
    await vi.waitFor(() =>
      expect(fetchFn.mock.calls.some(([u, i]) => i?.method === "DELETE" && String(u).endsWith("?ref=app%3Alatest"))).toBe(true),
    );

    await user.click(screen.getByRole("tab", { name: "History" }));
    expect(await screen.findByText("ADD rootfs.tar /")).toBeInTheDocument();
  });

  it("switches Untag off while the host is away, and says why", async () => {
    mockFetch((url) => jsonResponse(200, url === "/api/hosts" ? [{ id: "local", name: "atlas", status: "offline" }] : inspect));
    renderPage();
    const untag = await screen.findByRole("button", { name: "Untag app:latest" });
    await vi.waitFor(() => expect(untag).toBeDisabled());
    expect(untag).toHaveAttribute("title", "The host is not connected");
  });
});
