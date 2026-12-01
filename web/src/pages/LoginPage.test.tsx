import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { AuthProvider } from "../auth/AuthProvider";
import { BrandingProvider } from "../branding/BrandingProvider";
import { LoginPage } from "./LoginPage";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

async function submitCredentials(user = userEvent.setup()) {
  await user.type(await screen.findByLabelText("Username"), "admin");
  await user.type(screen.getByLabelText("Password"), "wrong-password");
  await user.click(screen.getByRole("button", { name: "Sign in" }));
  return user;
}

function renderLogin(handler: Handler) {
  const fetch = mockFetch((url, init) => {
    if (url === "/api/auth/me") return jsonResponse(401, { error: "not signed in" });
    return handler(url, init);
  });
  renderWithProviders(
    <AuthProvider>
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route path="/" element={<p>home page</p>} />
      </Routes>
    </AuthProvider>,
    "/login",
  );
  return fetch;
}

function simpleLogin(loginStatus: number, loginBody: unknown) {
  return renderLogin((url) => {
    if (url === "/api/auth/login") return jsonResponse(loginStatus, loginBody);
    return jsonResponse(404, { error: "not found" });
  });
}

const session = { user: { id: 1, username: "admin", isAdmin: true }, csrfToken: "t" };
const challenge = { twoFactor: { challenge: "ch-1", expiresIn: 300 } };

function body(init: RequestInit): Record<string, unknown> {
  return JSON.parse(String(init.body)) as Record<string, unknown>;
}

describe("LoginPage", () => {
  it("shows BoxShip with the built-in branding", async () => {
    simpleLogin(401, { error: "x" });
    expect(await screen.findByRole("heading", { name: "BoxShip" })).toHaveClass("sr-only");
    const wordmark = screen.getByTestId("boxship-wordmark");
    const [light, dark] = Array.from(wordmark.querySelectorAll("img"));
    expect(light).toHaveAttribute("src", "/boxship-logo.png");
    expect(light).toHaveClass("dark:hidden");
    expect(dark).toHaveAttribute("src", "/boxship-logo-white.png");
    expect(dark).toHaveClass("hidden", "dark:block");
    expect(screen.queryByTestId("boxship-logo")).toBeNull();
  });

  it("shows server error message on 401", async () => {
    simpleLogin(401, { error: "invalid username or password" });
    await submitCredentials();
    expect(await screen.findByRole("alert")).toHaveTextContent("invalid username or password");
  });

  it("shows rate-limit message on 429", async () => {
    simpleLogin(429, { error: "too many failed attempts, try again later" });
    await submitCredentials();
    expect(await screen.findByRole("alert")).toHaveTextContent("too many failed attempts, try again later");
  });

  it("signs in directly without two-factor", async () => {
    simpleLogin(200, session);
    await submitCredentials();
    expect(await screen.findByText("home page")).toBeInTheDocument();
  });

  it("asks for a code after the password when two-factor is on", async () => {
    const fetch = renderLogin((url, init) => {
      if (url === "/api/auth/login") return jsonResponse(200, challenge);
      if (url === "/api/auth/login/2fa") {
        return body(init).code === "123456" ? jsonResponse(200, session) : jsonResponse(401, { error: "wrong code" });
      }
      return jsonResponse(404, { error: "not found" });
    });
    const user = await submitCredentials();
    const code = await screen.findByLabelText("Code");
    expect(code).toHaveAttribute("inputmode", "numeric");
    expect(code).toHaveAttribute("autocomplete", "one-time-code");

    await user.type(code, "000000");
    await user.click(screen.getByRole("button", { name: "Verify" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("wrong code");

    await user.clear(screen.getByLabelText("Code"));
    await user.type(screen.getByLabelText("Code"), "12a3456");
    await user.click(screen.getByRole("button", { name: "Verify" }));
    expect(await screen.findByText("home page")).toBeInTheDocument();
    const second = fetch.mock.calls.filter(([u]) => String(u) === "/api/auth/login/2fa");
    expect(body(second[1][1] as RequestInit)).toEqual({ challenge: "ch-1", code: "123456" });
  });

  it("accepts a recovery code instead", async () => {
    const fetch = renderLogin((url) => {
      if (url === "/api/auth/login") return jsonResponse(200, challenge);
      if (url === "/api/auth/login/2fa") return jsonResponse(200, session);
      return jsonResponse(404, { error: "not found" });
    });
    const user = await submitCredentials();
    await user.click(await screen.findByRole("button", { name: "Use a recovery code instead" }));
    await user.type(screen.getByLabelText("Recovery code"), "abcd-efgh-ij");
    await user.click(screen.getByRole("button", { name: "Verify" }));
    expect(await screen.findByText("home page")).toBeInTheDocument();
    const call = fetch.mock.calls.find(([u]) => String(u) === "/api/auth/login/2fa");
    expect(body(call?.[1] as RequestInit)).toEqual({ challenge: "ch-1", recoveryCode: "abcd-efgh-ij" });
  });

  it("goes back to the password step when the sign-in expired", async () => {
    renderLogin((url) => {
      if (url === "/api/auth/login") return jsonResponse(200, challenge);
      if (url === "/api/auth/login/2fa") return jsonResponse(401, { error: "sign-in expired, start again" });
      return jsonResponse(404, { error: "not found" });
    });
    const user = await submitCredentials();
    await user.type(await screen.findByLabelText("Code"), "123456");
    await user.click(screen.getByRole("button", { name: "Verify" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Sign-in expired");
    expect(screen.getByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  it("has a back link from the code step", async () => {
    simpleLogin(200, challenge);
    const user = await submitCredentials();
    await user.click(await screen.findByRole("button", { name: "‹ Back" }));
    expect(screen.getByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });
});

describe("LoginPage branding", () => {
  function renderBranded(branding: unknown) {
    mockFetch((url) => {
      if (url === "/api/auth/me") return jsonResponse(401, { error: "not signed in" });
      if (url === "/api/branding") return jsonResponse(200, branding);
      return jsonResponse(404, { error: "not found" });
    });
    renderWithProviders(
      <BrandingProvider>
        <AuthProvider>
          <Routes>
            <Route path="/login" element={<LoginPage />} />
          </Routes>
        </AuthProvider>
      </BrandingProvider>,
      "/login",
    );
  }

  const logoUrl = "/api/branding/logo?v=" + "c".repeat(64);

  it("shows the custom name, logo and banner", async () => {
    renderBranded({
      appName: "Acme Ops",
      loginBanner: "Authorised use only.\nCall 4242 for help.",
      accentColor: "#0f766e",
      logo: { url: logoUrl, width: 128, height: 128 },
      favicon: null,
    });
    expect(await screen.findByRole("heading", { name: "Acme Ops" })).toBeInTheDocument();
    const banner = screen.getByTestId("login-banner");
    expect(banner.textContent).toBe("Authorised use only.\nCall 4242 for help.");
    expect(banner).toHaveClass("whitespace-pre-line");
    const img = document.querySelector(`img[src="${logoUrl}"]`);
    expect(img).toHaveAttribute("height", "64");
    expect(screen.queryByTestId("boxship-wordmark")).toBeNull();
    expect(img).toHaveAttribute("alt", "");
  });

  it("renders a banner with markup as literal text", async () => {
    const evil = '<img src=x onerror=alert(1)><script>alert(2)</script><a href="https://evil.example">x</a>';
    renderBranded({ appName: "<b>Acme</b>", loginBanner: evil, accentColor: "", logo: null, favicon: null });
    expect(await screen.findByRole("heading", { name: "<b>Acme</b>" })).toBeInTheDocument();
    expect(screen.getByTestId("login-banner").textContent).toBe(evil);
    expect(document.querySelector('img[src="x"]')).toBeNull();
    expect(document.body.querySelector("script")).toBeNull();
    expect(document.querySelector("a[href]")).toBeNull();
    expect(document.querySelector("b")).toBeNull();
  });

  it("shows no banner block when the banner is empty", async () => {
    renderBranded({ appName: "Acme", loginBanner: "", accentColor: "", logo: null, favicon: null });
    expect(await screen.findByRole("heading", { name: "Acme" })).not.toHaveClass("sr-only");
    expect(screen.queryByTestId("login-banner")).toBeNull();
    // A custom name keeps the mark and shows the name as text, never the BoxShip wordmark.
    expect(screen.getByTestId("boxship-logo")).toBeInTheDocument();
    expect(screen.queryByTestId("boxship-wordmark")).toBeNull();
  });
});
