import { Suspense, useEffect, useState, type MouseEvent } from "react";
import { Link, Navigate, Outlet, useLocation, useMatch } from "react-router";
import { Menu, Moon, Sun, X } from "lucide-react";
import { useHost } from "../api/hosts";
import { displayName } from "../api/types";
import { FORCED_PASSWORD_PATH } from "../config";
import { useAuth } from "../auth/context";
import { useBranding } from "../branding/useBranding";
import { tabTitleFor, useTabTitle } from "../tabTitle";
import { useTheme } from "../theme";
import { Avatar } from "./Avatar";
import { BrandMark } from "./BrandMark";
import { CommandPalette } from "./CommandPalette";
import { PageFallback } from "./PageFallback";
import { HostSwitcher, Sidebar, useNavHost } from "./Sidebar";
import { Loading } from "./ui";

export function Layout() {
  const { state } = useAuth();
  const { pathname } = useLocation();
  const { appName } = useBranding();
  const hostMatch = useMatch("/hosts/:hostId/*");
  const hostId = hostMatch?.params.hostId ?? null;
  const [drawer, setDrawer] = useState(false);
  const [theme, toggleTheme] = useTheme();
  const navHost = useNavHost(hostId);
  useTabTitle(tabTitleFor(pathname, useHost(hostId ?? "").host?.name));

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
    "inline-flex size-10 shrink-0 cursor-pointer items-center justify-center rounded-md text-nav-muted hover:bg-nav-hover hover:text-white";

  return (
    <div className="min-h-screen">
      {/* The bridge: brand, which host you are on, search, theme and account. */}
      <header className="fixed inset-x-0 top-0 z-30 flex h-15 items-center gap-2 border-b border-nav-line bg-nav-bg px-3 text-nav-fg sm:gap-4 sm:px-5">
        <button
          type="button"
          aria-label="Open navigation"
          onClick={() => setDrawer(true)}
          className={`${barButton} lg:hidden`}
        >
          <Menu className="size-5" />
        </button>
        <Link to="/" className="flex shrink-0 items-center gap-2.5 lg:w-[13.25rem]">
          <BrandMark size={32} />
          <span className="font-wide hidden truncate text-xl font-bold tracking-tight text-white sm:block">{appName}</span>
        </Link>
        <HostSwitcher hostId={navHost} />
        <CommandPalette hostId={navHost} />
        <span className="flex-1" />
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
          title={`${state.user.username}, ${state.user.isAdmin ? "administrator" : "user"}`}
          className="flex shrink-0 items-center gap-2.5 rounded-md p-1 hover:bg-nav-hover"
        >
          <Avatar name={displayName(state.user)} size={32} />
          <span className="hidden max-w-48 truncate pr-1.5 text-sm font-semibold text-white xl:block">
            {displayName(state.user)}
          </span>
        </Link>
      </header>

      <aside className="fixed top-15 bottom-0 left-0 z-20 hidden w-60 lg:block">
        <Sidebar hostId={navHost} />
      </aside>

      {drawer && (
        <div className="fixed inset-0 z-40 lg:hidden" role="dialog" aria-modal="true" aria-label="Navigation">
          <div className="absolute inset-0 bg-backdrop" onClick={() => setDrawer(false)} />
          <aside className="absolute inset-y-0 left-0 w-64 shadow-2xl" onClick={closeOnLink}>
            <Sidebar hostId={navHost} />
          </aside>
          <button
            type="button"
            aria-label="Close navigation"
            onClick={() => setDrawer(false)}
            className="absolute top-3 left-[17rem] inline-flex size-9 cursor-pointer items-center justify-center rounded-md bg-surface text-fg shadow"
          >
            <X className="size-5" />
          </button>
        </div>
      )}

      <div className="pt-15 lg:pl-60">
        <main className="mx-auto w-full max-w-[1600px] px-4 py-5 sm:px-6 lg:px-9 lg:py-7">
          <Suspense fallback={<PageFallback />}>
            <Outlet />
          </Suspense>
        </main>
      </div>
    </div>
  );
}
