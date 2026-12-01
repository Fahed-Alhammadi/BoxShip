// Building blocks shared by the users and teams pages.
import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import { Link } from "react-router";
import { ApiError } from "../../api/client";
import { useAuth } from "../../auth/context";
import { Button } from "../../components/ui";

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

/** Breadcrumb header: "Settings / Users and teams / <title>". */
export function PageHeader({ title, parent }: { title: string; parent?: { to: string; label: string } }) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Link to="/settings" className="text-sm text-muted hover:text-fg">
        Settings
      </Link>
      <span aria-hidden="true" className="text-muted">
        /
      </span>
      {parent && (
        <>
          <Link to={parent.to} className="text-sm text-muted hover:text-fg">
            {parent.label}
          </Link>
          <span aria-hidden="true" className="text-muted">
            /
          </span>
        </>
      )}
      <h1 className="text-lg font-semibold break-all">{title}</h1>
    </div>
  );
}

/** The signed-in user's id when they are an administrator, else null. */
export function useAdminId(): number | null {
  const { state } = useAuth();
  return state.status === "authenticated" && state.user.isAdmin ? state.user.id : null;
}

export function AdminOnlyNote() {
  return <p className="text-sm text-muted">Only administrators can manage users and teams.</p>;
}

/** A titled card on a detail page. */
export function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-3 rounded-xl border border-line bg-surface p-4">
      <h2 className="text-sm font-semibold">{title}</h2>
      {children}
    </section>
  );
}

const FOCUSABLE = 'button:not([disabled]), input:not([disabled]), select, textarea, [href], [tabindex]:not([tabindex="-1"])';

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
  const ref = useRef<HTMLFormElement>(null);
  const titleId = useId();

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    ref.current?.querySelector<HTMLElement>("input, " + FOCUSABLE)?.focus();
    return () => previous?.focus?.();
  }, []);

  function onKeyDown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab") return;
    const items = ref.current?.querySelectorAll<HTMLElement>(FOCUSABLE);
    if (!items || items.length === 0) return;
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!busy && !submitDisabled) onSubmit();
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4" onMouseDown={onClose}>
      <form
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        noValidate
        onSubmit={submit}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
        className="w-full max-w-md space-y-3 rounded-lg border border-line bg-surface p-4 shadow-xl"
      >
        <h2 id={titleId} className="text-base font-semibold">
          {title}
        </h2>
        {children}
        <div className="flex justify-end gap-2 pt-1">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant={danger ? "danger" : "primary"} disabled={busy || submitDisabled}>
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
          className={`min-w-0 flex-1 rounded-md border border-line bg-surface px-2.5 py-1.5 text-sm text-fg placeholder:text-muted ${mono ? "font-mono" : ""}`}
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

/** An on/off switch with a label and an optional hint (shown when disabled, too). */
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
    <div className="space-y-1">
      <div className="flex items-center justify-between gap-3">
        <label htmlFor={id} className="text-sm font-medium">
          {label}
        </label>
        <button
          id={id}
          type="button"
          role="switch"
          aria-checked={checked}
          aria-describedby={hint ? `${id}-hint` : undefined}
          disabled={disabled}
          onClick={() => onChange(!checked)}
          className={`relative h-6 w-11 shrink-0 cursor-pointer rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
            checked ? "bg-accent" : "bg-idle-bg"
          }`}
        >
          <span
            aria-hidden="true"
            className={`absolute top-0.5 left-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform ${
              checked ? "translate-x-5" : ""
            }`}
          />
        </button>
      </div>
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-muted">
          {hint}
        </p>
      )}
    </div>
  );
}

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
