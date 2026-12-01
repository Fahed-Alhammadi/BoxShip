import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import type { Branding } from "../../api/types";
import { AuthProvider } from "../../auth/AuthProvider";
import { jpegHeader, pngHeader } from "../../branding/testImages";
import { BrandingContext, BUILTIN_BRANDING } from "../../branding/useBranding";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../../test-utils";
import { AboutPage } from "../AboutPage";
import { BrandingPage, checkImageFile } from "./BrandingPage";

afterEach(() => vi.unstubAllGlobals());

const SHA = "d".repeat(64);
const saved: Branding = {
  appName: "Acme Ops",
  loginBanner: "Authorised use only.",
  accentColor: "#0f766e",
  logo: { url: `/api/branding/logo?v=${SHA}`, width: 120, height: 40 },
  favicon: null,
};

function renderPage(handler: Handler, isAdmin = true) {
  const fetch = mockFetch((url, init) => {
    if (url === "/api/auth/me") return jsonResponse(200, { user: { id: 1, username: "admin", isAdmin }, csrfToken: "t" });
    return handler(url, init);
  });
  renderWithProviders(
    <AuthProvider>
      <BrandingPage />
    </AuthProvider>,
    "/settings/branding",
  );
  return fetch;
}

function calls(fetch: ReturnType<typeof mockFetch>, method: string, url: string) {
  return fetch.mock.calls.filter(([u, i]) => String(u) === url && ((i as RequestInit | undefined)?.method ?? "GET") === method);
}

function bodyOf(init: unknown): Record<string, unknown> {
  return JSON.parse(String((init as RequestInit).body)) as Record<string, unknown>;
}

function fileOf(bytes: Uint8Array | string, name: string, type: string): File {
  return new File([bytes as BlobPart], name, { type });
}

describe("BrandingPage", () => {
  it("is for administrators only", async () => {
    const fetch = renderPage(() => jsonResponse(200, saved), false);
    expect(await screen.findByText("Only administrators can change the branding.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Branding" })).toBeInTheDocument();
    expect(screen.queryByLabelText("App name")).toBeNull();
    expect(calls(fetch, "GET", "/api/branding")).toHaveLength(0);
  });

  it("loads, previews live and saves the text", async () => {
    const fetch = renderPage((url, init) => {
      if (url === "/api/branding" && init.method === "PUT") return jsonResponse(200, { ...saved, ...bodyOf(init) });
      if (url === "/api/branding") return jsonResponse(200, saved);
      return jsonResponse(404, { error: "not found" });
    });
    const user = userEvent.setup();
    const name = await screen.findByLabelText("App name");
    expect(name).toHaveValue("Acme Ops");
    expect(screen.getByLabelText("Banner")).toHaveValue("Authorised use only.");
    expect(screen.getByLabelText("Accent colour")).toHaveValue("#0f766e");

    await user.clear(name);
    await user.type(name, "Night Shift");
    await user.clear(screen.getByLabelText("Banner"));
    await user.type(screen.getByLabelText("Banner"), "Line one{Enter}<b>not bold</b>");

    // Both previews (light and dark) follow the form before saving.
    const preview = screen.getByRole("complementary", { name: "Preview" });
    expect(within(preview).getAllByText("Night Shift").length).toBeGreaterThanOrEqual(2);
    const banners = within(preview).getAllByTestId("login-banner");
    expect(banners).toHaveLength(2);
    expect(banners[0].textContent).toBe("Line one\n<b>not bold</b>");
    expect(preview.querySelector("b")).toBeNull();
    expect(screen.getByText(/2\/10 lines/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Branding saved.")).toBeInTheDocument();
    const put = calls(fetch, "PUT", "/api/branding");
    expect(put).toHaveLength(1);
    expect(bodyOf(put[0][1])).toEqual({
      appName: "Night Shift",
      loginBanner: "Line one\n<b>not bold</b>",
      accentColor: "#0f766e",
    });
  });

  it("shows the server's refusal under the field", async () => {
    renderPage((url, init) => {
      if (url === "/api/branding" && init.method === "PUT") {
        return jsonResponse(400, { field: "appName", error: "name must not contain control, formatting or direction characters" });
      }
      if (url === "/api/branding") return jsonResponse(200, saved);
      return jsonResponse(404, {});
    });
    const user = userEvent.setup();
    const name = await screen.findByLabelText("App name");
    await user.clear(name);
    await user.type(name, "Evil");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("name must not contain control, formatting or direction characters")).toBeInTheDocument();
    expect(name).toHaveAttribute("aria-invalid", "true");
  });

  it("warns about a low-contrast colour and refuses a malformed one", async () => {
    renderPage(() => jsonResponse(200, { ...saved, accentColor: "" }));
    const user = userEvent.setup();
    const hex = await screen.findByLabelText("Accent colour");
    expect(hex).toHaveValue("");
    await user.type(hex, "#facc15");
    expect(screen.getByRole("status")).toHaveTextContent(/Low contrast.*light backgrounds/);
    await user.clear(hex);
    await user.type(hex, "#12");
    expect(screen.getByText(/six hex digits/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.clear(hex);
    await user.type(hex, "#1d4ed8");
    expect(screen.queryByText(/Low contrast/)).toBeNull();
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
  });

  it("resets everything to BoxShip after confirming", async () => {
    const fetch = renderPage((url, init) => {
      if (url === "/api/branding" && init.method === "PUT") return jsonResponse(200, BUILTIN_BRANDING);
      if (url === "/api/branding") return jsonResponse(200, saved);
      if (init.method === "DELETE") return new Response(null, { status: 204 });
      return jsonResponse(404, {});
    });
    const user = userEvent.setup();
    await screen.findByLabelText("App name");
    await user.click(screen.getByRole("button", { name: "Reset to BoxShip" }));
    const dialog = screen.getByRole("dialog", { name: "Reset to BoxShip?" });
    await user.click(within(dialog).getByRole("button", { name: "Reset" }));
    expect(await screen.findByText("Branding reset to BoxShip.")).toBeInTheDocument();
    expect(bodyOf(calls(fetch, "PUT", "/api/branding")[0][1])).toEqual({ appName: "", loginBanner: "", accentColor: "" });
    expect(calls(fetch, "DELETE", "/api/branding/logo")).toHaveLength(1);
    expect(calls(fetch, "DELETE", "/api/branding/favicon")).toHaveLength(1);
    expect(screen.getByLabelText("App name")).toHaveValue("BoxShip");
  });

  it("refuses SVG and wrong sizes before uploading", async () => {
    const fetch = renderPage(() => jsonResponse(200, { ...saved, logo: null }));
    const logo = await screen.findByLabelText("Logo");
    const svg = '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>';
    fireEvent.change(logo, { target: { files: [fileOf(svg, "logo.png", "image/png")] } });
    expect(await screen.findByText(/Use a PNG or JPEG image \(SVG is not accepted/)).toBeInTheDocument();

    const favicon = screen.getByLabelText("Browser tab icon");
    fireEvent.change(favicon, { target: { files: [fileOf(pngHeader(64, 32), "f.png", "image/png")] } });
    expect(await screen.findByText(/must be square/)).toBeInTheDocument();
    fireEvent.change(logo, { target: { files: [fileOf(pngHeader(2000, 100), "l.png", "image/png")] } });
    expect(await screen.findByText(/16 to 1024 pixels/)).toBeInTheDocument();
    expect(fetch.mock.calls.some(([, i]) => (i as RequestInit | undefined)?.method === "PUT")).toBe(false);
  });

  it("previews a chosen image, uploads it with its real type and shows server errors", async () => {
    let fail = false;
    const fetch = renderPage((url, init) => {
      if (url === "/api/branding/logo" && init.method === "PUT") {
        return fail
          ? jsonResponse(400, { error: "the image could not be read; it may be damaged" })
          : jsonResponse(200, { url: `/api/branding/logo?v=${"e".repeat(64)}`, width: 64, height: 64 });
      }
      if (url === "/api/branding") return jsonResponse(200, { ...saved, logo: null });
      return jsonResponse(404, {});
    });
    const user = userEvent.setup();
    const logo = await screen.findByLabelText("Logo");
    // A JPEG named .png with no browser type: the bytes decide.
    fireEvent.change(logo, { target: { files: [fileOf(jpegHeader(64, 64), "logo.png", "")] } });
    expect(await screen.findByText("not uploaded yet")).toBeInTheDocument();
    const preview = screen.getByRole("complementary", { name: "Preview" });
    expect(preview.querySelector('img[src^="data:image/jpeg;base64,"]')).not.toBeNull();

    await user.click(screen.getByRole("button", { name: "Upload" }));
    await waitFor(() => expect(calls(fetch, "PUT", "/api/branding/logo")).toHaveLength(1));
    const init = calls(fetch, "PUT", "/api/branding/logo")[0][1] as RequestInit;
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("image/jpeg");
    expect((init.headers as Record<string, string>)["X-CSRF-Token"]).toBe("t");
    await waitFor(() => expect(screen.queryByText("not uploaded yet")).toBeNull());
    await waitFor(() => expect(calls(fetch, "GET", "/api/branding").length).toBeGreaterThanOrEqual(2));

    fail = true;
    fireEvent.change(logo, { target: { files: [fileOf(pngHeader(64, 64), "logo.png", "image/png")] } });
    await user.click(await screen.findByRole("button", { name: "Upload" }));
    expect(await screen.findByText("the image could not be read; it may be damaged")).toBeInTheDocument();
  });

  it("removes a stored image", async () => {
    const fetch = renderPage((url, init) => {
      if (init.method === "DELETE") return new Response(null, { status: 204 });
      if (url === "/api/branding") return jsonResponse(200, saved);
      return jsonResponse(404, {});
    });
    const user = userEvent.setup();
    await screen.findByLabelText("Logo");
    await user.click(screen.getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(calls(fetch, "DELETE", "/api/branding/logo")).toHaveLength(1));
    expect(calls(fetch, "DELETE", "/api/branding/favicon")).toHaveLength(0);
  });

  it("checks image limits", () => {
    expect(checkImageFile("logo", 1000, 200, 50)).toBeNull();
    expect(checkImageFile("logo", 2 << 20, 200, 50)).toMatch(/1024 KiB/);
    expect(checkImageFile("logo", 1000, 15, 50)).toMatch(/16 to 1024/);
    expect(checkImageFile("favicon", 1000, 32, 32)).toBeNull();
    expect(checkImageFile("favicon", 1000, 32, 16)).toMatch(/square/);
    expect(checkImageFile("favicon", 300 << 10, 32, 32)).toMatch(/256 KiB/);
  });
});

describe("About with custom branding", () => {
  it("still names BoxShip", async () => {
    mockFetch((url) => (url === "/api/health" ? jsonResponse(200, { status: "ok", version: "0.5.0" }) : jsonResponse(404, {})));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <BrandingContext.Provider value={saved}>
          <MemoryRouter>
            <AboutPage />
          </MemoryRouter>
        </BrandingContext.Provider>
      </QueryClientProvider>,
    );
    expect(screen.getByRole("heading", { name: "About BoxShip" })).toBeInTheDocument();
    expect(screen.getByText("BoxShip", { selector: "p" })).toBeInTheDocument();
    expect(screen.queryByText("Acme Ops")).toBeNull();
    expect(await screen.findByText("Version 0.5.0")).toBeInTheDocument();
  });
});
