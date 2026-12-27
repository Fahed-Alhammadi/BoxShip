import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import type { EmailSettings } from "../../api/email";
import { AuthProvider } from "../../auth/AuthProvider";
import { ToastArea } from "../../components/ToastArea";
import { EmailSettingsPage } from "./EmailSettingsPage";
import { jsonResponse, mockFetch, refetchAll, renderWithProviders, sentOf } from "../../test-utils";

afterEach(() => vi.unstubAllGlobals());

const saved: EmailSettings = {
  enabled: true,
  host: "smtp.example.com",
  port: 587,
  security: "starttls",
  username: "boxship",
  hasPassword: true,
  fromAddress: "boxship@example.com",
  fromName: "BoxShip",
  publicUrl: "https://boxship.example.com",
  notifyUpdateFailed: true,
  notifyUpdateSucceeded: false,
  notifyHostOffline: true,
  hostOfflineMinutes: 10,
  welcomeEmail: true,
  forgotPassword: true,
};

type Sent = Record<string, unknown>;

function renderPage(opts: {
  settings?: EmailSettings;
  put?: (body: Sent) => Response;
  test?: (body: Sent) => Response;
  isAdmin?: boolean;
  /** What another admin saved meanwhile. */
  others?: Partial<EmailSettings>;
}) {
  const fetchFn = mockFetch((url, init) => {
    const settings = { ...(opts.settings ?? saved), ...opts.others };
    if (url === "/api/auth/me") {
      return jsonResponse(200, {
        user: { id: 1, username: "admin", email: "admin@example.com", isAdmin: opts.isAdmin ?? true },
        csrfToken: "t",
      });
    }
    const sent = init.body ? (JSON.parse(String(init.body)) as Sent) : {};
    if (url === "/api/settings/email/test" && init.method === "POST") {
      return opts.test ? opts.test(sent) : new Response(null, { status: 204 });
    }
    if (url === "/api/settings/email" && init.method === "PUT") {
      return opts.put ? opts.put(sent) : jsonResponse(200, { ...settings, ...sent, password: undefined });
    }
    if (url === "/api/settings/email") return jsonResponse(200, settings);
    return jsonResponse(404, { error: "not found" });
  });
  renderWithProviders(
    <AuthProvider>
      <Routes>
        <Route path="/settings/email" element={<EmailSettingsPage />} />
      </Routes>
      <ToastArea />
    </AuthProvider>,
    "/settings/email",
  );
  return fetchFn;
}

function puts(fetchFn: ReturnType<typeof mockFetch>): Sent[] {
  return fetchFn.mock.calls
    .filter(([u, i]) => String(u) === "/api/settings/email" && i?.method === "PUT")
    .map(([, i]) => (String(i!.method) === "PUT" ? sentOf(i!.body) : JSON.parse(String(i!.body))) as Sent);
}

describe("EmailSettingsPage", () => {
  it("loads the settings; the save bar shows only after a change", async () => {
    renderPage({});
    expect(await screen.findByLabelText("Server address")).toHaveValue("smtp.example.com");
    expect(screen.getByLabelText("Port")).toHaveValue(587);
    expect(screen.getByRole("checkbox", { name: "Send email" })).toBeChecked();
    expect(screen.getByRole("button", { name: "STARTTLS" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("button", { name: "TLS" })).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByRole("button", { name: "None" })).toBeInTheDocument();
    expect(screen.getByLabelText("Username")).toHaveValue("boxship");
    expect(screen.getByText("A password is saved.")).toBeInTheDocument();
    expect(screen.getByLabelText("From address")).toHaveValue("boxship@example.com");
    expect(screen.getByLabelText("Public address of BoxShip")).toHaveValue("https://boxship.example.com");
    expect(screen.getByRole("checkbox", { name: "Automatic update failed" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Automatic update succeeded" })).not.toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Host offline" })).toBeChecked();
    expect(screen.getByLabelText("Offline for")).toHaveValue(10);
    expect(screen.getByRole("checkbox", { name: "Welcome email for new users" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Forgot password link on the sign-in page" })).toBeChecked();
    expect(screen.getByText("Administrators with an email address receive the update and host emails.")).toBeInTheDocument();
    for (const title of ["Mail server", "Links", "Notifications", "Send test email"]) {
      expect(screen.getByRole("group", { name: title })).toBeInTheDocument();
    }
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("saves without the password when it was not touched", async () => {
    const fetchFn = renderPage({});
    const user = userEvent.setup();
    const port = await screen.findByLabelText("Port");
    await user.clear(port);
    await user.type(port, "465");
    await user.click(screen.getByRole("button", { name: "TLS" }));
    await user.click(screen.getByRole("checkbox", { name: "Automatic update succeeded" }));
    expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    const [sent] = puts(fetchFn);
    expect(sent).toEqual({ port: 465, security: "tls", notifyUpdateSucceeded: true });
    expect(sent).not.toHaveProperty("password");
    expect(sent).not.toHaveProperty("hasPassword");
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("replaces or clears the saved password only when asked", async () => {
    const fetchFn = renderPage({});
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Replace" }));
    // Nothing typed yet: nothing to save.
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    await user.type(screen.getByLabelText("New password"), "relay secret");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    expect(puts(fetchFn)[0]).toEqual({ password: "relay secret" });

    // Back to "A password is saved"; Clear sends the empty password.
    await user.click(await screen.findByRole("button", { name: "Clear" }));
    expect(screen.getByText("The saved password is removed when you save.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Keep the saved password" }));
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await vi.waitFor(() => expect(puts(fetchFn)).toHaveLength(2));
    expect(puts(fetchFn)[1]).toEqual({ password: "" });
  });

  it("offers a plain password field when none is saved", async () => {
    const fetchFn = renderPage({ settings: { ...saved, hasPassword: false } });
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Password"), "relay secret");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await vi.waitFor(() => expect(puts(fetchFn)).toHaveLength(1));
    expect(puts(fetchFn)[0]).toEqual({ password: "relay secret" });
  });

  it("checks the port and minutes before sending, and shows the server's field error", async () => {
    const fetchFn = renderPage({ put: () => jsonResponse(400, { error: "must be an https:// address", field: "publicUrl" }) });
    const user = userEvent.setup();
    const port = await screen.findByLabelText("Port");
    await user.clear(port);
    await user.type(port, "70000");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 1 and 65535")).toBeInTheDocument();
    await user.clear(port);
    await user.type(port, "25");
    const minutes = screen.getByLabelText("Offline for");
    await user.clear(minutes);
    await user.type(minutes, "0");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("must be between 1 and 1440")).toBeInTheDocument();
    expect(puts(fetchFn)).toEqual([]);

    await user.clear(minutes);
    await user.type(minutes, "30");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("must be an https:// address")).toBeInTheDocument();
    expect(screen.getByLabelText("Public address of BoxShip")).toHaveAttribute("aria-invalid", "true");
  });

  it("sends a test email to the admin's own address by default", async () => {
    const tests: Sent[] = [];
    renderPage({
      test: (b) => {
        tests.push(b);
        return new Response(null, { status: 204 });
      },
    });
    const user = userEvent.setup();
    const section = await screen.findByRole("group", { name: "Send test email" });
    expect(within(section).getByLabelText("Send to")).toHaveValue("admin@example.com");
    await user.click(within(section).getByRole("button", { name: "Send test email" }));
    expect(await within(section).findByRole("status")).toHaveTextContent("Test email sent to admin@example.com.");
    expect(tests).toEqual([{ to: "admin@example.com" }]);
  });

  it("disables the test while there are unsaved changes, and says why", async () => {
    renderPage({});
    const user = userEvent.setup();
    const section = await screen.findByRole("group", { name: "Send test email" });
    const send = within(section).getByRole("button", { name: "Send test email" });
    expect(send).toBeEnabled();
    await user.type(screen.getByLabelText("From name"), " alerts");
    expect(send).toBeDisabled();
    expect(within(section).getByText("Save your changes first: the test uses the saved settings.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Discard" }));
    expect(send).toBeEnabled();
  });

  it("disables the test while email is off", async () => {
    renderPage({ settings: { ...saved, enabled: false } });
    const section = await screen.findByRole("group", { name: "Send test email" });
    expect(within(section).getByRole("button", { name: "Send test email" })).toBeDisabled();
    expect(within(section).getByText("Turn on Send email and save first.")).toBeInTheDocument();
  });

  it("shows the mail server's error text when the test fails", async () => {
    renderPage({ test: () => jsonResponse(502, { error: "535 5.7.8 authentication failed" }) });
    const user = userEvent.setup();
    const section = await screen.findByRole("group", { name: "Send test email" });
    await user.click(within(section).getByRole("button", { name: "Send test email" }));
    expect(await within(section).findByRole("alert")).toHaveTextContent("535 5.7.8 authentication failed");
    expect(within(section).queryByRole("status")).not.toBeInTheDocument();
  });

  it("is not available to non-admins", async () => {
    const fetchFn = renderPage({ isAdmin: false });
    expect(await screen.findByText("Only administrators can change email settings.")).toBeInTheDocument();
    expect(fetchFn.mock.calls.some(([u]) => String(u) === "/api/settings/email")).toBe(false);
  });

  it("follows another admin's change and asks before a typed password goes to another server", async () => {
    const opts: Parameters<typeof renderPage>[0] = {};
    const fetchFn = renderPage(opts);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Replace" }));
    await user.type(screen.getByLabelText("New password"), "relay secret");
    opts.others = { host: "mail.other.example", fromName: "Ops" };
    await refetchAll();
    expect(screen.getByLabelText("Server address")).toHaveValue("mail.other.example");
    expect(screen.getByLabelText("From name")).toHaveValue("Ops");
    expect(screen.getByLabelText("New password")).toHaveValue("relay secret");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Keep mine" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await vi.waitFor(() => expect(puts(fetchFn)).toEqual([{ password: "relay secret" }]));
  });
});
