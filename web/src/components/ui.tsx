import type { ButtonHTMLAttributes, ReactNode } from "react";
import { Link } from "react-router";
import { ChevronLeft, Search } from "lucide-react";

const tones = {
  ok: "bg-ok-bg text-ok",
  warn: "bg-warn-bg text-warn",
  bad: "bg-bad-bg text-bad",
  idle: "bg-idle-bg text-idle",
} as const;
export type Tone = keyof typeof tones;

/** Dot shapes differ per tone so the state never rests on color alone. */
const dot: Record<Tone, string> = {
  ok: "rounded-full bg-current",
  warn: "rounded-[1px] bg-current",
  bad: "rotate-45 rounded-[1px] bg-current",
  idle: "rounded-full border-[1.5px] border-current",
};

/** Status chip: the text carries the meaning, the dot and color reinforce it. */
export function Badge({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md px-1.5 py-0.5 text-xs leading-4 font-medium whitespace-nowrap ${tones[tone]}`}
    >
      <span aria-hidden="true" className={`inline-block size-1.5 shrink-0 ${dot[tone]}`} />
      {children}
    </span>
  );
}

type Variant = "default" | "primary" | "danger" | "destructive" | "ghost";

const variants: Record<Variant, string> = {
  default: "border-line-strong bg-surface text-fg shadow-xs hover:bg-surface-2 hover:border-muted/50",
  primary: "border-transparent bg-accent text-accent-fg shadow-xs hover:brightness-110",
  danger: "border-line-strong bg-surface text-bad shadow-xs hover:border-bad hover:bg-bad-bg",
  /** Solid red: the confirm button of a destructive dialog. */
  destructive: "border-transparent bg-bad text-surface shadow-xs hover:brightness-110",
  ghost: "border-transparent bg-transparent text-muted hover:bg-idle-bg hover:text-fg",
};

/** Shared look of buttons and button-styled links. */
export function buttonClass(variant: Variant = "default", className = ""): string {
  return `inline-flex h-8 cursor-pointer items-center justify-center gap-1.5 rounded-md border px-3 text-[13px] font-medium whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-4 [&_svg]:shrink-0 ${variants[variant]} ${className}`;
}

export function Button({
  variant = "default",
  className = "",
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant }) {
  return <button type="button" {...props} className={buttonClass(variant, className)} />;
}

/** A Link that looks like a Button. */
export function ButtonLink({
  to,
  variant = "default",
  className = "",
  children,
}: {
  to: string;
  variant?: Variant;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Link to={to} className={buttonClass(variant, className)}>
      {children}
    </Link>
  );
}

/** The look of icon-only buttons and links (row actions). */
export function iconButtonClass(tone: "default" | "danger" = "default"): string {
  const color = tone === "danger" ? "hover:bg-bad-bg hover:text-bad" : "hover:bg-idle-bg hover:text-fg";
  return `inline-flex size-7 shrink-0 items-center justify-center rounded-md text-muted transition-colors [&_svg]:size-4 ${color}`;
}

/** An icon-only link that looks like IconButton; `label` is its accessible name and tooltip. */
export function IconLink({ to, label, children }: { to: string; label: string; children: ReactNode }) {
  return (
    <Link to={to} aria-label={label} title={label} className={iconButtonClass()}>
      {children}
    </Link>
  );
}

/** Square icon-only button; `label` is its accessible name and tooltip. */
export function IconButton({
  label,
  tone = "default",
  className = "",
  children,
  ...props
}: Omit<ButtonHTMLAttributes<HTMLButtonElement>, "aria-label"> & {
  label: string;
  tone?: "default" | "danger";
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      {...props}
      className={`${iconButtonClass(tone)} cursor-pointer disabled:cursor-not-allowed disabled:opacity-40 ${className}`}
    >
      {children}
    </button>
  );
}

export function ErrorBanner({ children, onDismiss }: { children: ReactNode; onDismiss?: () => void }) {
  return (
    <div
      role="alert"
      className="flex items-start justify-between gap-3 rounded-md border border-bad/40 bg-bad-bg px-3 py-2 text-sm text-bad"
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
  "h-8 rounded-md border border-line-strong bg-surface px-2.5 text-sm text-fg shadow-xs placeholder:text-muted focus:border-accent focus:outline-none focus-visible:ring-2 focus-visible:ring-accent/25 focus-visible:outline-none";

/** A page's title row: title (and optional description) on the left, actions on the right. */
export function PageHeader({
  title,
  description,
  actions,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-3">
      <div className="min-w-0 space-y-0.5">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
          {children}
        </div>
        {description && <p className="text-sm text-muted">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

/** The Save/Cancel bar at the bottom of a long form: stays in view while scrolling. */
export const stickyBar =
  "sticky bottom-0 z-10 flex flex-wrap items-center gap-2 rounded-lg border border-line bg-surface px-4 py-3 shadow-[0_-4px_16px_-8px_rgb(0_0_0/0.15)]";

/** Classes for the data tables, so every list reads the same. */
export const table = {
  wrap: "overflow-x-auto rounded-lg border border-line bg-surface shadow-xs",
  table: "w-full text-left text-sm",
  head: "border-b border-line bg-surface-2 text-xs text-muted",
  th: "px-3 py-2 font-medium whitespace-nowrap",
  row: "border-b border-line last:border-0 hover:bg-surface-2",
  td: "px-3 py-2",
} as const;

/** Search box with a leading magnifier; `label` is its accessible name. */
export function SearchField({
  label,
  placeholder,
  value,
  onChange,
  className = "w-72",
}: {
  label: string;
  placeholder?: string;
  value: string;
  onChange: (v: string) => void;
  className?: string;
}) {
  return (
    <div className={`relative max-w-full ${className}`}>
      <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted" />
      <input
        type="search"
        aria-label={label}
        placeholder={placeholder}
        className={`${inputClass} w-full pl-8`}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
    </div>
  );
}

/** A row of mutually exclusive filter buttons (aria-pressed). */
export function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: readonly { id: T; label: string }[];
  value: T;
  onChange: (v: T) => void;
}) {
  return (
    <div role="group" aria-label={label} className="inline-flex h-8 items-center gap-0.5 rounded-md bg-idle-bg p-0.5">
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          aria-pressed={value === o.id}
          onClick={() => onChange(o.id)}
          className={`h-7 cursor-pointer rounded-[5px] px-2.5 text-[13px] font-medium transition-colors ${
            value === o.id ? "bg-surface text-fg shadow-xs" : "text-muted hover:text-fg"
          }`}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** "‹ Containers": the way back from a detail page to its list. */
export function BackLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className="inline-flex items-center gap-0.5 text-[13px] text-muted hover:text-accent">
      <ChevronLeft aria-hidden="true" className="size-4" />
      {children}
    </Link>
  );
}

/**
 * Header of a detail or form page: back link, title with badges, an optional
 * line under it (image, ID, path), and the actions on the right.
 */
export function DetailHeader({
  back,
  title,
  badges,
  subtitle,
  actions,
  as: H = "h2",
}: {
  back?: { to: string; label: string };
  title: ReactNode;
  badges?: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  as?: "h1" | "h2";
}) {
  return (
    <div className="space-y-2">
      {back && <BackLink to={back.to}>{back.label}</BackLink>}
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
        <div className="min-w-0 space-y-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <H className="text-lg font-semibold tracking-tight break-all">{title}</H>
            {badges}
          </div>
          {subtitle && <div className="text-sm break-all text-muted">{subtitle}</div>}
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
    </div>
  );
}

/**
 * A titled panel. `flush` drops the body padding (for a table that runs edge
 * to edge); `actions` sit at the right of the title row.
 */
export function Card({
  title,
  actions,
  flush,
  className = "",
  as: H = "h3",
  children,
}: {
  title?: ReactNode;
  actions?: ReactNode;
  flush?: boolean;
  className?: string;
  as?: "h2" | "h3";
  children: ReactNode;
}) {
  return (
    <section className={`rounded-lg border border-line bg-surface shadow-xs ${className}`}>
      {(title || actions) && (
        <div className={`flex flex-wrap items-center justify-between gap-2 px-4 pt-3.5 ${flush ? "pb-3" : "pb-1"}`}>
          {title && <H className="text-sm font-semibold">{title}</H>}
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
      <div className={flush ? "" : "px-4 pt-2 pb-4"}>{children}</div>
    </section>
  );
}

/** Label / value pairs; empty values show "—". */
export function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-6 gap-y-1.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{v === "" || v === undefined || v === null ? "—" : v}</dd>
        </div>
      ))}
    </dl>
  );
}
