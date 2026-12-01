import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import type { User } from "../../api/types";
import { AuthProvider } from "../../auth/AuthProvider";
import { Layout } from "../../components/Layout";
import { jsonResponse, mockFetch, renderWithProviders, type Handler } from "../../test-utils";
import { AccountPage } from "../AccountPage";
import { ChangePasswordPage } from "./ChangePasswordPage";
import { TwoFactorPage } from "./TwoFactorPage";

afterEach(() => vi.unstubAllGlobals());

const base: User = { id: 2, username: "bob", isAdmin: false, mustChangePassword: false, twoFactorEnabled: false, recoveryCodesLeft: 0 };

function renderAt(route: string, user: Partial<User>, handler: Handler) {
  let me: User = { ...base, ...user };
  const fetch = mockFetch((url, init) => {
    if (url === "/api/auth/me") return jsonResponse(200, { user: me, csrfToken: "t" });
    if (url === "/api/health") return jsonResponse(200, { status: "ok", version: "1.2.3" });
    const r = handler(url, init);
    return r;
  });
  const setMe = (u: Partial<User>) => {
    me = { ...me, ...u };
  };
  renderWithProviders(
    <AuthProvider>
      <Routes>
        <Route path="/login" element={<p>login page</p>} />
        <Route element={<Layout />}>
          <Route path="/" element={<p>home page</p>} />
          <Route path="/settings/account" element={<AccountPage />} />
          <Route path="/settings/account/password" element={<ChangePasswordPage />} />
          <Route path="/settings/account/two-factor" element={<TwoFactorPage />} />
        </Route>
      </Routes>
    </AuthProvider>,
    route,
  );
  return { fetch, setMe };
}

function body(init: RequestInit): Record<string, unknown> {
  return JSON.parse(String(init.body)) as Record<string, unknown>;
}

const notFound = () => jsonResponse(404, { error: "not found" });

describe("ChangePasswordPage", () => {
  it("is the forced-change landing without a back link", async () => {
    const { fetch, setMe } = renderAt("/settings/account", { mustChangePassword: true }, (url, init) => {
      if (url === "/api/account/password") {
        setMe({ mustChangePassword: false });
        expect(body(init)).toEqual({ current: "the admin's password", new: "my own new password" });
        return jsonResponse(200, { user: { ...base, mustChangePassword: false }, csrfToken: "t" });
      }
      return notFound();
    });
    expect(await screen.findByRole("heading", { name: "Change password" })).toBeInTheDocument();
    expect(screen.getByText(/An administrator set the password/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Account/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign out" })).toBeInTheDocument();

    const user = userEvent.setup();
    await user.type(screen.getByLabelText("Current password"), "the admin's password");
    await user.type(screen.getByLabelText("New password"), "my own new password");
    await user.type(screen.getByLabelText("Confirm new password"), "my own new password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByText("home page")).toBeInTheDocument();
    expect(fetch.mock.calls.some(([u]) => String(u) === "/api/account/password")).toBe(true);
  });

  it("checks length and confirmation before sending", async () => {
    const { fetch } = renderAt("/settings/account/password", {}, notFound);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Current password"), "current password");
    await user.type(screen.getByLabelText("New password"), "short");
    await user.type(screen.getByLabelText("Confirm new password"), "short");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("at least 12");
    await user.clear(screen.getByLabelText("New password"));
    await user.type(screen.getByLabelText("New password"), "long enough password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("do not match");
    expect(fetch.mock.calls.some(([u]) => String(u) === "/api/account/password")).toBe(false);
    expect(screen.getByRole("link", { name: /Account/ })).toBeInTheDocument();
  });

  it("shows a wrong current password on its field", async () => {
    renderAt("/settings/account/password", {}, (url) =>
      url === "/api/account/password" ? jsonResponse(400, { error: "wrong password", field: "current" }) : notFound(),
    );
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Current password"), "not my password");
    await user.type(screen.getByLabelText("New password"), "long enough password");
    await user.type(screen.getByLabelText("Confirm new password"), "long enough password");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("wrong password");
    expect(screen.getByLabelText("Current password")).toHaveAttribute("aria-invalid", "true");
  });
});

describe("TwoFactorPage", () => {
  const codes = Array.from({ length: 10 }, (_, i) => `aaaa-bbbb-c${"234567ab"[i % 8]}`).map((c, i) => c + i);

  it("sets up with the QR code and shows the recovery codes once", async () => {
    const { setMe } = renderAt("/settings/account/two-factor", {}, (url, init) => {
      if (url === "/api/account/two-factor/setup") {
        expect(body(init)).toEqual({ password: "my password!!" });
        return jsonResponse(200, { secret: "JBSWY3DPEHPK3PXP", uri: "otpauth://totp/x", qr: "data:image/png;base64,iVBORw0KGgo=" });
      }
      if (url === "/api/account/two-factor/enable") {
        expect(body(init)).toEqual({ code: "654321" });
        setMe({ twoFactorEnabled: true, recoveryCodesLeft: 10 });
        return jsonResponse(200, { recoveryCodes: codes });
      }
      return notFound();
    });
    const user = userEvent.setup();
    expect(await screen.findByText("Off")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Set up" }));
    await user.type(screen.getByLabelText("Password"), "my password!!");
    await user.click(screen.getByRole("button", { name: "Continue" }));

    const img = await screen.findByRole("img", { name: "QR code for your authenticator app" });
    expect(img).toHaveAttribute("src", "data:image/png;base64,iVBORw0KGgo=");
    expect(screen.getByLabelText("Setup key")).toHaveTextContent("JBSW Y3DP EHPK 3PXP");

    await user.type(screen.getByLabelText("Code"), "654321");
    await user.click(screen.getByRole("button", { name: "Turn on" }));
    const list = await screen.findByRole("list", { name: "Recovery codes" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(10);
    expect(list).toHaveTextContent(codes[0]);

    await user.click(screen.getByRole("button", { name: "I saved them" }));
    expect(await screen.findByText("On")).toBeInTheDocument();
    expect(screen.getByText("10 recovery codes left.")).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Recovery codes" })).not.toBeInTheDocument();
  });

  it("turns off with password and code", async () => {
    const { setMe } = renderAt("/settings/account/two-factor", { twoFactorEnabled: true, recoveryCodesLeft: 2 }, (url, init) => {
      if (url === "/api/account/two-factor/disable") {
        if (body(init).code !== "123456") return jsonResponse(400, { error: "wrong code", field: "code" });
        setMe({ twoFactorEnabled: false, recoveryCodesLeft: 0 });
        return new Response(null, { status: 204 });
      }
      return notFound();
    });
    const user = userEvent.setup();
    expect(await screen.findByText("2 recovery codes left.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Turn off" }));
    await user.type(screen.getByLabelText("Password"), "my password!!");
    await user.type(screen.getByLabelText("Authenticator code or recovery code"), "000000");
    await user.click(screen.getByRole("button", { name: "Turn off" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("wrong code");
    await user.clear(screen.getByLabelText("Authenticator code or recovery code"));
    await user.type(screen.getByLabelText("Authenticator code or recovery code"), "123456");
    await user.click(screen.getByRole("button", { name: "Turn off" }));
    expect(await screen.findByText("Off")).toBeInTheDocument();
  });

  it("regenerates recovery codes", async () => {
    renderAt("/settings/account/two-factor", { twoFactorEnabled: true, recoveryCodesLeft: 1 }, (url) =>
      url === "/api/account/two-factor/recovery-codes" ? jsonResponse(200, { recoveryCodes: codes }) : notFound(),
    );
    const user = userEvent.setup();
    expect(await screen.findByText("1 recovery code left.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "New recovery codes" }));
    await user.type(screen.getByLabelText("Password"), "my password!!");
    await user.type(screen.getByLabelText("Authenticator code or recovery code"), "123456");
    await user.click(screen.getByRole("button", { name: "Get new codes" }));
    expect(await screen.findByRole("list", { name: "Recovery codes" })).toHaveTextContent(codes[9]);
  });
});

describe("AccountPage", () => {
  it("lists password, two-factor, sign out, then delete account last", async () => {
    renderAt("/settings/account", { twoFactorEnabled: true }, notFound);
    expect(await screen.findByRole("link", { name: /Change password/ })).toHaveAttribute("href", "/settings/account/password");
    expect(screen.getByRole("link", { name: /Two-factor authentication.*On/ })).toHaveAttribute(
      "href",
      "/settings/account/two-factor",
    );
    const buttons = within(screen.getByRole("main")).getAllByRole("button");
    expect(buttons).toHaveLength(2);
    expect(buttons[0]).toHaveAccessibleName("Sign out");
    expect(buttons[1]).toHaveAccessibleName("Delete account");
  });

  it("deletes the account with password and code, then goes to sign-in", async () => {
    const { fetch } = renderAt("/settings/account", { twoFactorEnabled: true }, (url, init) => {
      if (url === "/api/account" && init.method === "DELETE") {
        expect(body(init)).toEqual({ password: "my password!!", code: "123456" });
        return new Response(null, { status: 204 });
      }
      return notFound();
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Delete account" }));
    const dialog = screen.getByRole("dialog", { name: "Delete account" });
    const submit = within(dialog).getByRole("button", { name: "Delete account" });
    expect(submit).toBeDisabled();
    await user.type(within(dialog).getByLabelText("Password"), "my password!!");
    await user.type(within(dialog).getByLabelText("Authenticator code or recovery code"), "123456");
    await user.click(submit);
    expect(await screen.findByText("login page")).toBeInTheDocument();
    expect(fetch.mock.calls.some(([u, i]) => String(u) === "/api/account" && i?.method === "DELETE")).toBe(true);
  });

  it("keeps the last admin with the server's message", async () => {
    renderAt("/settings/account", { isAdmin: true }, (url) =>
      url === "/api/account"
        ? jsonResponse(409, { error: "you are the only administrator: make another user an administrator first" })
        : notFound(),
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Delete account" }));
    const dialog = screen.getByRole("dialog", { name: "Delete account" });
    expect(within(dialog).queryByLabelText("Authenticator code or recovery code")).not.toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Password"), "my password!!");
    await user.click(within(dialog).getByRole("button", { name: "Delete account" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("only administrator");
    expect(within(dialog).getByRole("button", { name: "Delete account" })).toBeDisabled();
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
