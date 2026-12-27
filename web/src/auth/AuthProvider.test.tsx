import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "../api/client";
import { resetLive } from "../api/live";
import { Layout } from "../components/Layout";
import { LoginPage } from "../pages/LoginPage";
import { jsonResponse, mockFetch, renderWithProviders, setVisibility } from "../test-utils";
import { AuthProvider } from "./AuthProvider";
import { useAuth } from "./context";

beforeEach(() => resetLive());
afterEach(() => vi.unstubAllGlobals());

const session = (id = 1, username = "sara", isAdmin = false, csrfToken = "t1") => ({ user: { id, username, isAdmin }, csrfToken });

function Page() {
  const { state, logout } = useAuth();
  const { pathname, search } = useLocation();
  return (
    <>
      <p data-testid="where">{pathname + search}</p>
      <p>signed in as {state.user?.username}</p>
      <input aria-label="draft" />
      <button onClick={() => void logout()}>Sign out</button>
    </>
  );
}

let me: () => Response;
let other: (url: string, init: RequestInit) => Response;

function show(route = "/hosts/local/images?q=x") {
  const fetchFn = mockFetch((url, init) => {
    if (url === "/api/auth/me") return me();
    return other(url, init);
  });
  renderWithProviders(
    <AuthProvider>
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route element={<Layout />}>
          <Route path="*" element={<Page />} />
        </Route>
      </Routes>
    </AuthProvider>,
    route,
  );
  return fetchFn;
}

beforeEach(() => {
  me = () => jsonResponse(200, session());
  other = (url) => (url === "/api/hosts" ? jsonResponse(200, []) : jsonResponse(404, { error: "not found" }));
});

async function signIn() {
  await userEvent.type(await screen.findByLabelText("Username"), "sara");
  await userEvent.type(screen.getByLabelText("Password"), "a-long-password");
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
}

describe("AuthProvider", () => {
  it("waits for a server that is starting instead of asking to sign in", async () => {
    let n = 0;
    me = () => {
      if (n++ === 0) throw new TypeError("network");
      return n === 2 ? new Response("<html>", { status: 502 }) : jsonResponse(200, session());
    };
    show();
    expect(await screen.findByText(/Cannot reach the BoxShip server/)).toBeInTheDocument();
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
    expect(await screen.findByText("signed in as sara", {}, { timeout: 5_000 })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/hosts/local/images?q=x");
  }, 10_000);

  it("leads back to the page that asked for the sign-in", async () => {
    me = () => jsonResponse(401, { error: "not signed in" });
    other = (url) => (url === "/api/auth/login" ? jsonResponse(200, session()) : jsonResponse(404, { error: "x" }));
    show();
    await signIn();
    expect(await screen.findByTestId("where")).toHaveTextContent("/hosts/local/images?q=x");
  });

  it("starts at the hosts after signing out on purpose", async () => {
    other = (url) => (url === "/api/auth/login" ? jsonResponse(200, session()) : url === "/api/auth/logout" ? jsonResponse(204) : jsonResponse(404, { error: "x" }));
    show();
    await userEvent.click((await screen.findAllByRole("button", { name: "Sign out" }))[0]);
    await signIn();
    expect((await screen.findByTestId("where")).textContent).toBe("/");
  });

  it("notices a new role when the tab is shown again", async () => {
    show();
    await screen.findByText("signed in as sara");
    expect(screen.queryByRole("link", { name: "Users & teams" })).not.toBeInTheDocument();
    me = () => jsonResponse(200, session(1, "sara", true));
    act(() => setVisibility("visible"));
    expect(await screen.findByRole("link", { name: "Users & teams" })).toBeInTheDocument();
  });

  const stale = () => {
    other = (_url, init) => {
      if (init.method !== "POST") return jsonResponse(200, []);
      return (init.headers as Record<string, string>)["X-CSRF-Token"] === "t2"
        ? jsonResponse(204)
        : jsonResponse(403, { error: "invalid csrf token" });
    };
  };

  it("repeats a change after the same user signed in again in another tab", async () => {
    show();
    await screen.findByText("signed in as sara");
    stale();
    me = () => jsonResponse(200, session(1, "sara", false, "t2"));
    await act(() => api.post("/hosts/local/containers/a/stop"));
  });

  it("starts afresh, and changes nothing, when another user signed in in another tab", async () => {
    const fetchFn = show();
    await userEvent.type(await screen.findByLabelText("draft"), "sara's words");
    stale();
    me = () => jsonResponse(200, session(2, "omar", false, "t2"));
    await act(async () => {
      await expect(api.post("/hosts/local/containers/a/stop")).rejects.toThrow(/Another user/);
    });
    expect(await screen.findByText("signed in as omar")).toBeInTheDocument();
    expect(screen.getByLabelText("draft")).toHaveValue("");
    expect(fetchFn.mock.calls.filter(([, i]) => i?.method === "POST")).toHaveLength(1);
  });
});
