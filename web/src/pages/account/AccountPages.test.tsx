import { formatDay } from "../../format";
import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import type { User } from "../../api/types";
import { AuthProvider } from "../../auth/AuthProvider";
import { Layout } from "../../components/Layout";
import { jsonResponse, mockFetch, renderWithProviders, stubPasskeys, unstubPasskeys, type Handler } from "../../test-utils";
import { AccountPage } from "../AccountPage";
import { ChangePasswordPage } from "./ChangePasswordPage";
import { TwoFactorPage } from "./TwoFactorPage";

afterEach(() => {
  vi.unstubAllGlobals();
  unstubPasskeys();
});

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
  // What the form started from comes along with a profile (updateProfile).
  const sent = JSON.parse(String(init.body)) as Record<string, unknown>;
  delete sent.base;
  return sent;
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
    // No other page opens yet, so there is no menu and no search either.
    expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /^Your account/ })).not.toBeInTheDocument();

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
    expect(within(screen.getByRole("main")).getAllByRole("link", { name: /Account/ })[0]).toHaveAttribute("href", "/settings/account");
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
    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong password");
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
    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong code");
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
    // Nothing changed yet, so the Profile section has no Save.
    expect(buttons).toHaveLength(2);
    expect(buttons[0]).toHaveAccessibleName("Sign out");
    expect(buttons[1]).toHaveAccessibleName("Delete account");
  });

  it("saves the names without asking for the password", async () => {
    const profile = { firstName: "Bob", lastName: "", email: "bob@example.com" };
    const { fetch } = renderAt("/settings/account", profile, (url, init) => {
      if (url === "/api/account/profile" && init.method === "PATCH") {
        return jsonResponse(200, { ...base, ...profile, lastName: "Stone" });
      }
      return notFound();
    });
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { name: "Bob" })).toBeInTheDocument();
    const section = screen.getByRole("group", { name: "Profile" });
    expect(within(section).queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    await user.type(within(section).getByLabelText("Last name"), " Stone ");
    expect(within(section).queryByLabelText("Current password")).not.toBeInTheDocument();
    await user.click(within(section).getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Profile saved.")).toBeInTheDocument();
    const call = fetch.mock.calls.find(([u]) => String(u) === "/api/account/profile")!;
    expect(body(call[1]!)).toEqual({ lastName: "Stone" });
    // The new name shows everywhere: the page title and the top bar.
    expect(screen.getByRole("heading", { name: "Bob Stone" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /^Your account/ })).toHaveTextContent("Bob Stone");
  });

  it("asks for the current password when the email address changes", async () => {
    const { fetch } = renderAt("/settings/account", { email: "bob@example.com" }, (url, init) => {
      if (url === "/api/account/profile" && init.method === "PATCH") {
        if (body(init).password !== "my password!!") return jsonResponse(400, { error: "wrong password", field: "password" });
        return jsonResponse(200, { ...base, email: "bob@new.example" });
      }
      return notFound();
    });
    const user = userEvent.setup();
    const section = await screen.findByRole("group", { name: "Profile" });
    const email = within(section).getByLabelText("Email");
    await user.clear(email);
    await user.type(email, "bob@new.example");
    const password = within(section).getByLabelText("Current password");

    // Without the password nothing is sent.
    await user.click(within(section).getByRole("button", { name: "Save" }));
    expect(within(section).getByRole("alert")).toHaveTextContent("Enter your current password");
    expect(fetch.mock.calls.some(([u]) => String(u) === "/api/account/profile")).toBe(false);

    // A wrong password is the server's field error on that field.
    await user.type(password, "not it");
    await user.click(within(section).getByRole("button", { name: "Save" }));
    expect(await within(section).findByText(/^wrong password$/i)).toBeInTheDocument();
    expect(password).toHaveAttribute("aria-invalid", "true");

    await user.clear(password);
    await user.type(password, "my password!!");
    await user.click(within(section).getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Profile saved.")).toBeInTheDocument();
    const calls = fetch.mock.calls.filter(([u]) => String(u) === "/api/account/profile");
    expect(body(calls[1][1]!)).toEqual({ email: "bob@new.example", password: "my password!!" });
    expect(within(section).queryByLabelText("Current password")).not.toBeInTheDocument();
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

describe("Passkeys on the Account page", () => {
  const laptop = { id: 1, name: "Work laptop", createdAt: "2026-11-20T10:00:00Z", lastUsedAt: "2026-12-01T08:30:00Z" };
  const phone = { id: 2, name: "Phone", createdAt: "2026-11-25T10:00:00Z", lastUsedAt: null };
  const registration = { challengeId: "reg-1", publicKey: { challenge: "Y2hhbGxlbmdl", rp: { name: "BoxShip" } } };
  const attestation = { id: "cred-9", rawId: "cred-9", type: "public-key", response: { attestationObject: "b2Jq" } };

  /** A fake passkeys API over a list; `writes` collects [path, body] of the calls that change something. */
  function world(initial: (typeof laptop | typeof phone)[]) {
    let list = [...initial];
    const writes: [string, unknown][] = [];
    const handler: Handler = (url, init) => {
      if (url === "/api/account/passkeys" && (init.method ?? "GET") === "GET") return jsonResponse(200, list);
      if (init.method !== "POST" || !url.startsWith("/api/account/passkeys/")) return notFound();
      writes.push([url.slice("/api/account/passkeys".length), body(init)]);
      if (url.endsWith("/begin")) return jsonResponse(200, registration);
      if (url.endsWith("/finish")) {
        const added = { id: 3, name: String(body(init).name), createdAt: "2026-12-02T09:00:00Z", lastUsedAt: null };
        list = [...list, added];
        return jsonResponse(201, added);
      }
      list = list.filter((p) => `/api/account/passkeys/${p.id}/remove` !== url);
      return new Response(null, { status: 204 });
    };
    return { handler, writes };
  }

  it("lists the passkeys with when they were added and last used", async () => {
    stubPasskeys();
    renderAt("/settings/account", {}, world([laptop, phone]).handler);
    const rows = within(await screen.findByRole("list", { name: "Your passkeys" })).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("Work laptop");
    expect(rows[0]).toHaveTextContent(`Added ${formatDay(laptop.createdAt)}`);
    expect(rows[0]).toHaveTextContent(`Last used ${formatDay(laptop.lastUsedAt)}`);
    expect(rows[1]).toHaveTextContent("Never used");
    expect(within(rows[1]).getByRole("button", { name: "Rename Phone" })).toBeInTheDocument();
    expect(screen.getByText(/needs no password or code/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add a passkey" })).toBeInTheDocument();
  });

  it("adds a passkey: password and code, the browser's sheet, then the name and credential", async () => {
    const credentials = stubPasskeys({ create: () => Promise.resolve({ toJSON: () => attestation }) });
    const { handler, writes } = world([laptop]);
    renderAt("/settings/account", { twoFactorEnabled: true, recoveryCodesLeft: 10 }, handler);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add a passkey" }));
    const dialog = screen.getByRole("dialog", { name: "Add a passkey" });
    const name = within(dialog).getByLabelText("Name");
    expect(name).not.toHaveValue("");
    await user.clear(name);
    await user.type(name, "Security key");
    await user.type(within(dialog).getByLabelText("Current password"), "my current password");
    await user.type(within(dialog).getByLabelText("Authenticator code or recovery code"), "123456");
    await user.click(within(dialog).getByRole("button", { name: "Continue" }));

    expect(await screen.findByText("Passkey added.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(credentials.create).toHaveBeenCalledWith({ publicKey: registration.publicKey });
    expect(writes).toEqual([
      ["/begin", { password: "my current password", code: "123456" }],
      ["/finish", { challengeId: "reg-1", name: "Security key", credential: attestation }],
    ]);
    expect(within(screen.getByRole("list", { name: "Your passkeys" })).getByText("Security key")).toBeInTheDocument();
  });

  it("keeps the dialog without a message when the sheet is closed, and does not ask the server again", async () => {
    let attempts = 0;
    stubPasskeys({
      create: () =>
        ++attempts === 1
          ? Promise.reject(new DOMException("cancelled", "NotAllowedError"))
          : Promise.resolve({ toJSON: () => attestation }),
    });
    const { handler, writes } = world([]);
    renderAt("/settings/account", {}, handler);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add a passkey" }));
    const dialog = screen.getByRole("dialog", { name: "Add a passkey" });
    await user.type(within(dialog).getByLabelText("Current password"), "my current password");
    expect(within(dialog).queryByLabelText("Authenticator code or recovery code")).not.toBeInTheDocument();
    const go = within(dialog).getByRole("button", { name: "Continue" });
    await user.click(go);
    await vi.waitFor(() => expect(attempts).toBe(1));
    await vi.waitFor(() => expect(go).toBeEnabled());
    expect(within(dialog).queryByRole("alert")).not.toBeInTheDocument();
    expect(writes).toEqual([["/begin", { password: "my current password", code: "" }]]);

    await user.click(go);
    expect(await screen.findByText("Passkey added.")).toBeInTheDocument();
    expect(writes.map(([path]) => path)).toEqual(["/begin", "/finish"]);
  });

  it("shows the server's field error when the password is wrong", async () => {
    const credentials = stubPasskeys();
    renderAt("/settings/account", {}, (url, init) => {
      if (url === "/api/account/passkeys" && init.method === "GET") return jsonResponse(200, []);
      if (url === "/api/account/passkeys/begin") return jsonResponse(400, { error: "wrong password", field: "password" });
      return notFound();
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add a passkey" }));
    const dialog = screen.getByRole("dialog", { name: "Add a passkey" });
    await user.type(within(dialog).getByLabelText("Current password"), "not my password");
    await user.click(within(dialog).getByRole("button", { name: "Continue" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Wrong password");
    expect(within(dialog).getByLabelText("Current password")).toHaveAttribute("aria-invalid", "true");
    expect(credentials.create).not.toHaveBeenCalled();
  });

  it("removes a passkey after the password", async () => {
    stubPasskeys();
    const { handler, writes } = world([laptop, phone]);
    renderAt("/settings/account", {}, handler);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove Phone" }));
    const dialog = screen.getByRole("dialog", { name: "Remove passkey" });
    const confirm = within(dialog).getByRole("button", { name: "Remove passkey" });
    expect(confirm).toBeDisabled();
    await user.type(within(dialog).getByLabelText("Password"), "my current password");
    await user.click(confirm);
    expect(await screen.findByText("Passkey removed.")).toBeInTheDocument();
    expect(writes).toEqual([["/2/remove", { password: "my current password", code: "" }]]);
    await vi.waitFor(() => expect(screen.queryByRole("button", { name: "Remove Phone" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Remove Work laptop" })).toBeInTheDocument();
  });

  it("renames a passkey", async () => {
    stubPasskeys();
    let sent: unknown;
    renderAt("/settings/account", {}, (url, init) => {
      if (url === "/api/account/passkeys" && init.method === "GET") return jsonResponse(200, [phone]);
      if (url === "/api/account/passkeys/2" && init.method === "PATCH") {
        sent = body(init);
        return jsonResponse(200, { ...phone, name: "Pixel" });
      }
      return notFound();
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Rename Phone" }));
    const dialog = screen.getByRole("dialog", { name: "Rename passkey" });
    await user.clear(within(dialog).getByLabelText("Name"));
    await user.type(within(dialog).getByLabelText("Name"), "Pixel");
    await user.click(within(dialog).getByRole("button", { name: "Rename" }));
    expect(await screen.findByText("Passkey renamed.")).toBeInTheDocument();
    expect(sent).toEqual({ name: "Pixel" });
  });

  it("says passkeys need HTTPS instead of offering Add, and keeps the list and Remove", async () => {
    // No stub: the test browser is not a secure context and has no WebAuthn.
    renderAt("/settings/account", {}, world([laptop]).handler);
    expect(await screen.findByRole("button", { name: "Remove Work laptop" })).toBeInTheDocument();
    expect(
      screen.getByText("Passkeys need HTTPS. Open BoxShip at its https:// address to add one."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add a passkey" })).not.toBeInTheDocument();
  });
});

it("asks before typed profile fields are left behind", async () => {
  renderAt("/settings/account", {}, notFound);
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("First name"), "Bob");
  await user.click(screen.getByRole("link", { name: "Change password" }));
  expect(screen.getByRole("dialog", { name: "Leave without saving?" })).toHaveTextContent("your profile");
  expect(screen.getByLabelText("First name")).toHaveValue("Bob");
});
