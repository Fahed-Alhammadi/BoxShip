import { Fragment, useEffect, useRef, useState } from "react";
import type { ButtonHTMLAttributes, ComponentType, InputHTMLAttributes, ReactNode } from "react";
import { Link } from "react-router";
import { ArrowDown, ArrowUp, Check, ChevronDown, ChevronLeft, CircleAlert, CircleCheck, ListFilter, LoaderCircle, Search, X, type LucideProps } from "lucide-react";
import { formatDate, formatDay, formatExact } from "../format";

/**
 * A state that is fine (ok, idle) is a coloured dot and word with no chip;
 * only a state that needs attention (warn, bad) sits on a soft fill, so a
 * long list of "Running" stays quiet and the one "Unhealthy" stands out.
 */
const tones = {
  ok: "border-transparent px-0 font-medium text-ok",
  warn: "border-transparent bg-warn-bg px-2 font-semibold text-warn",
  bad: "border-transparent bg-bad-bg px-2 font-semibold text-bad",
  idle: "border-transparent px-0 font-medium text-muted",
} as const;
export type Tone = keyof typeof tones;

/** Dot shapes differ per tone so the state never rests on color alone. */
const dot: Record<Tone, string> = {
  ok: "rounded-full bg-current",
  warn: "rounded-[1px] bg-current",
  bad: "rotate-45 rounded-[1px] bg-current",
  idle: "rounded-full border-[1.5px] border-idle",
};

/** The same states on a soft fill, for a status that stands alone (top bar, overview inventory). */
const chips = {
  ok: "border-transparent bg-ok-bg px-2 font-semibold text-ok",
  warn: tones.warn,
  bad: tones.bad,
  idle: "border-transparent bg-idle-bg px-2 font-semibold text-muted",
} as const;

/**
 * Status chip: the text carries the meaning, the dot and color reinforce it.
 * `chip` puts ok and idle states on a soft fill too.
 */
export function Badge({
  tone,
  chip = false,
  icon: Icon,
  children,
}: {
  tone: Tone;
  chip?: boolean;
  /** A symbol in place of the dot (Healthy, Updated, Restored…). */
  icon?: ComponentType<LucideProps>;
  children: ReactNode;
}) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md border text-xs leading-5 whitespace-nowrap ${(chip ? chips : tones)[tone]}`}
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

type Variant = "default" | "primary" | "danger" | "destructive" | "ghost" | "soft";

const variants: Record<Variant, string> = {
  default: "border-line-strong bg-transparent text-fg hover:bg-surface-2 hover:border-muted/50",
  primary: "border-transparent bg-primary text-primary-fg hover:bg-primary-hover",
  danger: "border-line-strong bg-transparent text-bad hover:border-bad hover:bg-bad-bg",
  /** Solid red: the confirm button of a destructive dialog. */
  destructive: "border-transparent bg-danger text-primary-fg hover:bg-danger-hover",
  ghost: "border-transparent bg-transparent text-muted hover:bg-idle-bg hover:text-fg",
  /** Accent on a soft fill: the quiet "go to" button in a card's header (Resources, Containers, Activity). */
  soft: "border-transparent bg-accent-soft text-accent hover:border-accent/30",
};

/** Shared look of buttons and button-styled links. */
export function buttonClass(variant: Variant = "default", className = ""): string {
  return `inline-flex h-10 cursor-pointer items-center justify-center gap-2 rounded-md border px-4 text-sm font-semibold whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-4 [&_svg]:shrink-0 ${variants[variant]} ${className}`;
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
  return `inline-flex size-10 shrink-0 items-center justify-center rounded-md text-muted transition-colors lg:size-8 [&_svg]:size-4 ${color}`;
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
    <div role="alert" className="flex items-start gap-2.5 rounded-md border border-bad/40 bg-bad-bg px-3 py-2 text-sm text-bad">
      <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      <span className="min-w-0 flex-1 break-words">{children}</span>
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

/** "Loading…" with a turning ring, wherever a page or a panel waits for its data. */
export function Loading({ label = "Loading…", className = "" }: { label?: string; className?: string }) {
  return (
    <p role="status" className={`inline-flex items-center gap-2 text-sm text-muted ${className}`}>
      <LoaderCircle aria-hidden="true" className="size-4 shrink-0 animate-spin" />
      {label}
    </p>
  );
}

export const inputClass =
  "h-10 rounded-md border border-line bg-bg px-3 text-sm text-fg placeholder:text-muted focus:border-accent focus:outline-none focus-visible:ring-2 focus-visible:ring-accent/25 focus-visible:outline-none";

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
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
      <div className="min-w-0 space-y-2">
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="font-wide text-2xl font-bold sm:text-3xl lg:text-5xl">{title}</h2>
          {children}
        </div>
        {description && <p className="text-sm text-muted lg:text-base">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

/** The Save/Cancel bar at the bottom of a long form: stays in view while scrolling. */
export const stickyBar =
  "sticky bottom-0 z-10 flex flex-wrap items-center gap-2 rounded-lg border border-line-strong bg-surface px-5 py-3 shadow-[0_-4px_16px_-8px_rgb(0_0_0/0.15)]";

/** The look of every panel on a page: a raised surface with a hairline, 12 px corners, no shadow. */
export const panelClass = "rounded-lg border border-line bg-surface";

/** Classes for the data tables, so every list reads the same. */
export const table = {
  wrap: `relative overflow-x-auto ${panelClass}`,
  table: "w-full text-left text-sm",
  head: "border-b border-line text-xs text-muted",
  th: "px-5 py-3 font-semibold whitespace-nowrap",
  row: "border-b border-line last:border-0 hover:bg-surface-2/60",
  td: "px-5 py-3.5",
  /** The link on a row's own name: dark and medium, the accent only on hover. Links to other things stay accent. */
  name: "font-medium text-fg hover:text-accent hover:underline",
} as const;

/**
 * One line across a table: "nothing here" under an optional symbol, or the
 * loading ring while the list is on its way.
 */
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
      <td colSpan={cols} className="px-5 py-12 text-center text-sm text-muted">
        {loading ? (
          <Loading />
        ) : (
          <div className="flex flex-col items-center gap-2.5">
            {icon && (
              <span
                aria-hidden="true"
                className="flex size-10 items-center justify-center rounded-full bg-surface-2 text-muted [&_svg]:size-5"
              >
                {icon}
              </span>
            )}
            <div className="max-w-prose">{children}</div>
          </div>
        )}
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
      <Search
        aria-hidden="true"
        className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted"
      />
      <input
        type="search"
        aria-label={label}
        placeholder={placeholder}
        className={`${inputClass} w-full pl-9`}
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
        className={`pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 ${active ? "text-accent" : "text-muted"}`}
      />
      <select
        aria-label={label}
        className={`${inputClass} pl-9 font-medium ${active ? "border-accent" : ""}`}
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
      className={`inline-flex h-10 cursor-pointer items-center gap-2 rounded-md border border-line bg-bg px-3 text-sm font-medium text-fg transition-colors hover:bg-surface-2 has-checked:border-accent has-checked:bg-accent-soft has-checked:text-accent has-disabled:cursor-not-allowed has-disabled:opacity-60 has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-accent ${className}`}
    >
      <input type="checkbox" className="peer sr-only" {...props} />
      <span
        aria-hidden="true"
        className="flex size-4 shrink-0 items-center justify-center rounded-sm border border-line-strong bg-surface text-transparent peer-checked:border-primary peer-checked:bg-primary peer-checked:text-primary-fg"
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
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);
  return (
    <div ref={box} className="relative">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className={`inline-flex h-10 cursor-pointer items-center gap-2 rounded-md border bg-bg px-3 text-sm font-medium transition-colors hover:bg-surface-2 ${
          active > 0 ? "border-accent text-accent" : "border-line text-fg"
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
        <div className="absolute top-full right-0 z-30 mt-1 flex w-72 max-w-[calc(100vw-2rem)] flex-col gap-3 rounded-lg border border-line bg-surface p-4 shadow-pop [&_select]:w-full">
          {children}
        </div>
      )}
    </div>
  );
}

/** One active filter as a chip with a button that clears it; `clearLabel` names that button. */
export function FilterChip({ clearLabel, onClear, children }: { clearLabel: string; onClear: () => void; children: ReactNode }) {
  return (
    <span className="inline-flex h-10 items-center gap-1 rounded-md bg-accent-soft pr-1 pl-2.5 lg:h-8 text-xs font-medium text-accent">
      {children}
      <button
        type="button"
        aria-label={clearLabel}
        title={clearLabel}
        onClick={onClear}
        className="inline-flex size-8 cursor-pointer items-center justify-center rounded-sm hover:bg-accent/15 lg:size-6"
      >
        <X aria-hidden="true" className="size-3.5" />
      </button>
    </span>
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
    <div
      role="group"
      aria-label={label}
      className="inline-flex h-10 items-stretch overflow-hidden rounded-md border border-line bg-bg"
    >
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          aria-pressed={value === o.id}
          onClick={() => onChange(o.id)}
          className={`cursor-pointer border-r border-line px-3 text-sm font-semibold transition-colors last:border-r-0 ${
            value === o.id
              ? "bg-accent-soft text-accent"
              : "text-muted hover:bg-surface-2 hover:text-fg"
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
    <Link to={to} className="-my-2 inline-flex min-h-10 items-center gap-0.5 text-sm text-muted hover:text-accent lg:my-0 lg:min-h-0">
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
            <H className="font-wide text-2xl font-bold [overflow-wrap:anywhere] sm:text-3xl">{title}</H>
            {badges}
          </div>
          {subtitle && <div className="text-sm [overflow-wrap:anywhere] text-muted">{subtitle}</div>}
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
    <section className={`${panelClass} ${className}`}>
      {(title || actions) && (
        <div className="flex min-h-14 flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-3">
          {title && <H className="text-base font-semibold">{title}</H>}
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
      <div className={flush ? "" : "p-5"}>{children}</div>
    </section>
  );
}

/** Label / value pairs; empty values show "—". */
/**
 * An image name that wraps after "/" and ":" instead of in the middle of a
 * word. Give its parent `[overflow-wrap:anywhere]` for parts that are still
 * too long for one line.
 */
export function WrappingRef({ text }: { text: string }) {
  return (
    <>
      {text.split(/(?<=[/:])/).map((part, i) => (
        <Fragment key={i}>
          {i > 0 && <wbr />}
          {part}
        </Fragment>
      ))}
    </>
  );
}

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
        className="relative h-[22px] w-[38px] shrink-0 rounded-full bg-line-strong transition-colors peer-checked:bg-primary peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-accent peer-disabled:opacity-50 after:absolute after:top-[3px] after:left-[3px] after:size-4 after:rounded-full after:bg-white after:transition-transform peer-checked:after:translate-x-4"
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
 * `descFirst` columns (sizes, counts, dates) start with the largest.
 */
export function useSort<K extends string>(descFirst: readonly K[] = []): [SortState<K> | null, (key: K) => void] {
  const [sort, setSort] = useState<SortState<K> | null>(null);
  const onSort = (key: K) =>
    setSort((cur) => {
      const first = descFirst.includes(key);
      if (cur?.key !== key) return { key, desc: first };
      return cur.desc === first ? { key, desc: !first } : null;
    });
  return [sort, onSort];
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
      <button type="button" onClick={() => onSort(k)} className="-my-2 inline-flex min-h-10 cursor-pointer items-center gap-1 font-[inherit] hover:text-fg lg:my-0 lg:min-h-0">
        {label}
        <Arrow aria-hidden="true" className={`size-3.5 ${on ? "text-accent" : "opacity-0"}`} />
      </button>
    </th>
  );
}
