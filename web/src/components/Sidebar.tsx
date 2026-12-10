import { useEffect, useRef, useState, type ComponentType, type ReactNode } from "react";
import { Link, NavLink, useLocation } from "react-router";
import {
  Cpu,
  Activity,
  Box,
  Check,
  ChevronsLeft,
  ChevronsRight,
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
import { ApiError } from "../api/client";
import { useHosts, useOverview } from "../api/hosts";
import { useMetricsSummary } from "../api/metrics";
import type { HostStatus } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { Logo } from "./Logo";
import { APP_NAME } from "../config";

type Icon = ComponentType<LucideProps>;

interface Section {
  to: string;
  label: string;
  icon: Icon;
  end?: boolean;
  adminOnly?: boolean;
  /** Shown only for a host that reports a GPU. */
  gpuOnly?: boolean;
}

/** The host's areas, grouped by what you do there. */
export const hostGroups: { label: string; items: Section[] }[] = [
  {
    label: "Workspace",
    items: [
      { to: "", label: "Overview", icon: LayoutDashboard, end: true },
      { to: "metrics", label: "Metrics", icon: Activity },
      { to: "gpus", label: "GPUs", icon: Cpu, gpuOnly: true },
      { to: "events", label: "Events", icon: History },
    ],
  },
  {
    label: "Docker",
    items: [
      { to: "containers", label: "Containers", icon: Box },
      { to: "stacks", label: "Stacks", icon: Layers },
      { to: "templates", label: "Templates", icon: LayoutTemplate },
      { to: "images", label: "Images", icon: Package },
      { to: "networks", label: "Networks", icon: Network },
      { to: "volumes", label: "Volumes", icon: HardDrive },
    ],
  },
  {
    label: "Operations",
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

const COLLAPSED_KEY = "boxship-sidebar-collapsed";

/** Whether the sidebar is an icon rail; remembered on this device. */
export function useSidebarCollapsed(): [boolean, () => void] {
  const [collapsed, setCollapsed] = useState(() => {
    try {
      return localStorage.getItem(COLLAPSED_KEY) === "1";
    } catch {
      return false;
    }
  });
  const toggle = () =>
    setCollapsed((c) => {
      try {
        localStorage.setItem(COLLAPSED_KEY, c ? "0" : "1");
      } catch {
        // storage blocked: the choice lasts for this page view
      }
      return !c;
    });
  return [collapsed, toggle];
}

/** Rows are 44 px in the phone drawer and 40 px beside the page. The current page has a blue rail on its left edge. */
const itemClass =
  (rail: boolean) =>
  ({ isActive }: { isActive: boolean }) =>
    `group flex h-11 items-center gap-3 rounded-md text-sm transition-colors lg:h-10 ${rail ? "justify-center px-0" : "px-3"} ${
      isActive
        ? "bg-accent-soft font-medium text-accent shadow-[inset_3px_0_0_var(--primary)]"
        : "text-fg/80 hover:bg-surface-2 hover:text-fg"
    }`;

/** One page in the sidebar. In the icon rail the label is the tooltip. */
function NavItem({
  to,
  end,
  icon: I,
  label,
  rail,
  children,
}: {
  to: string;
  end?: boolean;
  icon: Icon;
  label: string;
  rail: boolean;
  children?: ReactNode;
}) {
  return (
    <li>
      <NavLink to={to} end={end} title={rail ? label : undefined} className={itemClass(rail)}>
        <I aria-hidden="true" className="size-[18px] shrink-0" strokeWidth={1.75} />
        <span className={rail ? "sr-only" : "min-w-0 flex-1 truncate"}>{label}</span>
        {!rail && children}
      </NavLink>
    </li>
  );
}

function GroupLabel({ rail, children }: { rail: boolean; children: ReactNode }) {
  if (rail) return <div aria-hidden="true" className="mx-2 my-3 border-t border-line" />;
  return <p className="mt-6 px-3 pb-2 text-xs font-semibold text-muted">{children}</p>;
}

const dotColor: Record<HostStatus, string> = {
  online: "bg-ok",
  offline: "bg-box-idle",
  pending: "bg-warn",
  unreachable: "bg-bad",
  refused: "bg-bad",
};

/** A host's status as a small coloured dot, named for screen readers. */
export function StatusDot({ status, className = "" }: { status: HostStatus; className?: string }) {
  const name = status.charAt(0).toUpperCase() + status.slice(1);
  return (
    <span
      role="img"
      aria-label={name}
      title={name}
      className={`inline-block size-2 shrink-0 rounded-full ${dotColor[status] ?? "bg-box-idle"} ${className}`}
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
    <div ref={box} className="relative min-w-0 sm:w-52">
      <button
        type="button"
        aria-haspopup="true"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex h-11 w-full cursor-pointer items-center gap-2.5 rounded-md border border-transparent px-3 text-left hover:border-line hover:bg-surface-2 lg:h-10"
      >
        {current ? (
          <StatusDot status={current.status} />
        ) : (
          <Server aria-hidden="true" className="size-4 shrink-0 text-muted" strokeWidth={1.75} />
        )}
        <span className="min-w-0 flex-1 truncate text-sm font-medium">{current?.name ?? "Choose a host"}</span>
        <ChevronsUpDown aria-hidden="true" className="size-4 shrink-0 text-muted" />
        <span className="sr-only">Switch host</span>
      </button>
      {open && (
        <div className="absolute top-full right-0 z-30 mt-1 w-64 max-w-[80vw] overflow-hidden rounded-lg border border-line bg-surface-2 py-1 text-fg shadow-pop">
          <ul className="max-h-72 overflow-y-auto">
            {(hosts.data ?? []).map((h) => (
              <li key={h.id}>
                <Link
                  to={`/hosts/${encodeURIComponent(h.id)}${area && area !== "settings" ? `/${area}` : ""}`}
                  onClick={() => setOpen(false)}
                  className="flex min-h-11 items-center gap-2.5 px-3 text-sm hover:bg-accent-soft lg:min-h-9"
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
              className="flex min-h-11 items-center px-3 text-sm text-muted hover:bg-accent-soft hover:text-fg lg:min-h-9"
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
export function HostNav({ hostId, rail = false }: { hostId: string; rail?: boolean }) {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const updates = useUpdatesSummary();
  const updateCount = updates.data?.hosts.find((h) => h.hostId === hostId)?.available ?? 0;
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const info = useOverview(hostId).data;
  const hasGpu = (useMetricsSummary().data?.hosts?.find((h) => h.hostId === hostId)?.gpus ?? 0) > 0;
  // How many of each the host has, where the overview knows it.
  const counts: Record<string, number | undefined> = {
    containers: info?.info?.containers,
    images: info?.info?.images,
    networks: info?.networks,
    volumes: info?.volumes,
  };

  return (
    <nav aria-label="Host sections">
      {hostGroups.map((g, n) => {
        const items = g.items.filter((i) => (isAdmin || !i.adminOnly) && (hasGpu || !i.gpuOnly));
        if (items.length === 0) return null;
        return (
          <div key={g.label}>
            {(n > 0 || !rail) && <GroupLabel rail={rail}>{g.label}</GroupLabel>}
            <ul className="space-y-0.5">
              {items.map((i) => (
                <NavItem key={i.label} to={i.to ? `${base}/${i.to}` : base} end={i.end} icon={i.icon} label={i.label} rail={rail}>
                  {counts[i.to] !== undefined && (
                    <span aria-hidden="true" className="figures text-xs opacity-80">
                      {counts[i.to]}
                    </span>
                  )}
                  {i.to === "updates" && updateCount > 0 && (
                    <span className="figures rounded-full bg-warn-bg px-2 text-xs leading-5 font-semibold text-warn">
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

/** Who answers at the other end: the BoxShip server, and its version. */
function ServerStatus({ rail }: { rail: boolean }) {
  const hosts = useHosts();
  const version = useUpdatesSummary().data?.boxShip.current ?? "";
  // An answer that refuses the request (a password change is pending, say) still came from the server.
  const down = hosts.isError && !(hosts.error instanceof ApiError);
  const text = down ? "Server not reachable" : "Connected";
  if (rail) {
    return (
      <span
        role="img"
        aria-label={text}
        title={version ? `${text}, BoxShip ${version}` : text}
        className={`mx-auto block size-2 rounded-full ${down ? "bg-bad" : "bg-ok"}`}
      />
    );
  }
  return (
    <div className="min-w-0 flex-1 px-1">
      <p className="flex items-center gap-2 text-xs font-medium">
        <span aria-hidden="true" className={`size-2 shrink-0 rounded-full ${down ? "bg-bad" : "bg-ok"}`} />
        <span className="truncate">{text}</span>
      </p>
      {version && <p className="figures truncate pl-4 text-xs text-muted">BoxShip {version}</p>}
    </div>
  );
}

/**
 * The sidebar: brand, the host's areas, the pages that are not about one
 * host, then the server's status. `collapsed` draws it as an icon rail;
 * `onToggle` adds the button that switches between the two.
 */
export function Sidebar({
  hostId,
  collapsed = false,
  onToggle,
}: {
  hostId: string | null;
  collapsed?: boolean;
  onToggle?: () => void;
}) {
  const { state } = useAuth();
  if (state.status !== "authenticated") return null;
  const { user } = state;
  const rail = collapsed;
  const Toggle = rail ? ChevronsRight : ChevronsLeft;

  return (
    <div className="flex h-full flex-col border-r border-line bg-chrome">
      <Link to="/" title={rail ? APP_NAME : undefined} className={`flex h-16 shrink-0 items-center gap-3 ${rail ? "justify-center" : "px-5"}`}>
        <Logo size={rail ? 32 : 36} />
        <span className={rail ? "sr-only" : "truncate text-xl font-bold tracking-tight"}>{APP_NAME}</span>
      </Link>
      <div className={`min-h-0 flex-1 overflow-y-auto pb-4 ${rail ? "px-2.5 pt-1" : "px-4"}`}>
        {hostId && <HostNav hostId={hostId} rail={rail} />}
        <nav aria-label="Main">
          <GroupLabel rail={rail}>Administration</GroupLabel>
          <ul className="space-y-0.5">
            <NavItem to="/" end icon={Server} label="Hosts" rail={rail} />
            <NavItem to="/settings/registries" icon={Library} label="Registries" rail={rail} />
            {user.isAdmin && <NavItem to="/settings/users" icon={Users} label="Users and teams" rail={rail} />}
            <NavItem to="/settings" end icon={Settings} label="Settings" rail={rail} />
          </ul>
        </nav>
      </div>
      <div className={`mx-3 flex shrink-0 items-center gap-1 border-t border-line ${rail ? "flex-col gap-3 py-3" : "px-1 py-3"}`}>
        <ServerStatus rail={rail} />
        {onToggle && (
          <button
            type="button"
            onClick={onToggle}
            aria-label={rail ? "Expand sidebar" : "Collapse sidebar"}
            title={rail ? "Expand sidebar" : "Collapse sidebar"}
            className="inline-flex size-9 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted hover:bg-surface-2 hover:text-fg"
          >
            <Toggle aria-hidden="true" className="size-[18px]" strokeWidth={1.75} />
          </button>
        )}
      </div>
    </div>
  );
}
