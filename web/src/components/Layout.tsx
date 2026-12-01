import { Suspense } from "react";
import { Link, Navigate, Outlet, useLocation } from "react-router";
import { FORCED_PASSWORD_PATH } from "../config";
import { useAuth } from "../auth/context";
import { useBranding } from "../branding/useBranding";
import { Avatar } from "./Avatar";
import { BrandMark } from "./BrandMark";
import { PageFallback } from "./PageFallback";

export function Layout() {
  const { state } = useAuth();
  const { pathname } = useLocation();
  const { appName } = useBranding();

  if (state.status === "loading") {
    return <p className="p-6 text-muted">Loading…</p>;
  }
  if (state.status === "anonymous") {
    return <Navigate to="/login" replace />;
  }
  if (state.user.mustChangePassword && pathname !== FORCED_PASSWORD_PATH) {
    return <Navigate to={FORCED_PASSWORD_PATH} replace />;
  }

  return (
    <div className="flex min-h-screen flex-col">
      <header className="flex items-center justify-between border-b border-line bg-surface px-4 py-2">
        <Link to="/" className="flex min-w-0 items-center gap-2 text-base font-semibold tracking-tight">
          <BrandMark size={26} />
          <span className="truncate">{appName}</span>
        </Link>
        <Link
          to="/settings"
          className="flex items-center gap-2 rounded-md px-2 py-1 text-sm text-muted hover:bg-idle-bg"
          aria-label="Settings"
        >
          <span>{state.user.username}</span>
          <Avatar name={state.user.username} size={26} />
        </Link>
      </header>
      <main className="mx-auto w-full max-w-7xl flex-1 p-4">
        <Suspense fallback={<PageFallback />}>
          <Outlet />
        </Suspense>
      </main>
    </div>
  );
}
