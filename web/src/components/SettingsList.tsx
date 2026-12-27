import { useId, type ReactNode } from "react";
import { Link } from "react-router";
import { ArrowUpRight, ChevronRight } from "lucide-react";
import { DetailHeader, ErrorBanner, NotRefreshed, panelClass, SkeletonLines } from "./ui";
import { headingAbove, useFocusOnLeave } from "./useFocusOnLeave";

/** A group of rows without a header label, like the iOS Settings app. */
export function RowGroup({ children }: { children: ReactNode }) {
  return (
    <ul className={`divide-y divide-line overflow-hidden ${panelClass}`}>{children}</ul>
  );
}

/** White symbol on a coloured rounded tile. */
export function Tile({ color, children }: { color: string; children: ReactNode }) {
  return (
    <span
      aria-hidden="true"
      className="squircle size-7 rounded-[8px] [&_svg]:size-4"
      style={{ background: `linear-gradient(color-mix(in srgb, ${color} 72%, white), ${color})` }}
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

/**
 * A labelled group of rows (the About page's Support, Project and Legal):
 * a heading above one panel.
 */
export function RowSection({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id}>
      <h2 id={id} className="mb-2 text-base font-semibold">
        {title}
      </h2>
      <RowGroup>{children}</RowGroup>
    </section>
  );
}

/**
 * About page row: accent symbol, title, optional grey detail on the right,
 * then ↗ for a page outside the app (`href`) or › for one inside it (`to`).
 */
export function LinkRow({
  icon,
  title,
  detail,
  ...target
}: { icon: ReactNode; title: string; detail?: string } & ({ href: string } | { to: string })) {
  const inner = (
    <>
      <span aria-hidden="true" className="flex w-6 shrink-0 justify-center text-accent [&_svg]:size-[18px]">
        {icon}
      </span>
      <span className="min-w-0 flex-1 font-medium">{title}</span>
      {detail && <span className="shrink-0 text-sm text-muted">{detail}</span>}
    </>
  );
  if ("to" in target) {
    return (
      <li>
        <Link to={target.to} className={`${rowClass} min-h-12`}>
          {inner}
          <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-muted" />
        </Link>
      </li>
    );
  }
  return (
    <li>
      <a href={target.href} target="_blank" rel="noopener noreferrer" className={`${rowClass} min-h-12`}>
        {inner}
        <ArrowUpRight aria-hidden="true" className="size-4 shrink-0 text-muted" />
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
  // Beside the settings menu (SettingsFrame, from 1280 px on) the arrow would lead where the menu already is.
  parent = { to: "/settings", label: "Settings", hide: "xl:hidden" },
  description,
  badges,
  actions,
}: {
  title: ReactNode;
  parent?: { to: string; label: string; hide?: string } | null;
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
 * The column of a page under Settings: one width for all of them (`wide` and
 * `narrow` are the same now), beside the menu that SettingsFrame draws.
 */
export const settingsPage = {
  narrow: "w-full space-y-6",
  wide: "w-full space-y-6",
} as const;

/** Title, one line of description and optional buttons above a settings panel. */
function GroupHeader({
  id,
  title,
  description,
  actions,
}: {
  id: string;
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="mb-2 flex flex-wrap items-end justify-between gap-x-6 gap-y-2">
      <div className="min-w-0 flex-1 basis-64">
        <h2 id={id} className="text-base font-semibold">
          {title}
        </h2>
        {description && <p className="text-sm text-muted">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

/**
 * A titled part of a settings page: the title and a one-line description
 * above one panel that holds its fields (or anything else). It is a fieldset
 * named by its title. `flush` drops the padding, for a table that runs edge
 * to edge; `actions` sit at the right of the title; `foot` is a PanelFoot.
 */
export function FormSection({
  title,
  description,
  actions,
  flush = false,
  foot,
  children,
}: {
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
  flush?: boolean;
  foot?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <fieldset aria-labelledby={id} className="min-w-0">
      <GroupHeader id={id} title={title} description={description} actions={actions} />
      {/* Clipped, not hidden: a hidden box would hold the table's sticky header. */}
      <div className={`min-w-0 overflow-clip ${panelClass}`}>
        <div className={flush ? "" : "space-y-4 p-4"}>{children}</div>
        {foot}
      </div>
    </fieldset>
  );
}

/**
 * The foot of a panel that is saved on its own: a note on the left, the
 * buttons on the right, the primary one last. With `show` it appears only
 * after a change, so a page that is only read stays calm.
 */
export function PanelFoot({ show = true, note = "Unsaved changes", children }: { show?: boolean; note?: ReactNode; children: ReactNode }) {
  const focus = useFocusOnLeave(show, headingAbove);
  if (!show) return null;
  return (
    <div {...focus} className="flex flex-wrap items-center justify-end gap-2 border-t border-line bg-surface-2 px-4 py-2.5">
      {note && <span className="mr-auto text-xs text-muted">{note}</span>}
      {children}
    </div>
  );
}

/**
 * One thing to do, as a panel of its own: what it is and what it does on the
 * left, its button on the right ("Delete user"). A fieldset named by its title.
 */
export function ActionPanel({ title, description, children }: { title: string; description?: ReactNode; children: ReactNode }) {
  const id = useId();
  return (
    <fieldset aria-labelledby={id} className={`min-w-0 ${panelClass}`}>
      <div className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:gap-6">
        <div className="min-w-0">
          <h2 id={id} className="text-base font-semibold">
            {title}
          </h2>
          {description && <div className="max-w-prose text-sm text-muted">{description}</div>}
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">{children}</div>
      </div>
    </fieldset>
  );
}

/** The part of a query that SettingsState reads. */
interface QueryState {
  error: Error | null;
  isPending: boolean;
  data?: unknown;
  dataUpdatedAt: number;
}

/**
 * How the data of a settings page is doing: grey lines while it is on its way
 * the first time, the error when it never came, and one line above what is on
 * screen when only a refresh failed.
 */
export function SettingsState({ query, rows = 5 }: { query: QueryState; rows?: number }) {
  if (query.data !== undefined) return <NotRefreshed error={query.error} at={query.dataUpdatedAt} />;
  if (query.error) return <ErrorBanner>{query.error.message}</ErrorBanner>;
  return query.isPending ? <SkeletonLines rows={rows} className={panelClass} /> : null;
}

/** Anchor id of a settings group, for the list under "Server" in SettingsFrame. */
export function groupAnchor(title: string): string {
  return `group-${title.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`;
}

/**
 * A titled group of settings: the title and a one-line description above one
 * panel of rows (`SettingRow`). It is a fieldset named by its title.
 */
export function SettingsGroup({
  title,
  description,
  actions,
  children,
}: {
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <fieldset aria-labelledby={id} id={groupAnchor(title)} className="min-w-0 scroll-mt-16">
      <GroupHeader id={id} title={title} description={description} actions={actions} />
      <div className={`divide-y divide-line ${panelClass}`}>{children}</div>
    </fieldset>
  );
}

/**
 * One setting: its name and a line of help on the left, the control on the
 * right (under the text on a phone). `htmlFor` ties the name to the control;
 * `hintId` is the id the control names in `aria-describedby`. `wide` puts the
 * control on its own line (for an address field); `nested` indents a setting
 * that belongs to the switch above it; `inline` keeps a small control (a switch)
 * beside its name on a phone too.
 */
export function SettingRow({
  label,
  htmlFor,
  hint,
  hintId,
  error,
  wide = false,
  nested = false,
  inline = false,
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
  inline?: boolean;
  control: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className={`px-4 py-3 ${nested ? "bg-surface-2 sm:pl-8" : ""}`}>
      <div
        className={
          wide
            ? "space-y-2"
            : inline
              ? "flex items-center justify-between gap-6"
              : "flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-6"
        }
      >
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
