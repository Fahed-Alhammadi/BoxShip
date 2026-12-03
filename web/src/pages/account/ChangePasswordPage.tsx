// Change password: current, new and confirm. Also the forced-change landing
// (FORCED_PASSWORD_PATH) while an admin-set password must be replaced; the
// layout keeps the user here until then, so there is no back link.
import { useState, type FormEvent } from "react";
import { settingsPage } from "../../components/SettingsList";
import { useNavigate } from "react-router";
import { KeyRound } from "lucide-react";
import { changePassword } from "../../api/account";
import { ApiError } from "../../api/client";
import { useAuth } from "../../auth/context";
import { Button, ErrorBanner } from "../../components/ui";
import { AccountHeader, BackLink, Card, Field } from "./Field";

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
      void navigate(forced ? "/" : "/settings/account", { replace: true, state: { notice: "Password changed." } });
    } catch (err) {
      setError(err instanceof ApiError ? { message: err.message, field: err.field } : { message: "could not change the password" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className={settingsPage.narrow}>
      {!forced && <BackLink to="/settings/account">Account</BackLink>}
      <AccountHeader icon={<KeyRound />} title="Change password">
        {forced && <p>An administrator set the password of this account. Choose your own password to continue.</p>}
      </AccountHeader>
      <form onSubmit={(e) => void onSubmit(e)}>
        <Card>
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
          <Button type="submit" variant="primary" className="h-10 w-full text-sm" disabled={busy}>
            Change password
          </Button>
        </Card>
      </form>
      {forced && (
        <Button variant="ghost" className="h-10 w-full text-sm" onClick={() => void logout()}>
          Sign out
        </Button>
      )}
    </section>
  );
}
