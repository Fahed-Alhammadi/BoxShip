// Passkeys on the Account page: the list, Rename and Remove per row, and
// "Add a passkey" (name, password and a code with two-factor on, then the
// browser's own sheet). Where the browser or the address cannot use passkeys
// the list and Remove stay and one line says why nothing can be added.
import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { ApiError } from "../../api/client";
import {
  beginPasskey,
  createPasskeyCredential,
  defaultPasskeyName,
  finishPasskey,
  isPasskeyCancelled,
  MAX_PASSKEY_NAME_LENGTH,
  passkeyErrorMessage,
  passkeysKey,
  passkeysUnsupportedReason,
  removePasskey,
  renamePasskey,
  usePasskeys,
  type Passkey,
  type PasskeyRegistration,
} from "../../api/passkeys";
import { FormSection } from "../../components/SettingsList";
import { Button, ErrorBanner } from "../../components/ui";
import { FormDialog } from "../users/shared";
import { CodeField, Field } from "./Field";

/** The most passkeys one account can have (the server's limit). */
const MAX_PASSKEYS = 10;

interface FormError {
  message: string;
  field?: string;
}

function toFormError(err: unknown, fallback: string): FormError {
  if (err instanceof ApiError) return { message: err.message, field: err.field };
  return { message: passkeyErrorMessage(err, fallback) };
}

function nameError(name: string): string | null {
  if (!name.trim()) return "Give the passkey a name.";
  if ([...name.trim()].length > MAX_PASSKEY_NAME_LENGTH) return `Use at most ${MAX_PASSKEY_NAME_LENGTH} characters.`;
  return null;
}

/** A date without the time, in the browser's own format. */
function day(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "—" : d.toLocaleDateString();
}

function AddPasskeyDialog({ twoFactor, onClose, onAdded }: { twoFactor: boolean; onClose: () => void; onAdded: (p: Passkey) => void }) {
  const [name, setName] = useState(defaultPasskeyName);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState<FormError | null>(null);
  const [busy, setBusy] = useState(false);
  // A started registration is kept while the password and code stay the same,
  // so closing the browser's sheet and trying again does not need a new code.
  const pending = useRef<{ registration: PasskeyRegistration; credential?: unknown } | null>(null);

  function secret(set: (v: string) => void) {
    return (v: string) => {
      set(v);
      setError(null);
      pending.current = null;
    };
  }

  async function submit() {
    for (const [field, message] of [
      ["name", nameError(name)],
      ["password", password ? null : "Enter your password."],
      ["code", twoFactor && !code ? "Enter a code from your authenticator app." : null],
    ] as const) {
      if (message) return setError({ message, field });
    }
    setBusy(true);
    setError(null);
    try {
      pending.current ??= { registration: await beginPasskey(password, twoFactor ? code : "") };
      const step = pending.current;
      try {
        step.credential ??= await createPasskeyCredential(step.registration);
      } catch (err) {
        // Closing the browser's sheet is a choice, not a failure: back to the form.
        if (isPasskeyCancelled(err)) return;
        throw err;
      }
      try {
        onAdded(await finishPasskey(step.registration.challengeId, name.trim(), step.credential));
      } catch (err) {
        // Only a refused name can be sent again; anything else starts over.
        if (!(err instanceof ApiError && err.field === "name")) pending.current = null;
        throw err;
      }
    } catch (err) {
      setError(toFormError(err, "Could not add the passkey. Try again."));
    } finally {
      setBusy(false);
    }
  }

  return (
    <FormDialog title="Add a passkey" submitLabel="Continue" busy={busy} onSubmit={() => void submit()} onClose={onClose}>
      <p className="text-sm text-muted">
        Confirm it is you, then your browser asks where to keep the passkey: this device, a phone, a security key or a
        password manager.
      </p>
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      <Field
        id="passkey-name"
        label="Name"
        hint="Shown in your list, to tell your passkeys apart."
        maxLength={MAX_PASSKEY_NAME_LENGTH}
        autoComplete="off"
        invalid={error?.field === "name"}
        value={name}
        onChange={(e) => {
          setName(e.target.value);
          setError(null);
        }}
      />
      <Field
        id="passkey-password"
        label="Current password"
        type="password"
        autoComplete="current-password"
        invalid={error?.field === "password"}
        value={password}
        onChange={(e) => secret(setPassword)(e.target.value)}
      />
      {twoFactor && (
        <CodeField id="passkey-code" value={code} onChange={secret(setCode)} invalid={error?.field === "code"} />
      )}
    </FormDialog>
  );
}

function RenamePasskeyDialog({ passkey, onClose, onDone }: { passkey: Passkey; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState(passkey.name);
  const [error, setError] = useState<FormError | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit() {
    const bad = nameError(name);
    if (bad) return setError({ message: bad, field: "name" });
    if (name.trim() === passkey.name) return onClose();
    setBusy(true);
    setError(null);
    try {
      await renamePasskey(passkey.id, name.trim());
      onDone();
    } catch (err) {
      setBusy(false);
      setError(toFormError(err, "Could not rename the passkey."));
    }
  }

  return (
    <FormDialog title="Rename passkey" submitLabel="Rename" busy={busy} onSubmit={() => void submit()} onClose={onClose}>
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      <Field
        id="passkey-rename"
        label="Name"
        maxLength={MAX_PASSKEY_NAME_LENGTH}
        autoComplete="off"
        invalid={error?.field === "name"}
        value={name}
        onChange={(e) => {
          setName(e.target.value);
          setError(null);
        }}
      />
    </FormDialog>
  );
}

function RemovePasskeyDialog({
  passkey,
  twoFactor,
  onClose,
  onDone,
}: {
  passkey: Passkey;
  twoFactor: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState<FormError | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit() {
    setBusy(true);
    setError(null);
    try {
      await removePasskey(passkey.id, password, twoFactor ? code : "");
      onDone();
    } catch (err) {
      setBusy(false);
      setError(toFormError(err, "Could not remove the passkey."));
    }
  }

  return (
    <FormDialog
      title="Remove passkey"
      submitLabel="Remove passkey"
      danger
      busy={busy}
      submitDisabled={password === "" || (twoFactor && code === "")}
      onSubmit={() => void submit()}
      onClose={onClose}
    >
      <p className="text-sm text-muted">
        You can no longer sign in with <strong className="break-words text-fg">{passkey.name}</strong>. It stays on your
        device or in your password manager until you delete it there.
      </p>
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      <Field
        id="passkey-remove-password"
        label="Password"
        type="password"
        autoComplete="current-password"
        invalid={error?.field === "password"}
        value={password}
        onChange={(e) => setPassword(e.target.value)}
      />
      {twoFactor && (
        <CodeField id="passkey-remove-code" value={code} onChange={setCode} invalid={error?.field === "code"} />
      )}
    </FormDialog>
  );
}

type Dialog = { kind: "add" } | { kind: "rename"; passkey: Passkey } | { kind: "remove"; passkey: Passkey };

/** The Passkeys part of the Account page. `twoFactor`: the account has two-factor sign-in on. */
export function PasskeysSection({ twoFactor }: { twoFactor: boolean }) {
  const queryClient = useQueryClient();
  const passkeys = usePasskeys();
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [unsupported] = useState(passkeysUnsupportedReason);

  // A server without passkeys answers 404: no section at all.
  if (passkeys.error instanceof ApiError && passkeys.error.status === 404) return null;

  const list = passkeys.data ?? [];
  const full = list.length >= MAX_PASSKEYS;

  function done(message: string) {
    setDialog(null);
    setNotice(message);
    void queryClient.invalidateQueries({ queryKey: passkeysKey });
  }

  return (
    <FormSection
      title="Passkeys"
      description="A passkey signs you in with this device's screen lock, your phone or a security key. Signing in with one needs no password or code."
    >
      {passkeys.error && <ErrorBanner>{passkeys.error.message}</ErrorBanner>}
      {passkeys.isPending && <p className="text-sm text-muted">Loading…</p>}
      {passkeys.data && list.length === 0 && <p className="text-sm text-muted">No passkeys yet.</p>}
      {list.length > 0 && (
        <ul aria-label="Your passkeys" className="divide-y divide-line overflow-hidden rounded-md border border-line">
          {list.map((p) => (
            <li key={p.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
              <KeyRound aria-hidden="true" className="size-4 shrink-0 text-muted" />
              <div className="min-w-0 flex-1 basis-40">
                <p className="font-medium break-words">{p.name}</p>
                <p className="text-xs text-muted">
                  Added {day(p.createdAt)} · {p.lastUsedAt ? `Last used ${day(p.lastUsedAt)}` : "Never used"}
                </p>
              </div>
              <div className="ml-auto flex gap-2">
                <Button aria-label={`Rename ${p.name}`} onClick={() => setDialog({ kind: "rename", passkey: p })}>
                  Rename
                </Button>
                <Button
                  variant="danger"
                  aria-label={`Remove ${p.name}`}
                  onClick={() => setDialog({ kind: "remove", passkey: p })}
                >
                  Remove
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}
      {unsupported ? (
        <p className="text-sm text-muted">{unsupported}</p>
      ) : full ? (
        <p className="text-sm text-muted">
          You have {MAX_PASSKEYS} passkeys, the most an account can have. Remove one to add another.
        </p>
      ) : (
        <div className="flex flex-wrap items-center justify-end gap-3">
          {notice && (
            <span role="status" className="mr-auto text-sm text-ok">
              {notice}
            </span>
          )}
          <Button variant="primary" disabled={!passkeys.data} onClick={() => setDialog({ kind: "add" })}>
            Add a passkey
          </Button>
        </div>
      )}
      {(unsupported || full) && notice && (
        <p role="status" className="text-sm text-ok">
          {notice}
        </p>
      )}

      {dialog?.kind === "add" && (
        <AddPasskeyDialog
          twoFactor={twoFactor}
          onClose={() => setDialog(null)}
          onAdded={(p) => {
            queryClient.setQueryData<Passkey[]>(passkeysKey, (old) => [...(old ?? []).filter((x) => x.id !== p.id), p]);
            done("Passkey added.");
          }}
        />
      )}
      {dialog?.kind === "rename" && (
        <RenamePasskeyDialog passkey={dialog.passkey} onClose={() => setDialog(null)} onDone={() => done("Passkey renamed.")} />
      )}
      {dialog?.kind === "remove" && (
        <RemovePasskeyDialog
          passkey={dialog.passkey}
          twoFactor={twoFactor}
          onClose={() => setDialog(null)}
          onDone={() => done("Passkey removed.")}
        />
      )}
    </FormSection>
  );
}
