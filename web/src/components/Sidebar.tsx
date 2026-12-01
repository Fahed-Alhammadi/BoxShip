import { useEffect, useRef, useState, type ComponentType, type ReactNode } from "react";
import { Link, NavLink, useLocation } from "react-router";
import {
  Activity,
  Box,
  Check,
  ChevronsUpDown,
  CircleArrowUp,
  HardDrive,
  History,
  Layers,
  LayoutDashboard,
  LayoutTemplate,
  Library,
  Moon,
  Network,
  Package,
  Server,
  Settings,
  Settings2,
  Sun,
  Users,
  type LucideProps,
} from "lucide-react";
import { useHosts } from "../api/hosts";
import type { HostStatus } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { useBranding } from "../branding/useBranding";
import { useTheme } from "../theme";
import { Avatar } from "./Avatar";
import { BrandMark } from "./BrandMark";

type Icon = ComponentType<LucideProps>;

interface Section {
  to: string;
  label: string;
  icon: Icon;
  end?: boolean;
  adminOnly?: boolean;
}

/** The host's areas, grouped by what you do there. */
export const hostGroups: { label: string; items: Section[] }[] = [
  {
    label: "Host",
    items: [
      { to: "", label: "Overview", icon: LayoutDashboard, end: true },
      { to: "metrics", label: "Metrics", icon: Activity },
      { to: "events", label: "Events", icon: History },
    ],
  },
  {
    label: "Workloads",
    items: [
      { to: "containers", label: "Containers", icon: Box },
      { to: "stacks", label: "Stacks", icon: Layers },
      { to: "templates", label: "Templates", icon: LayoutTemplate },
    ],
  },
  {
    label: "Resources",
    items: [
      { to: "images", label: "Images", icon: Package },
      { to: "networks", label: "Networks", icon: Network },
      { to: "volumes", label: "Volumes", icon: HardDrive },
    ],
  },
  {
    label: "Maintenance",
    items: [
      { to: "updates", label: "Updates", icon: CircleArrowUp },
      { to: "settings", label: "Host settings", icon: Settings2, adminOnly: true },
    ],
  },
];

const LAST_HOST_KEY = "boxship-last-host";

function readLastHost(): string | null {
  try {
    return localStorage.getItem(LAST_HOST_KEY);
  } catch {
    return null;
  }
}

function writeLastHost(id: string) {
  try {
    localStorage.setItem(LAST_HOST_KEY, id);
  } catch {
    // storage blocked: the sidebar just forgets the host off its pages
  }
}

const itemClass = ({ isActive }: { isActive: boolean }) =>
  `group relative flex h-8 items-center gap-2.5 rounded-md px-2.5 text-[13px] font-medium transition-colors ${
    isActive ? "bg-nav-active text-white" : "text-nav-fg hover:bg-nav-hover hover:text-white"
  }`;

/** The cyan rail marks the current page: the one place the brand cyan is used. */
function Rail() {
  return (
    <span
      aria-hidden="true"
      className="absolute top-1.5 bottom-1.5 -left-3 w-[3px] rounded-r bg-nav-rail opacity-0 group-aria-[current=page]:opacity-100"
    />
  );
}

function NavItem({ to, end, icon: I, children }: { to: string; end?: boolean; icon: Icon; children: ReactNode }) {
  return (
    <li>
      <NavLink to={to} end={end} className={itemClass}>
        <Rail />
        <I aria-hidden="true" className="size-4 shrink-0 opacity-80" strokeWidth={1.75} />
        {children}
      </NavLink>
    </li>
  );
}

function GroupLabel({ children }: { children: ReactNode }) {
  return <p className="px-2.5 pt-4 pb-1 text-[11px] font-medium tracking-wide text-nav-muted">{children}</p>;
}

const dotColor: Record<HostStatus, string> = {
  online: "bg-[#34d399]",
  offline: "bg-[#94a3b8]",
  pending: "bg-[#fbbf24]",
  unreachable: "bg-[#f87171]",
  refused: "bg-[#f87171]",
};

/** A host's status as a small coloured dot, named for screen readers. */
export function StatusDot({ status, className = "" }: { status: HostStatus; className?: string }) {
  const name = status.charAt(0).toUpperCase() + status.slice(1);
  return (
    <span
      role="img"
      aria-label={name}
      title={name}
      className={`inline-block size-2 shrink-0 rounded-full ${dotColor[status] ?? "bg-[#94a3b8]"} ${className}`}
    />
  );
}

/** The current host, with a menu to switch to another one on the same page. */
function HostSwitcher({ hostId }: { hostId: string | null }) {
  const hosts = useHosts();
  const { pathname } = useLocation();
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const current = hosts.data?.find((h) => h.id === hostId);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  // Switching hosts keeps you in the same area (containers stay containers).
  const area = pathname.match(/^\/hosts\/[^/]+\/([^/]+)/)?.[1] ?? "";

  return (
    <div ref={box} className="relative">
      <button
        type="button"
        aria-haspopup="true"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex w-full cursor-pointer items-center gap-2.5 rounded-lg border border-nav-line bg-nav-bg-2 px-2.5 py-2 text-left hover:border-white/20"
      >
        <Server aria-hidden="true" className="size-4 shrink-0 text-nav-muted" strokeWidth={1.75} />
        <span className="min-w-0 flex-1">
          <span className="block text-[11px] leading-4 text-nav-muted">Host</span>
          <span className="block truncate text-[13px] leading-5 font-semibold text-white">
            {current?.name ?? "Choose a host"}
          </span>
        </span>
        {current && <StatusDot status={current.status} />}
        <ChevronsUpDown aria-hidden="true" className="size-4 shrink-0 text-nav-muted" />
        <span className="sr-only">Switch host</span>
      </button>
      {open && (
        <div className="absolute inset-x-0 top-full z-30 mt-1 overflow-hidden rounded-lg border border-line bg-surface py-1 text-fg shadow-xl">
          <ul className="max-h-72 overflow-y-auto">
            {(hosts.data ?? []).map((h) => (
              <li key={h.id}>
                <Link
                  to={`/hosts/${encodeURIComponent(h.id)}${area && area !== "settings" ? `/${area}` : ""}`}
                  onClick={() => setOpen(false)}
                  className="flex items-center gap-2.5 px-3 py-1.5 text-sm hover:bg-surface-2"
                >
                  <StatusDot status={h.status} />
                  <span className="min-w-0 flex-1 truncate">{h.name}</span>
                  {h.id === hostId && <Check aria-hidden="true" className="size-4 text-accent" />}
                </Link>
              </li>
            ))}
          </ul>
          <div className="mt-1 border-t border-line pt-1">
            <Link
              to="/"
              onClick={() => setOpen(false)}
              className="block px-3 py-1.5 text-sm text-muted hover:bg-surface-2 hover:text-fg"
            >
              All hosts
            </Link>
          </div>
        </div>
      )}
    </div>
  );
}

/** The host's areas. hostId may be the last host visited when you are elsewhere. */
export function HostNav({ hostId }: { hostId: string }) {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const updates = useUpdatesSummary();
  const updateCount = updates.data?.hosts.find((h) => h.hostId === hostId)?.available ?? 0;
  const base = `/hosts/${encodeURIComponent(hostId)}`;

  return (
    <nav aria-label="Host sections">
      {hostGroups.map((g) => {
        const items = g.items.filter((i) => isAdmin || !i.adminOnly);
        if (items.length === 0) return null;
        return (
          <div key={g.label}>
            <GroupLabel>{g.label}</GroupLabel>
            <ul className="space-y-0.5">
              {items.map((i) => (
                <NavItem key={i.label} to={i.to ? `${base}/${i.to}` : base} end={i.end} icon={i.icon}>
                  <span className="flex-1">{i.label}</span>
                  {i.to === "updates" && updateCount > 0 && (
                    <span className="rounded-full bg-nav-rail px-1.5 text-[11px] leading-[18px] font-semibold text-nav-bg">
                      <span className="sr-only">: </span>
                      {updateCount}
                    </span>
                  )}
                </NavItem>
              ))}
            </ul>
          </div>
        );
      })}
    </nav>
  );
}

/** The navigation rail: brand, host switcher, the host's areas, then the global pages and the account. */
export function Sidebar({ hostId }: { hostId: string | null }) {
  const { state } = useAuth();
  const { appName } = useBranding();
  const [theme, toggleTheme] = useTheme();
  const hosts = useHosts();

  useEffect(() => {
    if (hostId) writeLastHost(hostId);
  }, [hostId]);
  const last = readLastHost();
  // Off a host's pages: the last host visited, else the first one you may use,
  // so the host's areas are always one click away.
  const navHost =
    hostId ?? (last && hosts.data?.some((h) => h.id === last) ? last : (hosts.data?.[0]?.id ?? null));

  if (state.status !== "authenticated") return null;
  const { user } = state;

  return (
    <div className="flex h-full flex-col bg-nav-bg text-nav-fg">
      <Link to="/" className="flex h-14 shrink-0 items-center gap-2.5 px-4">
        <BrandMark size={28} />
        <span className="truncate text-[15px] font-semibold tracking-tight text-white">{appName}</span>
      </Link>

      <div className="flex-1 overflow-y-auto px-3 pb-4">
        <HostSwitcher hostId={navHost} />
        {navHost && <HostNav hostId={navHost} />}

        <nav aria-label="Main">
          <GroupLabel>Administration</GroupLabel>
          <ul className="space-y-0.5">
            <NavItem to="/" end icon={Server}>
              Hosts
            </NavItem>
            <NavItem to="/settings/registries" icon={Library}>
              Registries
            </NavItem>
            {user.isAdmin && (
              <NavItem to="/settings/users" icon={Users}>
                Users and teams
              </NavItem>
            )}
            <NavItem to="/settings" end icon={Settings}>
              Settings
            </NavItem>
          </ul>
        </nav>
      </div>

      <div className="flex shrink-0 items-center gap-1 border-t border-nav-line px-3 py-3">
        <Link
          to="/settings/account"
          aria-label="Your account"
          className="flex min-w-0 flex-1 items-center gap-2.5 rounded-md px-1.5 py-1 hover:bg-nav-hover"
        >
          <Avatar name={user.username} size={28} />
          <span className="min-w-0">
            <span className="block truncate text-[13px] leading-4 font-medium text-white">{user.username}</span>
            <span className="block text-[11px] leading-4 text-nav-muted">{user.isAdmin ? "Administrator" : "User"}</span>
          </span>
        </Link>
        <button
          type="button"
          onClick={toggleTheme}
          aria-label={theme === "dark" ? "Use light theme" : "Use dark theme"}
          title={theme === "dark" ? "Use light theme" : "Use dark theme"}
          className="inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md text-nav-muted hover:bg-nav-hover hover:text-white"
        >
          {theme === "dark" ? <Sun className="size-4" /> : <Moon className="size-4" />}
        </button>
      </div>
    </div>
  );
}
