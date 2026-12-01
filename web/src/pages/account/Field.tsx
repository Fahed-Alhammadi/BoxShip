import type { InputHTMLAttributes, ReactNode } from "react";
import { inputClass } from "../../components/ui";

export { BackLink } from "../../components/ui";

/** A labelled input for the account forms; `invalid` marks the field the server named. */
export function Field({
  id,
  label,
  hint,
  invalid,
  className = "",
  ...props
}: InputHTMLAttributes<HTMLInputElement> & { id: string; label: string; hint?: ReactNode; invalid?: boolean }) {
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <input
        id={id}
        aria-invalid={invalid || undefined}
        className={`${inputClass} h-9 w-full ${invalid ? "border-bad" : ""} ${className}`}
        {...props}
      />
      {hint && <p className="text-xs text-muted">{hint}</p>}
    </div>
  );
}

/** Field for an authenticator code or a recovery code. */
export function CodeField({
  value,
  onChange,
  invalid,
  id = "code",
}: {
  value: string;
  onChange: (v: string) => void;
  invalid?: boolean;
  id?: string;
}) {
  return (
    <Field
      id={id}
      label="Authenticator code or recovery code"
      className="font-mono"
      autoComplete="one-time-code"
      autoCapitalize="none"
      spellCheck={false}
      placeholder="123456"
      required
      invalid={invalid}
      value={value}
      onChange={(e) => onChange(e.target.value.trim())}
    />
  );
}

/** Card around an account form, styled like the sign-in card. */
export function Card({ children }: { children: ReactNode }) {
  return <div className="space-y-4 rounded-xl border border-line bg-surface p-6 shadow-sm">{children}</div>;
}

/** Centred top of an account screen: a symbol on a soft accent disc, the title (h1) and a line under it. */
export function AccountHeader({ icon, title, children }: { icon: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 text-center">
      <span
        aria-hidden="true"
        className="flex size-12 items-center justify-center rounded-full bg-accent/10 text-accent [&_svg]:size-6"
      >
        {icon}
      </span>
      <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
      {children && <div className="max-w-sm text-sm text-muted">{children}</div>}
    </div>
  );
}
