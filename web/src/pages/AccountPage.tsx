// Account (global rule §11): profile, details, password, two-factor sign-in,
// passkeys, Sign out, then Delete account in its own last section.
import { useState, type FormEvent } from "react";
import { useLocation, useNavigate } from "react-router";
import { KeyRound, LogOut, ShieldCheck } from "lucide-react";
import { updateProfile } from "../api/account";
import { ApiError } from "../api/client";
import { displayName, emailError, nameError, type User } from "../api/types";
import { useAuth } from "../auth/context";
import { Avatar } from "../components/Avatar";
import { ActionRow, FormSection, NavRow, RowGroup, Tile } from "../components/SettingsList";
import { BackLink, Button, ErrorBanner } from "../components/ui";
import { DeleteAccountDialog } from "./account/DeleteAccountDialog";
import { Field } from "./account/Field";
import { PasskeysSection } from "./account/PasskeysSection";

/**
 * Profile: first name, last name and email address. Changing the email
 * address needs the current password, asked for in the same form.
 */
function ProfileForm({ user, onSaved }: { user: User; onSaved: (u: User) => void }) {
  const saved = { firstName: user.firstName ?? "", lastName: user.lastName ?? "", email: user.email ?? "" };
  const [form, setForm] = useState(saved);
  const [password, setPassword] = useState("");
  const [error, setError] = useState<{ message: string; field?: string } | null>(null);
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);

  const next = { firstName: form.firstName.trim(), lastName: form.lastName.trim(), email: form.email.trim() };
  const emailChanged = next.email !== saved.email;
  const changed = emailChanged || next.firstName !== saved.firstName || next.lastName !== saved.lastName;
  const set = (k: keyof typeof form, v: string) => {
    setForm((f) => ({ ...f, [k]: v }));
    setError(null);
    setDone(false);
  };

  async function submit(e: FormEvent) {
    e.preventDefault();
    for (const [field, message] of [
      ["firstName", nameError(form.firstName)],
      ["lastName", nameError(form.lastName)],
      ["email", emailError(form.email)],
      ["password", emailChanged && !password ? "Enter your current password to change the email address." : null],
    ] as const) {
      if (message) return setError({ message, field });
    }
    setBusy(true);
    setError(null);
    try {
      const u = await updateProfile(emailChanged ? { ...next, password } : next);
      setForm({ firstName: u.firstName ?? "", lastName: u.lastName ?? "", email: u.email ?? "" });
      setPassword("");
      setDone(true);
      onSaved(u);
    } catch (err) {
      setError(err instanceof ApiError ? { message: err.message, field: err.field } : { message: "Could not save the profile." });
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={(e) => void submit(e)} noValidate>
      <FormSection title="Profile" description="Your name and email address. All optional.">
        {error && <ErrorBanner>{error.message}</ErrorBanner>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            id="first-name"
            label="First name"
            autoComplete="given-name"
            invalid={error?.field === "firstName"}
            value={form.firstName}
            onChange={(e) => set("firstName", e.target.value)}
          />
          <Field
            id="last-name"
            label="Last name"
            autoComplete="family-name"
            invalid={error?.field === "lastName"}
            value={form.lastName}
            onChange={(e) => set("lastName", e.target.value)}
          />
        </div>
        <Field
          id="email"
          label="Email"
          type="email"
          autoComplete="email"
          hint="Used for password reset links and, for administrators, notifications."
          invalid={error?.field === "email"}
          value={form.email}
          onChange={(e) => set("email", e.target.value)}
        />
        {emailChanged && (
          <Field
            id="profile-password"
            label="Current password"
            type="password"
            autoComplete="current-password"
            hint="Needed to change the email address."
            invalid={error?.field === "password"}
            value={password}
            onChange={(e) => {
              setPassword(e.target.value);
              setError(null);
            }}
          />
        )}
        <div className="flex flex-wrap items-center justify-end gap-3">
          {done && !changed && (
            <span role="status" className="mr-auto text-sm text-ok">
              Profile saved.
            </span>
          )}
          <Button type="submit" variant="primary" disabled={busy || !changed}>
            {busy ? "Saving…" : "Save"}
          </Button>
        </div>
      </FormSection>
    </form>
  );
}

export function AccountPage() {
  const { state, logout, endSession, setUser } = useAuth();
  const navigate = useNavigate();
  const location = useLocation();
  const [deleting, setDeleting] = useState(false);
  if (state.status !== "authenticated") return null;
  const { user } = state;
  const notice = (location.state as { notice?: string } | null)?.notice;

  const details: [string, string][] = [
    ["Username", user.username],
    ["Role", user.isAdmin ? "Administrator" : "User"],
    ["Server", window.location.host],
  ];

  return (
    <section className="mx-auto max-w-xl space-y-5">
      <BackLink to="/settings">Settings</BackLink>
      <div className="flex flex-col items-center gap-2 pt-1 text-center">
        <Avatar name={displayName(user)} size={76} />
        <h1 className="text-xl font-semibold tracking-tight break-all">{displayName(user)}</h1>
        <p className="text-sm text-muted">{user.isAdmin ? "Administrator" : "User"} account</p>
      </div>
      {notice && (
        <p role="status" className="rounded-md border border-ok/30 bg-ok-bg px-3 py-2 text-sm text-ok">
          {notice}
        </p>
      )}
      <ProfileForm user={user} onSaved={setUser} />

      <dl className="divide-y divide-line overflow-hidden rounded-lg border border-line bg-surface shadow-xs">
        {details.map(([k, v]) => (
          <div key={k} className="flex justify-between gap-4 px-4 py-2.5 text-sm">
            <dt className="text-muted">{k}</dt>
            <dd className="font-medium break-all">{v}</dd>
          </div>
        ))}
      </dl>

      <RowGroup>
        <NavRow
          to="/settings/account/password"
          icon={
            <Tile color="#64748b">
              <KeyRound />
            </Tile>
          }
          title="Change password"
        />
        <NavRow
          to="/settings/account/two-factor"
          icon={
            <Tile color="#16a34a">
              <ShieldCheck />
            </Tile>
          }
          title="Two-factor authentication"
          detail={user.twoFactorEnabled ? "On" : "Off"}
        />
      </RowGroup>

      <PasskeysSection twoFactor={user.twoFactorEnabled === true} />

      <RowGroup>
        <ActionRow
          icon={
            <Tile color="#f59e0b">
              <LogOut />
            </Tile>
          }
          title="Sign out"
          onClick={() => void logout()}
        />
      </RowGroup>

      <RowGroup>
        <li>
          <button
            type="button"
            onClick={() => setDeleting(true)}
            className="flex w-full cursor-pointer items-center justify-center px-4 py-2.5 font-medium text-bad transition-colors hover:bg-bad-bg"
          >
            Delete account
          </button>
        </li>
      </RowGroup>

      {deleting && (
        <DeleteAccountDialog
          username={user.username}
          twoFactor={user.twoFactorEnabled === true}
          onCancel={() => setDeleting(false)}
          onDeleted={() => {
            endSession();
            void navigate("/login", { replace: true });
          }}
        />
      )}
    </section>
  );
}
