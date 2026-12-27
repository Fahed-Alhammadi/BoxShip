// Settings → Email (admin): the mail server BoxShip sends through, the
// address used for links in emails, which emails are sent, and a test email.
import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, changedMeanwhile } from "../../api/client";
import {
  emailSettingsKey,
  HOST_OFFLINE_MINUTES,
  saveEmailSettings,
  sendTestEmail,
  useEmailSettings,
  type EmailSecurity,
  type EmailSettings,
  type EmailSettingsUpdate,
} from "../../api/email";
import { emailError } from "../../api/types";
import { useAuth } from "../../auth/context";
import { FieldsChanged } from "../../components/ChangedMeanwhile";
import { FormSection, SettingsGroup, SettingsHeader, settingsPage, SettingsState } from "../../components/SettingsList";
import { Button, ErrorBanner, inputClass, SaveBar, Segmented } from "../../components/ui";
import { pick, useFormDraft } from "../../components/useFormDraft";
import { useUnsavedGuard } from "../../components/useUnsavedGuard";
import { toast } from "../../toast";
import { NumberField, SwitchField } from "../ServerSettingsFields";

const SECURITY: readonly { id: EmailSecurity; label: string }[] = [
  { id: "starttls", label: "STARTTLS" },
  { id: "tls", label: "TLS" },
  { id: "none", label: "None" },
];

const SECURITY_HINT: Record<EmailSecurity, string> = {
  starttls: "Connects in plain text and switches to an encrypted connection first. Usual on port 587.",
  tls: "Encrypted from the first byte. Usual on port 465.",
  none: "Nothing is encrypted, the password included. Only for a mail server on your own network.",
};

const PORT: [number, number] = [1, 65535];

type Form = Omit<EmailSettings, "hasPassword" | "passwordVersion" | "port" | "hostOfflineMinutes"> & {
  port: string;
  hostOfflineMinutes: string;
};

/** What Save does with the stored password. */
type PasswordMode = "keep" | "replace" | "clear";

function toForm(v: EmailSettings): Form {
  return {
    enabled: v.enabled,
    host: v.host,
    port: String(v.port),
    security: v.security,
    username: v.username,
    fromAddress: v.fromAddress,
    fromName: v.fromName,
    publicUrl: v.publicUrl,
    notifyUpdateFailed: v.notifyUpdateFailed,
    notifyUpdateSucceeded: v.notifyUpdateSucceeded,
    notifyHostOffline: v.notifyHostOffline,
    hostOfflineMinutes: String(v.hostOfflineMinutes),
    welcomeEmail: v.welcomeEmail,
    forgotPassword: v.forgotPassword,
  };
}

const LABELS: Record<keyof Form, string> = {
  enabled: "Send email",
  host: "Server address",
  port: "Port",
  security: "Security",
  username: "Username",
  fromAddress: "From address",
  fromName: "From name",
  publicUrl: "Public address of BoxShip",
  notifyUpdateFailed: "Automatic update failed",
  notifyUpdateSucceeded: "Automatic update succeeded",
  notifyHostOffline: "Host offline",
  hostOfflineMinutes: "Offline for",
  welcomeEmail: "Welcome email for new users",
  forgotPassword: "Forgot password link on the sign-in page",
};

/** The settings as the API takes them, from a form that passed `check`. */
function toSettings(form: Form): Omit<EmailSettings, "hasPassword"> {
  return {
    ...form,
    host: form.host.trim(),
    port: Number(form.port),
    username: form.username.trim(),
    fromAddress: form.fromAddress.trim(),
    fromName: form.fromName.trim(),
    publicUrl: form.publicUrl.trim(),
    hostOfflineMinutes: Number(form.hostOfflineMinutes),
  };
}

function inRange(raw: string, [min, max]: [number, number]): boolean {
  const n = Number(raw.trim());
  return raw.trim() !== "" && Number.isInteger(n) && n >= min && n <= max;
}

/** Client-side check of what the form can know; returns [field, message] or null. */
function check(form: Form): [keyof Form, string] | null {
  if (!inRange(form.port, PORT)) return ["port", `must be between ${PORT[0]} and ${PORT[1]}`];
  if (!inRange(form.hostOfflineMinutes, HOST_OFFLINE_MINUTES)) {
    return ["hostOfflineMinutes", `must be between ${HOST_OFFLINE_MINUTES[0]} and ${HOST_OFFLINE_MINUTES[1]}`];
  }
  if (form.enabled && form.host.trim() === "") return ["host", "enter the mail server's address"];
  const from = emailError(form.fromAddress);
  if (from) return ["fromAddress", from];
  if (form.enabled && form.fromAddress.trim() === "") return ["fromAddress", "enter the address emails are sent from"];
  return null;
}

/** A labelled text input with an optional hint and the field's error. */
function TextField({
  label,
  value,
  onChange,
  error,
  hint,
  type = "text",
  placeholder,
  autoComplete = "off",
  className = "w-full",
  unit,
  trailing,
  onEnter,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  error?: string;
  hint?: ReactNode;
  type?: string;
  placeholder?: string;
  autoComplete?: string;
  className?: string;
  unit?: string;
  trailing?: ReactNode;
  /** Runs on Enter instead of submitting the form around the field. */
  onEnter?: () => void;
}) {
  const id = useId();
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <div className="flex flex-wrap items-center gap-2">
        <input
          id={id}
          type={type}
          inputMode={type === "number" ? "numeric" : undefined}
          placeholder={placeholder}
          autoComplete={autoComplete}
          spellCheck={false}
          className={`${inputClass} min-w-0 ${className} ${error ? "border-bad" : ""}`}
          value={value}
          aria-invalid={error ? true : undefined}
          aria-describedby={hint ? `${id}-hint` : undefined}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={(e) => {
            if (!onEnter || e.key !== "Enter") return;
            e.preventDefault();
            onEnter();
          }}
        />
        {unit && <span className="text-sm text-muted">{unit}</span>}
        {trailing}
      </div>
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-muted">
          {hint}
        </p>
      )}
      {error && <p className="text-xs text-bad">{error}</p>}
    </div>
  );
}

/** The mail server password: the stored one is never shown, only kept, replaced or cleared. */
function PasswordField({
  hasPassword,
  mode,
  onMode,
  value,
  onChange,
  error,
}: {
  hasPassword: boolean;
  mode: PasswordMode;
  onMode: (m: PasswordMode) => void;
  value: string;
  onChange: (v: string) => void;
  error?: string;
}) {
  if (!hasPassword || mode === "replace") {
    return (
      <TextField
        label={hasPassword ? "New password" : "Password"}
        type="password"
        autoComplete="new-password"
        value={value}
        onChange={onChange}
        error={error}
        hint={hasPassword ? "Replaces the saved password when you save." : "Leave empty when the mail server needs none."}
        trailing={hasPassword && <Button onClick={() => onMode("keep")}>Keep the saved password</Button>}
      />
    );
  }
  return (
    <div className="space-y-1">
      <p className="text-sm font-medium">Password</p>
      <div className="flex flex-wrap items-center gap-2">
        <p role="status" className="mr-1 text-sm text-muted">
          {mode === "clear" ? "The saved password is removed when you save." : "A password is saved."}
        </p>
        {mode === "clear" ? (
          <Button onClick={() => onMode("keep")}>Keep the saved password</Button>
        ) : (
          <>
            <Button onClick={() => onMode("replace")}>Replace</Button>
            <Button onClick={() => onMode("clear")}>Clear</Button>
          </>
        )}
      </div>
      {error && <p className="text-xs text-bad">{error}</p>}
    </div>
  );
}

/** Send test email: uses the saved settings, so it waits for unsaved changes to be saved. */
function TestEmail({ saved, dirty, defaultTo }: { saved: EmailSettings; dirty: boolean; defaultTo: string }) {
  const [to, setTo] = useState(defaultTo);
  const test = useMutation({ mutationFn: sendTestEmail });
  const address = to.trim();

  let blocked: string | null = null;
  if (dirty) blocked = "Save your changes first: the test uses the saved settings.";
  else if (!saved.enabled) blocked = "Turn on Send email and save first.";

  function send() {
    if (blocked || address === "" || test.isPending) return;
    test.mutate(address);
  }

  return (
    <FormSection title="Send test email" description="Checks the saved settings with a real email.">
      <TextField
        label="Send to"
        type="email"
        autoComplete="email"
        className="w-full sm:w-72"
        placeholder="name@example.com"
        value={to}
        onChange={(v) => {
          setTo(v);
          test.reset();
        }}
        onEnter={send}
        trailing={
          <Button disabled={blocked !== null || address === "" || test.isPending} onClick={send}>
            {test.isPending ? "Sending…" : "Send test email"}
          </Button>
        }
      />
      {blocked && <p className="text-xs text-muted">{blocked}</p>}
      {test.isSuccess && !blocked && (
        <p role="status" className="text-sm text-ok">
          Test email sent to {test.variables}. Check the inbox.
        </p>
      )}
      {test.error && !blocked && <ErrorBanner>{test.error.message}</ErrorBanner>}
    </FormSection>
  );
}

function EmailForm({ data, adminEmail }: { data: EmailSettings; adminEmail: string }) {
  const queryClient = useQueryClient();
  // Only what this admin changes, over the server's current values.
  const draft = useFormDraft<Form>(toForm(data));
  const form = draft.value;
  // The saved login a typed password was meant for: it must not end up at
  // another server because someone else changed the address meanwhile.
  const login = `${data.host}\n${data.username}`;
  const [passwordFor, setPasswordFor] = useState(login);
  const [password, setPassword] = useState("");
  const [passwordMode, setPasswordMode] = useState<PasswordMode>("keep");
  const [fieldError, setFieldError] = useState<{ field: string; message: string } | null>(null);

  const mutation = useMutation({
    mutationFn: (sent: { form: Form; password: string; update: EmailSettingsUpdate }) => saveEmailSettings(sent.update, data),
    onSuccess: (res, sent) => {
      queryClient.setQueryData(emailSettingsKey, res);
      draft.saved(sent.form, toForm(res));
      // A password typed while saving stays for the next save.
      if (password === sent.password) {
        setPassword("");
        setPasswordMode("keep");
      } else setPasswordFor(`${res.host}\n${res.username}`);
      toast("Settings saved.");
    },
    onError: (err) => {
      if (err instanceof ApiError && err.field) setFieldError({ field: err.field, message: err.message });
      if (changedMeanwhile(err)) void queryClient.invalidateQueries({ queryKey: emailSettingsKey });
    },
  });

  // What Save would do with the password: undefined keeps the stored one.
  let nextPassword: string | undefined;
  if (data.hasPassword) {
    if (passwordMode === "clear") nextPassword = "";
    else if (passwordMode === "replace" && password !== "") nextPassword = password;
  } else if (password !== "") nextPassword = password;

  const dirty = draft.dirty || nextPassword !== undefined;
  const passwordStale = nextPassword !== undefined && passwordFor !== login;
  const guard = useUnsavedGuard(dirty, "the email settings");

  const set = <K extends keyof Form>(k: K, v: Form[K]) => {
    draft.set({ [k]: v } as unknown as Partial<Form>);
    setFieldError(null);
  };

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!dirty || draft.conflicts.length > 0 || passwordStale || mutation.isPending) return;
    const bad = check(form);
    if (bad) {
      setFieldError({ field: bad[0], message: bad[1] });
      return;
    }
    const v: EmailSettingsUpdate = pick(toSettings(form), draft.changed);
    if (nextPassword !== undefined) v.password = nextPassword;
    mutation.mutate({ form, password, update: v });
  }

  // While the own save runs, its values may arrive through a refetch first.
  const conflicts = mutation.isPending ? [] : draft.conflicts.map((k) => LABELS[k]);
  const loginMoved = !mutation.isPending && passwordStale;
  if (loginMoved) conflicts.push("The mail server or username the typed password belongs to");
  const resetPassword = () => {
    setPassword("");
    setPasswordMode("keep");
  };

  const errorFor = (k: string) => (fieldError?.field === k ? fieldError.message : undefined);
  const generalError = mutation.error && !(mutation.error instanceof ApiError && mutation.error.field) ? mutation.error.message : null;

  return (
    <form onSubmit={submit} className="space-y-8" noValidate>
      {generalError && <ErrorBanner>{generalError}</ErrorBanner>}
      {guard.dialog}
      <SettingsGroup title="Mail server" description="The SMTP server BoxShip sends its emails through.">
        <SwitchField
          label="Send email"
          checked={form.enabled}
          onChange={(on) => set("enabled", on)}
          hint="While this is off, BoxShip sends no email at all."
        />
        <div className="grid items-start gap-x-6 gap-y-4 p-4 sm:grid-cols-2">
          <TextField
            label="Server address"
            placeholder="smtp.example.com"
            value={form.host}
            onChange={(v) => set("host", v)}
            error={errorFor("host")}
          />
          <TextField
            label="Port"
            type="number"
            className="w-24"
            value={form.port}
            onChange={(v) => set("port", v)}
            error={errorFor("port")}
          />
          <div className="space-y-1 sm:col-span-2">
            <p className="text-sm font-medium">Security</p>
            <Segmented label="Security" options={SECURITY} value={form.security} onChange={(v) => set("security", v)} />
            <p className={`text-xs ${form.security === "none" ? "text-warn" : "text-muted"}`}>{SECURITY_HINT[form.security]}</p>
            {errorFor("security") && <p className="text-xs text-bad">{errorFor("security")}</p>}
          </div>
          <TextField
            label="Username"
            value={form.username}
            onChange={(v) => set("username", v)}
            error={errorFor("username")}
            hint="Leave empty when the mail server needs no sign-in."
          />
          <PasswordField
            hasPassword={data.hasPassword}
            mode={passwordMode}
            onMode={(m) => {
              setPasswordMode(m);
              setPasswordFor(login);
              setPassword("");
              setFieldError(null);
            }}
            value={password}
            onChange={(v) => {
              if (password === "") setPasswordFor(login);
              setPassword(v);
              setFieldError(null);
            }}
            error={errorFor("password")}
          />
          <TextField
            label="From address"
            type="email"
            placeholder="boxship@example.com"
            value={form.fromAddress}
            onChange={(v) => set("fromAddress", v)}
            error={errorFor("fromAddress")}
            hint="The address emails are sent from. Most mail servers accept only their own addresses here."
          />
          <TextField
            label="From name"
            placeholder="BoxShip"
            value={form.fromName}
            onChange={(v) => set("fromName", v)}
            error={errorFor("fromName")}
          />
        </div>
      </SettingsGroup>

      <FormSection title="Links" description="Where links in emails lead.">
        <TextField
          label="Public address of BoxShip"
          type="url"
          placeholder="https://boxship.example.com"
          value={form.publicUrl}
          onChange={(v) => set("publicUrl", v)}
          error={errorFor("publicUrl")}
          hint="The address people open BoxShip at. It is used for links in emails, and Forgot password needs it. When it is set, agents must connect to this name or to an IP address of the server."
        />
      </FormSection>

      <SettingsGroup
        title="Notifications"
        description="Administrators with an email address receive the update and host emails."
      >
        <SwitchField
          label="Automatic update failed"
          checked={form.notifyUpdateFailed}
          onChange={(on) => set("notifyUpdateFailed", on)}
        />
        <SwitchField
          label="Automatic update succeeded"
          checked={form.notifyUpdateSucceeded}
          onChange={(on) => set("notifyUpdateSucceeded", on)}
        />
        <SwitchField
          label="Host offline"
          checked={form.notifyHostOffline}
          onChange={(on) => set("notifyHostOffline", on)}
        />
        {(form.notifyHostOffline || errorFor("hostOfflineMinutes")) && (
          <NumberField
            nested
            def={{ label: LABELS.hostOfflineMinutes, unit: "minutes", hint: "How long a host must be offline before the email is sent." }}
            bounds={HOST_OFFLINE_MINUTES}
            value={form.hostOfflineMinutes}
            onChange={(v) => set("hostOfflineMinutes", v)}
            error={errorFor("hostOfflineMinutes")}
          />
        )}
        <SwitchField
          label="Welcome email for new users"
          checked={form.welcomeEmail}
          onChange={(on) => set("welcomeEmail", on)}
          hint="Sent to a new user who has an email address."
        />
        <SwitchField
          label="Forgot password link on the sign-in page"
          checked={form.forgotPassword}
          onChange={(on) => set("forgotPassword", on)}
          hint={
            form.forgotPassword && form.publicUrl.trim() === ""
              ? "Needs the public address of BoxShip under Links."
              : "Users with an email address can ask for a link that sets a new password. It works for one hour."
          }
        />
      </SettingsGroup>

      <TestEmail saved={data} dirty={dirty} defaultTo={adminEmail} />

      <SaveBar show={dirty || mutation.isPending} note={conflicts.length > 0 ? "" : undefined}>
        {conflicts.length > 0 && (
          <div className="order-first w-full">
            <FieldsChanged
              fields={conflicts}
              onTheirs={() => {
                draft.takeTheirs();
                if (loginMoved) resetPassword();
              }}
              onMine={() => {
                draft.keepMine();
                setPasswordFor(login);
              }}
            />
          </div>
        )}
        <Button
          disabled={!dirty || mutation.isPending}
          onClick={() => {
            draft.reset();
            resetPassword();
            setFieldError(null);
          }}
        >
          Discard
        </Button>
        <Button type="submit" variant="primary" disabled={!dirty || conflicts.length > 0 || mutation.isPending}>
          {mutation.isPending ? "Saving…" : "Save"}
        </Button>
      </SaveBar>
    </form>
  );
}

export function EmailSettingsPage() {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const q = useEmailSettings(isAdmin);

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader title="Email" description="Mail server, notifications and password reset links." />
      {!isAdmin ? (
        <p className="text-sm text-muted">Only administrators can change email settings.</p>
      ) : (
        <>
          <SettingsState query={q} rows={8} />
          {q.data && <EmailForm data={q.data} adminEmail={state.user.email ?? ""} />}
        </>
      )}
    </section>
  );
}
