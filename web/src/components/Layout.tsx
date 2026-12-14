import { Suspense, useEffect, useState, type MouseEvent } from "react";
import { Link, Navigate, Outlet, useLocation, useMatch } from "react-router";
import { ChevronRight, Menu, Moon, Sun, X } from "lucide-react";
import { useHost } from "../api/hosts";
import { useLiveUpdates } from "../api/liveUpdates";
import { displayName } from "../api/types";
import { FORCED_PASSWORD_PATH } from "../config";
import { useAuth } from "../auth/context";
import { crumbsFor, tabTitleFor, useTabTitle } from "../tabTitle";
import { useTheme } from "../theme";
import { Avatar } from "./Avatar";
import { CommandPalette } from "./CommandPalette";
import { PageFallback } from "./PageFallback";
import { HostStatusBadge } from "./HostStatusBadge";
import { HostSwitcher, Sidebar, useNavHost, useSidebarCollapsed } from "./Sidebar";
import { Loading } from "./ui";

export function Layout() {
  const { state } = useAuth();
  const { pathname } = useLocation();
  const hostMatch = useMatch("/hosts/:hostId/*");
  const hostId = hostMatch?.params.hostId ?? null;
  const [drawer, setDrawer] = useState(false);
  const [theme, toggleTheme] = useTheme();
  const navHost = useNavHost(hostId);
  const [collapsed, toggleCollapsed] = useSidebarCollapsed();
  const { host } = useHost(hostId ?? "");
  useTabTitle(tabTitleFor(pathname, host?.name));
  useLiveUpdates(state.status === "authenticated");

  useEffect(() => {
    if (!drawer) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setDrawer(false);
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [drawer]);

  if (state.status === "loading") {
    return <Loading className="p-6" />;
  }
  if (state.status === "anonymous") {
    return <Navigate to="/login" replace />;
  }
  if (state.user.mustChangePassword && pathname !== FORCED_PASSWORD_PATH) {
    return <Navigate to={FORCED_PASSWORD_PATH} replace />;
  }

  // Following any link in the drawer closes it.
  const closeOnLink = (e: MouseEvent) => {
    if ((e.target as HTMLElement).closest("a")) setDrawer(false);
  };

  const barButton =
    "inline-flex size-11 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-surface-2 hover:text-fg lg:size-9";
  const crumbs = crumbsFor(pathname, host?.name);

  return (
    <div className="min-h-screen">
      <aside className={`fixed inset-y-0 left-0 z-30 hidden lg:block ${collapsed ? "w-16" : "w-60"}`}>
        <Sidebar hostId={navHost} collapsed={collapsed} onToggle={toggleCollapsed} />
      </aside>

      {/* The top bar: where you are, which host, search, theme and account. */}
      <header
        className={`fixed top-0 right-0 left-0 z-20 flex h-16 items-center gap-2 border-b border-line bg-chrome px-3 sm:gap-3 sm:px-4 lg:px-8 ${
          collapsed ? "lg:left-16" : "lg:left-60"
        }`}
      >
        <button type="button" aria-label="Open navigation" onClick={() => setDrawer(true)} className={`${barButton} lg:hidden`}>
          <Menu className="size-5" />
        </button>
        <nav aria-label="Breadcrumb" className="hidden min-w-0 flex-1 sm:block">
          <ol className="flex min-w-0 items-center gap-1.5 text-[0.9375rem]">
            {crumbs.map((c, i) => {
              const last = i === crumbs.length - 1;
              return (
                <li key={c.to} className={`flex items-center gap-1.5 ${last ? "min-w-0" : "shrink-0"}`}>
                  {i > 0 && <ChevronRight aria-hidden="true" className="size-3.5 shrink-0 text-muted" />}
                  {last ? (
                    <span aria-current="page" className="truncate font-semibold">
                      {c.label}
                    </span>
                  ) : (
                    <Link to={c.to} className="text-muted hover:text-fg">
                      {c.label}
                    </Link>
                  )}
                </li>
              );
            })}
            {host && (
              <li className="ml-1.5 shrink-0">
                <HostStatusBadge status={host.status} />
              </li>
            )}
          </ol>
        </nav>
        <span className="flex-1 sm:hidden" />
        <HostSwitcher hostId={navHost} />
        <CommandPalette hostId={navHost} />
        <button
          type="button"
          onClick={toggleTheme}
          aria-label={theme === "dark" ? "Use light theme" : "Use dark theme"}
          title={theme === "dark" ? "Use light theme" : "Use dark theme"}
          className={barButton}
        >
          {theme === "dark" ? <Sun className="size-[18px]" /> : <Moon className="size-[18px]" />}
        </button>
        <Link
          to="/settings/account"
          aria-label="Your account"
          title={`${displayName(state.user)}, ${state.user.isAdmin ? "administrator" : "user"}`}
          className="flex h-11 min-w-11 shrink-0 items-center justify-center gap-2 rounded-md hover:bg-surface-2 lg:h-9 lg:min-w-9 xl:px-1.5"
        >
          <Avatar name={displayName(state.user)} size={28} />
          <span className="hidden max-w-40 truncate text-sm font-medium xl:block">{displayName(state.user)}</span>
        </Link>
      </header>

      {drawer && (
        <div className="fixed inset-0 z-40 lg:hidden" role="dialog" aria-modal="true" aria-label="Navigation">
          <div className="absolute inset-0 bg-backdrop" onClick={() => setDrawer(false)} />
          <aside className="absolute inset-y-0 left-0 w-64 shadow-pop" onClick={closeOnLink}>
            <Sidebar hostId={navHost} />
          </aside>
          <button
            type="button"
            aria-label="Close navigation"
            onClick={() => setDrawer(false)}
            className="absolute top-2.5 left-[16.5rem] inline-flex size-11 cursor-pointer items-center justify-center rounded-md border border-line bg-surface text-fg"
          >
            <X className="size-5" />
          </button>
        </div>
      )}

      <div className={`pt-16 ${collapsed ? "lg:pl-16" : "lg:pl-60"}`}>
        <main className="mx-auto w-full max-w-[1700px] p-4 sm:p-6 lg:p-8">
          <Suspense fallback={<PageFallback />}>
            <Outlet />
          </Suspense>
        </main>
      </div>
    </div>
  );
}
