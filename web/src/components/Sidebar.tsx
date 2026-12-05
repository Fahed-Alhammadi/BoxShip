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
  Network,
  Package,
  Server,
  Settings,
  Settings2,
  Users,
  type LucideProps,
} from "lucide-react";
import { useHosts, useOverview } from "../api/hosts";
import type { HostStatus } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";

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
      {
        to: "settings",
        label: "Host settings",
        icon: Settings2,
        adminOnly: true,
      },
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
  `group flex h-9 items-center gap-2.5 rounded-md px-2.5 text-sm transition-colors ${
    isActive
      ? "bg-surface font-semibold text-fg shadow-xs ring-1 ring-line [&>svg]:text-accent"
      : "font-medium text-muted hover:bg-fg/5 hover:text-fg"
  }`;

function NavItem({ to, end, icon: I, children }: { to: string; end?: boolean; icon: Icon; children: ReactNode }) {
  return (
    <li>
      <NavLink to={to} end={end} className={itemClass}>
        <I aria-hidden="true" className="size-[18px] shrink-0" strokeWidth={1.9} />
        {children}
      </NavLink>
    </li>
  );
}

function GroupLabel({ children }: { children: ReactNode }) {
  return <p className="mt-5 px-2.5 pb-1.5 text-xs font-semibold text-muted">{children}</p>;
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

/** The current host, with a menu to switch to another one on the same page. Lives in the top bar. */
export function HostSwitcher({ hostId }: { hostId: string | null }) {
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
    <div ref={box} className="relative min-w-0 sm:w-56">
      <button
        type="button"
        aria-haspopup="true"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex h-10 w-full cursor-pointer items-center gap-2.5 rounded-md border border-nav-line bg-nav-bg-2 px-3 text-left hover:border-white/25"
      >
        {current ? (
          <StatusDot status={current.status} />
        ) : (
          <Server aria-hidden="true" className="size-4 shrink-0 text-nav-muted" strokeWidth={1.75} />
        )}
        <span className="min-w-0 flex-1 truncate text-sm font-semibold text-white">{current?.name ?? "Choose a host"}</span>
        <ChevronsUpDown aria-hidden="true" className="size-4 shrink-0 text-nav-muted" />
        <span className="sr-only">Switch host</span>
      </button>
      {open && (
        <div className="absolute top-full left-0 z-30 mt-1 w-64 max-w-[80vw] overflow-hidden rounded-lg border border-line bg-surface py-1 text-fg shadow-xl">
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
  const info = useOverview(hostId).data;
  // How many of each the host has, where the overview knows it.
  const counts: Record<string, number | undefined> = {
    containers: info?.info?.containers,
    images: info?.info?.images,
    networks: info?.networks,
    volumes: info?.volumes,
  };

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
                  {counts[i.to] !== undefined && (
                    <span aria-hidden="true" className="text-xs font-medium opacity-80">
                      {counts[i.to]}
                    </span>
                  )}
                  {i.to === "updates" && updateCount > 0 && (
                    <span className="rounded-full bg-box-warn px-2 text-xs leading-5 font-bold text-box-warn-fg">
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

/**
 * The host whose areas the navigation shows: the one in the address, else
 * the last host visited, else the first one you may use, so the host's
 * areas are always one click away.
 */
export function useNavHost(hostId: string | null): string | null {
  const hosts = useHosts();
  useEffect(() => {
    if (hostId) writeLastHost(hostId);
  }, [hostId]);
  const last = readLastHost();
  return hostId ?? (last && hosts.data?.some((h) => h.id === last) ? last : (hosts.data?.[0]?.id ?? null));
}

/** The sidebar: the host's areas, then the pages that are not about one host. */
export function Sidebar({ hostId }: { hostId: string | null }) {
  const { state } = useAuth();
  if (state.status !== "authenticated") return null;
  const { user } = state;

  return (
    <div className="h-full overflow-y-auto border-r border-line bg-chrome px-3 pb-4">
      {hostId && <HostNav hostId={hostId} />}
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
  );
}
