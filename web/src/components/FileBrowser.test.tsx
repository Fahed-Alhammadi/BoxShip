import { afterEach, describe, expect, it, vi } from "vitest";
import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import { decodeText, FileBrowser } from "./FileBrowser";
import { VolumeDetailPage } from "../pages/volumes/VolumeDetailPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

const volume = {
  name: "data",
  driver: "local",
  mountpoint: "/var/lib/docker/volumes/data/_data",
  scope: "local",
  created: "2026-01-01T00:00:00Z",
  labels: null,
  options: null,
  anonymous: false,
  usedBy: [],
  raw: {},
};
const entry = (name: string, type: string, size = 0, target?: string) => ({
  name,
  type,
  size,
  mode: type === "dir" ? "drwxr-xr-x" : "-rw-r--r--",
  modTime: "2026-01-01T00:00:00Z",
  target,
});
const listings: Record<string, unknown> = {
  "": { path: "", entries: [entry("conf", "dir"), entry("link", "symlink", 0, "/etc/passwd")], truncated: false },
  conf: {
    path: "conf",
    entries: [
      entry("site", "dir"),
      { ...entry("bad�dir", "dir"), unreadableName: true },
      entry("index.html", "file", 40),
      entry("big.bin", "file", 10 << 20),
      { ...entry("bad�name.txt", "file", 5), unreadableName: true },
    ],
    truncated: false,
  },
  "conf/site": { path: "conf/site", entries: [], truncated: true },
};

function Search() {
  return <output data-testid="search">{useLocation().search}</output>;
}

function setup(route = "/hosts/local/volumes/data?tab=files") {
  const fetchFn = mockFetch((url) => {
    const u = new URL(url, "http://x");
    if (u.pathname === "/api/hosts") return jsonResponse(200, []);
    if (u.pathname.endsWith("/files")) return jsonResponse(200, listings[u.searchParams.get("path") ?? ""]);
    if (u.pathname.endsWith("/files/content")) return new Response("<script>alert(1)</script><b>bold</b>", { status: 200 });
    return jsonResponse(200, volume);
  });
  renderWithProviders(
    <Routes>
      <Route
        path="/hosts/:hostId/volumes/:name"
        element={
          <>
            <VolumeDetailPage />
            <Search />
          </>
        }
      />
    </Routes>,
    route,
  );
  return fetchFn;
}

describe("FileBrowser", () => {
  it("navigates folders and the breadcrumb through ?path=", async () => {
    setup();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "conf/" }));
    expect(screen.getByTestId("search")).toHaveTextContent("path=conf");
    await user.click(await screen.findByRole("button", { name: "site/" }));
    expect(screen.getByTestId("search")).toHaveTextContent("path=conf%2Fsite");
    expect(await screen.findByText(/more entries than can be shown/)).toBeInTheDocument();
    expect(screen.getByText("This folder is empty.")).toBeInTheDocument();

    const crumbs = screen.getByRole("navigation", { name: "Folder" });
    expect(within(crumbs).getByRole("button", { name: "site" })).toHaveAttribute("aria-current", "page");
    await user.click(within(crumbs).getByRole("button", { name: "conf" }));
    expect(screen.getByTestId("search")).toHaveTextContent("path=conf");
    expect(await screen.findByText("index.html")).toBeInTheDocument();
    await user.click(within(crumbs).getByRole("button", { name: "data" }));
    expect(screen.getByTestId("search")).not.toHaveTextContent("path=");
  });

  it("shows symlink targets without offering to open them", async () => {
    setup();
    const row = (await screen.findByText("link")).closest("tr")!;
    expect(row).toHaveTextContent("→ /etc/passwd");
    expect(within(row).queryByRole("button")).not.toBeInTheDocument();
    expect(within(row).queryByRole("link")).not.toBeInTheDocument();
  });

  it("previews a file as plain text, never as HTML, and offers a download link", async () => {
    const fetchFn = setup("/hosts/local/volumes/data?tab=files&path=conf");
    const user = userEvent.setup();
    const row = (await screen.findByText("index.html")).closest("tr")!;
    const link = within(row).getByRole("link", { name: "Download index.html" });
    expect(link).toHaveAttribute("download", "index.html");
    expect(link).toHaveAttribute("href", "/api/hosts/local/volumes/data/files/content?path=conf%2Findex.html");

    await user.click(within(row).getByRole("button", { name: "Preview index.html" }));
    const preview = await screen.findByRole("region", { name: "Preview of conf/index.html" });
    expect(await within(preview).findByText("<script>alert(1)</script><b>bold</b>")).toBeInTheDocument();
    expect(preview.querySelector("script")).toBeNull();
    expect(preview.querySelector("b")).toBeNull();
    expect(fetchFn.mock.calls.some(([u]) => String(u).includes("/files/content?path=conf%2Findex.html"))).toBe(true);

    // too big to preview: download only
    const big = screen.getByText("big.bin").closest("tr")!;
    expect(within(big).queryByRole("button", { name: /Preview/ })).not.toBeInTheDocument();
    expect(within(big).getByRole("link", { name: "Download big.bin" })).toHaveAttribute("download", "big.bin");
  });

  it("greys out entries whose names are not UTF-8 and offers no action on them", async () => {
    setup("/hosts/local/volumes/data?tab=files&path=conf");
    const file = (await screen.findByText("bad�name.txt")).closest("tr")!;
    expect(within(file).getByTitle(/not valid UTF-8/)).toBeInTheDocument();
    expect(within(file).queryByRole("button")).not.toBeInTheDocument();
    expect(within(file).queryByRole("link")).not.toBeInTheDocument();
    const dir = screen.getByText("bad�dir/").closest("tr")!;
    expect(within(dir).queryByRole("button")).not.toBeInTheDocument();
  });

  it("shows the server's message when browsing is not available", async () => {
    mockFetch((url) =>
      url.includes("/files")
        ? jsonResponse(501, { error: "volume browsing needs BoxShip to run as a container" })
        : jsonResponse(200, url === "/api/hosts" ? [] : volume),
    );
    renderWithProviders(
      <Routes>
        <Route path="/hosts/:hostId/volumes/:name" element={<VolumeDetailPage />} />
      </Routes>,
      "/hosts/local/volumes/data?tab=files",
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("Volume browsing needs BoxShip to run as a container");
  });
});

describe("decodeText", () => {
  it("accepts UTF-8 text and refuses binary", () => {
    expect(decodeText(new TextEncoder().encode("héllo").buffer as ArrayBuffer)).toBe("héllo");
    expect(decodeText(new Uint8Array([0x68, 0, 0x69]).buffer)).toBeNull();
    expect(decodeText(new Uint8Array([0xff, 0xfe, 0x41]).buffer)).toBeNull();
  });
});

describe("FileBrowser preview", () => {
  it("shows the file asked for last, not the answer that came last", async () => {
    const answers: Record<string, (text: string) => void> = {};
    mockFetch((url) => {
      const path = new URL(url, "http://x").searchParams.get("path") ?? "";
      if (!url.includes("/files/content")) return jsonResponse(200, { path: "", entries: [entry("a.txt", "file", 1), entry("b.txt", "file", 1)], truncated: false });
      return new Promise<Response>((resolve) => (answers[path] = (text) => resolve(new Response(text))));
    });
    renderWithProviders(<FileBrowser hostId="local" volume="data" path="" onNavigate={() => {}} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Preview a.txt" }));
    await user.click(screen.getByRole("button", { name: "Preview b.txt" }));
    await act(async () => answers["b.txt"]("text of b"));
    expect(await screen.findByText("text of b")).toBeInTheDocument();
    await act(async () => answers["a.txt"]("text of a"));
    expect(screen.queryByText("text of a")).not.toBeInTheDocument();

    // Closed while loading: it stays closed.
    await user.click(screen.getByRole("button", { name: "Preview a.txt" }));
    await user.click(screen.getByRole("button", { name: "Close" }));
    await act(async () => answers["a.txt"]("text of a"));
    expect(screen.queryByRole("region", { name: /Preview of/ })).not.toBeInTheDocument();
  });
});
