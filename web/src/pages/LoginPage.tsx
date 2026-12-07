import { useTabTitle } from "../tabTitle";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { Link, Navigate, useNavigate } from "react-router";
import { KeyRound, ShieldCheck } from "lucide-react";
import { authOptions } from "../api/account";
import { ApiError } from "../api/client";
import { isPasskeyCancelled, passkeyErrorMessage, passkeysSupported } from "../api/passkeys";
import type { Branding } from "../api/types";
import { useAuth } from "../auth/context";
import { useBranding } from "../branding/useBranding";
import { BrandMark } from "../components/BrandMark";
import { Wordmark } from "../components/Logo";
import { APP_NAME } from "../config";
import { Button, ErrorBanner, inputClass } from "../components/ui";

const SIGN_IN_EXPIRED = "sign-in expired, start again";

/** The card of the sign-in screens: a card on navy on small screens, plain on the wide layout's panel. */
export const loginCard =
  "relative w-full max-w-sm space-y-4 rounded-lg border border-line bg-surface p-7 shadow-2xl shadow-black/30 lg:border-0 lg:p-0 lg:shadow-none";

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

export function LoginPage() {
  useTabTitle("Sign in");
  const { state, login, loginSecondStep, loginWithPasskey } = useAuth();
  const { appName, loginBanner } = useBranding();
  const navigate = useNavigate();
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

  async function onPasskey() {
    setBusy(true);
    setError(null);
    try {
      await loginWithPasskey();
      void navigate("/", { replace: true });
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
      void navigate("/", { replace: true });
    });
  }

  const card = loginCard;

  if (challenge) {
    return (
      <LoginFrame>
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
      </LoginFrame>
    );
  }

  return (
    <LoginFrame>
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
        {forgotPassword && (
          <p className="text-center text-sm">
            <Link to="/forgot-password" className="text-accent hover:underline">
              Forgot password?
            </Link>
          </p>
        )}
        {offerPasskey && (
          <>
            <div role="separator" className="flex items-center gap-3 text-xs text-muted">
              <span aria-hidden="true" className="h-px flex-1 bg-line" />
              or
              <span aria-hidden="true" className="h-px flex-1 bg-line" />
            </div>
            <Button className="h-10 w-full text-sm" disabled={busy} onClick={() => void onPasskey()}>
              <KeyRound aria-hidden="true" />
              Sign in with a passkey
            </Button>
          </>
        )}
      </form>
    </LoginFrame>
  );
}

/** How high each pile of the sign-in picture is, and which boxes are amber (update) or cyan. */
const ART_PILES: ("b" | "c" | "u")[][] = [
  ["c", "b", "u"],
  ["b", "b"],
  ["b", "c", "b"],
  ["c"],
  ["b", "b"],
  ["b", "c", "b"],
  ["b", "b"],
];
const ART_FILL = { b: "", c: "[--yard-fill:var(--box-self)]", u: "[--yard-fill:var(--box-warn)]" } as const;

/**
 * The sign-in screen: on wide screens a navy panel with a yard of boxes
 * beside the form; on small ones the form alone on navy.
 */
export function LoginFrame({ children }: { children: ReactNode }) {
  return (
    <div className="grid min-h-screen bg-nav-bg lg:grid-cols-[1.15fr_1fr]">
      <div aria-hidden="true" className="hidden flex-col justify-end p-14 text-white lg:flex">
        <div className="flex items-end gap-2.5 border-b-2 border-nav-line pb-3">
          {ART_PILES.map((pile, i) => (
            <div key={i} className="flex flex-col-reverse gap-1">
              {pile.map((kind, j) => (
                <span key={j} className={`yard-box h-7 w-20 ${ART_FILL[kind]}`} />
              ))}
            </div>
          ))}
        </div>
        <p className="font-wide mt-9 max-w-[16em] text-3xl leading-tight font-semibold">
          Every container on every host, in one place.
        </p>
      </div>
      <div className="flex items-center justify-center p-4 lg:bg-surface">{children}</div>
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
