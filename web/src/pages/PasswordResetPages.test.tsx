import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { AuthProvider } from "../auth/AuthProvider";
import { ForgotPasswordPage, RESET_LINK_SENT } from "./ForgotPasswordPage";
import { ResetPasswordPage } from "./ResetPasswordPage";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../test-utils";

afterEach(() => vi.unstubAllGlobals());

function renderAt(route: string, handler: Handler) {
  const fetch = mockFetch((url, init) => {
    if (url === "/api/auth/me") return jsonResponse(401, { error: "not signed in" });
    return handler(url, init);
  });
  renderWithProviders(
    <AuthProvider>
      <Routes>
        <Route path="/login" element={<p>login page</p>} />
        <Route path="/forgot-password" element={<ForgotPasswordPage />} />
        <Route path="/reset-password" element={<ResetPasswordPage />} />
      </Routes>
    </AuthProvider>,
    route,
  );
  return fetch;
}

function body(init: RequestInit | undefined): Record<string, unknown> {
  return JSON.parse(String(init?.body)) as Record<string, unknown>;
}

const noContent = () => new Response(null, { status: 204 });

describe("ForgotPasswordPage", () => {
  // The page must not tell a known account from an unknown one, whatever the server answers.
  it.each([
    ["the server accepted the request", noContent],
    ["the server failed", () => jsonResponse(500, { error: "no such user" })],
  ])("shows the same message when %s", async (_, answer) => {
    const fetch = renderAt("/forgot-password", (url) => (url === "/api/auth/forgot" ? answer() : jsonResponse(404, {})));
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Username"), " dana ");
    await user.click(screen.getByRole("button", { name: "Send reset link" }));

    expect(await screen.findByRole("status")).toHaveTextContent(RESET_LINK_SENT);
    expect(RESET_LINK_SENT).toBe("If that account has an email address, a reset link is on its way. It works for one hour.");
    expect(screen.queryByText("no such user")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Username")).not.toBeInTheDocument();
    const call = fetch.mock.calls.find(([u]) => String(u) === "/api/auth/forgot")!;
    expect(call[1]?.method).toBe("POST");
    expect(body(call[1])).toEqual({ username: "dana" });

    await user.click(screen.getByRole("link", { name: "Back to sign in" }));
    expect(await screen.findByText("login page")).toBeInTheDocument();
  });

  it("says so when there were too many requests", async () => {
    renderAt("/forgot-password", () => jsonResponse(429, { error: "too many requests" }));
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Username"), "dana");
    await user.click(screen.getByRole("button", { name: "Send reset link" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Too many requests");
    expect(screen.getByLabelText("Username")).toBeInTheDocument();
  });
});

describe("ResetPasswordPage", () => {
  it("sets the new password with the token from the link, then leads to sign-in", async () => {
    const fetch = renderAt("/reset-password#token=tok-123", (url) =>
      url === "/api/auth/reset" ? noContent() : jsonResponse(404, {}),
    );
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "short");
    await user.type(screen.getByLabelText("Confirm new password"), "short");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Use at least 12 characters.");

    await user.clear(screen.getByLabelText("New password"));
    await user.type(screen.getByLabelText("New password"), "my own new password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(screen.getByRole("alert")).toHaveTextContent("The passwords do not match.");
    expect(fetch.mock.calls.some(([u]) => String(u) === "/api/auth/reset")).toBe(false);

    await user.clear(screen.getByLabelText("Confirm new password"));
    await user.type(screen.getByLabelText("Confirm new password"), "my own new password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Password changed. Sign in with your new password.");
    const call = fetch.mock.calls.find(([u]) => String(u) === "/api/auth/reset")!;
    expect(body(call[1])).toEqual({ token: "tok-123", password: "my own new password" });

    await user.click(screen.getByRole("link", { name: "Sign in" }));
    expect(await screen.findByText("login page")).toBeInTheDocument();
  });

  it("shows the server's error for the password and keeps the form", async () => {
    renderAt("/reset-password#token=tok-123", () => jsonResponse(400, { error: "choose a password, not the example value", field: "password" }));
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "my own new password");
    await user.type(screen.getByLabelText("Confirm new password"), "my own new password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("not the example value");
    expect(screen.getByLabelText("New password")).toHaveAttribute("aria-invalid", "true");
  });

  it("explains an expired or used link and offers a new one", async () => {
    renderAt("/reset-password#token=old", () =>
      jsonResponse(400, { error: "this link is no longer valid; ask for a new one", field: "token" }),
    );
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "my own new password");
    await user.type(screen.getByLabelText("Confirm new password"), "my own new password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("heading", { name: "This link is no longer valid" })).toBeInTheDocument();
    expect(screen.queryByLabelText("New password")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Ask for a new link" })).toHaveAttribute("href", "/forgot-password");
  });

  it("explains a link without a token", async () => {
    const fetch = renderAt("/reset-password", () => jsonResponse(404, {}));
    expect(await screen.findByRole("heading", { name: "This link is no longer valid" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Ask for a new link" })).toHaveAttribute("href", "/forgot-password");
    expect(fetch.mock.calls.some(([u]) => String(u) === "/api/auth/reset")).toBe(false);
  });
});
