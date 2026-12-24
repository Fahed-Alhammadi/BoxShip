// Change password: current, new and confirm. Also the forced-change landing
// (FORCED_PASSWORD_PATH) while an admin-set password must be replaced; the
// layout keeps the user here until then, so it looks like the sign-in pages
// and has no way back.
import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { changePassword } from "../../api/account";
import { ApiError } from "../../api/client";
import { useAuth } from "../../auth/context";
import { FormSection, PanelFoot, SettingsHeader, settingsPage } from "../../components/SettingsList";
import { Button, ErrorBanner } from "../../components/ui";
import { toast } from "../../toast";
import { loginButton, LoginFrame, LoginTitle } from "../LoginFrame";
import { accountParent, Field } from "./Field";

const MIN_LENGTH = 12;

export function ChangePasswordPage() {
  const { state, setUser, logout } = useAuth();
  const navigate = useNavigate();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<{ message: string; field?: string } | null>(null);
  const [busy, setBusy] = useState(false);
  if (state.status !== "authenticated") return null;
  const forced = state.user.mustChangePassword === true;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (next.length < MIN_LENGTH) {
      setError({ message: `The new password must be at least ${MIN_LENGTH} characters.`, field: "new" });
      return;
    }
    if (next !== confirm) {
      setError({ message: "The new passwords do not match.", field: "confirm" });
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const s = await changePassword(current, next);
      setUser(s.user);
      toast("Password changed.");
      void navigate(forced ? "/" : accountParent.to, { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? { message: err.message, field: err.field } : { message: "Could not change the password." });
    } finally {
      setBusy(false);
    }
  }

  const fields = (
    <>
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      <Field
        id="current-password"
        label="Current password"
        type="password"
        autoComplete="current-password"
        required
        invalid={error?.field === "current"}
        value={current}
        onChange={(e) => setCurrent(e.target.value)}
      />
      <Field
        id="new-password"
        label="New password"
        type="password"
        autoComplete="new-password"
        required
        hint={`At least ${MIN_LENGTH} characters. Your other signed-in browsers are signed out.`}
        invalid={error?.field === "new"}
        value={next}
        onChange={(e) => setNext(e.target.value)}
      />
      <Field
        id="confirm-password"
        label="Confirm new password"
        type="password"
        autoComplete="new-password"
        required
        invalid={error?.field === "confirm"}
        value={confirm}
        onChange={(e) => setConfirm(e.target.value)}
      />
    </>
  );

  if (forced) {
    return (
      <LoginFrame>
        <form onSubmit={(e) => void onSubmit(e)} className="space-y-5">
          <LoginTitle title="Change password">
            <p>An administrator set the password of this account. Choose your own password to continue.</p>
          </LoginTitle>
          {fields}
          <Button type="submit" variant="primary" className={loginButton} disabled={busy}>
            Change password
          </Button>
          <Button variant="ghost" className={loginButton} onClick={() => void logout()}>
            Sign out
          </Button>
        </form>
      </LoginFrame>
    );
  }

  return (
    <section className={settingsPage.narrow}>
      <SettingsHeader title="Change password" parent={accountParent} />
      <form onSubmit={(e) => void onSubmit(e)}>
        <FormSection
          title="Choose a new password"
          description="You stay signed in here."
          foot={
            <PanelFoot note={null}>
              <Button type="submit" variant="primary" disabled={busy}>
                Change password
              </Button>
            </PanelFoot>
          }
        >
          <div className="max-w-md space-y-4">{fields}</div>
        </FormSection>
      </form>
    </section>
  );
}
