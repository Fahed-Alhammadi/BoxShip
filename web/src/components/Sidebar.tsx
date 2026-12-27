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
  LayoutGrid,
  LayoutTemplate,
  Library,
  LogOut,
  Moon,
  Network,
  Package,
  RefreshCw,
  Server,
  Settings2,
  SlidersHorizontal,
  Sun,
  Users,
  Wrench,
  type LucideProps,
} from "lucide-react";
import { useContainerList } from "../api/containers";
import { useHosts } from "../api/hosts";
import { useLive } from "../api/live";
import { useMetricsSummary } from "../api/metrics";
import { displayName, type Host, type HostStatus, type User } from "../api/types";
import { useUpdatesSummary } from "../api/updates";
import { useAuth } from "../auth/context";
import { useTheme } from "../theme";
import { Avatar } from "./Avatar";
import { Logo, Wordmark } from "./Logo";
import { Squircle } from "./Squircle";
import { APP_NAME } from "../config";
import { hostStatusLabel, lastSeenText } from "./HostStatusBadge";
import { AccentPill } from "./updates/shared";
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

/** The pages of the host in view, in the order they show in its box. */
export const hostSections: Section[] = [
  { to: "", label: "Dashboard", icon: LayoutGrid, end: true },
  { to: "templates", label: "Templates", icon: LayoutTemplate },
  { to: "stacks", label: "Stacks", icon: Layers },
  { to: "containers", label: "Containers", icon: Box },
  { to: "updates", label: "Updates", icon: RefreshCw },
  { to: "images", label: "Images", icon: Package },
  { to: "networks", label: "Networks", icon: Network },
  { to: "volumes", label: "Volumes", icon: HardDrive },
  { to: "ports", label: "Ports", icon: Cable },
  { to: "events", label: "Activity", icon: Activity },
  { to: "metrics", label: "Resources", icon: ChartNoAxesColumn },
  { to: "gpus", label: "GPUs", icon: Cpu, gpuOnly: true },
];

/** All hosts: the way out of the host in view, above its box. */
export const hostsSection: Section = { to: "/", label: "Hosts", icon: House, end: true, global: true };

/** The pages about BoxShip itself rather than one host. */
export const adminGroup: { label: string; items: Section[] } = {
  label: "Administration",
  items: [
    { to: "/settings/users", label: "Users & teams", icon: Users, adminOnly: true, global: true },
    { to: "/settings/registries", label: "Registries", icon: Library, global: true },
    { to: "/settings/updates", label: "Maintenance", icon: Wrench, adminOnly: true, global: true },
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

/** Rows are 44 px in the phone drawer, 32 px beside the page and 30 px in a low window. The current page is filled. */
function itemClass(rail: boolean, active: boolean): string {
  return `relative flex h-11 items-center gap-2.5 rounded-[14px] text-sm font-medium transition lg:h-8 low:h-7.5 low:rounded-[11px] ${
    rail ? "justify-center" : "px-2.5"
  } ${active ? "bg-primary primary-fill text-primary-fg" : "text-fg hover:bg-surface-2"}`;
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
  total,
}: {
  to: string;
  end?: boolean;
  /** Overrides the match by address. */
  active?: boolean;
  icon: Icon;
  label: string;
  rail: boolean;
  /** Things waiting there; 0 shows nothing. */
  count?: number;
  /** How many there are, said quietly. */
  total?: number;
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
        {({ isActive }) => {
          const on = active ?? isActive;
          return (
            <>
              <Squircle icon={I} size="xs" className={on ? "!bg-white/20 !bg-none !shadow-none" : ""} />
              <span className={rail ? "sr-only" : "min-w-0 flex-1 truncate"}>{label}</span>
              {total !== undefined && !rail && (
                <span aria-hidden="true" className={`figures text-xs ${on ? "" : "text-muted"}`}>
                  {total}
                </span>
              )}
              {count > 0 && (
                <span
                  className={`figures rounded-full text-xs font-semibold ${rail ? "absolute -top-0.5 right-0 px-1.5 leading-4" : "px-2 leading-5"} ${
                    on ? "bg-solid text-accent" : "bg-cyan text-solid"
                  }`}
                >
                  <span className="sr-only">: </span>
                  {count}
                </span>
              )}
            </>
          );
        }}
      </NavLink>
    </li>
  );
}

function GroupLabel({ rail, children }: { rail: boolean; children: ReactNode }) {
  if (rail) return <div aria-hidden="true" className="mx-2 my-2 border-t border-line low:my-1" />;
  return <p className="mt-3 px-2.5 pb-1 text-xs font-medium text-muted low:mt-1.5 low:pb-0.5">{children}</p>;
}

const dotColor: Record<HostStatus, string> = {
  online: "bg-dot-ok",
  offline: "bg-dot-idle",
  pending: "bg-dot-warn",
  unreachable: "bg-dot-bad",
  refused: "bg-dot-bad",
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
      className={`inline-block size-2 shrink-0 rounded-full ${state === "offline" ? "bg-dot-idle" : (dotColor[status] ?? "bg-dot-idle")} ${className}`}
    />
  );
}

/** What the switcher says under the host's name. While BoxShip cannot be reached nobody knows: grey, not green. */
function hostLine(host: Host | undefined, unknown: boolean): { dot: string; text: string; seen: string } {
  if (!host) return { dot: "bg-dot-idle", text: "", seen: "" };
  if (unknown) return { dot: "bg-dot-idle", text: "Status not known", seen: "" };
  return { dot: dotColor[host.status] ?? "bg-dot-idle", text: hostStatusLabel(host.status), seen: lastSeenText(host) };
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
  // The menu scrolls and cuts off what stands out of it, so the list is placed on the window. Scrolling closes it.
  const [at, setAt] = useState({ top: 0, left: 0 });
  const toggleOpen = () => {
    const r = trigger.current?.getBoundingClientRect();
    if (r) setAt(rail ? { top: r.top, left: r.right + 12 } : { top: r.bottom + 4, left: r.left });
    setOpen((o) => !o);
  };
  useEffect(() => {
    if (!open) return;
    const close = (e: Event) => {
      if (!(e.target instanceof Node && box.current?.contains(e.target))) setOpen(false);
    };
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    return () => {
      window.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
    };
  }, [open]);
  useDismiss(open, box, trigger, useCallback(() => setOpen(false), []));

  // Switching hosts keeps you in the same area (containers stay containers).
  const area = pathname.match(/^\/hosts\/[^/]+\/([^/]+)/)?.[1] ?? "";
  const menuItem = "flex focus-visible:-outline-offset-2 min-h-11 items-center gap-2.5 rounded-md px-2.5 text-sm hover:bg-surface-2 lg:min-h-9";
  const name = current?.name ?? "Choose a host";
  const updates = useUpdatesSummary().data;
  const waiting = (id: string) => updates?.hosts.find((h) => h.hostId === id)?.available ?? 0;

  return (
    <div ref={box} className="relative">
      <button
        ref={trigger}
        type="button"
        aria-haspopup="true"
        aria-expanded={open}
        title={rail ? [name, status.text, status.seen].filter(Boolean).join(", ") : undefined}
        onClick={toggleOpen}
        className={`relative flex w-full cursor-pointer items-center rounded-inner border border-line bg-surface text-left shadow-[inset_0_1px_0_var(--rim)] transition-colors hover:bg-solid ${
          rail ? "h-11 justify-center" : "min-h-12 gap-2.5 px-2.5 py-1.5 low:min-h-10 low:py-1"
        }`}
      >
        <span aria-hidden="true" className="relative flex size-7 shrink-0 items-center justify-center rounded-[9px] bg-accent-soft text-accent">
          <Server className="size-4" strokeWidth={1.75} />
          <span className={`absolute -right-0.5 -bottom-0.5 size-2.5 rounded-full ring-2 ring-solid ${status.dot}`} />
        </span>
        <span className={rail ? "sr-only" : "min-w-0 flex-1"}>
          <span className="block truncate text-sm font-semibold">{name}</span>
          {status.text && (
            <span className="block truncate text-xs text-muted">
              <span>{status.text}</span>
              {status.seen && <span>. {status.seen}</span>}
            </span>
          )}
        </span>
        <span className="sr-only">, switch host</span>
        {!rail && <ChevronsUpDown aria-hidden="true" className="size-4 shrink-0 text-muted" />}
      </button>
      {open && (
        <div
          style={at}
          className="animate-pop fixed z-30 w-64 max-w-[80vw] overflow-hidden rounded-lg float p-1.5"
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
                  <span className="min-w-0 flex-1 truncate font-medium">{h.name}</span>
                  {waiting(h.id) > 0 && <AccentPill>{waiting(h.id)}</AccentPill>}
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
 * The host's areas. hostId may be the last host visited when you are elsewhere.
 */
export function HostNav({
  hostId,
  rail = false,
}: {
  hostId: string;
  rail?: boolean;
}) {
  const { state } = useAuth();
  const online = useHosts().data?.find((h) => h.id === hostId)?.status === "online";
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const updates = useUpdatesSummary();
  const updateCount = updates.data?.hosts.find((h) => h.hostId === hostId)?.available ?? 0;
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const containers = useContainerList(hostId, { enabled: online }).data?.length;
  const hasGpu = (useMetricsSummary().data?.hosts?.find((h) => h.hostId === hostId)?.gpus ?? 0) > 0;

  return (
    <nav aria-label="Host sections">
      <ul className="space-y-0.5 low:space-y-px">
        {hostSections
          .filter((i) => visible(i, isAdmin, hasGpu))
          .map((i) => (
            <NavItem
              key={i.label}
              to={i.to ? `${base}/${i.to}` : base}
              end={i.end}
              icon={i.icon}
              label={i.label}
              rail={rail}
              count={i.to === "updates" ? updateCount : 0}
              total={i.to === "containers" ? containers : undefined}
            />
          ))}
      </ul>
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
        className="min-h-0 flex-1 overflow-y-auto px-2 pb-4 [scrollbar-width:thin] low:pb-1 lg:px-3"
      >
        {children}
      </div>
      {more && (
        <div
          aria-hidden="true"
          data-testid="menu-more"
          className="pointer-events-none absolute inset-x-0 bottom-0 flex h-12 items-end justify-center rounded-b-md bg-linear-to-t from-solid via-solid/70 to-transparent"
        >
          <ChevronDown className="size-4" strokeWidth={2} />
        </div>
      )}
    </div>
  );
}

/**
 * The menu: brand, the way to all hosts, a box with the host in view and its
 * pages, then what is not about one host. The theme, the account and the version are at the bottom.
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
  const hostCount = useHosts().data?.length;
  const wide = useWide();
  if (state.status !== "authenticated") return null;
  const rail = collapsed;

  const admin = adminGroup.items.filter((i) => visible(i, state.user.isAdmin, false));
  // Beside the settings menu (from 1280 px on) that one marks the page, and this one only says "Settings".
  const settingsMenu = wide && /^\/settings\/./.test(pathname);
  // Pages under Settings without an entry of their own (Account, Server, Email, About) belong to it.
  const inSettings =
    settingsMenu ||
    (/^\/settings(\/|$)/.test(pathname) &&
      !pathname.startsWith("/settings/teams") &&
      !adminGroup.items.some((i) => i.to.startsWith("/settings/") && pathname.startsWith(i.to)));
  const mark = (i: Section) => (i.to === "/settings" ? inSettings : settingsMenu ? false : undefined);

  return (
    <div className={`flex h-full flex-col ${rail ? "px-2" : "px-3"}`}>
      <div className={`flex shrink-0 items-center ${rail ? "h-14 justify-center" : "h-15 justify-between gap-2 pl-1 low:h-12"}`}>
        <Link
          to="/"
          aria-label={`${APP_NAME}, all hosts`}
          title={rail ? APP_NAME : undefined}
          className="flex min-w-0 items-center rounded-md"
        >
          {rail ? <Logo size={34} /> : <Wordmark height={32} />}
        </Link>
        {!rail && onToggle && <Collapse rail={false} onClick={onToggle} />}
      </div>
      <ScrollArea>
        <nav aria-label="All hosts">
          <ul>
            <NavItem to={hostsSection.to} end icon={hostsSection.icon} label={hostsSection.label} rail={rail} total={hostCount} />
          </ul>
        </nav>
        {hostId && (
          <>
            <GroupLabel rail={rail}>Current host</GroupLabel>
            <div className="mb-1.5 low:mb-1">
              <HostSwitcher hostId={hostId} rail={rail} />
            </div>
            <HostNav hostId={hostId} rail={rail} />
          </>
        )}
        <nav aria-label="Main">
          <GroupLabel rail={rail}>{adminGroup.label}</GroupLabel>
          <ul className="space-y-0.5 low:space-y-px">
            {admin.map((i) => (
              <NavItem key={i.label} to={i.to} end={i.end} active={mark(i)} icon={i.icon} label={i.label} rail={rail} />
            ))}
          </ul>
        </nav>
      </ScrollArea>
      <Dock user={state.user} rail={rail} version={version} onToggle={onToggle} />
    </div>
  );
}

function Collapse({ rail, onClick }: { rail: boolean; onClick: () => void }) {
  const label = rail ? "Expand sidebar" : "Collapse sidebar";
  const Icon = rail ? ChevronsRight : ChevronsLeft;
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      title={label}
      className="inline-flex size-8 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted hover:bg-surface-2 hover:text-fg"
    >
      <Icon aria-hidden="true" className="size-4" strokeWidth={1.75} />
    </button>
  );
}

/** The foot of the menu: the theme, then who is signed in, with the way to the account and out. */
function Dock({ user, rail, version, onToggle }: { user: User; rail: boolean; version: string; onToggle?: () => void }) {
  const { logout } = useAuth();
  const [theme, toggleTheme] = useTheme();
  const name = displayName(user);
  const role = user.isAdmin ? "administrator" : "user";
  const round = "inline-flex size-9 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted hover:bg-surface-2 hover:text-fg";
  if (rail)
    return (
      <div className="flex shrink-0 flex-col items-center gap-1 border-t border-line py-2">
        <button
          type="button"
          onClick={toggleTheme}
          aria-label={theme === "dark" ? "Use light theme" : "Use dark theme"}
          title={theme === "dark" ? "Use light theme" : "Use dark theme"}
          className={round}
        >
          {theme === "dark" ? <Sun className="size-4" /> : <Moon className="size-4" />}
        </button>
        <Link to="/settings/account" aria-label="Your account" title={`${name}, ${role}`} className={round}>
          <Avatar name={name} size={28} />
        </Link>
        {onToggle && <Collapse rail onClick={onToggle} />}
      </div>
    );
  const side = (on: boolean) =>
    `inline-flex h-10 cursor-pointer items-center justify-center gap-1.5 rounded-full text-xs font-semibold transition-colors lg:h-7 ${on ? "bg-solid text-fg shadow-sm ring-1 ring-line-strong" : "text-muted hover:text-fg"}`;
  return (
    <div className="shrink-0 space-y-2 border-t border-line pt-2.5 pb-3 low:space-y-1.5 low:pt-1.5 low:pb-2">
      <div role="group" aria-label="Theme" className="grid grid-cols-2 rounded-full border border-line bg-surface-2 p-0.5">
        <button type="button" aria-pressed={theme === "light"} title="Light theme" onClick={() => theme === "dark" && toggleTheme()} className={side(theme === "light")}>
          <Sun aria-hidden="true" className="size-3.5" />
          Daylight
        </button>
        <button type="button" aria-pressed={theme === "dark"} title="Dark theme" onClick={() => theme === "light" && toggleTheme()} className={side(theme === "dark")}>
          <Moon aria-hidden="true" className="size-3.5" />
          Midnight
        </button>
      </div>
      <div className="flex items-center gap-1 rounded-inner border border-line bg-surface p-1 pl-1.5">
        <Link to="/settings/account" title={`Your account: ${name}, ${role}`} className="flex min-w-0 flex-1 items-center gap-2.5 rounded-md py-0.5 hover:text-accent">
          <Avatar name={name} size={28} />
          <span className="min-w-0 leading-tight">
            <span className="sr-only">Your account: </span>
            <span className="block truncate text-sm font-semibold">{name}</span>
            <span className="figures block truncate text-xs text-muted">{version && `${APP_NAME} ${version}`}</span>
          </span>
        </Link>
        <button type="button" onClick={() => void logout()} aria-label="Sign out" title="Sign out" className={`${round} lg:size-8 hover:!bg-bad-bg hover:!text-bad`}>
          <LogOut aria-hidden="true" className="size-4" strokeWidth={1.75} />
        </button>
      </div>
    </div>
  );
}
