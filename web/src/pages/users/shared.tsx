// Building blocks shared by the users and teams pages.
import { useId, useState, type FormEvent, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import { useAuth } from "../../auth/context";
import { Button, inputClass, Switch as SwitchControl } from "../../components/ui";
import { useDialogFocus } from "../../components/useDialogFocus";
import { toast } from "../../toast";

/**
 * Pending edits of a list the server owns (members, hosts), kept as
 * "this item on / off" over the server's current list rather than as a
 * copy of it. When the server data changes (a refetch, another admin's
 * change), the draft follows it and only the items this admin touched
 * differ, so a stale copy can never put back what someone else removed.
 */
export function useListDraft<T>(server: readonly T[]) {
  const [edits, setEdits] = useState<ReadonlyMap<T, boolean>>(() => new Map());
  const pending = [...edits].filter(([item, on]) => server.includes(item) !== on);
  const value = [...server.filter((item) => edits.get(item) !== false), ...pending.filter(([, on]) => on).map(([item]) => item)];
  return {
    value,
    changed: pending.length > 0,
    /** Takes the whole new selection and records what differs from the server. */
    set(next: readonly T[]) {
      const m = new Map<T, boolean>();
      for (const item of new Set([...server, ...next, ...edits.keys()])) {
        const on = next.includes(item);
        if (on !== server.includes(item)) m.set(item, on);
      }
      setEdits(m);
    },
    reset: () => setEdits(new Map()),
  };
}

/** Message shown when a whole-list save was refused because the list changed meanwhile. */
export const STALE_LIST_MESSAGE =
  "Someone else changed this list. It has been reloaded with your changes still selected: check it and save again.";

/** True for the 409 a whole-list save gets when its version is stale. */
export function isStaleList(err: unknown): boolean {
  return err instanceof ApiError && err.status === 409 && err.message.startsWith("changed by someone else");
}

/** The message to show for a failed request. */
export function errorMessage(err: unknown, fallback = "Something went wrong."): string {
  if (err instanceof ApiError) return err.message;
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}

/** The signed-in user's id when they are an administrator, else null. */
export function useAdminId(): number | null {
  const { state } = useAuth();
  return state.status === "authenticated" && state.user.isAdmin ? state.user.id : null;
}

export function AdminOnlyNote() {
  return <p className="text-sm text-muted">Only administrators can manage users and teams.</p>;
}

/** Says how an action went, wherever on a long page it was started: a failure stays until it is closed. */
export function say(text: string, ok = true) {
  toast(text, { tone: ok ? "ok" : "bad" });
}

interface FormDialogProps {
  title: string;
  submitLabel: string;
  busy?: boolean;
  danger?: boolean;
  /** Disables the submit button (e.g. until a confirmation is typed). */
  submitDisabled?: boolean;
  onSubmit: () => void;
  onClose: () => void;
  children: ReactNode;
}

/** Modal form: focus moves in and is trapped, Escape cancels, focus returns on close. */
export function FormDialog({ title, submitLabel, busy, danger, submitDisabled, onSubmit, onClose, children }: FormDialogProps) {
  const { ref, onKeyDown } = useDialogFocus<HTMLFormElement>(onClose, "input");
  const titleId = useId();

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!busy && !submitDisabled) onSubmit();
  }

  return (
    <div className="fixed inset-0 z-50 m-0 flex items-center justify-center bg-backdrop p-4 backdrop-blur-[2px]" onMouseDown={onClose}>
      <form
        ref={ref}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        aria-labelledby={titleId}
        noValidate
        onSubmit={submit}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="max-h-[calc(100vh-2rem)] w-full max-w-md space-y-3 overflow-y-auto rounded-xl border border-line bg-surface p-5 shadow-2xl outline-none"
      >
        <h2 id={titleId} className="text-base font-semibold">
          {title}
        </h2>
        {children}
        <div className="flex justify-end gap-2 pt-1">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant={danger ? "destructive" : "primary"} disabled={busy || submitDisabled}>
            {busy ? "Working…" : submitLabel}
          </Button>
        </div>
      </form>
    </div>
  );
}

/** A labelled text input with an optional hint and error. */
export function Field({
  label,
  value,
  onChange,
  error,
  hint,
  type = "text",
  autoComplete = "off",
  mono,
  trailing,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  error?: string | null;
  hint?: string;
  type?: string;
  autoComplete?: string;
  mono?: boolean;
  trailing?: ReactNode;
}) {
  const id = useId();
  const describedBy = [hint ? `${id}-hint` : "", error ? `${id}-error` : ""].filter(Boolean).join(" ") || undefined;
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <div className="flex gap-2">
        <input
          id={id}
          type={type}
          autoComplete={autoComplete}
          spellCheck={false}
          className={`${inputClass} min-w-0 flex-1 ${error ? "border-bad" : ""} ${mono ? "font-mono" : ""}`}
          value={value}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy}
          onChange={(e) => onChange(e.target.value)}
        />
        {trailing}
      </div>
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-muted">
          {hint}
        </p>
      )}
      {error && (
        <p id={`${id}-error`} className="text-xs text-bad">
          {error}
        </p>
      )}
    </div>
  );
}

/** An on/off setting: the name and a hint on the left (shown when disabled, too), the switch on the right. */
export function Switch({
  label,
  checked,
  onChange,
  disabled,
  hint,
}: {
  label: string;
  checked: boolean;
  onChange: (on: boolean) => void;
  disabled?: boolean;
  hint?: string;
}) {
  const id = useId();
  return (
    <div className="flex items-start justify-between gap-6">
      <div className="min-w-0">
        <label htmlFor={id} className="text-sm font-medium">
          {label}
        </label>
        {hint && (
          <p id={`${id}-hint`} className="max-w-prose text-xs text-muted">
            {hint}
          </p>
        )}
      </div>
      <SwitchControl
        id={id}
        role="switch"
        checked={checked}
        disabled={disabled}
        aria-describedby={hint ? `${id}-hint` : undefined}
        onChange={(e) => onChange(e.target.checked)}
      />
    </div>
  );
}

/** Lines of tick boxes that fill a panel (teams of a user, members of a team). */
export const pickList = {
  box: "divide-y divide-line",
  row: "flex min-h-11 cursor-pointer items-center gap-3 px-4 py-2 text-sm hover:bg-surface-2 lg:min-h-10",
} as const;

/** Delete confirmation that needs the exact name typed. */
export function TypeToConfirmDialog({
  title,
  name,
  what,
  busy,
  error,
  onConfirm,
  onClose,
  children,
  value,
  onValue,
}: {
  title: string;
  name: string;
  what: string;
  busy?: boolean;
  error?: string | null;
  onConfirm: () => void;
  onClose: () => void;
  children?: ReactNode;
  value: string;
  onValue: (v: string) => void;
}) {
  return (
    <FormDialog
      title={title}
      submitLabel={`Delete ${what}`}
      danger
      busy={busy}
      submitDisabled={value !== name}
      onSubmit={onConfirm}
      onClose={onClose}
    >
      <div className="space-y-2 text-sm text-muted">{children}</div>
      <Field label={`Type "${name}" to confirm`} value={value} onChange={onValue} />
      {error && (
        <p role="alert" className="text-sm text-bad">
          {error}
        </p>
      )}
    </FormDialog>
  );
}
