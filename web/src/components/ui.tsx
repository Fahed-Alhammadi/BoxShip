import { Fragment, useCallback, useId, useRef, useState } from "react";
import type { ButtonHTMLAttributes, ComponentType, InputHTMLAttributes, ReactNode } from "react";
import { Link } from "react-router";
import { ArrowDown, ArrowUp, Check, ChevronDown, ChevronLeft, CircleAlert, CircleCheck, ListFilter, LoaderCircle, Search, Wrench, X, type LucideProps } from "lucide-react";
import { useDismiss } from "./useDismiss";
import { headingAbove, useFocusOnLeave } from "./useFocusOnLeave";
import { useLive } from "../api/live";
import { formatClock, formatDate, formatDay, formatExact, sentenceCase } from "../format";
import { useHostAway } from "./hostAway";
import { Squircle } from "./Squircle";

/** Every state is a label on a soft fill of its colour: green runs, amber waits, red is stopped or in trouble. */
const tones = {
  ok: "bg-ok-bg text-ok",
  warn: "bg-warn-bg text-warn",
  bad: "bg-bad-bg text-bad",
  /** Stopped on purpose: red like trouble, but its dot is a ring, not a filled mark. */
  stopped: "bg-bad-bg text-bad",
  idle: "bg-idle-bg text-muted",
} as const;
export type Tone = keyof typeof tones;

/** Dot shapes differ per tone so the state never rests on color alone. */
const dot: Record<Tone, string> = {
  ok: "rounded-full bg-dot-ok",
  warn: "rounded-[1px] bg-dot-warn",
  bad: "rotate-45 rounded-[1px] bg-dot-bad",
  stopped: "rounded-full border-[1.5px] border-current",
  idle: "rounded-full border-[1.5px] border-idle",
};

/** Status label: the text carries the meaning, the dot and color reinforce it. */
export function Badge({
  tone,
  icon: Icon,
  children,
}: {
  tone: Tone;
  /** A symbol in place of the dot (Healthy, Updated, Restored…). */
  icon?: ComponentType<LucideProps>;
  children: ReactNode;
}) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-full px-2.5 text-xs leading-[1.375rem] font-medium whitespace-nowrap ${tones[tone]}`}
    >
      {Icon ? (
        <Icon aria-hidden="true" className="size-3.5 shrink-0" strokeWidth={2} />
      ) : (
        <span aria-hidden="true" className={`inline-block size-1.5 shrink-0 ${dot[tone]}`} />
      )}
      {children}
    </span>
  );
}

const pills = {
  accent: "bg-accent-soft text-accent",
  cyan: "bg-cyan-bg text-cyan",
  ok: "bg-ok-bg text-ok",
  warn: "bg-warn-bg text-warn",
  bad: "bg-bad-bg text-bad",
  idle: "bg-idle-bg text-muted",
} as const;

/** A short word or count on a soft fill, without a dot: "Update" (accent), "Admin", "3". States use Badge. */
export function Pill({ tone = "idle", className = "", children }: { tone?: keyof typeof pills; className?: string; children: ReactNode }) {
  return (
    <span className={`figures inline-flex shrink-0 items-center gap-1 rounded-full px-2 text-xs leading-5 font-medium whitespace-nowrap [&_svg]:size-3 ${pills[tone]} ${className}`}>
      {children}
    </span>
  );
}

type Variant = "default" | "primary" | "danger" | "destructive" | "ghost";

const variants: Record<Variant, string> = {
  default: "border-edge bg-surface text-fg shadow-[inset_0_1px_0_var(--rim)] hover:border-control hover:bg-solid",
  primary: "border-transparent bg-primary primary-fill text-primary-fg hover:brightness-110 disabled:shadow-none",
  danger: "border-bad/25 bg-bad-bg text-bad hover:border-bad",
  /** Solid red: the confirm button of a destructive dialog. */
  destructive: "border-transparent bg-danger text-primary-fg hover:bg-danger-hover",
  ghost: "border-transparent bg-transparent text-muted hover:bg-idle-bg hover:text-fg",
};

/** Shared look of buttons and button-styled links. */
export function buttonClass(variant: Variant = "default", className = ""): string {
  return `btn inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-full border text-sm font-semibold whitespace-nowrap transition active:scale-[0.98] motion-reduce:active:scale-100 disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-4 [&_svg]:shrink-0 ${variants[variant]} ${className}`;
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
  replace,
  children,
}: {
  to: string;
  variant?: Variant;
  className?: string;
  /** Takes the place of this page in the browser's history. */
  replace?: boolean;
  children: ReactNode;
}) {
  return (
    <Link to={to} replace={replace} className={buttonClass(variant, className)}>
      {children}
    </Link>
  );
}

/** The look of icon-only buttons and links (row actions). */
export function iconButtonClass(tone: "default" | "danger" = "default"): string {
  const color = tone === "danger" ? "hover:bg-bad-bg hover:text-bad" : "hover:bg-idle-bg hover:text-fg";
  return `inline-flex size-10 shrink-0 items-center justify-center rounded-full text-muted transition-colors lg:size-8 [&_svg]:size-4 ${color}`;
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

/**
 * A message of the server as text on a page: it starts with a capital, unless
 * its first word may be a name ("web-1: no such image", "ports[1] …").
 */
function asSentence(children: ReactNode): ReactNode {
  return typeof children === "string" && /^[a-z]+ /.test(children) ? sentenceCase(children) : children;
}

export function ErrorBanner({ children, onDismiss }: { children: ReactNode; onDismiss?: () => void }) {
  return (
    <div role="alert" className="flex items-start gap-2.5 rounded-md border border-bad/40 bg-bad-bg px-3 py-2 text-sm text-bad">
      <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      <span className="min-w-0 flex-1 break-words">{asSentence(children)}</span>
      {onDismiss && (
        <button
          type="button"
          onClick={onDismiss}
          aria-label="Dismiss"
          title="Dismiss"
          className="-my-0.5 -mr-1 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-sm hover:bg-bad/15"
        >
          <X aria-hidden="true" className="size-4" />
        </button>
      )}
    </div>
  );
}

/** A line saying that something worked ("Saved.", "Removed 3 images."). */
export function Notice({ children, onDismiss }: { children: ReactNode; onDismiss?: () => void }) {
  return (
    <div role="status" className="flex items-start gap-2.5 rounded-md border border-ok/30 bg-ok-bg px-3 py-2 text-sm text-ok">
      <CircleCheck aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      <span className="min-w-0 flex-1 break-words">{children}</span>
      {onDismiss && (
        <button
          type="button"
          onClick={onDismiss}
          aria-label="Dismiss"
          title="Dismiss"
          className="-my-0.5 -mr-1 inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-sm hover:bg-ok/15"
        >
          <X aria-hidden="true" className="size-4" />
        </button>
      )}
    </div>
  );
}

/** Something to know that is not a failure ("Waiting for the agent to connect."): amber, and not read out as an alarm. */
export function WarnNote({ children }: { children: ReactNode }) {
  return (
    <p role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
      {children}
    </p>
  );
}

/** "Loading…" with a turning ring, wherever a page or a panel waits for its data. */
export function Loading({ label = "Loading…", className = "" }: { label?: string; className?: string }) {
  return (
    <p role="status" className={`inline-flex items-center gap-2 text-sm text-muted ${className}`}>
      <LoaderCircle aria-hidden="true" className="size-4 shrink-0 animate-spin" />
      {label}
    </p>
  );
}

/** An action under way on one row or thing ("Stopping…"), in the place of its state. */
export function Pending({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-xs leading-5 font-medium whitespace-nowrap text-muted">
      <LoaderCircle aria-hidden="true" className="size-3.5 shrink-0 animate-spin" />
      {children}
    </span>
  );
}

/**
 * A refresh in the background failed: what is on screen stays, and this line
 * above it says how old it is. `at` is the query's dataUpdatedAt. While the
 * whole server is away, the bar under the top bar says it for the page.
 */
export function NotRefreshed({ error, at }: { error: Error | null; at: number }) {
  const { state } = useLive();
  const away = useHostAway();
  if (!error || state === "offline") return null;
  const time = at > 0 ? formatClock(at) : "";
  // The banner above the page says why.
  if (away !== "") return <p className="text-xs text-muted">{time ? `Last known state, from ${time}.` : "Last known state."}</p>;
  return (
    <p role="alert" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-sm text-warn">
      Not refreshed: {error.message}. {time ? `Showing the last known state, from ${time}.` : "Showing the last known state."}
    </p>
  );
}

export const inputClass =
  "control rounded-md border border-control bg-solid text-sm text-fg placeholder:text-muted focus:border-accent focus:outline-none focus-visible:ring-2 focus-visible:ring-accent/30 focus-visible:outline-none disabled:cursor-not-allowed disabled:bg-surface-2 disabled:text-muted";

/** The title of every page: 24 px, also on a phone. */
export const pageTitleClass = "font-wide text-2xl font-semibold";

/**
 * The top of a page: its title (the same word as in the menu), one line of
 * facts (a LineSkeleton until it is known), and the actions on the right: at most one primary, the others
 * secondary or in a menu. On a phone the actions go under the title.
 * `children` are badges beside the title.
 */
export function PageHeader({
  title,
  description,
  actions,
  as: H = "h2",
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  /** h1 on a page outside a host (a host's pages have the host's name as their h1). */
  as?: "h1" | "h2";
  children?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <H className={pageTitleClass}>{title}</H>
          {children}
        </div>
        {/* Room for one line also while it is empty, so that nothing jumps when it comes. */}
        {description !== undefined && <div className="figures min-h-5 text-sm text-muted">{description}</div>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2 max-sm:w-full">{actions}</div>}
    </div>
  );
}

/** The Save/Cancel bar at the bottom of a long form: stays in view while scrolling. */
export const stickyBar =
  "sticky bottom-3 z-10 flex flex-wrap items-center gap-2 rounded-full float px-4 py-2.5";

/**
 * The bar of a form that is saved as a whole. It shows only after a change
 * (`show`), so a page that is only read stays calm. Put the buttons in it:
 * the primary one last, at the right, like in every dialog and panel foot.
 */
export function SaveBar({ show, note = "Unsaved changes", children }: { show: boolean; note?: ReactNode; children: ReactNode }) {
  const focus = useFocusOnLeave(show, headingAbove);
  if (!show) return null;
  return (
    <div {...focus} role="region" aria-label="Unsaved changes" data-savebar="" className={stickyBar}>
      <span className="mr-auto text-sm text-muted">{note}</span>
      {children}
    </div>
  );
}

/** The look of every panel on a page: glass with 20 px corners. */
export const panelClass = "rounded-lg glass";

/** Classes for the data tables, so every list reads the same. Put the table in a TableFrame (TableFrame.tsx). */
export const table = {
  wrap: `relative overflow-x-auto ${panelClass}`,
  table: "w-full text-left text-sm",
  head: "border-b border-line text-xs text-muted",
  th: "h-9 px-3 font-medium whitespace-nowrap first:pl-4 last:pr-4",
  row: "border-b border-line last:border-0 hover:bg-surface-2",
  /** 40 px with one line of text; a second line makes the row taller. */
  td: "h-10 px-3 py-1.5 first:pl-4 last:pr-4",
  /** A slim line that names the rows below it (a stack, a type): put it on the row's one th. */
  section: "h-8 bg-surface-2 px-4 text-left text-xs font-normal text-muted",
  /** The link on a row's own name: the heavier of the links in a row. */
  name: "font-semibold text-fg hover:text-accent hover:underline",
} as const;

/** A grey bar where text will be. Purely visual: say "Loading" beside it (SkeletonLines does). */
export function Skeleton({ className = "h-3 w-24" }: { className?: string }) {
  return <span aria-hidden="true" className={`block animate-pulse rounded-sm bg-idle-bg ${className}`} />;
}

/** One line of small text on its way (PageHeader's description, a fact): as high as the line. */
export function LineSkeleton({ className = "w-48" }: { className?: string }) {
  return (
    <span className="flex h-5 items-center">
      <Skeleton className={`h-3 ${className}`} />
    </span>
  );
}

const WIDTHS = ["w-3/5", "w-4/5", "w-1/2", "w-2/3"];

/** The first load of a list or a panel, in the shape of what comes: `rows` lines of 40 px. */
export function SkeletonLines({ rows = 5, label = "Loading…", className = "" }: { rows?: number; label?: string; className?: string }) {
  return (
    <div role="status" className={`divide-y divide-line ${className}`}>
      <span className="sr-only">{label}</span>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex h-10 items-center gap-6 px-4">
          <div className="min-w-0 flex-[2]">
            <Skeleton className={`h-3 ${WIDTHS[i % WIDTHS.length]}`} />
          </div>
          <div className="min-w-0 flex-1">
            <Skeleton className={`h-3 ${WIDTHS[(i + 1) % WIDTHS.length]}`} />
          </div>
          <div className="min-w-0 flex-1 max-sm:hidden">
            <Skeleton className={`h-3 ${WIDTHS[(i + 2) % WIDTHS.length]}`} />
          </div>
        </div>
      ))}
    </div>
  );
}

/** Nothing here: a symbol, one line that says so, and what to do about it. */
export function EmptyState({ icon, title, children, action }: { icon?: ReactNode; title?: ReactNode; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 px-5 py-10 text-center text-sm text-muted">
      {icon && (
        <span aria-hidden="true" className="mb-1 text-muted [&_svg]:size-6 [&_svg]:stroke-[1.5]">
          {icon}
        </span>
      )}
      {title && <p className="font-medium text-fg">{title}</p>}
      {children && <div className="max-w-prose">{children}</div>}
      {action && <div className="mt-2 flex flex-wrap justify-center gap-2">{action}</div>}
    </div>
  );
}

/** One line across a table: "nothing here" under an optional symbol, or grey lines while the list is on its way. */
export function TableMessage({
  cols,
  icon,
  loading = false,
  children,
}: {
  cols: number;
  icon?: ReactNode;
  loading?: boolean;
  children?: ReactNode;
}) {
  return (
    <tr>
      <td colSpan={cols} className="p-0">
        {loading ? <SkeletonLines rows={8} /> : <EmptyState icon={icon}>{children}</EmptyState>}
      </td>
    </tr>
  );
}

/** A date in a list or a fact: short on the page, to the second in its tooltip. `day` leaves the time out. */
export function When({ iso, day = false, empty = "—" }: { iso: string | null | undefined; day?: boolean; empty?: string }) {
  const at = iso ?? undefined;
  const exact = formatExact(at);
  if (!exact) return <>{empty}</>;
  return (
    <time dateTime={at} title={exact} className="whitespace-nowrap">
      {day ? formatDay(at) : formatDate(at)}
    </time>
  );
}

/** Search box with a leading magnifier; `label` is its accessible name. */
export function SearchField({
  label,
  placeholder,
  value,
  onChange,
  className = "w-full sm:w-72",
}: {
  label: string;
  placeholder?: string;
  value: string;
  onChange: (v: string) => void;
  className?: string;
}) {
  return (
    <div className={`relative max-w-full ${className}`}>
      <Search
        aria-hidden="true"
        className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted"
      />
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

/** A filter as a drop-down list; `label` is its accessible name. An option's `count` shows after its label. */
export function FilterSelect<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: readonly { id: T; label: string; count?: number }[];
  value: T;
  onChange: (v: T) => void;
}) {
  // The list is marked (accent border) while it hides rows, so a short list is not mistaken for all of it.
  const active = value !== options[0]?.id;
  return (
    <div className="relative">
      <ListFilter
        aria-hidden="true"
        className={`pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 ${active ? "text-accent" : "text-muted"}`}
      />
      <select
        aria-label={label}
        className={`${inputClass} max-w-full pl-8 ${active ? "border-accent" : ""}`}
        value={value}
        onChange={(e) => onChange(e.target.value as T)}
      >
        {options.map((o) => (
          <option key={o.id} value={o.id}>
            {o.count === undefined ? o.label : `${o.label} (${o.count})`}
          </option>
        ))}
      </select>
    </div>
  );
}

/**
 * A filter that is on or off, as a chip next to the search box. A real
 * checkbox underneath; the chip is marked (accent) while it hides rows.
 */
export function FilterToggle({
  children,
  className = "",
  ...props
}: Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "className"> & { children: ReactNode; className?: string }) {
  return (
    <label
      className={`control inline-flex cursor-pointer items-center gap-2 rounded-full border border-transparent text-sm whitespace-nowrap text-fg transition-colors hover:bg-surface-2 max-sm:border-control max-sm:has-checked:border-accent has-checked:bg-accent-soft has-checked:text-accent has-disabled:cursor-not-allowed has-disabled:opacity-60 has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-accent ${className}`}
    >
      <input type="checkbox" className="peer sr-only" {...props} />
      <span
        aria-hidden="true"
        className="flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-control bg-solid text-transparent peer-checked:border-primary peer-checked:bg-primary peer-checked:text-primary-fg"
      >
        <Check className="size-3" strokeWidth={3} />
      </span>
      {children}
    </label>
  );
}

/**
 * The secondary filters of a list behind one "Filters" button; `active`
 * (how many of them hide rows) shows on the button. Closes on Escape or a
 * click outside.
 */
export function FilterMenu({ active = 0, children }: { active?: number; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  useDismiss(open, box, trigger, useCallback(() => setOpen(false), []));
  return (
    <div ref={box} className="relative">
      <button
        ref={trigger}
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className={`control inline-flex cursor-pointer items-center gap-2 rounded-full border bg-surface text-sm transition-colors hover:bg-solid ${
          active > 0 ? "border-accent text-accent" : "border-control text-fg"
        }`}
      >
        <ListFilter aria-hidden="true" className="size-4" />
        Filters
        {active > 0 && (
          <span className="figures rounded-full bg-accent-soft px-1.5 text-xs leading-5">
            <span className="sr-only">, </span>
            {active}
            <span className="sr-only"> on</span>
          </span>
        )}
        <ChevronDown aria-hidden="true" className="size-4 text-muted" />
      </button>
      {open && (
        <div className="absolute top-full right-0 z-30 mt-1 flex w-72 max-w-[calc(100vw-2rem)] flex-col gap-3 animate-pop rounded-lg float p-4 [&_select]:w-full">
          {children}
        </div>
      )}
    </div>
  );
}

/** One active filter as a chip with a button that clears it; `clearLabel` names that button. */
export function FilterChip({ clearLabel, onClear, children }: { clearLabel: string; onClear: () => void; children: ReactNode }) {
  return (
    <span className="inline-flex h-10 items-center gap-1 rounded-full bg-accent-soft pr-1 pl-3 text-xs lg:h-7 font-medium text-accent">
      {children}
      <button
        type="button"
        aria-label={clearLabel}
        title={clearLabel}
        onClick={onClear}
        className="inline-flex size-8 cursor-pointer items-center justify-center rounded-full hover:bg-accent/15 lg:size-5"
      >
        <X aria-hidden="true" className="size-3.5" />
      </button>
    </span>
  );
}

/** The one look of a segmented control: a grey well, the chosen part raised. */
export const segmented = {
  box: "inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-full border border-line bg-surface-2 p-0.5",
  item: (on: boolean) =>
    `h-9 shrink-0 cursor-pointer rounded-full px-3 text-sm whitespace-nowrap tabular-nums transition-colors lg:h-7 ${
      on ? "bg-solid font-semibold text-fg shadow-sm ring-1 ring-control" : "text-muted hover:text-fg"
    }`,
} as const;

/** A row of mutually exclusive choices (aria-pressed): a view or a filter with two to five values. */
export function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  /** `count` stands quietly after the label. */
  options: readonly { id: T; label: string; count?: number }[];
  /** "" = none of them. */
  value: T | "";
  onChange: (v: T) => void;
}) {
  return (
    <div role="group" aria-label={label} className={segmented.box}>
      {options.map((o) => (
        <button key={o.id} type="button" aria-pressed={value === o.id} onClick={() => onChange(o.id)} className={segmented.item(value === o.id)}>
          {o.label}
          {o.count !== undefined && <span className="ml-1.5 text-xs font-medium text-muted">{o.count}</span>}
        </button>
      ))}
    </div>
  );
}

/** One live figure in a DetailHeader: "CPU 2.2 %". */
export interface HeaderFigure {
  label: string;
  value: ReactNode;
}

/**
 * Header of a detail or form page: a small way back, the title with its
 * state (`badges`), a line under it (image, ID, path) and live `figures`. With
 * `sticky` the actions get a panel of their own under it, which stays under
 * the top bar while the page scrolls; else they stand at the right.
 */
export function DetailHeader({
  back,
  title,
  badges,
  subtitle,
  figures,
  actions,
  sticky = false,
  oneAction = false,
  as: H = "h2",
}: {
  /** `hide` are classes that take the arrow away where another way back shows. */
  back?: { to: string; label: string; hide?: string };
  title: ReactNode;
  badges?: ReactNode;
  subtitle?: ReactNode;
  figures?: readonly HeaderFigure[];
  actions?: ReactNode;
  sticky?: boolean;
  /** The only action is a symbol on a phone: it stays beside the title there, also beside a long one. */
  oneAction?: boolean;
  as?: "h1" | "h2";
}) {
  // One symbol needs no panel of its own.
  const panel = sticky && !oneAction && Boolean(actions);
  const header = (
    <div className={`flex flex-wrap items-start justify-between gap-x-6 gap-y-3 ${oneAction ? "max-sm:flex-nowrap max-sm:gap-x-3" : ""}`}>
      <div className="flex min-w-0 items-start gap-1.5">
        {back && (
          <Link
            to={back.to}
            aria-label={back.label}
            title={`Back to ${back.label}`}
            className={`-my-1 -ml-2 inline-flex size-10 shrink-0 items-center justify-center rounded-full text-muted hover:bg-idle-bg hover:text-fg lg:my-0 lg:size-8 ${back.hide ?? ""}`}
          >
            <ChevronLeft aria-hidden="true" className="size-5" />
          </Link>
        )}
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <H className={`${pageTitleClass} [overflow-wrap:anywhere]`}>{title}</H>
            {badges}
          </div>
          {subtitle && <div className="text-sm [overflow-wrap:anywhere] text-muted">{subtitle}</div>}
        </div>
      </div>
      {(figures?.length || (actions && !panel)) && (
        <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
          {figures && figures.length > 0 && (
            <dl className={`flex items-center gap-5 ${sticky ? "max-md:hidden" : ""}`}>
              {figures.map((f) => (
                <div key={f.label}>
                  <dt className="text-xs text-muted">{f.label}</dt>
                  <dd className="figures text-sm font-semibold">{f.value}</dd>
                </div>
              ))}
            </dl>
          )}
          {actions && !panel && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
    </div>
  );
  if (!panel) return header;
  return (
    <>
      {header}
      <section aria-label="Actions" className={`sticky top-(--bar) z-[13] flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-line px-4 py-2.5 shadow-card stick`}>
        <span className="flex items-center gap-3 max-sm:hidden">
          <Squircle icon={Wrench} size="sm" color="blue" />
          <span className="text-base font-semibold">Actions</span>
        </span>
        <div className="flex min-w-0 flex-wrap items-center gap-2">{actions}</div>
      </section>
    </>
  );
}

/**
 * A titled panel. `flush` drops the body padding (for a table that runs edge
 * to edge); `actions` sit at the right of the title row; `icon` stands on a
 * coloured tile in front of the title.
 */
export function Card({
  title,
  icon,
  actions,
  flush,
  className = "",
  as: H = "h3",
  children,
}: {
  title?: ReactNode;
  icon?: ComponentType<LucideProps>;
  actions?: ReactNode;
  flush?: boolean;
  className?: string;
  as?: "h2" | "h3";
  children: ReactNode;
}) {
  return (
    <section className={`${panelClass} ${className}`}>
      {(title || actions) && (
        <div className="flex min-h-12 flex-wrap items-center justify-between gap-x-3 gap-y-2 border-b border-line px-4 py-2">
          {title && (
            <div className="flex min-w-0 items-center gap-3">
              {icon && <Squircle icon={icon} size="sm" />}
              <H className="text-base font-semibold">{title}</H>
            </div>
          )}
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
      <div className={flush ? "" : "p-4"}>{children}</div>
    </section>
  );
}

/**
 * An image name that wraps after "/" and ":" instead of in the middle of a
 * word. Give its parent `[overflow-wrap:anywhere]` for parts that are still
 * too long for one line. `fine` also wraps after ".", "-" and "_": for label
 * names and paths in a narrow cell.
 */
export function WrappingRef({ text, fine = false }: { text: string; fine?: boolean }) {
  return (
    <>
      {text.split(fine ? /(?<=[/:._-])/ : /(?<=[/:])/).map((part, i) => (
        <Fragment key={i}>
          {i > 0 && <wbr />}
          {part}
        </Fragment>
      ))}
    </>
  );
}

/** Label / value pairs; empty values show "—", or with `known` the row is left out. */
export function Facts({ rows, known = false }: { rows: [string, ReactNode][]; known?: boolean }) {
  const empty = (v: ReactNode) => v === "" || v === undefined || v === null || v === false;
  return (
    <dl className="grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-6 gap-y-1.5 text-sm">
      {rows.filter(([, v]) => !known || !empty(v)).map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-muted">{k}</dt>
          <dd className="min-w-0 break-words">{empty(v) ? "—" : v}</dd>
        </div>
      ))}
    </dl>
  );
}

/**
 * One field of a form: label above, then the control, then a line of help or
 * the error in its place. The control is drawn by a function that gets the
 * ids to put on it.
 */
export function FormRow({
  label,
  help,
  error,
  optional = false,
  className = "",
  children,
}: {
  label: ReactNode;
  help?: ReactNode;
  error?: ReactNode;
  optional?: boolean;
  className?: string;
  children: (field: { id: string; "aria-describedby"?: string; "aria-invalid"?: true }) => ReactNode;
}) {
  const id = useId();
  const note = error || help;
  return (
    <div className={`min-w-0 ${className}`}>
      <label htmlFor={id} className="mb-1 block text-sm font-medium">
        {label}
        {optional && <span className="font-normal text-muted"> (optional)</span>}
      </label>
      {children({ id, ...(note ? { "aria-describedby": `${id}-note` } : {}), ...(error ? { "aria-invalid": true as const } : {}) })}
      {note && (
        <p id={`${id}-note`} className={`mt-1 max-w-prose text-xs ${error ? "font-medium text-bad" : "text-muted"}`}>
          {note}
        </p>
      )}
    </div>
  );
}

/**
 * An on/off switch: a real checkbox underneath, so labels, keyboard and
 * forms work as usual. The children are its visible label.
 */
export function Switch({
  children,
  className = "",
  ...props
}: Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "className"> & {
  children?: ReactNode;
  className?: string;
}) {
  return (
    <label
      className={`inline-flex cursor-pointer items-center gap-2 text-sm font-medium has-disabled:cursor-not-allowed ${className}`}
    >
      <input type="checkbox" className="peer sr-only" {...props} />
      <span
        aria-hidden="true"
        className="relative h-[22px] w-[38px] shrink-0 rounded-full bg-control transition-colors peer-checked:bg-primary peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-accent peer-disabled:opacity-50 after:absolute after:top-[3px] after:left-[3px] after:size-4 after:rounded-full after:bg-white after:transition-transform peer-checked:after:translate-x-4"
      />
      {children}
    </label>
  );
}

/** Which column a table is sorted by; null keeps the order the server gave. */
export interface SortState<K extends string> {
  key: K;
  desc: boolean;
}

/**
 * Sorting for a table: click a heading to sort by it, again to turn the
 * order round, a third time to go back to the server's order.
 * `descFirst` columns (sizes, counts, dates) start with the largest. The
 * third value sets the order outright (for a "Sort" list on a phone).
 */
export function useSort<K extends string>(
  descFirst: readonly K[] = [],
): [SortState<K> | null, (key: K) => void, (sort: SortState<K> | null) => void] {
  const [sort, setSort] = useState<SortState<K> | null>(null);
  const onSort = (key: K) =>
    setSort((cur) => {
      const first = descFirst.includes(key);
      if (cur?.key !== key) return { key, desc: first };
      return cur.desc === first ? { key, desc: !first } : null;
    });
  return [sort, onSort, setSort];
}

/** `rows` in the order `sort` asks for; `pick` gives each column's value. Missing values go last. */
export function sortRows<T, K extends string>(
  rows: readonly T[],
  sort: SortState<K> | null,
  pick: Record<K, (row: T) => string | number | null | undefined>,
): T[] {
  if (!sort) return [...rows];
  const get = pick[sort.key];
  const dir = sort.desc ? -1 : 1;
  return [...rows].sort((a, b) => {
    const x = get(a);
    const y = get(b);
    if (x == null || y == null) return x == null ? (y == null ? 0 : 1) : -1;
    return (typeof x === "number" && typeof y === "number" ? x - y : String(x).localeCompare(String(y), undefined, { numeric: true })) * dir;
  });
}

/** A column heading that sorts its table (see useSort). */
export function SortTh<K extends string>({
  label,
  k,
  sort,
  onSort,
  right,
  className = table.th,
}: {
  label: string;
  k: K;
  sort: SortState<K> | null;
  onSort: (key: K) => void;
  right?: boolean;
  className?: string;
}) {
  const on = sort?.key === k;
  const Arrow = on && sort.desc ? ArrowDown : ArrowUp;
  return (
    <th scope="col" className={`${className} ${right ? "text-right" : ""}`} aria-sort={on ? (sort.desc ? "descending" : "ascending") : undefined}>
      <button type="button" onClick={() => onSort(k)} className={`-my-2 inline-flex min-h-10 cursor-pointer items-center gap-1 align-middle font-[inherit] whitespace-nowrap hover:text-fg lg:my-0 lg:min-h-0 ${right ? "flex-row-reverse" : ""}`}>
        {label}
        <Arrow aria-hidden="true" className={`size-3.5 ${on ? "text-accent" : "opacity-0"}`} />
      </button>
    </th>
  );
}
