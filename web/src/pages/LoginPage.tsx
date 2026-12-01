import { useState, type FormEvent } from "react";
import { Navigate, useNavigate } from "react-router";
import { ShieldCheck } from "lucide-react";
import { ApiError } from "../api/client";
import type { Branding } from "../api/types";
import { useAuth } from "../auth/context";
import { useBranding } from "../branding/useBranding";
import { BrandMark } from "../components/BrandMark";
import { Wordmark } from "../components/Logo";
import { APP_NAME } from "../config";
import { Button, ErrorBanner, inputClass } from "../components/ui";

const SIGN_IN_EXPIRED = "sign-in expired, start again";

export function LoginPage() {
  const { state, login, loginSecondStep } = useAuth();
  const { appName, loginBanner } = useBranding();
  const navigate = useNavigate();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [challenge, setChallenge] = useState<string | null>(null);
  const [useRecovery, setUseRecovery] = useState(false);
  const [code, setCode] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  if (state.status === "authenticated") return <Navigate to="/" replace />;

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
      void navigate("/", { replace: true });
    });
  }

  function onCode(e: FormEvent) {
    e.preventDefault();
    if (!challenge) return;
    const value = code.trim();
    void run(async () => {
      await loginSecondStep(challenge, useRecovery ? { recoveryCode: value } : { code: value });
      void navigate("/", { replace: true });
    });
  }

  const card = "relative w-full max-w-sm space-y-4 rounded-xl border border-line bg-surface p-7 shadow-2xl shadow-black/30";

  if (challenge) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-nav-bg bg-[radial-gradient(ellipse_at_top,rgb(1_90_208/0.35),transparent_60%)] p-4">
        <form onSubmit={onCode} className={card}>
          <div className="flex flex-col items-center gap-2 text-center">
            <span
              aria-hidden="true"
              className="flex size-12 items-center justify-center rounded-full bg-accent/10 text-accent"
            >
              <ShieldCheck className="size-6" />
            </span>
            <h1 className="text-xl font-semibold tracking-tight">Two-factor sign-in</h1>
            <p className="text-sm text-muted">
              {useRecovery
                ? "Enter one of the recovery codes you saved when you turned on two-factor sign-in. Each code works once."
                : "Enter the 6-digit code from your authenticator app."}
            </p>
          </div>
          {error && <ErrorBanner>{error}</ErrorBanner>}
          <div className="space-y-1">
            <label htmlFor="code" className="block text-sm font-medium">
              {useRecovery ? "Recovery code" : "Code"}
            </label>
            {useRecovery ? (
              <input
                id="code"
                key="recovery"
                className={`${inputClass} h-10 w-full text-center font-mono`}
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
                className={`${inputClass} h-10 w-full text-center font-mono text-base tracking-[0.4em]`}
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
          <Button type="submit" variant="primary" className="h-10 w-full text-sm" disabled={busy}>
            Verify
          </Button>
          <div className="flex flex-wrap justify-between gap-2 border-t border-line pt-3 text-sm">
            <button type="button" className="cursor-pointer text-muted hover:text-accent" onClick={() => backToPassword()}>
              ‹ Back
            </button>
            <button
              type="button"
              className="cursor-pointer text-accent hover:underline"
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
      </div>
    );
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-nav-bg bg-[radial-gradient(ellipse_at_top,rgb(1_90_208/0.35),transparent_60%)] p-4">
      <form onSubmit={onPassword} className={card}>
        <LoginHeader appName={appName} banner={loginBanner} />
        {error && <ErrorBanner>{error}</ErrorBanner>}
        <div className="space-y-1">
          <label htmlFor="username" className="block text-sm font-medium">
            Username
          </label>
          <input
            id="username"
            className={`${inputClass} h-9 w-full`}
            autoComplete="username"
            autoFocus
            required
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <label htmlFor="password" className="block text-sm font-medium">
            Password
          </label>
          <input
            id="password"
            type="password"
            className={`${inputClass} h-9 w-full`}
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </div>
        <Button type="submit" variant="primary" className="h-10 w-full text-sm" disabled={busy}>
          Sign in
        </Button>
      </form>
    </div>
  );
}

/**
 * The login card's top: the mark, the app name and the admin's banner.
 * With the built-in name and logo it shows the full BoxShip logo (the
 * name stays in the heading for screen readers); a custom name or logo
 * shows the mark and the name as text.
 * Both texts are plain text nodes (never HTML); the banner keeps its line
 * breaks. `preview` (the Branding settings) renders the name without a
 * heading and takes the logo to show.
 */
export function LoginHeader({
  appName,
  banner,
  logo,
  preview = false,
}: {
  appName: string;
  banner: string;
  logo?: Branding["logo"];
  preview?: boolean;
}) {
  const current = useBranding().logo;
  const builtIn = appName === APP_NAME && !(logo === undefined ? current : logo);
  const nameClass = builtIn ? "sr-only" : "text-xl font-semibold tracking-tight break-words";
  return (
    <div className="flex flex-col items-center gap-3 text-center">
      {builtIn ? <Wordmark height={preview ? 48 : 64} /> : <BrandMark size={64} logo={logo} />}
      {preview ? <p className={nameClass}>{appName}</p> : <h1 className={nameClass}>{appName}</h1>}
      {banner && (
        <p data-testid="login-banner" className="w-full text-left text-sm break-words whitespace-pre-line text-muted">
          {banner}
        </p>
      )}
    </div>
  );
}
