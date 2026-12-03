import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { TemplatesPage } from "./TemplatesPage";
import { Box, Cloud, Database, Layers, Newspaper, ShieldCheck } from "lucide-react";
import { templateIcon } from "./TemplateTile";
import { nginxTemplate, redisTemplate, templatesResponse, wordpressTemplate } from "./fixtures";
import { AuthContext, type AuthContextValue } from "../../auth/context";
import { jsonResponse, mockFetch, renderWithProviders } from "../../test-utils";
import type { TemplatesResponse } from "../../api/types";

afterEach(() => vi.unstubAllGlobals());

function renderPage(body: TemplatesResponse, isAdmin = false) {
  const fetchFn = mockFetch((url, init) => {
    if (url === "/api/templates") return jsonResponse(200, body);
    if (url === "/api/templates/refresh" && init.method === "POST")
      return jsonResponse(200, { ...body, templates: [...(body.templates ?? []), { ...redisTemplate, id: "dddddddddddd", title: "Fresh app" }] });
    return jsonResponse(404, { error: "not found" });
  });
  const auth = {
    state: { status: "authenticated", user: { id: 1, username: "u", isAdmin } },
  } as unknown as AuthContextValue;
  renderWithProviders(
    <AuthContext.Provider value={auth}>
      <Routes>
        <Route path="/hosts/:hostId/templates" element={<TemplatesPage />} />
      </Routes>
    </AuthContext.Provider>,
    "/hosts/local/templates",
  );
  return fetchFn;
}

describe("TemplatesPage", () => {
  it("lists templates with type badges and links, never loading logos", async () => {
    renderPage(templatesResponse([nginxTemplate, wordpressTemplate]));
    const link = await screen.findByRole("link", { name: /Nginx/ });
    expect(link).toHaveAttribute("href", "/hosts/local/templates/aaaaaaaaaaaa");
    expect(within(link).getByText("Container")).toBeInTheDocument();
    expect(within(screen.getByRole("link", { name: /WordPress/ })).getByText("Stack")).toBeInTheDocument();
    expect(document.querySelectorAll("img")).toHaveLength(0);
  });

  it("filters by search, type and category", async () => {
    const user = userEvent.setup();
    renderPage(templatesResponse([nginxTemplate, wordpressTemplate, redisTemplate]));
    await screen.findByRole("link", { name: /Nginx/ });

    await user.type(screen.getByLabelText("Search templates"), "key-value");
    expect(screen.queryByRole("link", { name: /Nginx/ })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Redis/ })).toBeInTheDocument();
    await user.clear(screen.getByLabelText("Search templates"));

    await user.click(within(screen.getByRole("group", { name: "Filter by type" })).getByRole("button", { name: "Stacks" }));
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(screen.getByRole("link", { name: /WordPress/ })).toBeInTheDocument();
    await user.click(within(screen.getByRole("group", { name: "Filter by type" })).getByRole("button", { name: "All" }));

    const cats = screen.getByRole("group", { name: "Filter by category" });
    await user.click(within(cats).getByRole("button", { name: "Database" }));
    expect(within(cats).getByRole("button", { name: "Database" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(screen.getByRole("link", { name: /Redis/ })).toBeInTheDocument();
    await user.click(within(cats).getByRole("button", { name: "Database" }));
    expect(screen.getAllByRole("link")).toHaveLength(3);

    await user.type(screen.getByLabelText("Search templates"), "nothing like this");
    expect(screen.getByText("No templates match.")).toBeInTheDocument();
  });

  it("shows what the server sends: users never get admin-only templates", async () => {
    // The server filters administrator-only templates for users; the page
    // shows the list as is and marks admin-only ones for admins.
    renderPage(templatesResponse([nginxTemplate]));
    await screen.findByRole("link", { name: /Nginx/ });
    expect(screen.queryByText("Admins only")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Refresh list" })).not.toBeInTheDocument();
  });

  it("lets admins refresh the admin list and shows its errors and skipped count", async () => {
    const user = userEvent.setup();
    const fetchFn = renderPage(
      templatesResponse([nginxTemplate, redisTemplate], {
        source: { url: "https://lists.example.com/t.json", fetchedAt: null, error: "could not fetch the template list: timed out" },
        skipped: 2,
      }),
      true,
    );
    await screen.findByRole("link", { name: /Redis/ });
    expect(screen.getByText("Admins only")).toBeInTheDocument();
    expect(screen.getByRole("note")).toHaveTextContent("could not fetch the template list: timed out");
    expect(screen.getByText(/2 templates were skipped/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Refresh list" }));
    expect(await screen.findByRole("link", { name: /Fresh app/ })).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([u, init]) => u === "/api/templates/refresh" && init?.method === "POST")).toBe(true);
  });
});

describe("TemplatesPage list address", () => {
  it("warns admins when the list address has a query string", async () => {
    renderPage(templatesResponse([nginxTemplate], { source: { url: "https://lists.example.com/t.json?token=abc", fetchedAt: null, error: "" } }), true);
    await screen.findByRole("link", { name: /Nginx/ });
    expect(screen.getByRole("note")).toHaveTextContent("query string");
  });

  it("shows users only what the server sends (the host), without the warning", async () => {
    renderPage(templatesResponse([nginxTemplate], { source: { url: "lists.example.com", fetchedAt: null, error: "" } }));
    await screen.findByRole("link", { name: /Nginx/ });
    expect(screen.queryByRole("note")).not.toBeInTheDocument();
    expect(screen.getByText(/the list at lists.example.com/)).toBeInTheDocument();
  });
});

describe("templateIcon", () => {
  const t = (title: string, categories: string[] | null, type: "container" | "stack" = "container") => ({ title, categories, type });
  it("picks a symbol by a known word in the title, then by category, then by kind", () => {
    expect(templateIcon(t("PostgreSQL", ["Tools"]))).toBe(Database);
    expect(templateIcon(t("WordPress with MariaDB", ["CMS"], "stack"))).toBe(Newspaper);
    expect(templateIcon(t("Nextcloud", ["Storage"], "stack"))).toBe(Cloud);
    expect(templateIcon(t("My app", ["Unknown", "Security"]))).toBe(ShieldCheck);
    expect(templateIcon(t("My app", null))).toBe(Box);
    expect(templateIcon(t("My app", [], "stack"))).toBe(Layers);
  });
});
