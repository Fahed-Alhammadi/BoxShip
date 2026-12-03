// Two-factor sign-in: set up with a QR code and a first code, recovery
// codes, regenerate them, turn it off.
import { useState, type FormEvent, type ReactNode } from "react";
import { settingsPage } from "../../components/SettingsList";
import { ShieldCheck } from "lucide-react";
import {
  disableTwoFactor,
  enableTwoFactor,
  regenerateRecoveryCodes,
  setupTwoFactor,
  type TwoFactorSetup,
} from "../../api/account";
import { ApiError } from "../../api/client";
import { useAuth } from "../../auth/context";
import { Badge, Button, ErrorBanner } from "../../components/ui";
import { AccountHeader, BackLink, Card, CodeField, Field } from "./Field";
import { RecoveryCodesPanel } from "./RecoveryCodesPanel";

type View =
  | { kind: "idle" }
  | { kind: "password" }
  | { kind: "scan"; setup: TwoFactorSetup }
  | { kind: "codes"; codes: string[] }
  | { kind: "regenerate" }
  | { kind: "disable" };

interface FormError {
  message: string;
  field?: string;
}

function toFormError(err: unknown): FormError {
  return err instanceof ApiError ? { message: err.message, field: err.field } : { message: "something went wrong" };
}

/** The secret in groups of four, easier to type. */
function grouped(secret: string): string {
  return secret.replace(/(.{4})/g, "$1 ").trim();
}

export function TwoFactorPage() {
  const { state, refresh } = useAuth();
  const [view, setView] = useState<View>({ kind: "idle" });
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState<FormError | null>(null);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  if (state.status !== "authenticated") return null;
  const { user } = state;
  const enabled = user.twoFactorEnabled === true;
  const left = user.recoveryCodesLeft ?? 0;

  function go(next: View) {
    setView(next);
    setPassword("");
    setCode("");
    setError(null);
  }

  async function submit(e: FormEvent, action: () => Promise<void>) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await action();
    } catch (err) {
      setError(toFormError(err));
    } finally {
      setBusy(false);
    }
  }

  const cancel = (
    <Button className="h-9" onClick={() => go({ kind: "idle" })}>
      Cancel
    </Button>
  );

  let body: ReactNode;
  if (view.kind === "codes") {
    body = <RecoveryCodesPanel codes={view.codes} username={user.username} onDone={() => go({ kind: "idle" })} />;
  } else if (view.kind === "password") {
    body = (
      <form onSubmit={(e) => void submit(e, async () => go({ kind: "scan", setup: await setupTwoFactor(password) }))}>
        <Card>
          <p className="text-sm text-muted">Enter your password to start. You need an authenticator app on your phone.</p>
          {error && <ErrorBanner>{error.message}</ErrorBanner>}
          <Field
            id="password"
            label="Password"
            type="password"
            autoComplete="current-password"
            required
            invalid={error?.field === "password"}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <div className="flex justify-end gap-2">
            {cancel}
            <Button type="submit" variant="primary" className="h-9" disabled={busy}>
              Continue
            </Button>
          </div>
        </Card>
      </form>
    );
  } else if (view.kind === "scan") {
    const { setup } = view;
    body = (
      <form
        onSubmit={(e) =>
          void submit(e, async () => {
            const r = await enableTwoFactor(code);
            go({ kind: "codes", codes: r.recoveryCodes });
            await refresh();
          })
        }
      >
        <Card>
          <ol className="list-decimal space-y-4 pl-5 text-sm">
            <li className="space-y-2">
              <p>Scan this QR code with your authenticator app.</p>
              <img
                src={setup.qr}
                alt="QR code for your authenticator app"
                width={200}
                height={200}
                className="rounded-lg border border-line bg-white p-2 shadow-xs"
              />
              <p className="text-muted">Can't scan it? Enter this key in the app instead:</p>
              <div className="flex flex-wrap items-center gap-2">
                <code aria-label="Setup key" className="rounded-md bg-idle-bg px-2 py-1 font-mono text-sm break-all">
                  {grouped(setup.secret)}
                </code>
                <Button
                  onClick={() =>
                    void navigator.clipboard.writeText(setup.secret).then(
                      () => setCopied(true),
                      () => setCopied(false),
                    )
                  }
                >
                  {copied ? "Copied" : "Copy key"}
                </Button>
              </div>
            </li>
            <li className="space-y-2">
              <p>Enter the 6-digit code the app shows.</p>
              {error && <ErrorBanner>{error.message}</ErrorBanner>}
              <Field
                id="code"
                label="Code"
                className="font-mono tracking-widest"
                inputMode="numeric"
                autoComplete="one-time-code"
                pattern="[0-9]{6}"
                maxLength={6}
                placeholder="123456"
                required
                invalid={error?.field === "code"}
                value={code}
                onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
              />
            </li>
          </ol>
          <div className="flex justify-end gap-2">
            {cancel}
            <Button type="submit" variant="primary" className="h-9" disabled={busy}>
              Turn on
            </Button>
          </div>
        </Card>
      </form>
    );
  } else if (view.kind === "regenerate" || view.kind === "disable") {
    const regenerate = view.kind === "regenerate";
    body = (
      <form
        onSubmit={(e) =>
          void submit(e, async () => {
            if (regenerate) {
              const r = await regenerateRecoveryCodes(password, code);
              go({ kind: "codes", codes: r.recoveryCodes });
            } else {
              await disableTwoFactor(password, code);
              go({ kind: "idle" });
            }
            await refresh();
          })
        }
      >
        <Card>
          <p className="text-sm text-muted">
            {regenerate
              ? "You get 10 new recovery codes; the old ones stop working."
              : "Signing in will need only your password. Confirm with your password and a code."}
          </p>
          {error && <ErrorBanner>{error.message}</ErrorBanner>}
          <Field
            id="password"
            label="Password"
            type="password"
            autoComplete="current-password"
            required
            invalid={error?.field === "password"}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <CodeField value={code} onChange={setCode} invalid={error?.field === "code"} />
          <div className="flex justify-end gap-2">
            {cancel}
            <Button type="submit" variant={regenerate ? "primary" : "danger"} className="h-9" disabled={busy}>
              {regenerate ? "Get new codes" : "Turn off"}
            </Button>
          </div>
        </Card>
      </form>
    );
  } else if (enabled) {
    body = (
      <Card>
        <div className="flex items-center justify-between gap-2">
          <span className="font-medium">Two-factor sign-in</span>
          <Badge tone="ok">On</Badge>
        </div>
        <p className="text-sm text-muted">
          Signing in needs your password and a code from your authenticator app.{" "}
          <span className={left <= 3 ? "font-medium text-warn" : ""}>
            {left === 1 ? "1 recovery code left." : `${left} recovery codes left.`}
          </span>
        </p>
        <div className="flex flex-wrap gap-2">
          <Button className="h-9" onClick={() => go({ kind: "regenerate" })}>
            New recovery codes
          </Button>
          <Button variant="danger" className="h-9" onClick={() => go({ kind: "disable" })}>
            Turn off
          </Button>
        </div>
      </Card>
    );
  } else {
    body = (
      <Card>
        <div className="flex items-center justify-between gap-2">
          <span className="font-medium">Two-factor sign-in</span>
          <Badge tone="idle">Off</Badge>
        </div>
        <p className="text-sm text-muted">
          Protect your account with a second step at sign-in: a 6-digit code from an authenticator app on your phone. You
          also get recovery codes in case you lose the phone.
        </p>
        <Button variant="primary" className="h-9 w-full" onClick={() => go({ kind: "password" })}>
          Set up
        </Button>
      </Card>
    );
  }

  return (
    <section className={settingsPage.narrow}>
      <BackLink to="/settings/account">Account</BackLink>
      <AccountHeader icon={<ShieldCheck />} title="Two-factor authentication" />
      {body}
    </section>
  );
}
