import type { ButtonHTMLAttributes, ReactNode } from "react";

const tones = {
  ok: "bg-ok-bg text-ok",
  warn: "bg-warn-bg text-warn",
  bad: "bg-bad-bg text-bad",
  idle: "bg-idle-bg text-idle",
} as const;
export type Tone = keyof typeof tones;

const glyph: Record<Tone, string> = { ok: "●", warn: "▮▮", bad: "✕", idle: "○" };

/** Status pill: the text and glyph carry the meaning, color only reinforces it. */
export function Badge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium ${tones[tone]}`}>
      <span aria-hidden="true" className="text-[0.65rem] leading-none">
        {glyph[tone]}
      </span>
      {children}
    </span>
  );
}

type Variant = "default" | "primary" | "danger";

const variants: Record<Variant, string> = {
  default: "border-line bg-surface text-fg hover:bg-idle-bg",
  primary: "border-transparent bg-accent text-accent-fg hover:opacity-90",
  danger: "border-bad text-bad bg-surface hover:bg-bad-bg",
};

export function Button({
  variant = "default",
  className = "",
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant }) {
  return (
    <button
      type="button"
      {...props}
      className={`inline-flex cursor-pointer items-center justify-center rounded-md border px-2.5 py-1 text-xs font-medium disabled:cursor-not-allowed disabled:opacity-50 ${variants[variant]} ${className}`}
    />
  );
}

export function ErrorBanner({ children, onDismiss }: { children: ReactNode; onDismiss?: () => void }) {
  return (
    <div
      role="alert"
      className="flex items-start justify-between gap-3 rounded-md border border-bad bg-bad-bg px-3 py-2 text-sm text-bad"
    >
      <span>{children}</span>
      {onDismiss && (
        <button type="button" onClick={onDismiss} aria-label="Dismiss" className="cursor-pointer font-bold">
          ×
        </button>
      )}
    </div>
  );
}

export const inputClass =
  "rounded-md border border-line bg-surface px-2.5 py-1.5 text-sm text-fg placeholder:text-muted";
