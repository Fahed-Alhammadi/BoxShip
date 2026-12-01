import type { ReactNode } from "react";
import { Link } from "react-router";

/** A group of rows without a header label, like the iOS Settings app. */
export function RowGroup({ children }: { children: ReactNode }) {
  return <ul className="divide-y divide-line overflow-hidden rounded-xl border border-line bg-surface">{children}</ul>;
}

/** White symbol on a coloured rounded tile. */
export function Tile({ color, children }: { color: string; children: ReactNode }) {
  return (
    <span
      aria-hidden="true"
      className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-white"
      style={{ background: color }}
    >
      {children}
    </span>
  );
}

const rowClass = "flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left hover:bg-idle-bg";

const chevron = (
  <span aria-hidden="true" className="ml-auto text-muted">
    ›
  </span>
);

/** Row that navigates inside the app. */
export function NavRow({ to, icon, title, detail }: { to: string; icon: ReactNode; title: string; detail?: string }) {
  return (
    <li>
      <Link to={to} className={rowClass}>
        {icon}
        <span className="flex flex-col">
          <span className="font-medium">{title}</span>
          {detail && <span className="text-xs text-muted">{detail}</span>}
        </span>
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
        <span aria-hidden="true" className="w-6 text-center text-lg text-accent">
          {icon}
        </span>
        <span className="flex flex-col">
          <span className="font-medium">{title}</span>
          {detail && <span className="text-xs text-muted">{detail}</span>}
        </span>
        <span aria-hidden="true" className="ml-auto text-muted">
          ↗
        </span>
        <span className="sr-only">(opens in a new tab)</span>
      </a>
    </li>
  );
}
