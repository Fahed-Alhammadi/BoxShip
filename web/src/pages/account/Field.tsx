import type { InputHTMLAttributes, ReactNode } from "react";
import { inputClass } from "../../components/ui";

/** The way back from a page below Account. */
export const accountParent = { to: "/settings/account", label: "Account" };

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
        className={`${inputClass} w-full ${invalid ? "border-bad" : ""} ${className}`}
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
