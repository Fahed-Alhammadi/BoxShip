import { useCallback, useEffect, useRef, useState, type ComponentType, type ReactNode } from "react";
import { Link, NavLink, useLocation } from "react-router";
import {
  Activity,
  Box,
  Cable,
  ChartNoAxesColumn,
  Check,
  ChevronDown,
  ChevronsUpDown,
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
import { useHosts } from "../api/hosts";
import { useLive } from "../api/live";
import { useMetricsSummary } from "../api/metrics";
import type { Host, HostStatus } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { Logo, Wordmark } from "./Logo";
import { APP_NAME } from "../config";
import { hostStatusLabel, lastSeenText } from "./HostStatusBadge";
import { useDismiss } from "./useDismiss";
import { useWide } from "./useWide";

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
}

/**
 * The sidebar's groups that belong to the host in view, in the order they
 * show. Paths are the old ones: only the labels and the grouping changed.
 */
export const hostGroups: { label: string; items: Section[] }[] = [
  {
    label: "Host",
    items: [
      { to: "", label: "Overview", icon: House, end: true },
      { to: "containers", label: "Containers", icon: Box },
      { to: "stacks", label: "Stacks", icon: Layers },
      { to: "updates", label: "Updates", icon: RefreshCw },
      { to: "events", label: "Activity", icon: Activity },
    ],
  },
  {
    label: "Infrastructure",
    items: [
      { to: "images", label: "Images", icon: Package },
      { to: "ports", label: "Ports", icon: Cable },
      { to: "networks", label: "Networks", icon: Network },
      { to: "volumes", label: "Volumes", icon: HardDrive },
      { to: "metrics", label: "Resources", icon: ChartNoAxesColumn },
      { to: "gpus", label: "GPUs", icon: Cpu, gpuOnly: true },
    ],
  },
  {
    label: "Deployment",
    items: [
      { to: "templates", label: "Templates", icon: LayoutTemplate },
      { to: "/settings/registries", label: "Registries", icon: Library, global: true },
    ],
  },
];

/** The pages about BoxShip itself rather than one host. */
export const adminGroup: { label: string; items: Section[] } = {
  label: "Administration",
  items: [
    { to: "/", label: "Hosts", icon: Server, end: true, global: true },
    { to: "/settings/updates", label: "Maintenance", icon: Wrench, adminOnly: true, global: true },
    { to: "/settings/users", label: "Users & teams", icon: Users, adminOnly: true, global: true },
    { to: "/settings", label: "Settings", icon: SlidersHorizontal, end: true, global: true },
  ],
};

/** Host settings sit in the host switcher's menu (admins only). */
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

/** Rows are 44 px in the phone drawer, 32 px beside the page and 28 px in a low window. A cyan bar at the edge marks the current page. */
function itemClass(rail: boolean, active: boolean): string {
  return `relative flex h-11 items-center gap-3 rounded-md text-sm transition-colors lg:h-8 lg:gap-2.5 low:h-7 ${
    rail ? "justify-center" : "px-3"
  } ${
    active
      ? "bg-shell-2 font-medium text-shell-fg before:absolute before:inset-y-1.5 before:-left-2 before:w-[3px] before:rounded-r-full before:bg-shell-accent"
      : "text-shell-muted hover:bg-shell-2 hover:text-shell-fg"
  }`;
}

/** One page in the sidebar. In the icon rail the label is the tooltip. */
function NavItem({
  to,
  end,
  active,
  icon: I,
  label,
  rail,
  count = 0,
}: {
  to: string;
  end?: boolean;
  /** Overrides the match by address. */
  active?: boolean;
  icon: Icon;
  label: string;
  rail: boolean;
  /** Things waiting there; 0 shows nothing. In the rail it is a dot. */
  count?: number;
}) {
  return (
    <li>
      <NavLink
        to={to}
        end={end}
        aria-current={active === false ? "false" : "page"}
        title={rail ? (count > 0 ? `${label}: ${count}` : label) : undefined}
        className={({ isActive }) => itemClass(rail, active ?? isActive)}
      >
        <I aria-hidden="true" className="size-[18px] shrink-0 lg:size-4" strokeWidth={1.75} />
        <span className={rail ? "sr-only" : "min-w-0 flex-1 truncate"}>{label}</span>
        {count > 0 && (
          <>
            {rail && <span aria-hidden="true" className="absolute top-1 right-1.5 size-2 rounded-full bg-shell-accent" />}
            <span className={rail ? "sr-only" : "figures rounded-full bg-shell-accent/15 px-2 text-xs leading-5 font-medium text-shell-accent"}>
              <span className="sr-only">: </span>
              {count}
            </span>
          </>
        )}
      </NavLink>
    </li>
  );
}

function GroupLabel({ rail, children }: { rail: boolean; children: ReactNode }) {
  if (rail) return <div aria-hidden="true" className="mx-2 my-2 border-t border-shell-line low:my-1" />;
  return <p className="mt-3 px-3 pb-1 text-xs text-shell-idle low:mt-1.5 low:pb-0">{children}</p>;
}

const dotColor: Record<HostStatus, string> = {
  online: "bg-ok",
  offline: "bg-box-idle",
  pending: "bg-warn",
  unreachable: "bg-bad",
  refused: "bg-bad",
};

const shellDotColor: Record<HostStatus, string> = {
  online: "bg-shell-ok",
  offline: "bg-shell-idle",
  pending: "bg-shell-warn",
  unreachable: "bg-shell-bad",
  refused: "bg-shell-bad",
};

/** A host's status as a small coloured dot, named for screen readers. */
export function StatusDot({ status, className = "" }: { status: HostStatus; className?: string }) {
  const { state } = useLive();
  const name = hostStatusLabel(status);
  return (
    <span
      role="img"
      aria-label={state === "offline" ? "Status not known" : name}
      title={state === "offline" ? `Status not known, was: ${name}` : name}
      className={`inline-block size-2 shrink-0 rounded-full ${state === "offline" ? "bg-box-idle" : (dotColor[status] ?? "bg-box-idle")} ${className}`}
    />
  );
}

/** What the switcher says under the host's name. While BoxShip cannot be reached nobody knows: grey, not green. */
function hostLine(host: Host | undefined, unknown: boolean): { dot: string; text: string; seen: string } {
  if (!host) return { dot: "bg-shell-idle", text: "", seen: "" };
  if (unknown) return { dot: "bg-shell-idle", text: "Status not known", seen: "" };
  return { dot: shellDotColor[host.status] ?? "bg-shell-idle", text: hostStatusLabel(host.status), seen: lastSeenText(host) };
}

/**
 * The current host at the top of the menu, with its status, and a list to
 * switch to another one on the same page, its Host settings (admins) and all hosts.
 */
export function HostSwitcher({ hostId, rail = false }: { hostId: string | null; rail?: boolean }) {
  const hosts = useHosts();
  const { pathname } = useLocation();
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const current = hosts.data?.find((h) => h.id === hostId);
  const status = hostLine(current, useLive().state === "offline");

  const trigger = useRef<HTMLButtonElement>(null);
  useDismiss(open, box, trigger, useCallback(() => setOpen(false), []));

  // Switching hosts keeps you in the same area (containers stay containers).
  const area = pathname.match(/^\/hosts\/[^/]+\/([^/]+)/)?.[1] ?? "";
  const menuItem = "flex focus-visible:-outline-offset-2 min-h-11 items-center gap-2.5 px-3 text-sm hover:bg-surface-2 lg:min-h-9";
  const name = current?.name ?? "Choose a host";

  return (
    <div ref={box} className="relative">
      <button
        ref={trigger}
        type="button"
        aria-haspopup="true"
        aria-expanded={open}
        title={rail ? [name, status.text, status.seen].filter(Boolean).join(", ") : undefined}
        onClick={() => setOpen((o) => !o)}
        className={`relative flex w-full cursor-pointer items-center rounded-md border border-shell-control/60 bg-shell-2 text-left text-shell-fg transition-colors hover:border-shell-control ${
          rail ? "h-9 justify-center" : "min-h-12 gap-2.5 px-3 py-1.5"
        }`}
      >
        {rail && <Server aria-hidden="true" className="size-4 shrink-0" strokeWidth={1.75} />}
        <span
          aria-hidden="true"
          className={`size-2 shrink-0 rounded-full ${status.dot} ${rail ? "absolute top-1 right-1" : "mt-0.5 self-start translate-y-1.5"}`}
        />
        <span className={rail ? "sr-only" : "min-w-0 flex-1"}>
          <span className="block truncate text-sm font-semibold">{name}</span>
          {status.text && (
            <span className="block truncate text-xs text-shell-muted">
              <span>{status.text}</span>
              {status.seen && <span>. {status.seen}</span>}
            </span>
          )}
        </span>
        <span className="sr-only">, switch host</span>
        {!rail && <ChevronsUpDown aria-hidden="true" className="size-4 shrink-0 text-shell-muted" />}
      </button>
      {open && (
        <div
          className={`absolute z-30 w-64 max-w-[80vw] overflow-hidden rounded-lg border border-line-strong bg-surface py-1 text-fg shadow-pop [--focus:var(--accent)] ${
            rail ? "top-0 left-full ml-3" : "top-full left-0 mt-1"
          }`}
        >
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
export function HostNav({
  hostId,
  rail = false,
  mark,
}: {
  hostId: string;
  rail?: boolean;
  /** Overrides whether an entry is marked as the current page. */
  mark?: (i: Section) => boolean | undefined;
}) {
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
            <ul className="space-y-px">
              {items.map((i) => (
                <NavItem
                  key={i.label}
                  to={i.global ? i.to : i.to ? `${base}/${i.to}` : base}
                  end={i.end}
                  active={mark?.(i)}
                  icon={i.icon}
                  label={i.label}
                  rail={rail}
                  count={i.to === "updates" ? updateCount : 0}
                />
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
  // An address may name a host that is gone: its areas lead nowhere.
  const known = hostId !== null && (!hosts.data || hosts.data.some((h) => h.id === hostId));
  useEffect(() => {
    if (known && hostId) writeLastHost(hostId);
  }, [known, hostId]);
  if (known) return hostId;
  const last = readLastHost();
  return (last && hosts.data?.some((h) => h.id === last) ? last : (hosts.data?.[0]?.id ?? null));
}

/** The part of the menu that scrolls. While there is more below, its lower edge fades. */
function ScrollArea({ children }: { children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState(false);
  const measure = useCallback(() => {
    const el = box.current;
    if (el) setMore(el.scrollHeight - el.clientHeight - el.scrollTop > 4);
  }, []);
  useEffect(() => {
    if (!box.current || typeof ResizeObserver === "undefined") return;
    // The box changes with the window, its content with the host (GPUs) and the user's role.
    const watch = new ResizeObserver(measure);
    watch.observe(box.current);
    for (const part of box.current.children) watch.observe(part);
    return () => watch.disconnect();
  }, [measure, children]);
  return (
    <div className="relative -mx-2 flex min-h-0 flex-1 flex-col lg:-mx-3">
      <div
        ref={box}
        onScroll={measure}
        className="min-h-0 flex-1 overflow-y-auto px-2 pb-4 [scrollbar-color:var(--shell-line)_transparent] [scrollbar-width:thin] low:pb-1 lg:px-3"
      >
        {children}
      </div>
      {more && (
        <div
          aria-hidden="true"
          data-testid="menu-more"
          className="pointer-events-none absolute inset-x-0 bottom-0 flex h-12 items-end justify-center bg-linear-to-t from-shell via-shell/80 to-transparent text-shell-fg"
        >
          <ChevronDown className="size-4" strokeWidth={2} />
        </div>
      )}
    </div>
  );
}

/**
 * The menu: brand, the host in view, its areas, the pages that are not about
 * one host, and at the bottom, always in view, Settings and the version.
 * `collapsed` draws it as an icon rail; `onToggle` adds the button that
 * switches between the two.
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
  const { pathname } = useLocation();
  const version = useUpdatesSummary().data?.boxShip.current ?? "";
  const wide = useWide();
  if (state.status !== "authenticated") return null;
  const { user } = state;
  const rail = collapsed;
  const Toggle = rail ? ChevronsRight : ChevronsLeft;

  const isAdmin = user.isAdmin;
  // Without a host the deployment pages that are not about one host still show.
  const loose = hostId ? [] : hostGroups.flatMap((g) => g.items.filter((i) => i.global));
  const admin = adminGroup.items.filter((i) => isAdmin || !i.adminOnly);
  const settings = admin.filter((i) => i.to === "/settings");
  // Pages under Settings without an entry of their own (Account, Server, Email, About) belong to it.
  const elsewhere = [...hostGroups.flatMap((g) => g.items), ...adminGroup.items].filter((i) => i.global && i.to.startsWith("/settings/"));
  // Beside the settings menu (from 1280 px on) that one marks the page, and this one only says "Settings".
  const settingsMenu = wide && /^\/settings\/./.test(pathname);
  const inSettings =
    settingsMenu ||
    (/^\/settings(\/|$)/.test(pathname) && !pathname.startsWith("/settings/teams") && !elsewhere.some((i) => pathname.startsWith(i.to)));
  const mark = (i: Section) => (settingsMenu && i.to.startsWith("/settings/") ? false : undefined);

  return (
    <div className={`flex h-full flex-col bg-shell text-shell-fg [--focus:var(--shell-accent)] ${rail ? "px-2" : "px-2 lg:px-3"}`}>
      <Link
        to="/"
        aria-label={`${APP_NAME}, all hosts`}
        title={rail ? APP_NAME : undefined}
        className={`flex h-12 shrink-0 items-center rounded-md focus-visible:-outline-offset-2 ${rail ? "justify-center" : "px-1"}`}
      >
        {rail ? <Logo size={30} /> : <Wordmark height={30} on="shell" />}
      </Link>
      <div className="mt-2 shrink-0 pb-2 low:mt-1 low:pb-1">
        <HostSwitcher hostId={hostId} rail={rail} />
      </div>
      <ScrollArea>
        {hostId && <HostNav hostId={hostId} rail={rail} mark={mark} />}
        <nav aria-label="Main">
          {loose.length > 0 && (
            <>
              <GroupLabel rail={rail}>Deployment</GroupLabel>
              <ul className="space-y-px">
                {loose.map((i) => (
                  <NavItem key={i.label} to={i.to} end={i.end} active={mark(i)} icon={i.icon} label={i.label} rail={rail} />
                ))}
              </ul>
            </>
          )}
          <GroupLabel rail={rail}>{adminGroup.label}</GroupLabel>
          <ul className="space-y-px">
            {admin
              .filter((i) => i.to !== "/settings")
              .map((i) => (
                <NavItem key={i.label} to={i.to} end={i.end} active={mark(i)} icon={i.icon} label={i.label} rail={rail} />
              ))}
          </ul>
        </nav>
      </ScrollArea>
      <div className="shrink-0 border-t border-shell-line py-2 low:py-1">
        <nav aria-label="Settings">
          <ul>
            {settings.map((i) => (
              <NavItem key={i.label} to={i.to} active={inSettings} icon={i.icon} label={i.label} rail={rail} />
            ))}
          </ul>
        </nav>
        <div className={`mt-1 flex items-center ${rail ? "justify-center" : "min-h-8 justify-between pl-3"}`}>
          {!rail && <p className="figures truncate text-xs text-shell-idle">{version && `${APP_NAME} ${version}`}</p>}
          {onToggle && (
            <button
              type="button"
              onClick={onToggle}
              aria-label={rail ? "Expand sidebar" : "Collapse sidebar"}
              title={rail ? "Expand sidebar" : "Collapse sidebar"}
              className="inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-md text-shell-muted hover:bg-shell-2 hover:text-shell-fg"
            >
              <Toggle aria-hidden="true" className="size-4" strokeWidth={1.75} />
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
