// Reset password (public): opened from the emailed link
// `/reset-password#token=<token>`. The token is in the fragment, so it is
// never sent to the server in a request line or a Referer header.
import { useTabTitle } from "../tabTitle";
import { useEffect, useState, type FormEvent } from "react";
import { useLocation, useNavigate } from "react-router";
import { CircleCheck, KeyRound, Link2Off } from "lucide-react";
import { resetPassword } from "../api/account";
import { ApiError } from "../api/client";
import { passwordError } from "../api/users";
import { Button, ButtonLink, ErrorBanner, inputClass } from "../components/ui";
import { BackToSignIn, PasswordHeader } from "./ForgotPasswordPage";
import { LoginFrame, loginCard } from "./LoginPage";

function tokenFrom(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";
}

export function ResetPasswordPage() {
  useTabTitle("Reset password");
  const location = useLocation();
  const navigate = useNavigate();
  // Read once, then taken out of the address bar and the history entry.
  const [token] = useState(() => tokenFrom(location.hash));
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState<{ message: string; field?: string } | null>(null);
  const [status, setStatus] = useState<"form" | "done" | "invalid">(token ? "form" : "invalid");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (location.hash) void navigate({ pathname: location.pathname, hash: "" }, { replace: true });
  }, [location.hash, location.pathname, navigate]);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    const bad = passwordError(password);
    if (bad) return setError({ message: bad, field: "password" });
    if (password !== confirm) return setError({ message: "The passwords do not match.", field: "confirm" });
    setBusy(true);
    setError(null);
    try {
      await resetPassword(token, password);
      setStatus("done");
    } catch (err) {
      if (err instanceof ApiError && err.field === "token") setStatus("invalid");
      else if (err instanceof ApiError) setError({ message: err.message, field: err.field });
      else setError({ message: "Could not change the password." });
    } finally {
      setBusy(false);
    }
  }

  if (status === "invalid") {
    return (
      <LoginFrame>
        <div className={loginCard}>
          <PasswordHeader icon={<Link2Off />} title="This link is no longer valid">
            <p>A reset link works once and for one hour. Ask for a new one.</p>
          </PasswordHeader>
          <ButtonLink to="/forgot-password" variant="primary" className="h-10 w-full text-sm">
            Ask for a new link
          </ButtonLink>
          <BackToSignIn />
        </div>
      </LoginFrame>
    );
  }

  if (status === "done") {
    return (
      <LoginFrame>
        <div className={loginCard}>
          <PasswordHeader icon={<CircleCheck />} title="Password changed">
            <p role="status">Password changed. Sign in with your new password.</p>
          </PasswordHeader>
          <ButtonLink to="/login" variant="primary" className="h-10 w-full text-sm">
            Sign in
          </ButtonLink>
        </div>
      </LoginFrame>
    );
  }

  return (
    <LoginFrame>
      <form onSubmit={(e) => void onSubmit(e)} noValidate className={loginCard}>
        <PasswordHeader icon={<KeyRound />} title="Choose a new password" />
        {error && <ErrorBanner>{error.message}</ErrorBanner>}
        <div className="space-y-1">
          <label htmlFor="new-password" className="block text-sm font-medium">
            New password
          </label>
          <input
            id="new-password"
            type="password"
            className={`${inputClass} h-9 w-full ${error?.field === "password" ? "border-bad" : ""}`}
            autoComplete="new-password"
            aria-invalid={error?.field === "password" || undefined}
            aria-describedby="new-password-hint"
            autoFocus
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <p id="new-password-hint" className="text-xs text-muted">
            At least 12 characters. You are signed out everywhere else.
          </p>
        </div>
        <div className="space-y-1">
          <label htmlFor="confirm-password" className="block text-sm font-medium">
            Repeat new password
          </label>
          <input
            id="confirm-password"
            type="password"
            className={`${inputClass} h-9 w-full ${error?.field === "confirm" ? "border-bad" : ""}`}
            autoComplete="new-password"
            aria-invalid={error?.field === "confirm" || undefined}
            required
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
          />
        </div>
        <Button type="submit" variant="primary" className="h-10 w-full text-sm" disabled={busy}>
          {busy ? "Saving…" : "Change password"}
        </Button>
        <BackToSignIn />
      </form>
    </LoginFrame>
  );
}
