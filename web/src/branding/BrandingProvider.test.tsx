import { useEffect } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider, useQueryClient } from "@tanstack/react-query";
import { brandingKey } from "../api/branding";
import type { Branding } from "../api/types";
import { jsonResponse, mockFetch } from "../test-utils";
import { BUILTIN_FAVICON, BrandingProvider } from "./BrandingProvider";
import { BUILTIN_BRANDING, normalizeBranding, useBranding, useBrandingQueryClient } from "./useBranding";

const SHA = "a".repeat(64);

const custom: Branding = {
  appName: "Acme Ops",
  loginBanner: "Authorised use only.",
  accentColor: "#0f766e",
  logo: { url: `/api/branding/logo?v=${SHA}`, width: 120, height: 40 },
  favicon: { url: `/api/branding/favicon?v=${SHA}` },
};

let brandingClient: QueryClient | null = null;
let appClient: QueryClient | null = null;

function Show({ onClients }: { onClients: (branding: QueryClient, app: QueryClient) => void }) {
  const b = useBranding();
  const branding = useBrandingQueryClient();
  const app = useQueryClient();
  useEffect(() => onClients(branding, app), [onClients, branding, app]);
  return <p>name: {b.appName}</p>;
}

function keepClients(branding: QueryClient, app: QueryClient) {
  brandingClient = branding;
  appClient = app;
}

function renderProvider() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <BrandingProvider>
        <Show onClients={keepClients} />
      </BrandingProvider>
    </QueryClientProvider>,
  );
}

const icon = () => document.head.querySelector<HTMLLinkElement>('link[rel~="icon"]');
const icons = () =>
  Array.from(document.head.querySelectorAll<HTMLLinkElement>('link[rel~="icon"]')).map((l) => l.getAttribute("href"));
const accentStyle = () => document.getElementById("bs-branding-accent");

beforeEach(() => {
  document.head.innerHTML =
    '<link rel="icon" type="image/png" sizes="32x32" href="/favicon-32.png" />' +
    '<link rel="icon" type="image/png" sizes="16x16" href="/favicon-16.png" />';
  document.title = "BoxShip";
});
afterEach(() => vi.unstubAllGlobals());

describe("BrandingProvider", () => {
  it("applies the title, favicon and accent, and restores the defaults on reset", async () => {
    mockFetch((url) => (url === "/api/branding" ? jsonResponse(200, custom) : jsonResponse(404, {})));
    renderProvider();

    expect(await screen.findByText("name: Acme Ops")).toBeInTheDocument();
    await waitFor(() => expect(document.title).toBe("Acme Ops"));
    expect(icons()).toEqual([custom.favicon!.url, custom.favicon!.url]);
    expect(icon()?.type).toBe("image/png");
    expect(accentStyle()?.textContent).toContain("--accent:#0f766e");
    expect(accentStyle()?.textContent).toContain(':root[data-theme="dark"]{--accent:#6fada8');

    // Reset (what the settings page does after its changes).
    act(() => brandingClient!.setQueryData(brandingKey, { ...BUILTIN_BRANDING }));
    expect(await screen.findByText("name: BoxShip")).toBeInTheDocument();
    expect(document.title).toBe("BoxShip");
    expect(icons()).toEqual([BUILTIN_FAVICON, "/favicon-16.png"]);
    expect(icon()?.type).toBe("image/png");
    expect(accentStyle()).toBeNull();
  });

  it("keeps the branding when the app's query cache is cleared (sign-out, 401)", async () => {
    mockFetch((url) => (url === "/api/branding" ? jsonResponse(200, custom) : jsonResponse(404, {})));
    renderProvider();
    expect(await screen.findByText("name: Acme Ops")).toBeInTheDocument();
    expect(brandingClient).not.toBe(appClient);
    act(() => appClient!.clear());
    expect(screen.getByText("name: Acme Ops")).toBeInTheDocument();
    expect(document.title).toBe("Acme Ops");
  });

  it("keeps the built-in branding when the server cannot answer", async () => {
    const fetch = mockFetch(() => jsonResponse(500, { error: "boom" }));
    renderProvider();
    await waitFor(() => expect(fetch).toHaveBeenCalledWith("/api/branding", expect.anything()));
    expect(screen.getByText("name: BoxShip")).toBeInTheDocument();
    expect(document.title).toBe("BoxShip");
    expect(icons()).toEqual(["/favicon-32.png", "/favicon-16.png"]);
  });

  it("adds the built-in favicon when the page has no icon link", async () => {
    document.head.innerHTML = "";
    const fetch = mockFetch(() => jsonResponse(500, { error: "boom" }));
    renderProvider();
    await waitFor(() => expect(fetch).toHaveBeenCalledWith("/api/branding", expect.anything()));
    expect(icons()).toEqual([BUILTIN_FAVICON]);
    expect(BUILTIN_FAVICON).toBe("/favicon-32.png");
  });
});

describe("normalizeBranding", () => {
  it("keeps only well-formed values", () => {
    const bad = {
      appName: "  ",
      loginBanner: 42,
      accentColor: "#123456;}body{display:none}",
      logo: { url: "https://evil.example/x.png", width: 10, height: 10 },
      favicon: { url: "javascript:alert(1)" },
    } as unknown as Branding;
    expect(normalizeBranding(bad)).toEqual(BUILTIN_BRANDING);
    expect(normalizeBranding({ ...custom, logo: { ...custom.logo!, width: 0 } }).logo).toBeNull();
    expect(normalizeBranding({ ...custom, accentColor: "#0F766E" })).toEqual(custom);
    expect(normalizeBranding(null)).toEqual(BUILTIN_BRANDING);
  });
});
