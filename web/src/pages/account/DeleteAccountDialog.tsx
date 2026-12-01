// Delete your own account: explains what goes, asks for the password (and a
// code with two-factor sign-in on). The server refuses the last admin (409):
// the message stays and the button is disabled.
import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { deleteAccount } from "../../api/account";
import { ApiError } from "../../api/client";
import { Button, ErrorBanner } from "../../components/ui";
import { CodeField, Field } from "./Field";

interface Props {
  username: string;
  twoFactor: boolean;
  onCancel: () => void;
  onDeleted: () => void;
}

export function DeleteAccountDialog({ username, twoFactor, onCancel, onDeleted }: Props) {
  const ref = useRef<HTMLFormElement>(null);
  const titleId = useId();
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState<{ message: string; field?: string } | null>(null);
  const [blocked, setBlocked] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    ref.current?.querySelector<HTMLElement>("input")?.focus();
    return () => previous?.focus?.();
  }, []);

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onCancel();
    }
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await deleteAccount(password, twoFactor ? code : undefined);
      onDeleted();
    } catch (err) {
      if (err instanceof ApiError) {
        setError({ message: err.message, field: err.field });
        if (err.status === 409) setBlocked(true);
      } else {
        setError({ message: "could not delete the account" });
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onCancel}>
      <form
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        onSubmit={(e) => void onSubmit(e)}
        className="w-full max-w-md space-y-3 rounded-xl border border-line bg-surface p-5 shadow-2xl"
      >
        <h2 id={titleId} className="text-base font-semibold">
          Delete account
        </h2>
        <p className="text-sm text-muted">
          This deletes the account <strong className="text-fg">{username}</strong>: your sign-in, sessions, two-factor
          settings and host access. Containers, images and other things on your hosts stay as they are. This cannot be
          undone.
        </p>
        {error && <ErrorBanner>{error.message}</ErrorBanner>}
        <Field
          id="delete-password"
          label="Password"
          type="password"
          autoComplete="current-password"
          required
          disabled={blocked}
          invalid={error?.field === "password"}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        {twoFactor && (
          <CodeField id="delete-code" value={code} onChange={setCode} invalid={error?.field === "code"} />
        )}
        <div className="flex justify-end gap-2 pt-1">
          <Button onClick={onCancel}>Cancel</Button>
          <Button type="submit" variant="destructive" disabled={busy || blocked || password === ""}>
            Delete account
          </Button>
        </div>
      </form>
    </div>
  );
}
