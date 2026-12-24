// Two-factor sign-in: set up with a QR code and a first code, recovery
// codes, regenerate them, turn it off.
import { useState, type FormEvent, type ReactNode } from "react";
import {
  disableTwoFactor,
  enableTwoFactor,
  regenerateRecoveryCodes,
  setupTwoFactor,
  type TwoFactorSetup,
} from "../../api/account";
import { ApiError } from "../../api/client";
import { useAuth } from "../../auth/context";
import { ActionPanel, FormSection, PanelFoot, SettingsHeader, settingsPage } from "../../components/SettingsList";
import { Badge, Button, ErrorBanner } from "../../components/ui";
import { accountParent, CodeField, Field } from "./Field";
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
  return err instanceof ApiError ? { message: err.message, field: err.field } : { message: "Something went wrong." };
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
    <Button onClick={() => go({ kind: "idle" })}>
      Cancel
    </Button>
  );

  let body: ReactNode;
  if (view.kind === "codes") {
    body = <RecoveryCodesPanel codes={view.codes} username={user.username} onDone={() => go({ kind: "idle" })} />;
  } else if (view.kind === "password") {
    body = (
      <form onSubmit={(e) => void submit(e, async () => go({ kind: "scan", setup: await setupTwoFactor(password) }))}>
        <FormSection
          title="Set up"
          description="Enter your password to start. You need an authenticator app on your phone."
          foot={
            <PanelFoot note={null}>
              {cancel}
              <Button type="submit" variant="primary" disabled={busy}>
                Continue
              </Button>
            </PanelFoot>
          }
        >
          <div className="max-w-md space-y-4">
            {error && <ErrorBanner>{error.message}</ErrorBanner>}
            <Field
              id="password"
              label="Password"
              type="password"
              autoComplete="current-password"
              required
              autoFocus
              invalid={error?.field === "password"}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>
        </FormSection>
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
        <FormSection
          title="Set up"
          description="Two steps, then every sign-in asks for a code."
          foot={
            <PanelFoot note={null}>
              {cancel}
              <Button type="submit" variant="primary" disabled={busy}>
                Turn on
              </Button>
            </PanelFoot>
          }
        >
          <ol className="grid list-inside list-decimal gap-6 text-sm marker:font-medium sm:grid-cols-2">
            <li className="[&>*+*]:mt-3">
              <span className="font-medium">Scan this QR code with your authenticator app.</span>
              <img
                src={setup.qr}
                alt="QR code for your authenticator app"
                width={200}
                height={200}
                className="block rounded-md border border-line bg-white p-2"
              />
              <p className="text-muted">Can't scan it? Enter this key in the app instead:</p>
              <div className="flex flex-wrap items-center gap-2">
                <code aria-label="Setup key" className="rounded-md bg-bg px-2 py-1 font-mono text-code break-all">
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
            <li className="[&>*+*]:mt-3">
              <span className="font-medium">Enter the 6-digit code the app shows.</span>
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
        </FormSection>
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
        <FormSection
          title={regenerate ? "New recovery codes" : "Turn off two-factor sign-in"}
          description={
            regenerate
              ? "You get 10 new recovery codes; the old ones stop working."
              : "Signing in will need only your password. Confirm with your password and a code."
          }
          foot={
            <PanelFoot note={null}>
              {cancel}
              <Button type="submit" variant={regenerate ? "primary" : "danger"} disabled={busy}>
                {regenerate ? "Get new codes" : "Turn off"}
              </Button>
            </PanelFoot>
          }
        >
          <div className="max-w-md space-y-4">
            {error && <ErrorBanner>{error.message}</ErrorBanner>}
            <Field
              id="password"
              label="Password"
              type="password"
              autoComplete="current-password"
              required
              autoFocus
              invalid={error?.field === "password"}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
            <CodeField value={code} onChange={setCode} invalid={error?.field === "code"} />
          </div>
        </FormSection>
      </form>
    );
  } else if (enabled) {
    body = (
      <>
        <ActionPanel
          title="Recovery codes"
          description={
            <span className={left <= 3 ? "font-medium text-warn" : ""}>
              {left === 1 ? "1 recovery code left." : `${left} recovery codes left.`}
            </span>
          }
        >
          <Button onClick={() => go({ kind: "regenerate" })}>New recovery codes</Button>
        </ActionPanel>
        <ActionPanel title="Turn off two-factor sign-in" description="Signing in will need only your password.">
          <Button variant="danger" onClick={() => go({ kind: "disable" })}>
            Turn off
          </Button>
        </ActionPanel>
      </>
    );
  } else {
    body = (
      <ActionPanel
        title="Protect your account with a second step"
        description="Signing in then also asks for a 6-digit code from an authenticator app on your phone. You get recovery codes in case you lose the phone."
      >
        <Button variant="primary" onClick={() => go({ kind: "password" })}>
          Set up
        </Button>
      </ActionPanel>
    );
  }

  return (
    <section className={settingsPage.narrow}>
      <SettingsHeader
        title="Two-factor authentication"
        parent={accountParent}
        badges={<Badge tone={enabled ? "ok" : "idle"}>{enabled ? "On" : "Off"}</Badge>}
        description={enabled ? "Signing in needs your password and a code from your authenticator app." : undefined}
      />
      <div className="space-y-4">{body}</div>
    </section>
  );
}
