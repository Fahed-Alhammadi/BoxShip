import type { ReactNode } from "react";
import { Link } from "react-router";
import { plainClick, useSheet, type SheetTab } from "./useSheet";

/** The tab of the container's own page that shows the same thing. */
const PAGE_TAB: Record<SheetTab, string> = { overview: "", logs: "?tab=logs", stats: "?tab=stats", console: "?tab=console", inspect: "?tab=inspect" };

/**
 * A container's name, or a symbol for one of its tabs. A click opens the
 * container in the sheet over the page, so that the list stays where it is;
 * as a link it leads to the container's own page (a new tab, a bookmark).
 */
export function ContainerLink({
  hostId,
  id,
  name,
  tab = "overview",
  label,
  className,
  title,
  children,
  ...rest
}: {
  hostId: string;
  id: string;
  name: string;
  tab?: SheetTab;
  /** Accessible name, when the content does not say it. */
  label?: string;
  className?: string;
  title?: string;
  children: ReactNode;
  "data-row-name"?: string;
}) {
  const sheet = useSheet();
  return (
    <Link
      {...rest}
      to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(id)}${PAGE_TAB[tab]}`}
      aria-label={label}
      title={title}
      className={className}
      onClick={(e) => {
        if (!plainClick(e)) return;
        e.preventDefault();
        sheet.open(name, tab);
      }}
    >
      {children}
    </Link>
  );
}
