import { useTabTitle } from "../tabTitle";
import { useEffect, useState, type FormEvent } from "react";
import { Link, Navigate, useLocation, useNavigate } from "react-router";
import { KeyRound } from "lucide-react";
import { authOptions } from "../api/account";
import { ApiError } from "../api/client";
import { isPasskeyCancelled, passkeyErrorMessage, passkeysSupported } from "../api/passkeys";
import { useAuth } from "../auth/context";
import { APP_NAME } from "../config";
import { Button, ErrorBanner, inputClass } from "../components/ui";
import { loginButton, loginField, LoginFrame, LoginTitle } from "./LoginFrame";

const SIGN_IN_EXPIRED = "sign-in expired, start again";

/**
 * What the server says the sign-in page may offer: "Forgot password?" and
 * passkey sign-in. Both are off while unknown.
 */
function useSignInOptions(): { forgotPassword: boolean; passkeys: boolean } {
  const [options, setOptions] = useState({ forgotPassword: false, passkeys: false });
  useEffect(() => {
    let cancelled = false;
    authOptions()
      .then((o) => {
        if (!cancelled) setOptions({ forgotPassword: o?.forgotPassword === true, passkeys: o?.passkeys === true });
      })
      .catch(() => {
        // An older server or no connection: no link, no passkey button.
      });
    return () => {
      cancelled = true;
    };
  }, []);
  return options;
}

/** The page to open after signing in: the one that asked for it, when it is a page of this app. */
function returnTo(state: unknown): string {
  const from = (state as { from?: unknown } | null)?.from;
  return typeof from === "string" && /^\/(?![/\\])/.test(from) ? from : "/";
}

export function LoginPage() {
  useTabTitle("Sign in");
  const { state, login, loginSecondStep, loginWithPasskey } = useAuth();
  const navigate = useNavigate();
  const target = returnTo(useLocation().state);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [challenge, setChallenge] = useState<string | null>(null);
  const [useRecovery, setUseRecovery] = useState(false);
  const [code, setCode] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const options = useSignInOptions();
  const forgotPassword = options.forgotPassword;
  // Only where it can work: the server offers it and this browser, at this address, has WebAuthn.
  const [passkeys] = useState(passkeysSupported);
  const offerPasskey = options.passkeys && passkeys;

  if (state.status === "authenticated") return <Navigate to={target} replace />;

  function backToPassword(message: string | null = null) {
    setChallenge(null);
    setCode("");
    setUseRecovery(false);
    setPassword("");
    setError(message);
  }

  async function run(action: () => Promise<void>) {
    setBusy(true);
    setError(null);
    try {
      await action();
    } catch (err) {
      const message = err instanceof ApiError ? err.message : "sign-in failed";
      if (challenge && message === SIGN_IN_EXPIRED) backToPassword("Sign-in expired. Enter your password again.");
      else setError(message);
    } finally {
      setBusy(false);
    }
  }

  function onPassword(e: FormEvent) {
    e.preventDefault();
    void run(async () => {
      const next = await login(username, password);
      if (next) {
        setChallenge(next.challenge);
        return;
      }
      void navigate(target, { replace: true });
    });
  }

  async function onPasskey() {
    setBusy(true);
    setError(null);
    try {
      await loginWithPasskey();
      void navigate(target, { replace: true });
    } catch (err) {
      // Closing the browser's sheet is a choice, not a failure: back to the form.
      if (!isPasskeyCancelled(err)) setError(passkeyErrorMessage(err, "Could not sign in with a passkey. Try again."));
    } finally {
      setBusy(false);
    }
  }

  function onCode(e: FormEvent) {
    e.preventDefault();
    if (!challenge) return;
    const value = code.trim();
    void run(async () => {
      await loginSecondStep(challenge, useRecovery ? { recoveryCode: value } : { code: value });
      void navigate(target, { replace: true });
    });
  }

  if (challenge) {
    return (
      <LoginFrame>
        <form onSubmit={onCode} className="space-y-5">
          <LoginTitle title="Two-factor sign-in">
            {useRecovery
              ? "Enter one of the recovery codes you saved when you turned on two-factor sign-in. Each code works once."
              : "Enter the 6-digit code from your authenticator app."}
          </LoginTitle>
          {error && <ErrorBanner>{error}</ErrorBanner>}
          <div className="space-y-1">
            <label htmlFor="code" className="block text-sm font-medium">
              {useRecovery ? "Recovery code" : "Code"}
            </label>
            {useRecovery ? (
              <input
                id="code"
                key="recovery"
                className={`${inputClass} ${loginField} font-mono`}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                placeholder="abcd-efgh-ij"
                autoFocus
                required
                value={code}
                onChange={(e) => setCode(e.target.value)}
              />
            ) : (
              <input
                id="code"
                key="totp"
                className={`${inputClass} h-12 w-full font-mono text-xl tracking-[0.4em]`}
                inputMode="numeric"
                autoComplete="one-time-code"
                pattern="[0-9]{6}"
                maxLength={6}
                placeholder="123456"
                autoFocus
                required
                value={code}
                onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
              />
            )}
          </div>
          <Button type="submit" variant="primary" className={loginButton} disabled={busy}>
            Verify
          </Button>
          <div className="flex flex-wrap items-center justify-between gap-x-4 text-sm">
            <button type="button" className="min-h-10 cursor-pointer text-muted hover:text-fg" onClick={() => backToPassword()}>
              ‹ Back
            </button>
            <button
              type="button"
              className="min-h-10 cursor-pointer text-accent hover:underline"
              onClick={() => {
                setUseRecovery(!useRecovery);
                setCode("");
                setError(null);
              }}
            >
              {useRecovery ? "Use the authenticator app" : "Use a recovery code instead"}
            </button>
          </div>
        </form>
      </LoginFrame>
    );
  }

  return (
    <LoginFrame>
      <form onSubmit={onPassword} className="space-y-5">
        <LoginTitle title={`Sign in to ${APP_NAME}`} />
        {error && <ErrorBanner>{error}</ErrorBanner>}
        <div className="space-y-1">
          <label htmlFor="username" className="block text-sm font-medium">
            Username
          </label>
          <input
            id="username"
            className={`${inputClass} ${loginField}`}
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            required
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </div>
        <div className="relative space-y-1">
          <label htmlFor="password" className="block text-sm font-medium">
            Password
          </label>
          <input
            id="password"
            type="password"
            className={`${inputClass} ${loginField}`}
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          {/* Beside the label, but after the field for the Tab key; it never moves the form when it comes. */}
          {forgotPassword && (
            <Link to="/forgot-password" className="absolute -top-2.5 right-0 inline-flex min-h-10 items-center text-sm text-accent hover:underline">
              Forgot password?
            </Link>
          )}
        </div>
        <Button type="submit" variant="primary" className={loginButton} disabled={busy}>
          Sign in
        </Button>
        {offerPasskey && (
          <>
            <div role="separator" className="flex items-center gap-3 text-xs text-muted">
              <span aria-hidden="true" className="h-px flex-1 bg-line" />
              or
              <span aria-hidden="true" className="h-px flex-1 bg-line" />
            </div>
            <Button className={loginButton} disabled={busy} onClick={() => void onPasskey()}>
              <KeyRound aria-hidden="true" />
              Sign in with a passkey
            </Button>
          </>
        )}
      </form>
    </LoginFrame>
  );
}
