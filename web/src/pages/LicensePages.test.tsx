import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { LicensePage, ThirdPartyLicensesPage } from "./LicensePages";
import { mockFetch, renderWithProviders } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

function text(body: string, type = "text/plain; charset=utf-8") {
  return new Response(body, { status: 200, headers: { "Content-Type": type } });
}

describe("License pages", () => {
  it("shows BoxShip's own MIT license from the bundle", () => {
    renderWithProviders(
      <Routes>
        <Route path="/settings/about/license" element={<LicensePage />} />
      </Routes>,
      "/settings/about/license",
    );
    expect(screen.getByRole("heading", { name: "Software license" })).toBeInTheDocument();
    expect(screen.getByText(/Permission is hereby granted, free of charge/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /About/ })).toHaveAttribute("href", "/settings/about");
  });

  it("shows the web and server notices, and says when a build has none", async () => {
    mockFetch((url) => {
      if (url === "/licenses/web.txt") return text("react 19.3.1\nLicense: MIT");
      // A build without go.txt: the UI answers with index.html.
      if (url === "/licenses/go.txt") return text("<!doctype html>", "text/html; charset=utf-8");
      return new Response(null, { status: 404 });
    });
    renderWithProviders(
      <Routes>
        <Route path="/settings/about/licenses" element={<ThirdPartyLicensesPage />} />
      </Routes>,
      "/settings/about/licenses",
    );
    expect(await screen.findByText(/react 19\.3\.1/)).toBeInTheDocument();
    expect(await screen.findByText(/This build does not include them/)).toBeInTheDocument();
  });
});
