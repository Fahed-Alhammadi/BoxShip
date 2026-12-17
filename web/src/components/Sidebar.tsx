import { useEffect, useRef, useState, type ComponentType, type ReactNode } from "react";
import { Link, NavLink, useLocation } from "react-router";
import {
  Activity,
  Box,
  Cable,
  ChartNoAxesColumn,
  Check,
  ChevronDown,
  ChevronsLeft,
  ChevronsRight,
  Cpu,
  HardDrive,
  House,
  Layers,
  LayoutTemplate,
  Library,
  Network,
  Package,
  RefreshCw,
  Server,
  Settings2,
  SlidersHorizontal,
  Users,
  Wrench,
  type LucideProps,
} from "lucide-react";
import { ApiError } from "../api/client";
import { useHosts } from "../api/hosts";
import { useMetricsSummary } from "../api/metrics";
import type { HostStatus } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { Logo, Wordmark } from "./Logo";
import { APP_NAME } from "../config";
import { resourceText, type Resource } from "./ResourceIcon";

type Icon = ComponentType<LucideProps>;

export interface Section {
  /** Under the host ("containers"), or a whole path when `global` is set. */
  to: string;
  label: string;
  icon: Icon;
  end?: boolean;
  adminOnly?: boolean;
  /** Shown only for a host that reports a GPU. */
  gpuOnly?: boolean;
  /** A page that is not about one host (`to` is the whole path). */
  global?: boolean;
  /** The resource family whose colour the symbol takes. */
  tint?: Resource;
}

/**
 * The sidebar's groups that belong to the host in view, in the order they
 * show. Paths are the old ones: only the labels and the grouping changed.
 */
export const hostGroups: { label: string; items: Section[] }[] = [
  {
    label: "Host",
    items: [
      { to: "", label: "Overview", icon: House, end: true, tint: "container" },
      { to: "containers", label: "Containers", icon: Box, tint: "container" },
      { to: "stacks", label: "Stacks", icon: Layers, tint: "stack" },
      { to: "updates", label: "Updates", icon: RefreshCw, tint: "update" },
      { to: "events", label: "Activity", icon: Activity, tint: "activity" },
    ],
  },
  {
    label: "Infrastructure",
    items: [
      { to: "images", label: "Images", icon: Package, tint: "image" },
      { to: "ports", label: "Ports", icon: Cable, tint: "port" },
      { to: "networks", label: "Networks", icon: Network, tint: "network" },
      { to: "volumes", label: "Volumes", icon: HardDrive, tint: "volume" },
      { to: "metrics", label: "Resources", icon: ChartNoAxesColumn, tint: "metrics" },
      { to: "gpus", label: "GPUs", icon: Cpu, gpuOnly: true, tint: "gpu" },
    ],
  },
  {
    label: "Deployment",
    items: [
      { to: "templates", label: "Templates", icon: LayoutTemplate, tint: "template" },
      { to: "/settings/registries", label: "Registries", icon: Library, global: true, tint: "image" },
    ],
  },
];

/** The pages about BoxShip itself rather than one host. */
export const adminGroup: { label: string; items: Section[] } = {
  label: "Administration",
  items: [
    { to: "/", label: "Hosts", icon: Server, end: true, global: true, tint: "host" },
    { to: "/settings/updates", label: "Maintenance", icon: Wrench, adminOnly: true, global: true, tint: "update" },
    { to: "/settings/users", label: "Users & teams", icon: Users, adminOnly: true, global: true, tint: "user" },
    { to: "/settings", label: "Settings", icon: SlidersHorizontal, end: true, global: true, tint: "settings" },
  ],
};

/** Host settings sit in the host menu of the top bar (admins only). */
export const hostSettingsSection: Section = { to: "settings", label: "Host settings", icon: Settings2, adminOnly: true };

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

/** Rows are 44 px in the phone drawer and 36 px beside the page. The current page sits on a soft accent tile. */
const itemClass =
  (rail: boolean) =>
  ({ isActive }: { isActive: boolean }) =>
    `group flex h-11 items-center gap-3 rounded-md text-sm transition-colors lg:h-9 ${rail ? "justify-center px-0" : "px-3"} ${
      isActive ? "bg-accent-soft font-semibold text-accent" : "text-fg/80 hover:bg-surface-2 hover:text-fg"
    }`;

/** One page in the sidebar. In the icon rail the label is the tooltip. */
function NavItem({
  to,
  end,
  icon: I,
  label,
  rail,
  tint,
  children,
}: {
  to: string;
  end?: boolean;
  icon: Icon;
  label: string;
  rail: boolean;
  tint?: Resource;
  children?: ReactNode;
}) {
  return (
    <li>
      <NavLink to={to} end={end} title={rail ? label : undefined} className={itemClass(rail)}>
        <I aria-hidden="true" className={`size-[18px] shrink-0 ${tint ? resourceText[tint] : ""}`} strokeWidth={1.75} />
        <span className={rail ? "sr-only" : "min-w-0 flex-1 truncate"}>{label}</span>
        {!rail && children}
      </NavLink>
    </li>
  );
}

function GroupLabel({ rail, children }: { rail: boolean; children: ReactNode }) {
  if (rail) return <div aria-hidden="true" className="mx-2 my-3 border-t border-line" />;
  return <p className="mt-5 px-3 pb-1.5 text-xs font-semibold tracking-wider text-muted uppercase">{children}</p>;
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

/**
 * The current host with a menu to switch to another one on the same page,
 * its Host settings (admins) and the list of all hosts. Lives in the top bar.
 */
export function HostSwitcher({ hostId }: { hostId: string | null }) {
  const hosts = useHosts();
  const { pathname } = useLocation();
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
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
  const menuItem = "flex min-h-11 items-center gap-2.5 px-3 text-sm hover:bg-accent-soft lg:min-h-9";

  return (
    <div ref={box} className="relative min-w-0">
      <button
        type="button"
        aria-haspopup="true"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex h-11 max-w-full min-w-0 cursor-pointer items-center gap-2.5 rounded-md border border-transparent px-2.5 text-left hover:border-line hover:bg-surface-2 lg:h-10"
      >
        <Server aria-hidden="true" className="size-[18px] shrink-0 text-muted" strokeWidth={1.75} />
        <span className="min-w-0 truncate text-sm font-semibold sm:max-w-56">{current?.name ?? "Choose a host"}</span>
        <ChevronDown aria-hidden="true" className="ml-1 size-4 shrink-0 text-muted" />
        <span className="sr-only">, switch host</span>
      </button>
      {open && (
        <div className="absolute top-full left-0 z-30 mt-1 w-64 max-w-[80vw] overflow-hidden rounded-lg border border-line bg-surface-2 py-1 text-fg shadow-pop">
          <ul className="max-h-72 overflow-y-auto">
            {(hosts.data ?? []).map((h) => (
              <li key={h.id}>
                <Link
                  to={`/hosts/${encodeURIComponent(h.id)}${area && area !== "settings" ? `/${area}` : ""}`}
                  onClick={() => setOpen(false)}
                  className={menuItem}
                >
                  <StatusDot status={h.status} />
                  <span className="min-w-0 flex-1 truncate">{h.name}</span>
                  {h.id === hostId && <Check aria-hidden="true" className="size-4 text-accent" />}
                </Link>
              </li>
            ))}
          </ul>
          <div className="mt-1 border-t border-line pt-1">
            {isAdmin && current && (
              <Link
                to={`/hosts/${encodeURIComponent(current.id)}/settings`}
                onClick={() => setOpen(false)}
                className={`${menuItem} text-muted hover:text-fg`}
              >
                <Settings2 aria-hidden="true" className="size-4" strokeWidth={1.75} />
                Host settings
              </Link>
            )}
            <Link to="/" onClick={() => setOpen(false)} className={`${menuItem} text-muted hover:text-fg`}>
              <Server aria-hidden="true" className="size-4" strokeWidth={1.75} />
              All hosts
            </Link>
          </div>
        </div>
      )}
    </div>
  );
}

/** Whether a section shows for this user and host. */
function visible(i: Section, isAdmin: boolean, hasGpu: boolean): boolean {
  return (isAdmin || !i.adminOnly) && (hasGpu || !i.gpuOnly);
}

/**
 * The host's areas, plus the deployment pages next to them. hostId may be
 * the last host visited when you are elsewhere.
 */
export function HostNav({ hostId, rail = false }: { hostId: string; rail?: boolean }) {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const updates = useUpdatesSummary();
  const updateCount = updates.data?.hosts.find((h) => h.hostId === hostId)?.available ?? 0;
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const hasGpu = (useMetricsSummary().data?.hosts?.find((h) => h.hostId === hostId)?.gpus ?? 0) > 0;

  return (
    <nav aria-label="Host sections">
      {hostGroups.map((g, n) => {
        const items = g.items.filter((i) => visible(i, isAdmin, hasGpu));
        if (items.length === 0) return null;
        return (
          <div key={g.label}>
            {(n > 0 || !rail) && <GroupLabel rail={rail}>{g.label}</GroupLabel>}
            <ul className="space-y-0.5">
              {items.map((i) => (
                <NavItem
                  key={i.label}
                  to={i.global ? i.to : i.to ? `${base}/${i.to}` : base}
                  end={i.end}
                  icon={i.icon}
                  label={i.label}
                  rail={rail}
                  tint={i.tint}
                >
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

  const isAdmin = user.isAdmin;
  // Without a host the deployment pages that are not about one host still show.
  const loose = hostId ? [] : hostGroups.flatMap((g) => g.items.filter((i) => i.global));

  return (
    <div className="flex h-full flex-col border-r border-line bg-chrome">
      <Link
        to="/"
        aria-label={`${APP_NAME}, all hosts`}
        title={rail ? APP_NAME : undefined}
        className={`flex h-16 shrink-0 items-center ${rail ? "justify-center" : "px-5"}`}
      >
        {rail ? <Logo size={32} /> : <Wordmark height={36} />}
      </Link>
      <div className={`min-h-0 flex-1 overflow-y-auto pb-4 ${rail ? "px-2.5 pt-1" : "px-3"}`}>
        {hostId && <HostNav hostId={hostId} rail={rail} />}
        <nav aria-label="Main">
          {loose.length > 0 && (
            <>
              <GroupLabel rail={rail}>Deployment</GroupLabel>
              <ul className="space-y-0.5">
                {loose.map((i) => (
                  <NavItem key={i.label} to={i.to} end={i.end} icon={i.icon} label={i.label} rail={rail} tint={i.tint} />
                ))}
              </ul>
            </>
          )}
          <GroupLabel rail={rail}>{adminGroup.label}</GroupLabel>
          <ul className="space-y-0.5">
            {adminGroup.items
              .filter((i) => isAdmin || !i.adminOnly)
              .map((i) => (
                <NavItem key={i.label} to={i.to} end={i.end} icon={i.icon} label={i.label} rail={rail} tint={i.tint} />
              ))}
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
