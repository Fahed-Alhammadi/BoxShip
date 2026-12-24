import { Suspense, useCallback, useRef, useState, type MouseEvent } from "react";
import { Link, Navigate, Outlet, useLocation, useMatch } from "react-router";
import { Menu, Moon, Sun, X } from "lucide-react";
import { useHost } from "../api/hosts";
import { useLiveUpdates } from "../api/liveUpdates";
import { displayName, type Host, type User } from "../api/types";
import { FORCED_PASSWORD_PATH } from "../config";
import { useAuth } from "../auth/context";
import { crumbsFor, tabTitleFor, useTabTitle, type Crumb } from "../tabTitle";
import { useTheme } from "../theme";
import { Avatar } from "./Avatar";
import { CommandPalette } from "./CommandPalette";
import { ErrorBoundary } from "./ErrorBoundary";
import { LiveIndicator, LiveNotices } from "./LiveStatus";
import { PageFallback } from "./PageFallback";
import { SettingsFrame } from "./SettingsFrame";
import { Sidebar, StatusDot, useNavHost, useSidebarCollapsed } from "./Sidebar";
import { useScrollReset } from "./useScrollReset";
import { ToastArea } from "./ToastArea";
import { Loading } from "./ui";
import { useDialogFocus } from "./useDialogFocus";

/** Signed in or not: the gate in front of every page but the sign-in ones. */
export function Layout() {
  const { state } = useAuth();
  const { pathname, search, hash } = useLocation();

  if (state.status === "loading") {
    return <Loading className="p-6" />;
  }
  if (state.status === "unreachable") {
    return <Loading className="p-6" label="Cannot reach the BoxShip server. Trying again…" />;
  }
  if (state.status === "anonymous") {
    // Signing in again leads back here, unless the user signed out on purpose.
    return <Navigate to="/login" replace state={state.signedOut ? null : { from: pathname + search + hash }} />;
  }
  if (state.user.mustChangePassword) {
    return pathname === FORCED_PASSWORD_PATH ? <ForcedPassword /> : <Navigate to={FORCED_PASSWORD_PATH} replace />;
  }
  return <SignedIn user={state.user} />;
}

function Page() {
  const { pathname } = useLocation();
  return (
    <ErrorBoundary resetKey={pathname}>
      <Suspense fallback={<PageFallback />}>
        <Outlet />
      </Suspense>
    </ErrorBoundary>
  );
}

/**
 * Until the first own password is set no other page opens: the page draws its
 * own frame, without the menu. The server answers nothing else in this state,
 * so there is no live stream and no host list here either.
 */
function ForcedPassword() {
  useTabTitle(tabTitleFor(FORCED_PASSWORD_PATH));
  return <Page />;
}

function SignedIn({ user }: { user: User }) {
  const { refresh } = useAuth();
  const { pathname } = useLocation();
  const hostMatch = useMatch("/hosts/:hostId/*");
  const hostId = hostMatch?.params.hostId ?? null;
  const [drawer, setDrawer] = useState(false);
  const main = useRef<HTMLElement>(null);
  const [theme, toggleTheme] = useTheme();
  const navHost = useNavHost(hostId);
  const [collapsed, toggleCollapsed] = useSidebarCollapsed();
  const { host, data: hosts } = useHost(hostId ?? "");
  useTabTitle(tabTitleFor(pathname, host?.name));
  useScrollReset();
  // Reads the signed-in user again; a failure needs nothing here (a 401 ends the session by itself).
  const readMe = useCallback(() => void refresh().catch(() => {}), [refresh]);
  useLiveUpdates(true, readMe);

  const barButton =
    "inline-flex size-11 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-surface-2 hover:text-fg lg:size-8";
  // A host that is not in the list has no name, and its ID says nothing.
  const crumbs = crumbsFor(pathname, host?.name ?? (hosts ? "Unknown host" : undefined));
  const inSettings = /^\/settings(\/|$)/.test(pathname);

  return (
    <div className="min-h-screen">
      {/* A button, not a "#main" link: the address stays as it is. */}
      <button
        type="button"
        onClick={() => main.current?.focus()}
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-surface focus:px-4 focus:py-2 focus:text-sm focus:font-medium focus:text-fg focus:shadow-pop"
      >
        Skip to the page
      </button>
      <aside className={`fixed inset-y-0 left-0 z-30 hidden lg:block ${collapsed ? "w-14" : "w-58"}`}>
        <Sidebar hostId={navHost} collapsed={collapsed} onToggle={toggleCollapsed} />
      </aside>

      {/* The top bar: where you are, then search, live state, theme and account. */}
      <header
        className={`fixed top-0 right-0 left-0 z-20 flex h-12 items-center border-b border-line bg-surface pr-2 pl-1 sm:gap-1 sm:pr-4 lg:pl-6 ${
          collapsed ? "lg:left-14" : "lg:left-58"
        }`}
      >
        <button type="button" aria-label="Open navigation" onClick={() => setDrawer(true)} className={`${barButton} lg:hidden`}>
          <Menu className="size-5" />
        </button>
        <div className="min-w-0 flex-1 pr-2">
          <Breadcrumbs crumbs={crumbs} pathname={pathname} host={host} />
        </div>
        <CommandPalette hostId={navHost} />
        <LiveIndicator />
        <button
          type="button"
          onClick={toggleTheme}
          aria-label={theme === "dark" ? "Use light theme" : "Use dark theme"}
          title={theme === "dark" ? "Use light theme" : "Use dark theme"}
          className={barButton}
        >
          {theme === "dark" ? <Sun className="size-4" /> : <Moon className="size-4" />}
        </button>
        <Link
          to="/settings/account"
          aria-label="Your account"
          title={`${displayName(user)}, ${user.isAdmin ? "administrator" : "user"}`}
          className="flex h-11 min-w-11 shrink-0 items-center justify-center gap-2 rounded-md hover:bg-surface-2 lg:h-8 lg:min-w-8 xl:px-1.5"
        >
          <Avatar name={displayName(user)} size={24} />
          <span className="hidden max-w-40 truncate text-sm xl:block">{displayName(user)}</span>
        </Link>
      </header>

      {drawer && <Drawer hostId={navHost} onClose={() => setDrawer(false)} />}

      <div className={`pt-12 ${collapsed ? "lg:pl-14" : "lg:pl-58"}`}>
        <LiveNotices />
        <main ref={main} tabIndex={-1} className="mx-auto w-full max-w-[1760px] p-4 outline-none sm:p-6">
          {inSettings ? (
            <SettingsFrame>
              <Page />
            </SettingsFrame>
          ) : (
            <Page />
          )}
        </main>
      </div>
      <ToastArea className={collapsed ? "lg:pl-14" : "lg:pl-58"} />
    </div>
  );
}

/** The menu on a phone and a small tablet: over the page, closed by a link, Escape or a press beside it. */
function Drawer({ hostId, onClose }: { hostId: string | null; onClose: () => void }) {
  const { ref, onKeyDown } = useDialogFocus<HTMLDivElement>(onClose);
  const closeOnLink = (e: MouseEvent) => {
    if ((e.target as HTMLElement).closest("a")) onClose();
  };
  return (
    <div
      ref={ref}
      tabIndex={-1}
      onKeyDown={onKeyDown}
      className="fixed inset-0 z-40 outline-none lg:hidden"
      role="dialog"
      aria-modal="true"
      aria-label="Navigation"
    >
      <div className="absolute inset-0 bg-backdrop" onClick={onClose} />
      <aside className="absolute inset-y-0 left-0 w-72 shadow-pop" onClick={closeOnLink}>
        <Sidebar hostId={hostId} />
      </aside>
      <button
        type="button"
        aria-label="Close navigation"
        onClick={onClose}
        className="absolute top-2 left-[18.5rem] inline-flex size-11 cursor-pointer items-center justify-center rounded-md border border-control bg-surface text-fg"
      >
        <X className="size-5" />
      </button>
    </div>
  );
}

/**
 * "Hosts / atlas / Containers" in the top bar. The last step is plain text
 * on its own page and a link on the pages below it. On a phone the host's
 * name gets the room: the page's own title is right under the bar.
 */
function Breadcrumbs({ crumbs, pathname, host }: { crumbs: Crumb[]; pathname: string; host?: Host }) {
  return (
    <nav aria-label="Breadcrumb">
      <ol className="flex min-w-0 items-center gap-x-1.5 text-sm text-muted">
        {crumbs.map((c, i) => {
          const last = i === crumbs.length - 1;
          const isHost = host !== undefined && i === 1;
          // Off a phone everything shows; on it: the host, or the page where there is no host.
          const phone = host ? isHost : last;
          return (
            <li key={i} className={`flex items-center gap-1.5 ${phone ? "min-w-0" : "max-sm:hidden"} ${last ? "min-w-0" : ""}`}>
              {i > 0 && (
                <span aria-hidden="true" className="text-line-strong max-sm:hidden">
                  /
                </span>
              )}
              {isHost && (
                <span className="flex sm:hidden">
                  <StatusDot status={host.status} />
                </span>
              )}
              {last && c.to === pathname ? (
                <span aria-current="page" className="truncate font-medium text-fg">
                  {c.label}
                </span>
              ) : (
                <Link to={c.to} className={`truncate rounded-sm py-1 hover:text-fg hover:underline ${isHost ? "max-w-64 max-sm:font-semibold max-sm:text-fg" : ""}`}>
                  {c.label}
                </Link>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}
