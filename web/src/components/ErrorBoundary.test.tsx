import { Suspense } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, Outlet, Route, Routes, useLocation } from "react-router";
import { lazyPage } from "../lazyPage";
import { renderWithProviders } from "../test-utils";
import { ErrorBoundary, pageEnv } from "./ErrorBoundary";

// React reports caught errors on the console.
beforeEach(() => void vi.spyOn(console, "error").mockImplementation(() => {}));
afterEach(() => void vi.restoreAllMocks());

function Shell() {
  const { pathname } = useLocation();
  return (
    <>
      <nav>
        <Link to="/">Home</Link>
        <Link to="/other">Other</Link>
      </nav>
      <ErrorBoundary resetKey={pathname}>
        <Suspense fallback={<p>loading</p>}>
          <Outlet />
        </Suspense>
      </ErrorBoundary>
    </>
  );
}

function show(Other: React.ComponentType) {
  renderWithProviders(
    <Routes>
      <Route element={<Shell />}>
        <Route index element={<p>home page</p>} />
        <Route path="other" element={<Other />} />
      </Route>
    </Routes>,
  );
}

function Fine() {
  return <p>other page</p>;
}

describe("ErrorBoundary", () => {
  it("keeps the menu when a page's code is gone, offers Reload, and lets the user go on", async () => {
    const reload = vi.spyOn(pageEnv, "reload").mockImplementation(() => {});
    const load = vi.fn(() => Promise.reject(new TypeError("Failed to fetch dynamically imported module")));
    show(lazyPage(load as unknown as () => Promise<{ Fine: typeof Fine }>, "Fine"));
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "Other" }));
    expect(await screen.findByText("This page could not be loaded", {}, { timeout: 3_000 })).toBeInTheDocument();
    // Tried once more by itself, never reloaded by itself.
    expect(load).toHaveBeenCalledTimes(2);
    expect(reload).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Reload" }));
    expect(reload).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("link", { name: "Home" }));
    expect(await screen.findByText("home page")).toBeInTheDocument();
  });

  it("loads the page after all once the connection is back", async () => {
    let up = false;
    show(lazyPage(() => (up ? Promise.resolve({ Fine }) : Promise.reject(new TypeError("network"))), "Fine"));
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "Other" }));
    await screen.findByText("This page could not be loaded", {}, { timeout: 3_000 });
    up = true;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("other page")).toBeInTheDocument();
  });

  it("holds a page that throws while it renders", async () => {
    show(() => {
      throw new Error("cannot read x");
    });
    await userEvent.click(screen.getByRole("link", { name: "Other" }));
    expect(await screen.findByText("This page stopped working")).toBeInTheDocument();
    expect(screen.getByText("cannot read x")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Home" })).toBeInTheDocument();
  });
});
