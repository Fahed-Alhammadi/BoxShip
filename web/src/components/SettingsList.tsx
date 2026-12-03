import { useId, type ReactNode } from "react";
import { Link } from "react-router";
import { ArrowUpRight, ChevronRight } from "lucide-react";
import { DetailHeader } from "./ui";

/** A group of rows without a header label, like the iOS Settings app. */
export function RowGroup({ children }: { children: ReactNode }) {
  return (
    <ul className="divide-y divide-line overflow-hidden rounded-lg border border-line bg-surface shadow-xs">{children}</ul>
  );
}

/** White symbol on a coloured rounded tile. */
export function Tile({ color, children }: { color: string; children: ReactNode }) {
  return (
    <span
      aria-hidden="true"
      className="flex size-7 shrink-0 items-center justify-center rounded-md text-white shadow-xs [&_svg]:size-4"
      style={{ background: color }}
    >
      {children}
    </span>
  );
}

const rowClass =
  "flex w-full cursor-pointer items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-surface-2 focus-visible:bg-surface-2";

const chevron = <ChevronRight aria-hidden="true" className="ml-auto size-4 shrink-0 text-muted" />;

function RowText({ title, detail }: { title: string; detail?: string }) {
  return (
    <span className="flex min-w-0 flex-col">
      <span className="font-medium">{title}</span>
      {detail && <span className="text-xs text-muted">{detail}</span>}
    </span>
  );
}

/** Row that navigates inside the app. */
export function NavRow({ to, icon, title, detail }: { to: string; icon: ReactNode; title: string; detail?: string }) {
  return (
    <li>
      <Link to={to} className={rowClass}>
        {icon}
        <RowText title={title} detail={detail} />
        {chevron}
      </Link>
    </li>
  );
}

/** Row that runs an action in place, with an optional value on the right. */
export function ActionRow({
  icon,
  title,
  value,
  onClick,
}: {
  icon: ReactNode;
  title: string;
  value?: string;
  onClick: () => void;
}) {
  return (
    <li>
      <button type="button" onClick={onClick} className={rowClass}>
        {icon}
        <span className="font-medium">{title}</span>
        {value && <span className="ml-auto text-sm text-muted">{value}</span>}
      </button>
    </li>
  );
}

/** Row that opens a page outside the app: accent symbol, title, grey detail, ↗. */
export function ExternalRow({ href, icon, title, detail }: { href: string; icon: ReactNode; title: string; detail?: string }) {
  return (
    <li>
      <a href={href} target="_blank" rel="noopener noreferrer" className={rowClass}>
        <span aria-hidden="true" className="flex w-6 shrink-0 justify-center text-accent [&_svg]:size-[18px]">
          {icon}
        </span>
        <RowText title={title} detail={detail} />
        <ArrowUpRight aria-hidden="true" className="ml-auto size-4 shrink-0 text-muted" />
        <span className="sr-only">(opens in a new tab)</span>
      </a>
    </li>
  );
}

/**
 * Title row of a page under Settings: "‹ Settings" (or the given parent),
 * the page title as the h1, an optional line under it and actions.
 */
export function SettingsHeader({
  title,
  parent = { to: "/settings", label: "Settings" },
  description,
  badges,
  actions,
}: {
  title: ReactNode;
  parent?: { to: string; label: string } | null;
  description?: ReactNode;
  badges?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <DetailHeader
      as="h1"
      back={parent ?? undefined}
      title={title}
      badges={badges}
      subtitle={description}
      actions={actions}
    />
  );
}

/**
 * A titled part of a settings form: a card with the title and a one-line
 * description, then its fields. `columns` puts the intro on the left and the
 * fields on the right on wide screens. It is a fieldset named by its title.
 */
export function FormSection({
  title,
  description,
  columns = false,
  tone = "default",
  children,
}: {
  title: string;
  description?: ReactNode;
  columns?: boolean;
  tone?: "default" | "danger";
  children: ReactNode;
}) {
  const id = useId();
  const border = tone === "danger" ? "border-bad/30" : "border-line";
  return (
    <fieldset aria-labelledby={id} className={`min-w-0 rounded-lg border bg-surface shadow-xs ${border}`}>
      <div className={columns ? "md:grid md:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]" : ""}>
        <div className={columns ? `px-4 pt-4 md:border-r md:pb-4 ${border}` : "px-4 pt-3.5"}>
          <h2 id={id} className={`text-sm font-semibold ${tone === "danger" ? "text-bad" : ""}`}>
            {title}
          </h2>
          {description && <p className="mt-0.5 text-xs text-muted">{description}</p>}
        </div>
        <div className="min-w-0 space-y-4 p-4">{children}</div>
      </div>
    </fieldset>
  );
}


/** Anchor id of a settings group, for the "On this page" list. */
export function groupAnchor(title: string): string {
  return `group-${title.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
}

/**
 * A titled group of settings: the title and a one-line description above one
 * panel of rows (`SettingRow`). It is a fieldset named by its title.
 */
export function SettingsGroup({ title, description, children }: { title: string; description?: ReactNode; children: ReactNode }) {
  const id = useId();
  return (
    <fieldset aria-labelledby={id} id={groupAnchor(title)} className="min-w-0 scroll-mt-20">
      <div className="mb-2 px-1">
        <h2 id={id} className="font-wide text-base font-semibold">
          {title}
        </h2>
        {description && <p className="text-sm text-muted">{description}</p>}
      </div>
      <div className="divide-y divide-line rounded-md border border-line bg-surface">{children}</div>
    </fieldset>
  );
}

/**
 * One setting: its name and a line of help on the left, the control on the
 * right (under the text on a phone). `htmlFor` ties the name to the control;
 * `hintId` is the id the control names in `aria-describedby`. `wide` puts the
 * control on its own line (for an address field); `nested` indents a setting
 * that belongs to the switch above it.
 */
export function SettingRow({
  label,
  htmlFor,
  hint,
  hintId,
  error,
  wide = false,
  nested = false,
  control,
  children,
}: {
  label: ReactNode;
  htmlFor?: string;
  hint?: ReactNode;
  hintId?: string;
  error?: string;
  wide?: boolean;
  nested?: boolean;
  control: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className={`px-4 py-3 ${nested ? "bg-surface-2 sm:pl-8" : ""}`}>
      <div className={wide ? "space-y-2" : "flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-6"}>
        <div className="min-w-0">
          {htmlFor ? (
            <label htmlFor={htmlFor} className="block cursor-pointer text-sm font-medium">
              {label}
            </label>
          ) : (
            <p className="text-sm font-medium">{label}</p>
          )}
          {hint && (
            <p id={hintId} className="max-w-prose text-xs text-muted">
              {hint}
            </p>
          )}
          {error && <p className="text-xs font-medium text-bad">{error}</p>}
        </div>
        <div className="shrink-0">{control}</div>
      </div>
      {children}
    </div>
  );
}
