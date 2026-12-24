import type { ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { useAuth } from "../auth/context";
import { SERVER_GROUPS } from "./serverSettingsGroups";
import { groupAnchor } from "./SettingsList";

interface Entry {
  to: string;
  label: string;
  adminOnly?: boolean;
  /** Other addresses that belong to this entry. */
  also?: string;
  /** The groups of a long page, listed under it while it is open. */
  groups?: readonly string[];
}

/** The pages under Settings, in the order of the second-level menu. */
const entries: Entry[] = [
  { to: "/settings/account", label: "Account" },
  { to: "/settings/server", label: "Server", adminOnly: true, groups: SERVER_GROUPS },
  { to: "/settings/email", label: "Email", adminOnly: true },
  { to: "/settings/users", label: "Users & teams", adminOnly: true, also: "/settings/teams" },
  { to: "/settings/registries", label: "Registries" },
  { to: "/settings/updates", label: "Maintenance", adminOnly: true },
  { to: "/settings/about", label: "About" },
];

/**
 * The frame of every page under /settings (Layout puts it there): its menu
 * on the left, the page in one width on the right. On a narrow screen only
 * the page shows; "Settings" in the top bar leads back to the list.
 */
export function SettingsFrame({ children }: { children: ReactNode }) {
  const { state } = useAuth();
  const { pathname } = useLocation();
  // The list of all settings pages is its own menu.
  const index = pathname.replace(/\/$/, "") === "/settings";
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  return (
    <div className={index ? "" : "xl:grid xl:grid-cols-[11rem_minmax(0,56rem)] xl:gap-10"}>
      {!index && (
      <nav aria-label="Settings pages" className="hidden xl:block">
        <ul className="sticky top-18 space-y-0.5">
          {entries
            .filter((e) => isAdmin || !e.adminOnly)
            .map((e) => {
              const here = [e.to, e.also].some((p) => p !== undefined && (pathname === p || pathname.startsWith(`${p}/`)));
              return (
                <li key={e.to}>
                  <Link
                    to={e.to}
                    aria-current={here ? "page" : undefined}
                    className={`flex h-8 items-center rounded-md px-3 text-sm transition-colors ${
                      here ? "bg-accent-soft font-medium text-accent" : "text-muted hover:bg-idle-bg hover:text-fg"
                    }`}
                  >
                    {e.label}
                  </Link>
                  {here && e.groups && (
                    <ul aria-label={`On the ${e.label} page`} className="mt-0.5 mb-1.5 ml-3 border-l border-line">
                      {e.groups.map((g) => (
                        <li key={g}>
                          <a
                            href={`#${groupAnchor(g)}`}
                            className="-ml-px flex h-7 items-center border-l border-transparent pl-3 text-xs text-muted hover:border-accent hover:text-fg"
                          >
                            {g}
                          </a>
                        </li>
                      ))}
                    </ul>
                  )}
                </li>
              );
            })}
        </ul>
      </nav>
      )}
      <div className="mx-auto w-full max-w-4xl min-w-0 xl:mx-0">{children}</div>
    </div>
  );
}
