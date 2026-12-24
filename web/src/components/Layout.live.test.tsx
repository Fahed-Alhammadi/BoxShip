import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { resetLive } from "../api/live";
import { ImagesPage } from "../pages/images/ImagesPage";
import { FakeEventSource, jsonResponse, mockFetch, renderWithProviders } from "../test-utils";
import { HostLayout } from "./HostLayout";
import { Layout } from "./Layout";
import { AuthContext, type AuthContextValue } from "../auth/context";
import { withAuth } from "./metrics/fixtures";

beforeEach(() => {
  resetLive();
  FakeEventSource.instances = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});
afterEach(() => vi.unstubAllGlobals());

it("shows a change made elsewhere, on the open page, without a click", async () => {
  const image = (id: string, tag: string) => ({ id, repoTags: [tag], repoDigests: [], created: "2026-12-01T00:00:00Z", size: 1, containers: 0, inUse: false, dangling: false });
  const images = [image("sha256:" + "a".repeat(64), "nginx:1")];
  const host = { id: "local", name: "atlas", kind: "local", status: "online", error: "", engine: { version: "29", os: "linux", arch: "amd64" } };
  mockFetch((url) => {
    if (url === "/api/hosts") return jsonResponse(200, [host]);
    if (url === "/api/hosts/local/images") return jsonResponse(200, images);
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    withAuth(
      <Routes>
        <Route element={<Layout />}>
          <Route path="/hosts/:hostId" element={<HostLayout />}>
            <Route path="images" element={<ImagesPage />} />
          </Route>
        </Route>
      </Routes>,
      true,
    ),
    "/hosts/local/images",
  );
  expect(await screen.findByText("nginx:1")).toBeInTheDocument();
  act(() => FakeEventSource.last().receive({ type: "hello", version: "1.22.0" }));
  expect(screen.getByTestId("live-indicator")).toHaveTextContent("Live");

  images.push(image("sha256:" + "b".repeat(64), "redis:8"));
  act(() => FakeEventSource.last().receive({ type: "engine", hostId: "local", kinds: ["image"] }));
  expect(await screen.findByText("redis:8")).toBeInTheDocument();

  host.status = "offline";
  act(() => FakeEventSource.last().receive({ type: "host", hostId: "local", status: "offline", watching: false }));
  await waitFor(() => expect(screen.getAllByText("Offline").length).toBeGreaterThan(0));

  act(() => FakeEventSource.last().receive({ type: "hello", version: "1.23.0" }));
  await userEvent.click(screen.getByRole("button", { name: "Later" }));
});

it("asks for nothing while the user must set a password first", async () => {
  const fetchFn = mockFetch(() => jsonResponse(403, { error: "change your password first" }));
  const value = { state: { status: "authenticated", user: { id: 1, username: "new", isAdmin: false, mustChangePassword: true } }, refresh: async () => {} };
  renderWithProviders(
    <AuthContext.Provider value={value as unknown as AuthContextValue}>
      <Routes>
        <Route element={<Layout />}>
          <Route path="*" element={<p>the only page</p>} />
        </Route>
      </Routes>
    </AuthContext.Provider>,
    "/hosts/local",
  );
  expect(await screen.findByText("the only page")).toBeInTheDocument();
  expect(FakeEventSource.instances).toHaveLength(0);
  expect(fetchFn).not.toHaveBeenCalled();
});
