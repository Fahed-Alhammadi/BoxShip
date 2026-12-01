import { Suspense, useEffect, useState, type MouseEvent } from "react";
import { Link, Navigate, Outlet, useLocation, useMatch } from "react-router";
import { Menu, X } from "lucide-react";
import { FORCED_PASSWORD_PATH } from "../config";
import { useAuth } from "../auth/context";
import { useBranding } from "../branding/useBranding";
import { BrandMark } from "./BrandMark";
import { PageFallback } from "./PageFallback";
import { Sidebar } from "./Sidebar";

export function Layout() {
  const { state } = useAuth();
  const { pathname } = useLocation();
  const { appName } = useBranding();
  const hostMatch = useMatch("/hosts/:hostId/*");
  const hostId = hostMatch?.params.hostId ?? null;
  const [drawer, setDrawer] = useState(false);

  useEffect(() => {
    if (!drawer) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setDrawer(false);
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [drawer]);

  if (state.status === "loading") {
    return <p className="p-6 text-muted">Loading…</p>;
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

  return (
    <div className="min-h-screen">
      <aside className="fixed inset-y-0 left-0 z-30 hidden w-60 lg:block">
        <Sidebar hostId={hostId} />
      </aside>

      {drawer && (
        <div className="fixed inset-0 z-40 lg:hidden" role="dialog" aria-modal="true" aria-label="Navigation">
          <div className="absolute inset-0 bg-black/40" onClick={() => setDrawer(false)} />
          <aside className="absolute inset-y-0 left-0 w-64 shadow-2xl" onClick={closeOnLink}>
            <Sidebar hostId={hostId} />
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

      <div className="lg:pl-60">
        <header className="sticky top-0 z-20 flex h-14 items-center gap-3 border-b border-line bg-surface/90 px-4 backdrop-blur lg:hidden">
          <button
            type="button"
            aria-label="Open navigation"
            onClick={() => setDrawer(true)}
            className="-ml-1 inline-flex size-9 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-idle-bg hover:text-fg"
          >
            <Menu className="size-5" />
          </button>
          <Link to="/" className="flex min-w-0 items-center gap-2 text-[15px] font-semibold tracking-tight">
            <BrandMark size={26} />
            <span className="truncate">{appName}</span>
          </Link>
        </header>
        <main className="mx-auto w-full max-w-[1600px] px-4 py-5 sm:px-6 lg:px-8 lg:py-6">
          <Suspense fallback={<PageFallback />}>
            <Outlet />
          </Suspense>
        </main>
      </div>
    </div>
  );
}
