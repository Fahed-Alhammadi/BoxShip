// Forgot password (public): asks for a reset link by email. The answer is
// the same for every username, so it never says whether an account exists.
import { useTabTitle } from "../tabTitle";
import { useState, type FormEvent, type ReactNode } from "react";
import { Link } from "react-router";
import { KeyRound, MailCheck } from "lucide-react";
import { forgotPassword } from "../api/account";
import { ApiError } from "../api/client";
import { Button, ErrorBanner, inputClass } from "../components/ui";
import { LoginFrame, loginCard } from "./LoginPage";

export const RESET_LINK_SENT = "If that account has an email address, a reset link is on its way. It works for one hour.";

/** Top of the password screens: a symbol on a soft accent disc, the title (h1) and a line under it. */
export function PasswordHeader({ icon, title, children }: { icon: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 text-center">
      <span
        aria-hidden="true"
        className="flex size-12 items-center justify-center rounded-full bg-accent/10 text-accent [&_svg]:size-6"
      >
        {icon}
      </span>
      <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
      {children && <div className="text-sm text-muted">{children}</div>}
    </div>
  );
}

/** "‹ Back to sign in", under the card's content. */
export function BackToSignIn({ label = "Back to sign in" }: { label?: string }) {
  return (
    <p className="border-t border-line pt-3 text-center text-sm">
      <Link to="/login" className="text-accent hover:underline">
        {label}
      </Link>
    </p>
  );
}

export function ForgotPasswordPage() {
  useTabTitle("Forgot password");
  const [username, setUsername] = useState("");
  const [sent, setSent] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    const name = username.trim();
    if (!name) return;
    setBusy(true);
    setError(null);
    try {
      await forgotPassword(name);
      setSent(true);
    } catch (err) {
      // Only "too many requests" and "cannot reach the server" are told apart:
      // neither says anything about the account.
      if (err instanceof ApiError && err.status === 429) setError("Too many requests. Wait a few minutes and try again.");
      else if (err instanceof ApiError && err.status === 0) setError("Cannot reach the server. Try again.");
      else setSent(true);
    } finally {
      setBusy(false);
    }
  }

  if (sent) {
    return (
      <LoginFrame>
        <div className={loginCard}>
          <PasswordHeader icon={<MailCheck />} title="Check your email">
            <p role="status">{RESET_LINK_SENT}</p>
          </PasswordHeader>
          <BackToSignIn />
        </div>
      </LoginFrame>
    );
  }

  return (
    <LoginFrame>
      <form onSubmit={(e) => void onSubmit(e)} className={loginCard}>
        <PasswordHeader icon={<KeyRound />} title="Forgot password">
          <p>Enter your username. We email a link that sets a new password.</p>
        </PasswordHeader>
        {error && <ErrorBanner>{error}</ErrorBanner>}
        <div className="space-y-1">
          <label htmlFor="username" className="block text-sm font-medium">
            Username
          </label>
          <input
            id="username"
            className={`${inputClass} h-9 w-full`}
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            required
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </div>
        <Button type="submit" variant="primary" className="h-10 w-full text-sm" disabled={busy}>
          {busy ? "Sending…" : "Send reset link"}
        </Button>
        <BackToSignIn />
      </form>
    </LoginFrame>
  );
}
