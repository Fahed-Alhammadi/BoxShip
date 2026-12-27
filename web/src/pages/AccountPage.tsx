// Account (global rule §11): profile, details, password, two-factor sign-in,
// passkeys, Sign out, then Delete account in its own last section.
import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { KeyRound, LogOut, ShieldCheck } from "lucide-react";
import { updateProfile } from "../api/account";
import { ApiError, changedMeanwhile } from "../api/client";
import { displayName, emailError, nameError, type User } from "../api/types";
import { useAuth } from "../auth/context";
import { Avatar } from "../components/Avatar";
import { FieldsChanged } from "../components/ChangedMeanwhile";
import { ActionRow, FormSection, NavRow, PanelFoot, RowGroup, SettingsHeader, Tile, settingsPage } from "../components/SettingsList";
import { Button, ErrorBanner, panelClass } from "../components/ui";
import { pick, useFormDraft } from "../components/useFormDraft";
import { useUnsavedGuard } from "../components/useUnsavedGuard";
import { toast } from "../toast";
import { DeleteAccountDialog } from "./account/DeleteAccountDialog";
import { Field } from "./account/Field";
import { PasskeysSection } from "./account/PasskeysSection";

const PROFILE_LABELS = { firstName: "First name", lastName: "Last name", email: "Email" };

/**
 * Profile: first name, last name and email address. Changing the email
 * address needs the current password, asked for in the same form.
 */
function ProfileForm({ user, onSaved }: { user: User; onSaved: (u: User) => void }) {
  const { refresh } = useAuth();
  const saved = { firstName: user.firstName ?? "", lastName: user.lastName ?? "", email: user.email ?? "" };
  const draft = useFormDraft(saved);
  const form = draft.value;
  const [password, setPassword] = useState("");
  const [error, setError] = useState<{ message: string; field?: string } | null>(null);
  const [busy, setBusy] = useState(false);

  const next = { firstName: form.firstName.trim(), lastName: form.lastName.trim(), email: form.email.trim() };
  const changed = draft.changed.filter((k) => next[k] !== saved[k]);
  const emailChanged = changed.includes("email");
  const guard = useUnsavedGuard(changed.length > 0, "your profile");
  // Someone else (an administrator, another tab) may change the profile too.
  const conflicts = busy ? [] : draft.conflicts;
  const set = (k: keyof typeof form, v: string) => {
    draft.set({ [k]: v });
    setError(null);
  };

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || conflicts.length > 0) return;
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
      const u = await updateProfile({ ...pick(next, changed), ...(emailChanged ? { password } : {}) }, saved);
      draft.saved(form, { firstName: u.firstName ?? "", lastName: u.lastName ?? "", email: u.email ?? "" });
      setPassword("");
      toast("Profile saved.");
      onSaved(u);
    } catch (err) {
      setError(err instanceof ApiError ? { message: err.message, field: err.field } : { message: "Could not save the profile." });
      if (changedMeanwhile(err)) await refresh().catch(() => {});
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={(e) => void submit(e)} noValidate>
      {guard.dialog}
      <FormSection
        title="Profile"
        description="Your name and email address. All optional."
        foot={
          <PanelFoot show={changed.length > 0 || busy}>
            <Button
              disabled={busy}
              onClick={() => {
                draft.reset();
                setPassword("");
                setError(null);
              }}
            >
              Discard
            </Button>
            <Button type="submit" variant="primary" disabled={busy || changed.length === 0 || conflicts.length > 0}>
              {busy ? "Saving…" : "Save"}
            </Button>
          </PanelFoot>
        }
      >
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
        <FieldsChanged fields={conflicts.map((k) => PROFILE_LABELS[k])} onTheirs={draft.takeTheirs} onMine={draft.keepMine} />
      </FormSection>
    </form>
  );
}

export function AccountPage() {
  const { state, logout, endSession, setUser } = useAuth();
  const navigate = useNavigate();
  const [deleting, setDeleting] = useState(false);
  if (state.status !== "authenticated") return null;
  const { user } = state;

  const details: [string, string][] = [
    ["Username", user.username],
    ["Role", user.isAdmin ? "Administrator" : "User"],
    ["Server", window.location.host],
  ];

  return (
    <section className={settingsPage.narrow}>
      <SettingsHeader title="Account" />
      <div className={`flex flex-wrap items-center gap-x-10 gap-y-4 p-4 ${panelClass}`}>
        <div className="flex min-w-0 items-center gap-4">
          <Avatar name={displayName(user)} size={52} />
          <div className="min-w-0">
            <h2 className="text-lg font-semibold [overflow-wrap:anywhere]">{displayName(user)}</h2>
            {user.email && <p className="text-sm [overflow-wrap:anywhere] text-muted">{user.email}</p>}
          </div>
        </div>
        <dl className="flex flex-wrap gap-x-8 gap-y-2 sm:ml-auto">
          {details.map(([k, v]) => (
            <div key={k}>
              <dt className="text-xs text-muted">{k}</dt>
              <dd className="text-sm font-medium [overflow-wrap:anywhere]">{v}</dd>
            </div>
          ))}
        </dl>
      </div>
      <ProfileForm user={user} onSaved={setUser} />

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
