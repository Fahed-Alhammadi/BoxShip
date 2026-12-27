import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { AuthProvider } from "../auth/AuthProvider";
import { Layout } from "../components/Layout";
import { AboutPage } from "./AboutPage";
import { AccountPage } from "./AccountPage";
import { SettingsPage } from "./SettingsPage";
import { jsonResponse, mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

function renderAt(route: string, isAdmin = true, mustChangePassword = false) {
  const fetch = mockFetch((url) => {
    if (url === "/api/auth/me")
      return jsonResponse(200, { user: { id: 1, username: "admin", isAdmin, mustChangePassword }, csrfToken: "t" });
    if (url === "/api/health") return jsonResponse(200, { status: "ok", version: "1.2.3" });
    if (url === "/api/auth/logout") return new Response(null, { status: 204 });
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    <AuthProvider>
      <Routes>
        <Route path="/login" element={<p>login page</p>} />
        <Route element={<Layout />}>
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="/settings/account" element={<AccountPage />} />
          <Route path="/settings/about" element={<AboutPage />} />
          <Route path="/settings/account/password" element={<p>password page</p>} />
        </Route>
      </Routes>
    </AuthProvider>,
    route,
  );
  return fetch;
}

describe("Settings", () => {
  it("shows the account card and opens the Account page", async () => {
    renderAt("/settings");
    await userEvent.click(await screen.findByRole("link", { name: /admin.*Administrator/ }));
    expect(await screen.findByText("Role")).toBeInTheDocument();
    expect(within(screen.getByRole("main")).getByRole("button", { name: "Sign out" })).toBeInTheDocument();
  });

  it("has About as its own last row", async () => {
    renderAt("/settings");
    await userEvent.click(await screen.findByRole("link", { name: "About BoxShip" }));
    expect(await screen.findByText("Version 1.2.3")).toBeInTheDocument();
  });

  it("shows the Server row to admins only", async () => {
    renderAt("/settings");
    expect(await screen.findByRole("link", { name: /Server/ })).toHaveAttribute("href", "/settings/server");
  });

  it("hides the Server row from non-admins", async () => {
    renderAt("/settings", false);
    expect(await screen.findByRole("link", { name: "About BoxShip" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Server/ })).not.toBeInTheDocument();
  });

  it("shows the Email row to admins only", async () => {
    renderAt("/settings");
    expect(await screen.findByRole("link", { name: /Email/ })).toHaveAttribute("href", "/settings/email");
  });

  it("hides the Email row from non-admins", async () => {
    renderAt("/settings", false);
    expect(await screen.findByRole("link", { name: "About BoxShip" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Email/ })).not.toBeInTheDocument();
  });

  it("shows the Users & teams row to admins only", async () => {
    renderAt("/settings");
    // Scoped to the page: the sidebar has a Users & teams item too.
    const main = await screen.findByRole("main");
    expect(await within(main).findByRole("link", { name: /Users & teams/ })).toHaveAttribute("href", "/settings/users");
  });

  it("hides the Users & teams row from non-admins", async () => {
    renderAt("/settings", false);
    expect(await screen.findByRole("link", { name: "About BoxShip" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Users & teams/ })).not.toBeInTheDocument();
  });

  it("shows the Registries row to admins and users", async () => {
    renderAt("/settings");
    const main = await screen.findByRole("main");
    expect(await within(main).findByRole("link", { name: /Registries/ })).toHaveAttribute("href", "/settings/registries");
  });

  it("has no Branding row", async () => {
    renderAt("/settings");
    expect(await screen.findByRole("link", { name: "About BoxShip" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Branding/ })).not.toBeInTheDocument();
  });

  it("shows the Maintenance row to admins only, before About (Milestone 6)", async () => {
    renderAt("/settings");
    const row = await within(await screen.findByRole("main")).findByRole("link", { name: /Maintenance/ });
    expect(row).toHaveAttribute("href", "/settings/updates");
    const links = within(screen.getByRole("main")).getAllByRole("link").map((l) => l.getAttribute("href"));
    expect(links.indexOf("/settings/updates")).toBe(links.indexOf("/settings/about") - 1);
  });

  it("hides the Maintenance row from non-admins", async () => {
    renderAt("/settings", false);
    expect(await screen.findByRole("link", { name: "About BoxShip" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Maintenance/ })).not.toBeInTheDocument();
  });

  it("shows the Registries row to non-admins too", async () => {
    renderAt("/settings", false);
    const main = await screen.findByRole("main");
    const row = await within(main).findByRole("link", { name: /Registries/ });
    expect(row).toHaveAttribute("href", "/settings/registries");
    expect(row).toHaveTextContent("Shared registry logins");
  });

  it("redirects to the password page while a password change is required", async () => {
    renderAt("/settings", false, true);
    expect(await screen.findByText("password page")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Settings" })).not.toBeInTheDocument();
  });

  it("signs out from the Account page", async () => {
    const fetch = renderAt("/settings/account");
    await userEvent.click(await within(await screen.findByRole("main")).findByRole("button", { name: "Sign out" }));
    expect(fetch.mock.calls.some(([u]) => String(u) === "/api/auth/logout")).toBe(true);
  });
});

describe("About", () => {
  it("shows the brand panel, the three sections and the footer", async () => {
    renderAt("/settings/about");
    expect(await screen.findByRole("button", { name: "Version 1.2.3" })).toBeInTheDocument();
    expect(screen.getByText("Developed by Fahed Alhammadi")).toBeInTheDocument();
    expect(screen.getByText("© 2026 Fahed Alhammadi")).toBeInTheDocument();
    expect(screen.queryByText(/All rights reserved/)).not.toBeInTheDocument();
    expect(screen.getByText("BoxShip", { selector: "p" })).toBeInTheDocument();
    // The mark on its white tile, and the faint mark behind it.
    const tile = screen.getAllByTestId("boxship-logo").find((t) => t.style.width === "72px");
    expect(tile).toHaveClass("bg-white");
    expect(document.querySelector('img[src="/boxship-mark-512.png"]')).toHaveAttribute("aria-hidden", "true");

    const section = (name: string) => within(screen.getByRole("region", { name }));
    const outside: [string, RegExp, string][] = [
      ["Support", /Help and documentation/, "https://github.com/Fahed-Alhammadi/BoxShip#readme"],
      ["Support", /Send feedback/, "https://github.com/Fahed-Alhammadi/BoxShip/issues"],
      ["Project", /Official website/, "https://fahed-alhammadi.github.io/BoxShip/"],
      ["Project", /Source code/, "https://github.com/Fahed-Alhammadi/BoxShip"],
      ["Project", /What's new/, "https://github.com/Fahed-Alhammadi/BoxShip/releases/tag/v1.2.3"],
      ["Legal", /Privacy policy/, "https://fahed-alhammadi.github.io/BoxShip/privacy.html"],
    ];
    for (const [where, name, href] of outside) {
      const link = section(where).getByRole("link", { name });
      expect(link).toHaveAttribute("href", href);
      expect(link).toHaveAttribute("target", "_blank");
      expect(link).toHaveAttribute("rel", "noopener noreferrer");
    }
    // The website row shows no address.
    expect(screen.queryByText(/github\.io/)).not.toBeInTheDocument();
    const license = section("Legal").getByRole("link", { name: /Software license/ });
    expect(license).toHaveAttribute("href", "/settings/about/license");
    expect(license).toHaveTextContent("MIT");
    expect(section("Legal").getByRole("link", { name: /Third-party licenses/ })).toHaveAttribute(
      "href",
      "/settings/about/licenses",
    );
  });

  it("copies the version number from the capsule", async () => {
    const user = userEvent.setup();
    renderAt("/settings/about");
    const capsule = await screen.findByRole("button", { name: "Version 1.2.3" });
    await user.click(capsule);
    expect(await navigator.clipboard.readText()).toBe("1.2.3");
    expect(screen.getByText("Version 1.2.3 copied")).toHaveAttribute("role", "status");
  });
});
